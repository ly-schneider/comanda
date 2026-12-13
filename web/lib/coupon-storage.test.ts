import { afterEach, describe, expect, it } from "vitest"
import type { CartItem } from "@/types/cart"
import {
  type ActiveCoupon,
  clearCoupon,
  couponChoicesLeft,
  estimateCouponDiscountCents,
  loadCoupon,
  needsChoice,
  saveCoupon,
} from "./coupon-storage"

function item(id: string, productId: string, quantity: number, totalPriceCents: number): CartItem {
  return { id, product: { id: productId, name: productId } as CartItem["product"], quantity, totalPriceCents }
}

const coupon = (quantity: number, percent = 100, expiresAt: string | null = null): ActiveCoupon => ({
  code: "c",
  label: "100er Club",
  percent,
  expiresAt,
  items: [{ productId: "burger", quantity }],
})

afterEach(() => clearCoupon())

describe("estimateCouponDiscountCents", () => {
  it("takes off the dearest units of the coupon's products", () => {
    const items = [item("a", "burger", 1, 900), item("b", "burger", 1, 1200), item("c", "mate", 1, 400)]
    expect(estimateCouponDiscountCents(items, coupon(1))).toBe(1200)
    expect(estimateCouponDiscountCents(items, coupon(5))).toBe(2100)
  })

  it("applies the coupon's percent per unit", () => {
    expect(estimateCouponDiscountCents([item("a", "burger", 2, 1000)], coupon(2, 50))).toBe(1000)
  })

  it("takes off nothing without a coupon", () => {
    expect(estimateCouponDiscountCents([item("a", "burger", 1, 900)], null)).toBe(0)
  })
})

describe("loadCoupon", () => {
  it("keeps a coupon without an expiry", () => {
    saveCoupon(coupon(1))
    expect(loadCoupon()?.code).toBe("c")
  })

  it("drops an expired coupon", () => {
    saveCoupon(coupon(1, 100, new Date(Date.now() - 1000).toISOString()))
    expect(loadCoupon()).toBeNull()
  })
})

describe("couponChoicesLeft", () => {
  const menu = { id: "menu", type: "bundle" as const }
  const shirt = { id: "shirt", type: "simple" as const, variants: [{ id: "m" }] as never }
  const mate = { id: "mate", type: "simple" as const }
  const products = [menu, shirt, mate]
  const withChoices: ActiveCoupon = {
    code: "c",
    label: "100er Club",
    percent: 100,
    expiresAt: null,
    items: [
      { productId: "menu", quantity: 1 },
      { productId: "mate", quantity: 2 },
      { productId: "shirt", quantity: 1 },
    ],
  }

  it("lists menus and products with variants that aren't in the basket yet", () => {
    expect(couponChoicesLeft(withChoices, products, () => 0)).toEqual(["menu", "shirt"])
  })

  it("drops a product once the basket holds the coupon's units", () => {
    expect(couponChoicesLeft(withChoices, products, (id) => (id === "menu" ? 1 : 0))).toEqual(["shirt"])
  })

  it("ignores products the shop no longer sells and works without a coupon", () => {
    expect(couponChoicesLeft(withChoices, [mate], () => 0)).toEqual([])
    expect(couponChoicesLeft(null, products, () => 0)).toEqual([])
  })

  it("tells simple products apart from those with choices", () => {
    expect(needsChoice(mate)).toBe(false)
    expect(needsChoice(menu)).toBe(true)
    expect(needsChoice(shirt)).toBe(true)
  })
})
