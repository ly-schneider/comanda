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
  // What booking these products would take off the order, and the total after it.
  discountCents: number
  totalCents: number
}

export interface Club100Booking {
  orderId: string
  label: string
  discountCents: number
  totalCents: number
}

export interface Club100BookingRemoved {
  orderId: string
  totalCents: number
}

function bearer(token: string) {
  return { Authorization: `Bearer ${token}` }
}

function bookingPath(orderId: string) {
  return `/v1/plugins/club100/orders/${encodeURIComponent(orderId)}/booking`
}

export function checkClub100(token: string, memberId: string, orderId: string) {
  return apiRequest<Club100Redeemable>("/v1/plugins/club100/redeemable", {
    method: "POST",
    headers: bearer(token),
    body: JSON.stringify({ memberId, orderId }),
  })
}

export function bookClub100(token: string, orderId: string, memberId: string, products: Club100ProductQuantity[]) {
  return apiRequest<Club100Booking>(bookingPath(orderId), {
    method: "POST",
    headers: bearer(token),
    body: JSON.stringify({ memberId, products }),
  })
}

export function removeClub100Booking(token: string, orderId: string) {
  return apiRequest<Club100BookingRemoved>(bookingPath(orderId), {
    method: "DELETE",
    headers: bearer(token),
  })
}

// What the POS tells the cashier for the club's answer.
export function club100Message(code: string | undefined): string {
  switch (code) {
    case "member_not_found":
      return "Diese Karte kennt der 100er Club nicht."
    case "member_inactive":
      return "Die Mitgliedschaft ist im Moment nicht gültig."
    case "not_redeemable":
      return "Für dieses Mitglied ist in dieser Bestellung nichts gratis."
    case "club_unavailable":
      return "Der 100er Club ist gerade nicht erreichbar."
    case "order_not_bookable":
      return "Diese Bestellung lässt sich nicht mehr mit dem 100er Club buchen."
    default:
      return "Das hat nicht geklappt. Bitte nochmals versuchen."
  }
}
