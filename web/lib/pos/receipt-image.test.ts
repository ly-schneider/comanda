import { describe, expect, it } from "vitest"
import {
  buildReceiptRows,
  formatMoney,
  formatReceiptDate,
  payMethodLabel,
  qrSegments,
  type ReceiptRow,
  refundMethodLabel,
} from "@/lib/pos/receipt-image"

// Byte-exact golden vector, identical to backend/internal/qrsign (TestGoldenVector)
// and the station qr-verify test.
const goldenToken =
  "A3RlbmFudF9zZWVkMUhTNzlVMXlIN1pkM2VT8QACcHJvZF9wb21tZXMxdnJudF9zaXplX3hsAnByb2RfY29sYTAwMQAAAAAAAAAAAAAAAAH-io89pj7lJ4n0DW50ZTd5NU-q3E4FX1v8VUvSkn9XVq1-1uea_qSnTtS8W4XlnIHsbk0yK6ZT94-xQy6RX6QF"

const texts = (rows: ReceiptRow[]) =>
  rows.flatMap((r) => (r.kind === "text" ? [r.text] : r.kind === "columns" ? [`${r.left} | ${r.right}`] : []))

describe("payMethodLabel", () => {
  it("masks the card's last four digits, for cards only", () => {
    expect(payMethodLabel("card", "1234")).toBe("Karte •••• 1234")
    expect(payMethodLabel("card")).toBe("Karte")
    expect(payMethodLabel("card", "   ")).toBe("Karte")
    expect(payMethodLabel("cash", "1234")).toBe("Bar")
    expect(payMethodLabel("twint", "1234")).toBe("TWINT")
    expect(payMethodLabel("CARD")).toBe("Karte")
  })

  it("labels gratis and capitalizes unknown methods", () => {
    expect(payMethodLabel("gratis_guest")).toBe("Gratis (Gast)")
    expect(payMethodLabel("gratis_vip")).toBe("Gratis (VIP)")
    expect(payMethodLabel("gratis_staff")).toBe("Gratis (Mitarbeiter)")
    expect(payMethodLabel("gratis_plugin")).toBe("Gratis")
    expect(payMethodLabel("voucher")).toBe("Voucher")
    expect(payMethodLabel("")).toBe("")
  })

  it("labels refund methods", () => {
    expect(refundMethodLabel("cash-out")).toBe("Cash-out")
    expect(refundMethodLabel("twint")).toBe("TWINT")
  })
})

describe("formatReceiptDate", () => {
  it("uses the order time, or now without one", () => {
    const ts = new Date(2026, 11, 13, 18, 5).getTime()
    expect(formatReceiptDate(ts, 0)).toBe("13.12.2026 18:05")
    expect(formatReceiptDate(undefined, ts)).toBe("13.12.2026 18:05")
    expect(formatReceiptDate(0, ts)).toBe("13.12.2026 18:05")
  })
})

describe("formatMoney", () => {
  it("prints francs with two decimals, negative too", () => {
    expect(formatMoney("CHF", 1250)).toBe("CHF 12.50")
    expect(formatMoney("CHF", -1200)).toBe("CHF -12.00")
  })
})

describe("qrSegments", () => {
  it("prints a v3 pickup token byte-mode and anything else as text", () => {
    const segments = qrSegments(goldenToken)
    expect(Array.isArray(segments)).toBe(true)
    const bytes = (segments as { data: Uint8Array }[])[0]!.data
    expect(bytes.length).toBe(144)
    expect(bytes[0]).toBe(0x03)
    expect(new TextDecoder("latin1").decode(bytes.slice(30, 42))).toBe("prod_pommes1")
    expect(qrSegments("https://acme.comanda.leys.ch/o/HS79U1yH7Zd3")).toBe(
      "https://acme.comanda.leys.ch/o/HS79U1yH7Zd3"
    )
  })
})

describe("buildReceiptRows", () => {
  const branding = { displayName: "BlessThun", address: "Seestrasse 1\n3600 Thun", currency: "CHF" }

  it("lays out a sale with items, a discount, deposits, the total and the pickup QR", () => {
    const rows = buildReceiptRows(
      {
        method: "card",
        cardLast4: "4242",
        totalCents: 1400,
        orderId: "ord1",
        orderTimestamp: new Date(2026, 11, 13, 18, 5).getTime(),
        items: [
          {
            title: "Burger",
            quantity: 2,
            unitPriceCents: 1200,
            depositCents: 200,
            configuration: [{ slot: "Sauce", choice: "BBQ" }],
          },
          { title: "100er Club", quantity: 1, unitPriceCents: -1200 },
          { title: "Wasser", quantity: 1, unitPriceCents: -1 },
        ],
        pickupQr: goldenToken,
        branding,
      },
      0
    )
    expect(texts(rows)).toEqual([
      "Abhol-Quittung",
      "2x Burger | CHF 24.00",
      "Sauce: BBQ",
      "Depot | CHF 4.00",
      "1x 100er Club | CHF -12.00",
      "1x Wasser",
      "Total | CHF 14.00",
      "Bestellung: ord1",
      "Zahlart: Karte •••• 4242",
      "13.12.2026 18:05",
      "BlessThun",
      "Seestrasse 1",
      "3600 Thun",
    ])
    expect(rows.some((r) => r.kind === "qr" && r.value === goldenToken)).toBe(true)
  })

  it("lays out a refund slip without total or QR", () => {
    const rows = buildReceiptRows(
      {
        kind: "refund",
        method: "cash-out",
        totalCents: 1200,
        refundCents: 500,
        orderId: "ord1",
        pickupQr: goldenToken,
      },
      new Date(2026, 11, 13, 18, 5).getTime()
    )
    expect(texts(rows)).toEqual([
      "Rückerstattung",
      "Rückerstattung | -CHF 5.00",
      "Bestellung: ord1",
      "Methode: Cash-out",
      "13.12.2026 18:05",
    ])
    expect(rows.some((r) => r.kind === "qr")).toBe(false)
  })

  it("lays out a re-issued pickup slip with the QR and no total", () => {
    const rows = buildReceiptRows(
      { kind: "pickup", method: "twint", totalCents: 1200, orderId: "ord1", pickupQr: goldenToken },
      new Date(2026, 11, 13, 18, 5).getTime()
    )
    expect(texts(rows)).toEqual(["Abhol-Quittung", "Bestellung: ord1", "Zahlart: TWINT", "13.12.2026 18:05"])
    expect(rows.some((r) => r.kind === "qr")).toBe(true)
  })
})
