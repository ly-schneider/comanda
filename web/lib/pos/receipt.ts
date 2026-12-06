import { renderReceiptImage } from "@/lib/pos/receipt-image"
import type { PosPaymentMethod } from "@/types/order-queue"

export type ReceiptBranding = {
  displayName: string
  address: string | null
  currency: string
}

// Absent ⇒ "sale".
export type ReceiptKind = "sale" | "refund" | "pickup"

export type ReceiptRefundMethod = "cash-out" | "twint"

export type Receipt = {
  kind?: ReceiptKind
  method: PosPaymentMethod | ReceiptRefundMethod
  totalCents: number
  // Included in totalCents (sale slips).
  depositCents?: number
  // Rendered negative on refund slips.
  refundCents?: number
  orderId?: string
  cardTransactionId?: string
  items?: Array<{
    title: string
    quantity: number
    unitPriceCents: number
    // Per-unit; the slip prints an indented "Depot" line at depositCents × quantity.
    depositCents?: number
    configuration?: Array<{ slot: string; choice: string }>
  }>
  pickupQr?: string | null
  branding?: ReceiptBranding
  orderTimestamp?: number
  cardLast4?: string
}

export type CardCheckoutPayload = {
  amountCents: number
  currency: string
  reference: string
  title?: string
  items?: string
}

export type PosBridge = {
  // Takes {image: base64 PNG at the printer's width, correlationId}.
  printImage?: (s: string) => void
  // Apps before printImage drew the receipt themselves from this JSON.
  print?: (s: string) => void
  payWithCard?: (p: CardCheckoutPayload | string) => void
}

export function buildCardCheckoutSummary(items: NonNullable<Receipt["items"]>): {
  title: string
  details: string
} {
  const title = items.map((it) => `${it.quantity}× ${it.title}`).join(", ")
  const details = items
    .map((it) => {
      const cfg = it.configuration?.map((c) => `${c.slot}: ${c.choice}`).join(", ")
      return cfg ? `${it.quantity}× ${it.title} (${cfg})` : `${it.quantity}× ${it.title}`
    })
    .join("\n")
  return { title, details }
}

export function getPosBridge(): PosBridge | undefined {
  return (globalThis as unknown as { PosBridge?: PosBridge }).PosBridge
}

export function canPrintReceipt(): boolean {
  const bridge = getPosBridge()
  return typeof bridge?.printImage === "function" || typeof bridge?.print === "function"
}

// Fire-and-forget; results arrive on the "comanda:print:result" window event.
export function printReceipt(receipt: Receipt): void {
  const bridge = getPosBridge()
  try {
    if (typeof bridge?.printImage === "function") {
      const image = renderReceiptImage(receipt)
      bridge.printImage(JSON.stringify({ image, correlationId: `print_${Date.now()}` }))
      return
    }
    bridge?.print?.(JSON.stringify(receipt))
  } catch {
    window.dispatchEvent(
      new CustomEvent("comanda:print:result", {
        detail: { success: false, error: "Die Quittung konnte nicht erstellt werden." },
      })
    )
  }
}
