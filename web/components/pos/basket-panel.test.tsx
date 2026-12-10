import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { BasketPanel } from "@/components/pos/basket-panel"
import type { CreateOrderResult } from "@/types/order-queue"

// One over-stock basket line: the cashier holds qty 1 but live stock (stockMap)
// reads 0, so the sold-out UI ("Ausverkauft") shows — until their own pending
// order goes in flight, at which point it must be suppressed.
const h = vi.hoisted(() => {
  const product = {
    id: "p1",
    type: "simple",
    name: "Cola",
    image: null,
    priceCents: 350,
    depositCents: 0,
    isActive: true,
    category: { id: "c1", name: "Drinks" },
    bundle: null,
  }
  const item = { id: "i1", product, quantity: 1, totalPriceCents: 350 }
  return {
    cart: { items: [item], totalCents: 350 },
    clearCart: vi.fn(),
    updateQuantity: vi.fn(),
    removeFromCart: vi.fn(),
    discount: {
      pluginKey: "club100",
      label: "100er Club",
      discountCents: 350,
      totalCents: 0,
      remove: vi.fn(() => Promise.resolve(350)),
    },
  }
})

vi.mock("@/contexts/cart-context", () => ({
  useCart: () => ({
    cart: h.cart,
    clearCart: h.clearCart,
    updateQuantity: h.updateQuantity,
    removeFromCart: h.removeFromCart,
    addToCart: vi.fn(),
  }),
}))
vi.mock("@/hooks/use-mobile", () => ({ useIsMobile: () => false }))
vi.mock("@/components/cart/use-best-bundle-suggestion", () => ({
  useBestBundleSuggestion: () => ({
    suggestion: null,
    allProductsReady: false,
    contiguous: false,
    startIndex: -1,
    endIndex: -1,
    dismissSuggestion: vi.fn(),
  }),
}))
vi.mock("@/components/plugins/plugin-slot", () => ({
  PluginSlot: ({ name, ctx }: { name: string; ctx: { applyDiscount?: (d: unknown) => void } }) =>
    name === "pos.gratis.actions" ? <button onClick={() => ctx.applyDiscount?.(h.discount)}>Testrabatt</button> : null,
}))

const OK_RESULT: CreateOrderResult = { ok: true, serverId: "o1", idempotencyKey: "k1" }

function renderPanel(overrides?: {
  createOrder?: () => Promise<CreateOrderResult>
  discardOrder?: () => Promise<void>
  submitOrder?: () => unknown
}) {
  const createOrder = vi.fn(overrides?.createOrder ?? (() => Promise.resolve(OK_RESULT)))
  const discardOrder = vi.fn(overrides?.discardOrder ?? (() => Promise.resolve()))
  const submitOrder = vi.fn<(...args: unknown[]) => unknown>(
    overrides?.submitOrder ?? (() => ({ localId: "l1", serverId: "o1" }))
  )
  render(
    <BasketPanel
      submitOrder={submitOrder as never}
      createOrder={createOrder as never}
      discardOrder={discardOrder as never}
      stockMap={new Map([["p1", 0]])}
    />
  )
  return { createOrder, discardOrder, submitOrder }
}

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
  h.discount.discountCents = 350
  h.discount.totalCents = 0
})

async function openGratisDialog() {
  fireEvent.click(screen.getByRole("button", { name: "Jetzt bezahlen" }))
  fireEvent.click(await screen.findByRole("button", { name: "Gratis" }))
  fireEvent.click(await screen.findByRole("button", { name: "Testrabatt" }))
}

describe("BasketPanel plugin discount from the Gratis dialog", () => {
  it("settles the order without a plugin when the server says nothing is left to pay", async () => {
    const { submitOrder } = renderPanel()

    await openGratisDialog()

    await waitFor(() => expect(submitOrder).toHaveBeenCalledTimes(1))
    const call = submitOrder.mock.calls[0]!
    expect(call[1]).toBe(0)
    expect(call[2]).toBe("gratis_plugin")
    expect(call[6]).toBeUndefined()
    expect(call[7]).toMatchObject({ serverId: "o1" })
    const receipt = call[3] as { items: Array<{ title: string; unitPriceCents: number }> }
    expect(receipt.items).toContainEqual(expect.objectContaining({ title: "100er Club", unitPriceCents: -350 }))
  })

  it("charges the server's total when a remainder is left", async () => {
    const { submitOrder } = renderPanel()
    h.discount.discountCents = 100
    h.discount.totalCents = 250

    await openGratisDialog()

    // Once in the basket summary, once in the tender dialog.
    expect(await screen.findAllByText("100er Club")).toHaveLength(2)
    expect(submitOrder).not.toHaveBeenCalled()

    fireEvent.click(await screen.findByRole("button", { name: "Mit TWINT bezahlen" }))
    fireEvent.click(screen.getByRole("button", { name: "TWINT-Zahlung abschliessen" }))

    await waitFor(() => expect(submitOrder).toHaveBeenCalledTimes(1))
    const call = submitOrder.mock.calls[0]!
    expect(call[1]).toBe(250)
    expect(call[2]).toBe("twint")
    expect(call[6]).toBeUndefined()
  })

  it("takes the discount off on the server and charges the full total again", async () => {
    const { submitOrder } = renderPanel()
    h.discount.discountCents = 100
    h.discount.totalCents = 250

    await openGratisDialog()
    fireEvent.click(await screen.findByRole("button", { name: "Entfernen" }))

    await waitFor(() => expect(h.discount.remove).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(screen.queryByText("100er Club")).not.toBeInTheDocument())

    fireEvent.click(await screen.findByRole("button", { name: "Mit TWINT bezahlen" }))
    fireEvent.click(screen.getByRole("button", { name: "TWINT-Zahlung abschliessen" }))

    await waitFor(() => expect(submitOrder).toHaveBeenCalledTimes(1))
    expect(submitOrder.mock.calls[0]![1]).toBe(350)
  })
})

describe("BasketPanel sold-out suppression while a checkout is in flight", () => {
  it("flags the over-stock line before checkout, then hides it once the hold is created", async () => {
    const { createOrder } = renderPanel()

    expect(screen.getByText("Ausverkauft")).toBeInTheDocument()

    fireEvent.click(screen.getByRole("button", { name: "Jetzt bezahlen" }))

    await waitFor(() => expect(createOrder).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(screen.queryByText("Ausverkauft")).not.toBeInTheDocument())
  })

  it("restores the sold-out flag when the till is locked mid-checkout", async () => {
    renderPanel()

    fireEvent.click(screen.getByRole("button", { name: "Jetzt bezahlen" }))
    await waitFor(() => expect(screen.queryByText("Ausverkauft")).not.toBeInTheDocument())

    act(() => {
      window.dispatchEvent(new Event("pos:lock"))
    })

    expect(await screen.findByText("Ausverkauft")).toBeInTheDocument()
  })

  it("releases the hold and restores the flag when the checkout is abandoned", async () => {
    const { discardOrder } = renderPanel()

    fireEvent.click(screen.getByRole("button", { name: "Jetzt bezahlen" }))
    await waitFor(() => expect(screen.queryByText("Ausverkauft")).not.toBeInTheDocument())

    fireEvent.click(screen.getByRole("button", { name: "Close" }))

    await waitFor(() => expect(discardOrder).toHaveBeenCalledWith("o1"))
    expect(await screen.findByText("Ausverkauft")).toBeInTheDocument()
  })

  it("hands the pre-created order to the tender so completing consumes the hold", async () => {
    const { submitOrder, discardOrder } = renderPanel()

    fireEvent.click(screen.getByRole("button", { name: "Jetzt bezahlen" }))
    fireEvent.click(await screen.findByRole("button", { name: "Mit TWINT bezahlen" }))
    fireEvent.click(screen.getByRole("button", { name: "TWINT-Zahlung abschliessen" }))

    await waitFor(() => expect(submitOrder).toHaveBeenCalledTimes(1))
    // The 8th argument is the pre-created order; its presence proves the tender
    // consumed the in-flight hold rather than leaving it to be discarded.
    expect(submitOrder.mock.calls[0]?.[7]).toMatchObject({ serverId: "o1" })
    expect(discardOrder).not.toHaveBeenCalled()
  })
})
