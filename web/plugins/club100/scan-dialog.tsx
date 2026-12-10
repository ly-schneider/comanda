"use client"

import { useCallback, useEffect, useRef, useState } from "react"
import QrScanner, { type QrScanResult } from "@/components/qr-scanner"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { isApiError } from "@/lib/api"
import { formatChf } from "@/lib/utils"
import type { CartItem } from "@/types/cart"
import { bookClub100, checkClub100, type Club100Booking, club100Message, type Club100Redeemable } from "./api"

interface Club100ScanDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  token: string
  orderId: string | undefined
  cartItems: CartItem[]
  onBooked: (booking: Club100Booking) => void
  onContinueWithout: () => void
}

type Failed = { code: string | undefined; retry: () => void }

const codeOf = (e: unknown) => (isApiError(e) ? e.code : undefined)

// Scan the member's card (or type what's under the QR code), let the club say
// what is free on the pending order, and book it before any money is taken.
// The server applies the discount; this only shows what it says.
export function Club100ScanDialog({
  open,
  onOpenChange,
  token,
  orderId,
  cartItems,
  onBooked,
  onContinueWithout,
}: Club100ScanDialogProps) {
  const [manual, setManual] = useState("")
  const [checked, setChecked] = useState<Club100Redeemable | null>(null)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<Failed | null>(null)
  const lockedRef = useRef(false)

  useEffect(() => {
    if (!open) return
    lockedRef.current = false
    setManual("")
    setChecked(null)
    setFailed(null)
  }, [open])

  const check = useCallback(
    async (memberId: string) => {
      const id = memberId.trim()
      if (!id || !orderId) return
      setBusy(true)
      setFailed(null)
      try {
        setChecked(await checkClub100(token, id, orderId))
      } catch (e) {
        lockedRef.current = false
        setFailed({ code: codeOf(e), retry: () => void check(id) })
      } finally {
        setBusy(false)
      }
    },
    [token, orderId]
  )

  const handleScan = useCallback(
    (result: QrScanResult) => {
      if (lockedRef.current) return
      lockedRef.current = true
      void check(result.text)
    },
    [check]
  )

  const book = useCallback(async () => {
    if (!checked || !orderId) return
    setBusy(true)
    setFailed(null)
    try {
      onBooked(await bookClub100(token, orderId, checked.memberId, checked.products))
    } catch (e) {
      const code = codeOf(e)
      if (code !== "club_unavailable") {
        // A decline means the credit changed since the check: scan again.
        setChecked(null)
        lockedRef.current = false
      }
      setFailed({ code, retry: () => void book() })
    } finally {
      setBusy(false)
    }
  }, [token, orderId, checked, onBooked])

  const nameOf = (productId: string, fallback?: string) =>
    cartItems.find((it) => it.product.id === productId)?.product.name ?? fallback ?? productId

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[85vh] flex-col">
        <DialogHeader>
          <DialogTitle>100er Club</DialogTitle>
          <DialogDescription>Karte scannen oder die Nummer unter dem QR-Code eintippen.</DialogDescription>
        </DialogHeader>

        {!checked && (
          <div className="space-y-3">
            {open && <QrScanner fps={10} maxWidthRem={24} onResult={handleScan} />}
            <form
              className="flex gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                void check(manual)
              }}
            >
              <Input
                value={manual}
                onChange={(e) => setManual(e.target.value)}
                placeholder="Mitglieder-Nummer"
                autoComplete="off"
                disabled={busy}
              />
              <Button type="submit" variant="outline" disabled={busy || !manual.trim() || !orderId}>
                Prüfen
              </Button>
            </form>
          </div>
        )}

        {checked && (
          <div className="space-y-3">
            <p className="text-lg font-semibold">{checked.displayName}</p>
            <ul className="space-y-1 text-sm">
              {checked.products.map((p) => (
                <li key={p.productId} className="flex justify-between">
                  <span>
                    {p.quantity}× {nameOf(p.productId, p.name)}
                  </span>
                  <span className="text-green-700">gratis</span>
                </li>
              ))}
              <li className="flex justify-between border-t pt-1 font-medium">
                <span>100er Club</span>
                <span className="text-green-700">−{formatChf(checked.discountCents)}</span>
              </li>
              <li className="flex justify-between font-medium">
                <span>Noch zu bezahlen</span>
                <span>{formatChf(checked.totalCents)}</span>
              </li>
            </ul>
          </div>
        )}

        {failed && (
          <p role="alert" className="text-sm text-red-600">
            {club100Message(failed.code)}
          </p>
        )}

        <DialogFooter className="flex-wrap gap-2">
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            Abbrechen
          </Button>
          {failed && (
            <Button variant="outline" onClick={onContinueWithout} disabled={busy}>
              Ohne 100er Club weiter
            </Button>
          )}
          {failed?.code === "club_unavailable" && (
            <Button onClick={failed.retry} disabled={busy}>
              Nochmals versuchen
            </Button>
          )}
          {checked && failed?.code !== "club_unavailable" && (
            <Button onClick={book} disabled={busy || !orderId}>
              Gratis buchen
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
