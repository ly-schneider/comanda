"use client"

import { useParams, useRouter } from "next/navigation"
import { useEffect, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import { useCart } from "@/contexts/cart-context"
import { getCouponByCode } from "@/lib/api/coupons"
import { listProducts } from "@/lib/api/products"
import { couponChoicesLeft, needsChoice, saveCoupon } from "@/lib/coupon-storage"

// A coupon's link: put its free products in the basket and go to checkout.
// Menus and products with variants are picked in the shop first, which opens
// the choice for them. The guest can add paid products before paying.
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
        const expired = coupon.expiresAt !== null && new Date(coupon.expiresAt).getTime() <= Date.now()
        if (coupon.status !== "open" || expired) {
          setMessage("Dieser Gratis-Link ist abgelaufen oder wurde schon verwendet.")
          return
        }
        const { items: products } = await listProducts({ visible: true })
        for (const item of coupon.items) {
          const product = products.find((p) => p.id === item.productId)
          if (!product || needsChoice(product)) continue
          const missing = item.quantity - getTotalProductQuantity(product.id)
          for (let i = 0; i < missing; i++) addToCart(product)
        }
        const active = {
          code,
          label: coupon.label,
          percent: coupon.percent,
          expiresAt: coupon.expiresAt,
          items: coupon.items.map(({ productId, quantity }) => ({ productId, quantity })),
        }
        saveCoupon(active)
        router.replace(couponChoicesLeft(active, products, getTotalProductQuantity).length > 0 ? "/" : "/checkout")
      } catch {
        setMessage("Diesen Gratis-Link gibt es nicht.")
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
