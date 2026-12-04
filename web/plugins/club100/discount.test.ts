import { describe, expect, it } from "vitest"
import type { CartItem } from "@/types/cart"
import { club100Basket, computeClub100Discount } from "./discount"

function item(id: string, productId: string, quantity: number, totalPriceCents: number): CartItem {
  return {
    id,
    product: { id: productId, name: productId } as CartItem["product"],
    quantity,
    totalPriceCents,
  }
}

describe("club100Basket", () => {
  it("lists each product once with its variants added up", () => {
    expect(
      club100Basket([item("a", "burger", 1, 900), item("b", "burger", 2, 1100), item("c", "mate", 1, 400)])
    ).toEqual([
      { productId: "burger", name: "burger", quantity: 3 },
      { productId: "mate", name: "mate", quantity: 1 },
    ])
  })
})

describe("computeClub100Discount", () => {
  it("makes exactly what the club allows free", () => {
    const d = computeClub100Discount(
      [item("a", "burger", 2, 900), item("c", "mate", 1, 400)],
      [{ productId: "burger", quantity: 1 }]
    )
    expect(d?.totalDiscountCents).toBe(900)
    expect(d?.items).toEqual([
      { cartItemId: "a", productId: "burger", productName: "burger", discountedQuantity: 1, unitPriceCents: 900 },
    ])
  })

  it("takes the dearest variant of a product first", () => {
    const d = computeClub100Discount(
      [item("a", "burger", 1, 900), item("b", "burger", 1, 1100)],
      [{ productId: "burger", quantity: 1 }]
    )
    expect(d?.items[0]?.cartItemId).toBe("b")
    expect(d?.totalDiscountCents).toBe(1100)
  })

  it("never gives away more units than the basket holds", () => {
    const d = computeClub100Discount([item("a", "burger", 1, 900)], [{ productId: "burger", quantity: 3 }])
    expect(d?.items[0]?.discountedQuantity).toBe(1)
  })

  it("gives nothing when the club named nothing in the basket", () => {
    expect(computeClub100Discount([item("a", "burger", 1, 900)], [])).toBeNull()
    expect(computeClub100Discount([item("a", "burger", 1, 900)], [{ productId: "mate", quantity: 1 }])).toBeNull()
  })
})
