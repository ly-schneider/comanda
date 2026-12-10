import { afterEach, describe, expect, it } from "vitest"
import type { CartItem } from "@/types/cart"
import { type ActiveCoupon, clearCoupon, estimateCouponDiscountCents, loadCoupon, saveCoupon } from "./coupon-storage"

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
