import { apiRequest } from "../api"

export type CouponStatus = "open" | "redeemed" | "expired" | "cancelled"

export interface CouponPublic {
  status: CouponStatus
  label: string
  // Percent off each discounted unit; 100 means free.
  percent: number
  expiresAt: string | null
  items: { productId: string; name: string; image: string | null; quantity: number }[]
}

export interface CouponAdmin {
  id: string
  issuer: string | null
  reference: string | null
  status: CouponStatus
  label: string
  percent: number
  items: { productId: string; quantity: number }[]
  uses: number
  maxUses: number | null
  expiresAt: string | null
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
