"use client"

import { ArrowLeft, ShoppingCart } from "lucide-react"
import { useRouter, useSearchParams } from "next/navigation"
import { useEffect, useRef, useState } from "react"
import { AuthNudgeBanner } from "@/components/auth/auth-nudge"
import { CartItemDisplay } from "@/components/cart/cart-item-display"
import { CartTotalSummary } from "@/components/cart/cart-total-summary"
import { InlineBundleGroup } from "@/components/cart/inline-bundle-group"
import { ProductConfigurationModal } from "@/components/cart/product-configuration-modal"
import { useBestBundleSuggestion } from "@/components/cart/use-best-bundle-suggestion"
import { Button } from "@/components/ui/button"
import { useCart } from "@/contexts/cart-context"
import { buildSoldOutMap, soldOutErrorForItem, type SoldOutMap, takeSoldOut } from "@/lib/checkout-sold-out"
import { type ActiveCoupon, estimateCouponDiscountCents, loadCoupon } from "@/lib/coupon-storage"
import { cartDepositCents, formatChf } from "@/lib/utils"
import { CartItem } from "@/types/cart"

export default function CheckoutClient() {
  const { cart, updateQuantity, removeFromCart } = useCart()
  const [editingItem, setEditingItem] = useState<CartItem | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [soldOut, setSoldOut] = useState<SoldOutMap>(new Map())
  const [coupon, setCoupon] = useState<ActiveCoupon | null>(null)

  useEffect(() => {
    setCoupon(loadCoupon())
  }, [])

  const couponCents = estimateCouponDiscountCents(cart.items, coupon)
  const router = useRouter()

  // Picked up when the payment step bounces back here after a sold-out result.
  useEffect(() => {
    const items = takeSoldOut()
    if (!items.length) return
    setSoldOut(buildSoldOutMap(items))
    setError("Ein Artikel ist nicht mehr verfügbar. Bitte passe deinen Warenkorb an.")
  }, [])
  const sp = useSearchParams()
  const from = sp.get("from")
  const footerRef = useRef<HTMLDivElement>(null)
  const [footerHeight, setFooterHeight] = useState(0)

  // Measure footer height to ensure last cart item isn’t obscured
  useEffect(() => {
    const el = footerRef.current
    if (!el) return

    const update = () => setFooterHeight(el.offsetHeight || 0)
    update()

    let ro: ResizeObserver | null = null
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(() => update())
      ro.observe(el)
    }

    const onResize = () => update()
    window.addEventListener("resize", onResize)

    return () => {
      window.removeEventListener("resize", onResize)
      if (ro) ro.disconnect()
    }
  }, [cart.items.length, loading, error])

  const handlePay = async () => {
    setLoading(true)
    setError(null)
    try {
      router.push("/checkout/payment")
    } catch (e: unknown) {
      const message = e instanceof Error ? e.message : "Fehler beim Starten der Zahlung"
      setError(message)
    } finally {
      setLoading(false)
    }
  }

  const { suggestion, contiguous, startIndex, endIndex, dismissSuggestion } = useBestBundleSuggestion()

  return (
    <div className="flex flex-1 flex-col">
      <main
        className="container mx-auto flex-1 overflow-y-auto px-4 pt-4"
        style={{ paddingBottom: footerHeight ? footerHeight + 16 : 16 }}
      >
        <h2 className="mb-4 text-2xl font-semibold">Warenkorb</h2>

        {/* Soft sign-in encouragement */}
        <AuthNudgeBanner />

        <div>
          {cart.items.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <ShoppingCart className="text-muted-foreground mb-4 size-10" />
              <p className="text-muted-foreground text-lg font-semibold">Warenkorb ist leer</p>
            </div>
          ) : (
            <div className="divide-border mt-4 -mb-5 flex flex-col divide-y [&>*]:py-5 [&>*:first-child]:pt-0">
              {(() => {
                const rows: React.ReactNode[] = []
                if (suggestion && contiguous && startIndex >= 0 && endIndex >= startIndex) {
                  for (let i = 0; i < startIndex; i++) {
                    const item = cart.items[i]!
                    rows.push(
                      <CartItemDisplay
                        key={item.id}
                        item={item}
                        onUpdateQuantity={(q) => updateQuantity(item.id, q)}
                        onRemove={() => removeFromCart(item.id)}
                        onEdit={() => setEditingItem(item)}
                        error={soldOutErrorForItem(soldOut, item)}
                      />
                    )
                  }
                  const grouped = cart.items.slice(startIndex, endIndex + 1)
                  rows.push(
                    <InlineBundleGroup
                      key={`group-${grouped.map((g) => g.id).join("-")}`}
                      suggestion={suggestion}
                      items={grouped}
                      onEditItem={(it) => setEditingItem(it)}
                      onDismiss={dismissSuggestion}
                    />
                  )
                  for (let i = endIndex + 1; i < cart.items.length; i++) {
                    const item = cart.items[i]!
                    rows.push(
                      <CartItemDisplay
                        key={item.id}
                        item={item}
                        onUpdateQuantity={(q) => updateQuantity(item.id, q)}
                        onRemove={() => removeFromCart(item.id)}
                        onEdit={() => setEditingItem(item)}
                        error={soldOutErrorForItem(soldOut, item)}
                      />
                    )
                  }
                } else {
                  for (const item of cart.items) {
                    rows.push(
                      <CartItemDisplay
                        key={item.id}
                        item={item}
                        onUpdateQuantity={(q) => updateQuantity(item.id, q)}
                        onRemove={() => removeFromCart(item.id)}
                        onEdit={() => setEditingItem(item)}
                        error={soldOutErrorForItem(soldOut, item)}
                      />
                    )
                  }
                }
                return rows
              })()}
            </div>
          )}
        </div>
      </main>

      <div ref={footerRef} className="bg-background fixed right-0 bottom-0 left-0 z-50 p-4">
        <div className="mx-auto flex max-w-xl flex-col gap-3">
          {cart.items.length > 0 && error && <p className="text-sm text-red-600">{error}</p>}
          {coupon && couponCents > 0 && (
            <p className="text-sm text-green-700">
              Gutschein «{coupon.label}»: −{formatChf(couponCents)}
            </p>
          )}
          {cart.items.length > 0 && (
            <div className="py-2">
              <CartTotalSummary
                productCents={cart.totalCents - couponCents}
                depositCents={cartDepositCents(cart.items)}
                itemCount={cart.items.length}
              />
            </div>
          )}

          {cart.items.length > 0 ? (
            <div className="flex items-center justify-between gap-3">
              <Button
                onClick={() => {
                  if (from === "cancel") {
                    router.push("/")
                  } else {
                    router.back()
                  }
                }}
                size="icon"
                variant="outline"
                className="size-12 shrink-0 rounded-full bg-white text-black"
              >
                <ArrowLeft className="size-5" />
              </Button>

              <Button
                className="rounded-pill h-12 flex-1 text-base font-medium md:min-w-64 md:flex-none"
                onClick={handlePay}
                disabled={loading}
              >
                {loading
                  ? "Weiterleiten…"
                  : cart.totalCents - couponCents + cartDepositCents(cart.items) === 0
                    ? "Weiter"
                    : "Mit TWINT bezahlen"}
              </Button>
            </div>
          ) : (
            <div>
              <Button
                variant="outline"
                className="rounded-pill h-12 w-full bg-white text-base font-medium text-black"
                onClick={() => {
                  if (from === "cancel") {
                    router.push("/")
                  } else {
                    router.back()
                  }
                }}
              >
                <ArrowLeft className="mr-2 size-5" />
                Zurück
              </Button>
            </div>
          )}
        </div>
      </div>

      {editingItem && (
        <ProductConfigurationModal
          product={editingItem.product}
          isOpen={true}
          onClose={() => setEditingItem(null)}
          initialConfiguration={editingItem.configuration}
          initialConfigurationVariants={editingItem.configurationVariants}
          editingItemId={editingItem.id}
        />
      )}
    </div>
  )
}
