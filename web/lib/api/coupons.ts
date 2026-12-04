import { apiRequest } from "../api"

export type CouponStatus = "open" | "redeemed" | "expired" | "cancelled"

export interface CouponPublic {
  status: CouponStatus
  label: string
  expiresAt: string
  items: { productId: string; name: string; image: string | null; quantity: number }[]
}

export interface CouponAdmin {
  id: string
  source: string
  reference: string
  status: CouponStatus
  label: string
  items: { productId: string; quantity: number }[]
  orderId: string | null
  expiresAt: string
  createdAt: string
}

export function getCouponByCode(code: string) {
  return apiRequest<CouponPublic>(`/v1/coupons/code/${encodeURIComponent(code)}`)
}

export async function listCoupons(token: string) {
  const res = await apiRequest<{ items: CouponAdmin[] }>("/v1/coupons", {
    headers: { Authorization: `Bearer ${token}` },
  })
  return res.items
}

export function cancelCoupon(token: string, id: string) {
  return apiRequest<CouponAdmin>(`/v1/coupons/${encodeURIComponent(id)}/cancel`, {
    method: "POST",
    headers: { Authorization: `Bearer ${token}` },
  })
}
