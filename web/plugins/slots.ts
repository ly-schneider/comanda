import type { ComponentType } from "react"
import type { CartItem } from "@/types/cart"
import type { TenantPluginUpdate } from "@/types/plugin"

export type PluginSlotName =
  | "pos.gratis.actions"
  | "admin.settings.section"
  | "admin.stations.actions"
  | "device.pairing.actions"
  | "platform.plugin.config"

export type PluginDiscount = {
  pluginKey: string
  label: string
  amountCents: number
  paymentData: unknown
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

export type PlatformPluginConfigProps = {
  tenantId: string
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
