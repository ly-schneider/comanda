import { hasVariants } from "@/lib/variants"
import type { ProductDTO } from "@/types"
import type { CartItem } from "@/types/cart"

// The coupon the guest opened from its link, kept for this tab until the order
// with it is paid. The server decides the real discount; this only estimates it
// for the basket before the order exists.
export interface ActiveCoupon {
  code: string
  label: string
  percent: number
  expiresAt: string | null
  items: { productId: string; quantity: number }[]
}

const KEY = "comanda.coupon"

export function loadCoupon(): ActiveCoupon | null {
  try {
    const raw = sessionStorage.getItem(KEY)
    if (!raw) return null
    const coupon = JSON.parse(raw) as ActiveCoupon
    if (coupon.expiresAt && new Date(coupon.expiresAt).getTime() <= Date.now()) {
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

// Estimate only: per product the dearest units, the way the server picks them.
export function estimateCouponDiscountCents(items: CartItem[], coupon: ActiveCoupon | null): number {
  if (!coupon) return 0
  const percent = coupon.percent ?? 100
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
      discount += units * Math.round((item.totalPriceCents * percent) / 100)
    }
  }
  return discount
}

// Menus and products with variants can't go into the basket from the coupon
// link, because the guest still picks the choices.
export function needsChoice(product: Pick<ProductDTO, "type" | "variants">): boolean {
  return product.type !== "simple" || hasVariants(product)
}

// The coupon's products that need a choice and aren't in the basket yet.
export function couponChoicesLeft(
  coupon: ActiveCoupon | null,
  products: Pick<ProductDTO, "id" | "type" | "variants">[],
  inCart: (productId: string) => number
): string[] {
  if (!coupon) return []
  return coupon.items
    .filter(({ productId, quantity }) => {
      const product = products.find((p) => p.id === productId)
      return product !== undefined && needsChoice(product) && inCart(productId) < quantity
    })
    .map(({ productId }) => productId)
}
