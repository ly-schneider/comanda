import type { CartItem } from "@/types/cart"
import type { Club100ProductQuantity } from "./api"

export interface Club100DiscountItem {
  cartItemId: string
  productId: string
  productName: string
  discountedQuantity: number
  unitPriceCents: number
}

export interface Club100Discount {
  items: Club100DiscountItem[]
  totalDiscountCents: number
}

// The basket as the club expects it: each product once, all variants added up.
export function club100Basket(cartItems: CartItem[]): Club100ProductQuantity[] {
  const byProduct = new Map<string, Club100ProductQuantity>()
  for (const item of cartItems) {
    const current = byProduct.get(item.product.id)
    if (current) current.quantity += item.quantity
    else
      byProduct.set(item.product.id, { productId: item.product.id, name: item.product.name, quantity: item.quantity })
  }
  return Array.from(byProduct.values())
}

// The club names products and quantities; the till makes the dearest units of
// each product free, the way the backend books them.
export function computeClub100Discount(cartItems: CartItem[], free: Club100ProductQuantity[]): Club100Discount | null {
  const items: Club100DiscountItem[] = []
  let totalDiscountCents = 0
  for (const { productId, quantity } of free) {
    let left = quantity
    const lines = cartItems
      .filter((item) => item.product.id === productId)
      .sort((a, b) => b.totalPriceCents - a.totalPriceCents)
    for (const item of lines) {
      if (left <= 0) break
      const discountedQuantity = Math.min(item.quantity, left)
      left -= discountedQuantity
      totalDiscountCents += discountedQuantity * item.totalPriceCents
      items.push({
        cartItemId: item.id,
        productId,
        productName: item.product.name,
        discountedQuantity,
        unitPriceCents: item.totalPriceCents,
      })
    }
  }
  return items.length > 0 ? { items, totalDiscountCents } : null
}
