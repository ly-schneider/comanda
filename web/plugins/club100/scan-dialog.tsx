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
import { bookClub100, checkClub100, club100Message, type Club100Redeemable } from "./api"
import { club100Basket, type Club100Discount, computeClub100Discount } from "./discount"

interface Club100ScanDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  token: string
  orderId: string | undefined
  cartItems: CartItem[]
  onBooked: (member: Club100Redeemable, discount: Club100Discount) => void
}

const codeOf = (e: unknown) => (isApiError(e) ? e.code : undefined)

// Scan the member's card (or type what's under the QR code), let the club say
// what is free, and book it before the cashier takes any money.
export function Club100ScanDialog({ open, onOpenChange, token, orderId, cartItems, onBooked }: Club100ScanDialogProps) {
  const [manual, setManual] = useState("")
  const [checked, setChecked] = useState<Club100Redeemable | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const lockedRef = useRef(false)

  useEffect(() => {
    if (!open) return
    lockedRef.current = false
    setManual("")
    setChecked(null)
    setError(null)
  }, [open])

  const check = useCallback(
    async (memberId: string) => {
      const id = memberId.trim()
      if (!id) return
      setBusy(true)
      setError(null)
      try {
        setChecked(await checkClub100(token, id, club100Basket(cartItems)))
      } catch (e) {
        lockedRef.current = false
        setError(club100Message(codeOf(e)))
      } finally {
        setBusy(false)
      }
    },
    [token, cartItems]
  )

  const handleScan = useCallback(
    (result: QrScanResult) => {
      if (lockedRef.current) return
      lockedRef.current = true
      void check(result.text)
    },
    [check]
  )

  const discount = checked ? computeClub100Discount(cartItems, checked.products) : null

  async function book() {
    if (!checked || !discount || !orderId) return
    setBusy(true)
    setError(null)
    try {
      await bookClub100(token, orderId, checked.memberId, checked.displayName, checked.products)
      onBooked(checked, discount)
    } catch (e) {
      // A decline means the credit changed since the check: ask again.
      setChecked(null)
      lockedRef.current = false
      setError(club100Message(codeOf(e)))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[85vh] flex-col">
        <DialogHeader>
          <DialogTitle>100 Club</DialogTitle>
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
              <Button type="submit" variant="outline" disabled={busy || !manual.trim()}>
                Prüfen
              </Button>
            </form>
          </div>
        )}

        {checked && (
          <div className="space-y-3">
            <p className="text-lg font-semibold">{checked.displayName}</p>
            {discount ? (
              <ul className="space-y-1 text-sm">
                {discount.items.map((item) => (
                  <li key={item.cartItemId} className="flex justify-between">
                    <span>
                      {item.discountedQuantity}× {item.productName}
                    </span>
                    <span className="text-green-700">−{formatChf(item.discountedQuantity * item.unitPriceCents)}</span>
                  </li>
                ))}
                <li className="flex justify-between border-t pt-1 font-medium">
                  <span>Gratis</span>
                  <span className="text-green-700">−{formatChf(discount.totalDiscountCents)}</span>
                </li>
              </ul>
            ) : (
              <p className="text-sm text-amber-600">{club100Message("not_redeemable")}</p>
            )}
          </div>
        )}

        {error && (
          <p role="alert" className="text-sm text-red-600">
            {error}
          </p>
        )}

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            Abbrechen
          </Button>
          {checked && (
            <Button onClick={book} disabled={busy || !discount || !orderId}>
              Gratis buchen
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
