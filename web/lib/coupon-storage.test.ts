import { describe, expect, it } from "vitest"
import type { CartItem } from "@/types/cart"
import { couponDiscountCents } from "./coupon-storage"

function item(id: string, productId: string, quantity: number, totalPriceCents: number): CartItem {
  return { id, product: { id: productId, name: productId } as CartItem["product"], quantity, totalPriceCents }
}

const coupon = (quantity: number) => ({
  code: "c",
  label: "100er Club",
  expiresAt: new Date(Date.now() + 60_000).toISOString(),
  items: [{ productId: "burger", quantity }],
})

describe("couponDiscountCents", () => {
  it("takes off the dearest units of the coupon's products", () => {
    const items = [item("a", "burger", 1, 900), item("b", "burger", 1, 1200), item("c", "mate", 1, 400)]
    expect(couponDiscountCents(items, coupon(1))).toBe(1200)
    expect(couponDiscountCents(items, coupon(5))).toBe(2100)
  })

  it("takes off nothing without a coupon", () => {
    expect(couponDiscountCents([item("a", "burger", 1, 900)], null)).toBe(0)
  })
})
