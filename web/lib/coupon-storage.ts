import type { CartItem } from "@/types/cart"

// The coupon the guest opened from its link, kept for this tab until the order
// is placed. The server decides what is free; this only shows it.
export interface ActiveCoupon {
  code: string
  label: string
  expiresAt: string
  items: { productId: string; quantity: number }[]
}

const KEY = "comanda.coupon"

export function loadCoupon(): ActiveCoupon | null {
  try {
    const raw = sessionStorage.getItem(KEY)
    if (!raw) return null
    const coupon = JSON.parse(raw) as ActiveCoupon
    if (new Date(coupon.expiresAt).getTime() <= Date.now()) {
      sessionStorage.removeItem(KEY)
      return null
    }
    return coupon
  } catch {
    return null
  }
}

export function saveCoupon(coupon: ActiveCoupon) {
  try {
    sessionStorage.setItem(KEY, JSON.stringify(coupon))
  } catch {}
}

export function clearCoupon() {
  try {
    sessionStorage.removeItem(KEY)
  } catch {}
}

// What the coupon takes off the basket: per product the dearest units, the
// way the checkout prices them.
export function couponDiscountCents(items: CartItem[], coupon: ActiveCoupon | null): number {
  if (!coupon) return 0
  let discount = 0
  for (const { productId, quantity } of coupon.items) {
    let left = quantity
    const lines = items
      .filter((item) => item.product.id === productId)
      .sort((a, b) => b.totalPriceCents - a.totalPriceCents)
    for (const item of lines) {
      if (left <= 0) break
      const units = Math.min(item.quantity, left)
      left -= units
      discount += units * item.totalPriceCents
    }
  }
  return discount
}
