"use client"

import { useParams, useRouter } from "next/navigation"
import { useEffect, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import { useCart } from "@/contexts/cart-context"
import { getCouponByCode } from "@/lib/api/coupons"
import { listProducts } from "@/lib/api/products"
import { saveCoupon } from "@/lib/coupon-storage"

// A coupon's link: put its free products in the basket and go to checkout.
// The guest can add paid products before paying.
export default function CouponPage() {
  const { code } = useParams<{ code: string }>()
  const router = useRouter()
  const { addToCart, getTotalProductQuantity } = useCart()
  const [message, setMessage] = useState<string | null>(null)
  const started = useRef(false)

  useEffect(() => {
    if (started.current) return
    started.current = true
    ;(async () => {
      try {
        const coupon = await getCouponByCode(code)
        if (coupon.status !== "open" || new Date(coupon.expiresAt).getTime() <= Date.now()) {
          setMessage(
            coupon.status === "redeemed"
              ? "Dieser Gutschein ist schon eingelöst."
              : "Dieser Gutschein ist nicht mehr gültig."
          )
          return
        }
        const { items: products } = await listProducts({ visible: true })
        for (const item of coupon.items) {
          const product = products.find((p) => p.id === item.productId)
          // Products with choices (variants, menus) are picked in the shop.
          if (!product || product.type !== "simple" || (product.variants?.length ?? 0) > 0) continue
          const missing = item.quantity - getTotalProductQuantity(product.id)
          for (let i = 0; i < missing; i++) addToCart(product)
        }
        saveCoupon({
          code,
          label: coupon.label,
          expiresAt: coupon.expiresAt,
          items: coupon.items.map(({ productId, quantity }) => ({ productId, quantity })),
        })
        router.replace("/checkout")
      } catch {
        setMessage("Diesen Gutschein gibt es nicht.")
      }
    })()
  }, [code, router, addToCart, getTotalProductQuantity])

  return (
    <main className="container mx-auto flex flex-1 flex-col items-center justify-center gap-4 px-4 py-16 text-center">
      {message ? (
        <>
          <p className="text-lg">{message}</p>
          <Button onClick={() => router.push("/")}>Zum Sortiment</Button>
        </>
      ) : (
        <p className="text-muted-foreground">Gutschein wird geladen …</p>
      )}
    </main>
  )
}
