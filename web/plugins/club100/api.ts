import { apiRequest } from "@/lib/api"

export interface Club100ProductQuantity {
  productId: string
  name?: string
  quantity: number
}

export interface Club100Redeemable {
  memberId: string
  displayName: string
  products: Club100ProductQuantity[]
}

export interface Club100Booking {
  orderId: string
  memberName: string
  products: Club100ProductQuantity[]
}

function bearer(token: string) {
  return { Authorization: `Bearer ${token}` }
}

export function checkClub100(token: string, memberId: string, products: Club100ProductQuantity[]) {
  return apiRequest<Club100Redeemable>("/v1/plugins/club100/redeemable", {
    method: "POST",
    headers: bearer(token),
    body: JSON.stringify({ memberId, products }),
  })
}

export function bookClub100(
  token: string,
  orderId: string,
  memberId: string,
  memberName: string,
  products: Club100ProductQuantity[]
) {
  return apiRequest<Club100Booking>(`/v1/plugins/club100/orders/${encodeURIComponent(orderId)}/booking`, {
    method: "POST",
    headers: bearer(token),
    body: JSON.stringify({ memberId, memberName, products }),
  })
}

// What the till tells the cashier for the club's answer.
export function club100Message(code: string | undefined): string {
  switch (code) {
    case "member_not_found":
      return "Diese Karte kennt der 100 Club nicht."
    case "member_inactive":
      return "Die Mitgliedschaft ist gerade nicht gültig."
    case "not_redeemable":
      return "Im Warenkorb ist nichts gratis für dieses Mitglied."
    case "club_unavailable":
      return "Der 100 Club ist gerade nicht erreichbar. Bitte normal bezahlen."
    case "order_not_bookable":
      return "Diese Bestellung lässt sich nicht mehr mit dem 100 Club buchen."
    default:
      return "Das hat nicht geklappt. Bitte nochmals versuchen."
  }
}
