"use client"

import { Ticket } from "lucide-react"
import { useState } from "react"
import { Button } from "@/components/ui/button"
import { getDeviceToken } from "@/lib/device-auth"
import type { SlotComponentProps } from "@/plugins/slots"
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
        aria-label="100 Club"
      >
        <Ticket className="size-10" />
        <span className="text-base font-medium">100 Club</span>
      </Button>
      <Club100ScanDialog
        open={open}
        onOpenChange={setOpen}
        token={token}
        orderId={ctx.orderId}
        cartItems={ctx.cartItems}
        onBooked={(member, discount) => {
          setOpen(false)
          // The booking is on the order already; the payment only names the plugin.
          ctx.applyDiscount({
            pluginKey: "club100",
            label: `100 Club · ${member.displayName}`,
            amountCents: discount.totalDiscountCents,
            paymentData: {},
          })
        }}
      />
    </>
  )
}
