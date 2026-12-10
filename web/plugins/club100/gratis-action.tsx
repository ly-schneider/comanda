"use client"

import { Ticket } from "lucide-react"
import { useState } from "react"
import { Button } from "@/components/ui/button"
import { getDeviceToken } from "@/lib/device-auth"
import type { SlotComponentProps } from "@/plugins/slots"
import { removeClub100Booking } from "./api"
import { Club100ScanDialog } from "./scan-dialog"

export default function Club100GratisAction({ ctx }: SlotComponentProps<"pos.gratis.actions">) {
  const [open, setOpen] = useState(false)
  const token = getDeviceToken()

  if (!token) return null

  return (
    <>
      <Button
        className="flex h-28 flex-col items-center justify-center gap-2 rounded-xl"
        variant="outline"
        onClick={() => setOpen(true)}
        aria-label="100er Club"
      >
        <Ticket className="size-10" />
        <span className="text-base font-medium">100er Club</span>
      </Button>
      <Club100ScanDialog
        open={open}
        onOpenChange={setOpen}
        token={token}
        orderId={ctx.orderId}
        cartItems={ctx.cartItems}
        onContinueWithout={() => {
          setOpen(false)
          ctx.applyDiscount(null)
        }}
        onBooked={(booking) => {
          setOpen(false)
          ctx.applyDiscount({
            pluginKey: "club100",
            label: booking.label,
            discountCents: booking.discountCents,
            totalCents: booking.totalCents,
            remove: async () => (await removeClub100Booking(token, booking.orderId)).totalCents,
          })
        }}
      />
    </>
  )
}
