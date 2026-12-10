"use client"

import { useEffect, useState } from "react"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { isApiError } from "@/lib/api"
import { cancelCoupon, type CouponAdmin, listCoupons } from "@/lib/api/coupons"
import type { SlotComponentProps } from "@/plugins/slots"

const STATUS: Record<CouponAdmin["status"], string> = {
  open: "Offen",
  redeemed: "Eingelöst",
  expired: "Abgelaufen",
  cancelled: "Storniert",
}

// The coupons the 100er Club used: shop links from the club's system and the
// ones the POS created while booking. An open one can be withdrawn here.
export default function Club100AdminSettings({ ctx }: SlotComponentProps<"admin.settings.section">) {
  const { token } = ctx
  const [coupons, setCoupons] = useState<CouponAdmin[]>([])
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState<string | null>(null)

  useEffect(() => {
    if (!token) return
    listCoupons(token)
      .then(setCoupons)
      .catch((e) => setError(e instanceof Error ? e.message : "Laden fehlgeschlagen"))
  }, [token])

  async function cancel(id: string) {
    setBusy(id)
    setError(null)
    try {
      const updated = await cancelCoupon(token, id)
      setCoupons((list) => list.map((c) => (c.id === id ? updated : c)))
    } catch (e) {
      setError(
        isApiError(e) && e.code === "coupon_in_use"
          ? "Mit diesem Gutschein wird gerade bezahlt."
          : "Stornieren hat nicht geklappt."
      )
    } finally {
      setBusy(null)
    }
  }

  return (
    <Card className="rounded-2xl">
      <CardHeader>
        <CardTitle>100er Club – Gutscheine</CardTitle>
      </CardHeader>
      <CardContent className="space-y-2">
        {error && (
          <p role="alert" className="text-destructive text-sm">
            {error}
          </p>
        )}
        {coupons.length === 0 && <p className="text-muted-foreground text-sm">Noch keine Gutscheine.</p>}
        <ul className="divide-y">
          {coupons.map((c) => (
            <li key={c.id} className="flex items-center justify-between gap-3 py-2 text-sm">
              <span>
                {new Date(c.createdAt).toLocaleString("de-CH")} · {c.items.reduce((n, i) => n + i.quantity, 0)} Artikel
                {c.percent < 100 ? ` · ${c.percent} %` : ""} · {STATUS[c.status]}
              </span>
              {c.status === "open" && (
                <Button size="sm" variant="outline" onClick={() => cancel(c.id)} disabled={busy === c.id}>
                  Stornieren
                </Button>
              )}
            </li>
          ))}
        </ul>
      </CardContent>
    </Card>
  )
}
