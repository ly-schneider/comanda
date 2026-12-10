import type { ComponentType } from "react"
import type { CartItem } from "@/types/cart"
import type { TenantPluginUpdate } from "@/types/plugin"

export type PluginSlotName =
  | "pos.gratis.actions"
  | "admin.settings.section"
  | "admin.stations.actions"
  | "device.pairing.actions"
  | "platform.plugin.config"

// A discount a plugin booked on the server for the pending checkout order. From
// then on the POS charges the server's total.
export type PluginDiscount = {
  pluginKey: string
  label: string
  discountCents: number
  // Deposits included. Zero means nothing is left to pay.
  totalCents: number
  // Takes the discount off the order again and returns the full total.
  remove: () => Promise<number>
}

export type PosGratisActionsCtx = {
  cartItems: CartItem[]
  // The pending order the checkout holds, so a plugin can book against it
  // before any money is taken.
  orderId?: string
  applyDiscount: (discount: PluginDiscount | null) => void
}

export type AdminSettingsSectionCtx = {
  token: string
}

export type AdminStationsActionsCtx = {
  token: string
}

export type DevicePairingActionsCtx = {
  deviceType: "POS" | "STATION"
}

export type PlatformFetch = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>

export type PlatformPluginConfigProps = {
  tenantId: string
  // The platform admin's authenticated fetch, for the plugin's own platform calls.
  fetchAuth: PlatformFetch
  pluginKey: string
  config: Record<string, unknown>
  secretsConfiguredAt: string | null
  onSave: (patch: TenantPluginUpdate) => Promise<void>
  saving: boolean
}

export type PluginSlotCtx = {
  "pos.gratis.actions": PosGratisActionsCtx
  "admin.settings.section": AdminSettingsSectionCtx
  "admin.stations.actions": AdminStationsActionsCtx
  "device.pairing.actions": DevicePairingActionsCtx
}

export type SlotComponentProps<Name extends keyof PluginSlotCtx> = {
  ctx: PluginSlotCtx[Name]
  config: Record<string, unknown>
}

export type PluginSlotComponents = {
  [Name in keyof PluginSlotCtx]?: ComponentType<SlotComponentProps<Name>>
} & {
  "platform.plugin.config"?: ComponentType<PlatformPluginConfigProps>
}
