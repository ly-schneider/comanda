import { apiRequest } from "../api"

export interface CheckoutItem {
  productId: string
  quantity: number
  bundleSelections?: { slotId: string; productId: string; variantId?: string }[]
  variantId?: string
}

export interface CreateOrderRequest {
  items: CheckoutItem[]
  contactEmail?: string
  // From a coupon's link. The server applies the discount and, for a club's
  // coupon, books with the club first; it may decline.
  couponCode?: string
}

export interface CreateOrderResponse {
  id: string
  status: string
  // After discounts, deposits included.
  totalCents: number
  discountCents?: number
}

export interface InitiatePaymentRequest {
  method: "twint"
  channel: "web"
  returnUrl: string
}

export interface InitiatePaymentResponse {
  orderId: string
  method: string
  redirectUrl?: string
  gatewayId?: number
}

export interface PaymentStatusResponse {
  id: string
  orderId: string
  status: "pending" | "paid" | "cancelled" | "refunded"
  method?: string
  amountCents?: number
}

export async function createOrder(body: CreateOrderRequest, accessToken?: string) {
  return apiRequest<CreateOrderResponse>("/v1/orders", {
    method: "POST",
    body: JSON.stringify(body),
    headers: accessToken ? { Authorization: `Bearer ${accessToken}` } : undefined,
  })
}

export async function initiatePayment(orderId: string, body: InitiatePaymentRequest, accessToken?: string) {
  return apiRequest<InitiatePaymentResponse>(`/v1/orders/${orderId}/payment`, {
    method: "POST",
    body: JSON.stringify(body),
    headers: accessToken ? { Authorization: `Bearer ${accessToken}` } : undefined,
  })
}

export async function getPaymentStatus(orderId: string) {
  return apiRequest<PaymentStatusResponse>(`/v1/orders/${orderId}/payment`, {
    method: "GET",
  })
}
