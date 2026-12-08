import { create as createQr, type QRCodeSegment } from "qrcode"
import { base64UrlToBytes } from "@/lib/base64url"
import type { Receipt } from "@/lib/pos/receipt"

// 58 mm thermal paper at 203 dpi.
const WIDTH = 384
const PADDING = 10
const LINE_SPACING = 8
const TOP_PAD = 12
const QR_SIZE = 288
const QR_MARGIN = 2
const INDENT = 16

// The WebView renders "sans-serif" with the system font, as the app did.
export const RECEIPT_FONTS = {
  title: "500 34px sans-serif",
  item: "22px sans-serif",
  total: "500 26px sans-serif",
  small: "18px sans-serif",
} as const

export type ReceiptFont = keyof typeof RECEIPT_FONTS

export type ReceiptRow =
  | { kind: "gap"; height: number }
  | { kind: "text"; text: string; font: ReceiptFont; center?: boolean; indent?: number }
  | { kind: "columns"; left: string; right: string; font: ReceiptFont; indent?: number }
  | { kind: "qr"; value: string }

export type PrintableReceipt = Receipt

export function formatMoney(currency: string, cents: number): string {
  return `${currency} ${(cents / 100).toFixed(2)}`
}

export function formatReceiptDate(orderTimestamp: number | undefined, now: number): string {
  const d = new Date(orderTimestamp && orderTimestamp > 0 ? orderTimestamp : now)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${pad(d.getDate())}.${pad(d.getMonth() + 1)}.${d.getFullYear()} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function payMethodLabel(method: string, cardLast4?: string): string {
  const labels: Record<string, string> = {
    twint: "TWINT",
    cash: "Bar",
    card: "Karte",
    gratis_guest: "Gratis (Gast)",
    gratis_vip: "Gratis (VIP)",
    gratis_staff: "Gratis (Mitarbeiter)",
    gratis_plugin: "Gratis",
  }
  const base = labels[method.toLowerCase()] ?? (method ? method[0]!.toUpperCase() + method.slice(1) : method)
  return method.toLowerCase() === "card" && cardLast4?.trim() ? `${base} •••• ${cardLast4.trim()}` : base
}

export function refundMethodLabel(method: string): string {
  const labels: Record<string, string> = {
    twint: "TWINT",
    "cash-out": "Cash-out",
    cashout: "Cash-out",
    cash: "Bar",
    card: "Karte",
  }
  return labels[method.toLowerCase()] ?? method
}

// -1 means "no price" (a line printed without an amount); a discount is negative.
const NO_PRICE = -1

/** The receipt's rows, top to bottom: a sale receipt, a refund slip or a re-issued pickup slip. */
export function buildReceiptRows(r: PrintableReceipt, now: number): ReceiptRow[] {
  const kind = r.kind ?? "sale"
  const currency = r.branding?.currency ?? "CHF"
  const rows: ReceiptRow[] = []

  rows.push({ kind: "gap", height: TOP_PAD })
  rows.push({
    kind: "text",
    text: kind === "refund" ? "Rückerstattung" : "Abhol-Quittung",
    font: "title",
    center: true,
  })
  rows.push({ kind: "gap", height: LINE_SPACING })

  for (const it of r.items ?? []) {
    const qtyTitle = `${it.quantity}x ${it.title}`
    if (it.unitPriceCents !== NO_PRICE) {
      rows.push({
        kind: "columns",
        left: qtyTitle,
        right: formatMoney(currency, it.unitPriceCents * it.quantity),
        font: "item",
      })
    } else {
      rows.push({ kind: "text", text: qtyTitle, font: "item" })
    }
    for (const c of it.configuration ?? []) {
      rows.push({ kind: "text", text: `${c.slot}: ${c.choice}`, font: "small", indent: INDENT })
    }
    if (it.depositCents && it.depositCents > 0) {
      rows.push({
        kind: "columns",
        left: "Depot",
        right: formatMoney(currency, it.depositCents * it.quantity),
        font: "small",
        indent: INDENT,
      })
    }
  }
  rows.push({ kind: "gap", height: LINE_SPACING })

  if (kind === "sale" && r.totalCents >= 0) {
    rows.push({ kind: "columns", left: "Total", right: formatMoney(currency, r.totalCents), font: "total" })
  }
  if (kind === "refund") {
    const amount = r.refundCents ?? r.totalCents
    if (amount >= 0)
      rows.push({ kind: "columns", left: "Rückerstattung", right: `-${formatMoney(currency, amount)}`, font: "total" })
  }

  if (kind !== "refund" && r.pickupQr) {
    rows.push({ kind: "gap", height: LINE_SPACING * 2 })
    rows.push({ kind: "qr", value: r.pickupQr })
    rows.push({ kind: "gap", height: LINE_SPACING })
  }

  rows.push({ kind: "gap", height: LINE_SPACING })
  rows.push({ kind: "text", text: `Bestellung: ${r.orderId || "-"}`, font: "small" })
  if (r.method) {
    const line =
      kind === "refund"
        ? `Methode: ${refundMethodLabel(r.method)}`
        : `Zahlart: ${payMethodLabel(r.method, r.cardLast4)}`
    rows.push({ kind: "text", text: line, font: "small" })
  }
  rows.push({ kind: "text", text: formatReceiptDate(r.orderTimestamp, now), font: "small" })
  if (r.branding?.displayName) rows.push({ kind: "text", text: r.branding.displayName, font: "small" })
  for (const line of (r.branding?.address ?? "").split("\n")) {
    if (line.trim()) rows.push({ kind: "text", text: line.trim(), font: "small" })
  }
  rows.push({ kind: "gap", height: kind === "sale" ? 16 : 4 })
  return rows
}

/**
 * The QR's content: a v3 pickup token is base64url of raw binary whose first
 * byte is 0x03, printed byte-mode so the station reads the bytes back exactly.
 * Anything else is a text QR.
 */
export function qrSegments(value: string): string | QRCodeSegment[] {
  const bytes = base64UrlToBytes(value.trim())
  if (bytes && bytes.length > 64 && bytes[0] === 0x03) return [{ data: bytes, mode: "byte" }]
  return value
}

type Ctx = CanvasRenderingContext2D

function lineHeight(ctx: Ctx, font: ReceiptFont): { height: number; ascent: number } {
  ctx.font = RECEIPT_FONTS[font]
  const m = ctx.measureText("Hg")
  const ascent = m.fontBoundingBoxAscent ?? m.actualBoundingBoxAscent
  const descent = m.fontBoundingBoxDescent ?? m.actualBoundingBoxDescent
  return { height: Math.ceil(ascent + descent) + LINE_SPACING, ascent }
}

function ellipsize(ctx: Ctx, text: string, maxWidth: number): string {
  if (ctx.measureText(text).width <= maxWidth) return text
  let s = text
  while (s && ctx.measureText(s + "…").width > maxWidth) s = s.slice(0, -1)
  return s + "…"
}

function drawQr(ctx: Ctx, value: string, y: number) {
  const qr = createQr(qrSegments(value), { errorCorrectionLevel: "M" })
  const n = qr.modules.size
  const total = n + QR_MARGIN * 2
  const scale = Math.floor(QR_SIZE / total)
  const x0 = Math.floor((WIDTH - QR_SIZE) / 2) + Math.floor((QR_SIZE - total * scale) / 2) + QR_MARGIN * scale
  const y0 = y + Math.floor((QR_SIZE - total * scale) / 2) + QR_MARGIN * scale
  ctx.fillStyle = "#000"
  for (let row = 0; row < n; row++) {
    for (let col = 0; col < n; col++) {
      if (qr.modules.get(row, col)) ctx.fillRect(x0 + col * scale, y0 + row * scale, scale, scale)
    }
  }
}

function rowHeight(ctx: Ctx, row: ReceiptRow): number {
  switch (row.kind) {
    case "gap":
      return row.height
    case "qr":
      return QR_SIZE + LINE_SPACING
    default:
      return lineHeight(ctx, row.font).height
  }
}

// Thermal printers are 1-bit. Light anti-aliasing greys count as black so thin
// strokes print solid instead of breaking up.
function toBlackAndWhite(ctx: Ctx, width: number, height: number) {
  const img = ctx.getImageData(0, 0, width, height)
  const d = img.data
  for (let i = 0; i < d.length; i += 4) {
    const lum = 0.299 * d[i]! + 0.587 * d[i + 1]! + 0.114 * d[i + 2]!
    const v = lum < 170 ? 0 : 255
    d[i] = d[i + 1] = d[i + 2] = v
    d[i + 3] = 255
  }
  ctx.putImageData(img, 0, 0)
}

/** Draws the receipt at the printer's width and returns it as base64 PNG. */
export function renderReceiptImage(receipt: PrintableReceipt, now = Date.now()): string {
  const rows = buildReceiptRows(receipt, now)
  const canvas = document.createElement("canvas")
  canvas.width = WIDTH
  const measure = canvas.getContext("2d")
  if (!measure) throw new Error("canvas unavailable")
  canvas.height = Math.max(
    200,
    rows.reduce((h, r) => h + rowHeight(measure, r), 0)
  )

  const ctx = canvas.getContext("2d")!
  ctx.fillStyle = "#fff"
  ctx.fillRect(0, 0, canvas.width, canvas.height)
  ctx.textBaseline = "alphabetic"
  const contentWidth = WIDTH - PADDING * 2

  let y = 0
  for (const row of rows) {
    const h = rowHeight(ctx, row)
    if (row.kind === "qr") {
      drawQr(ctx, row.value, y)
    } else if (row.kind === "text") {
      const { ascent } = lineHeight(ctx, row.font)
      ctx.fillStyle = "#000"
      const indent = row.indent ?? 0
      const text = ellipsize(ctx, row.text, contentWidth - indent)
      const x = row.center ? Math.max(PADDING, (WIDTH - ctx.measureText(text).width) / 2) : PADDING + indent
      ctx.fillText(text, x, y + ascent)
    } else if (row.kind === "columns") {
      const { ascent } = lineHeight(ctx, row.font)
      ctx.fillStyle = "#000"
      const indent = row.indent ?? 0
      const rightWidth = ctx.measureText(row.right).width
      const left = ellipsize(ctx, row.left, Math.max(0, contentWidth - rightWidth - 8 - indent))
      ctx.fillText(left, PADDING + indent, y + ascent)
      ctx.fillText(row.right, WIDTH - PADDING - rightWidth, y + ascent)
    }
    y += h
  }

  toBlackAndWhite(ctx, canvas.width, canvas.height)
  return canvas.toDataURL("image/png").slice("data:image/png;base64,".length)
}
