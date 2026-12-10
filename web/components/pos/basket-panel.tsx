"use client"

import { Banknote, Check, CreditCard, Gift, Printer, QrCode, ShoppingCart, XCircle } from "lucide-react"
import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { CartItemDisplay } from "@/components/cart/cart-item-display"
import { InlineBundleGroup } from "@/components/cart/inline-bundle-group"
import { ProductConfigurationModal } from "@/components/cart/product-configuration-modal"
import { useBestBundleSuggestion } from "@/components/cart/use-best-bundle-suggestion"
import { GratisTypeDialog } from "@/components/pos/gratis-type-dialog"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { useBranding } from "@/contexts/branding-context"
import { useCart } from "@/contexts/cart-context"
import { useIsMobile } from "@/hooks/use-mobile"
import { buildSoldOutMap, soldOutErrorForItem, type SoldOutMap } from "@/lib/checkout-sold-out"
import {
  buildCardCheckoutSummary,
  type CardCheckoutPayload,
  getPosBridge as getBridge,
  type Receipt,
  type ReceiptBranding,
  type ReceiptRefundMethod,
} from "@/lib/pos/receipt"
import { cartDepositCents, formatChf } from "@/lib/utils"
import { findVariant, hasVariants } from "@/lib/variants"
import type { PluginDiscount } from "@/plugins/slots"

import type { CartItem, CartItemConfigurationVariants } from "@/types/cart"
import type { PosFulfillmentMode } from "@/types/jeton"
import type {
  CardMeta,
  CreateOrderResult,
  GratisInfo,
  PluginPayment,
  PosPaymentMethod,
  PreCreatedOrder,
  QueuedOrder,
  QueuedOrderItem,
  ReceiptItem,
} from "@/types/order-queue"
import type { ProductSummaryDTO } from "@/types/product"

type Tender = PosPaymentMethod | null

type JetonTotal = { id: string; name: string; color: string; count: number }

function toBundleSelections(config?: Record<string, string>, configVariants?: CartItemConfigurationVariants) {
  if (!config) return undefined
  return Object.entries(config).map(([slotId, productId]) => ({
    slotId,
    productId,
    variantId: configVariants?.[slotId]?.id,
  }))
}

function buildOrderItems(items: CartItem[]) {
  return items.map((it) => ({
    productId: it.product.id,
    quantity: it.quantity,
    bundleSelections: toBundleSelections(it.configuration, it.configurationVariants),
    variantId: it.variantId,
  }))
}

function textColorForBg(hex: string) {
  const h = (hex || "").replace("#", "")
  if (h.length !== 6) return "#0f172a"
  const r = parseInt(h.slice(0, 2), 16) / 255
  const g = parseInt(h.slice(2, 4), 16) / 255
  const b = parseInt(h.slice(4, 6), 16) / 255
  const luminance = 0.299 * r + 0.587 * g + 0.114 * b
  return luminance > 0.55 ? "#0f172a" : "#ffffff"
}

interface BasketPanelProps {
  mode?: PosFulfillmentMode
  submitOrder: (
    items: QueuedOrderItem[],
    totalCents: number,
    paymentMethod: PosPaymentMethod,
    receiptData?: { items: ReceiptItem[]; pickupQr: string | null },
    gratisInfo?: GratisInfo,
    cardMeta?: CardMeta,
    plugin?: PluginPayment,
    preCreated?: PreCreatedOrder
  ) => QueuedOrder | null
  // createOrder places the online pending order + hold before the tender modal
  // opens; discardOrder releases it when the cashier abandons the checkout.
  createOrder: (items: QueuedOrderItem[]) => Promise<CreateOrderResult>
  discardOrder: (serverId: string) => Promise<void>
  stockMap?: Map<string, number>
}

export function BasketPanel({ mode = "QR_CODE", submitOrder, createOrder, discardOrder, stockMap }: BasketPanelProps) {
  const { cart, updateQuantity, removeFromCart, clearCart } = useCart()
  const { displayName, legal, currency } = useBranding()
  const receiptBranding: ReceiptBranding = {
    displayName,
    address: legal.address,
    currency,
  }
  const isMobile = useIsMobile()

  // True while our own pending order holds stock (Bezahlen pressed, not yet
  // tendered or discarded). The SSE decrement from that hold would otherwise flag
  // the cashier's own basket as sold out.
  const [checkoutInFlight, setCheckoutInFlight] = useState(false)
  const [checkoutOrderId, setCheckoutOrderId] = useState<string | undefined>(undefined)

  const getMaxQuantity = useCallback(
    (item: CartItem): number | null => {
      if (checkoutInFlight || !stockMap || item.product.type === "bundle") return null
      const key = item.variantId ?? item.product.id
      return stockMap.get(key) ?? null
    },
    [stockMap, checkoutInFlight]
  )
  const { suggestion, contiguous, startIndex, endIndex, dismissSuggestion } = useBestBundleSuggestion()
  const [showCheckout, setShowCheckout] = useState(false)
  const [tender, setTender] = useState<Tender>(null)
  const [received, setReceived] = useState<string>("")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [startingCheckout, setStartingCheckout] = useState(false)
  const [soldOut, setSoldOut] = useState<SoldOutMap>(new Map())
  // The online pending order created when Bezahlen is pressed; a tender consumes
  // it, and any abandon path discards it (releasing the hold). transferringRef
  // guards the checkout→card / checkout→gratis hand-off from being read as an abandon.
  const checkoutOrderRef = useRef<PreCreatedOrder | null>(null)
  const transferringRef = useRef(false)
  const [editingItem, setEditingItem] = useState<CartItem | null>(null)
  const [showReceipt, setShowReceipt] = useState(false)
  const [receipt, setReceipt] = useState<Receipt | null>(null)
  const [printing, setPrinting] = useState(false)
  const [printed, setPrinted] = useState(false)
  const [printError, setPrintError] = useState<string | null>(null)
  const [hasPosBridge, setHasPosBridge] = useState(false)
  const [canPrint, setCanPrint] = useState(false)
  const [canPayWithCard, setCanPayWithCard] = useState(false)
  const [showCard, setShowCard] = useState(false)
  const [cardProcessing, setCardProcessing] = useState(false)
  const [cardSuccess, setCardSuccess] = useState(false)
  const [cardError, setCardError] = useState<string | null>(null)
  const [cardRef, setCardRef] = useState<string | null>(null)
  const [cardPrintInProgress, setCardPrintInProgress] = useState(false)
  const [cardPrintDone, setCardPrintDone] = useState(false)
  const [printErrorDialog, setPrintErrorDialog] = useState<string | null>(null)
  const [jetonSummary, setJetonSummary] = useState<{
    items: JetonTotal[]
    orderId?: string
    payment?: PosPaymentMethod
    receiptPayload?: Receipt & { orderTimestamp?: number }
    missingJeton?: boolean
  } | null>(null)
  const [showGratisDialog, setShowGratisDialog] = useState(false)
  const [pluginDiscount, setPluginDiscount] = useState<PluginDiscount | null>(null)
  // The pending order's total as the server last reported it (after a plugin
  // booked or removed a discount). It wins over the basket's own sum.
  const [serverTotalCents, setServerTotalCents] = useState<number | null>(null)
  const [removingDiscount, setRemovingDiscount] = useState(false)
  const originalTotal = cart.totalCents
  // Deposit is never discounted (refunded on return, not revenue). Real tenders
  // collect it; gratis comps stay product-only.
  const depositCents = cartDepositCents(cart.items)
  const payableTotal = serverTotalCents ?? originalTotal + depositCents
  const receivedCents = useMemo(() => Math.round((parseFloat(received || "0") || 0) * 100), [received])
  const changeCents = Math.max(0, receivedCents - payableTotal)
  const scrollRef = useRef<HTMLDivElement>(null)
  const prevItemCount = useRef(cart.items.length)
  const pendingPrintsRef = useRef<
    Map<string, { template: Omit<Receipt, "orderId" | "pickupQr"> & { orderTimestamp?: number } }>
  >(new Map())
  const cartIsEmpty = cart.items.length === 0
  const itemTileClass = "border-border bg-card rounded-xl border p-3"
  const jetonMode = mode === "JETON" || mode === "HYBRID"
  const shouldPrint = mode !== "JETON"
  const resolveBundleSelections = useCallback((item: CartItem) => {
    if (item.product.type !== "bundle" || !item.configuration) return []
    const slots = item.product.bundle?.slots || []
    const selections: ProductSummaryDTO[] = []
    for (const [slotId, productId] of Object.entries(item.configuration)) {
      const slot = slots.find((s) => s.id === slotId)
      const choice = slot?.options?.find((p) => p.id === productId)
      if (choice) selections.push(choice)
    }
    return selections
  }, [])
  const hasMissingJeton = useMemo(() => {
    for (const it of cart.items) {
      if (it.product.type === "bundle") {
        const selections = resolveBundleSelections(it)
        const configuredSlots = Object.keys(it.configuration || {})
        if (configuredSlots.length === 0 || selections.length < configuredSlots.length) return true
        for (const choice of selections) {
          if (!choice.jeton) return true
        }
      } else if (!it.product?.jeton) {
        return true
      }
    }
    return false
  }, [cart.items, resolveBundleSelections])
  const computeJetonTotals = useCallback((): JetonTotal[] => {
    const totals = new Map<string, JetonTotal>()
    for (const it of cart.items) {
      if (it.product.type === "bundle") {
        const selections = resolveBundleSelections(it)
        for (const choice of selections) {
          const jeton = choice.jeton
          if (!jeton) continue
          const existing = totals.get(jeton.id)
          if (existing) existing.count += it.quantity
          else totals.set(jeton.id, { id: jeton.id, name: jeton.name, color: jeton.color, count: it.quantity })
        }
        continue
      }
      const jeton = it.product.jeton
      if (!jeton) continue
      const existing = totals.get(jeton.id)
      if (existing) existing.count += it.quantity
      else totals.set(jeton.id, { id: jeton.id, name: jeton.name, color: jeton.color, count: it.quantity })
    }
    return Array.from(totals.values()).sort((a, b) => a.name.localeCompare(b.name))
  }, [cart.items, resolveBundleSelections])
  const buildPrintItems = useCallback(
    (includeDeposit = true, discount: PluginDiscount | null = pluginDiscount): NonNullable<Receipt["items"]> => {
      const lines: NonNullable<Receipt["items"]> = cart.items.map((it) => {
        const cfg: Array<{ slot: string; choice: string }> = []
        if (it.product.type === "bundle" && it.configuration && it.product.bundle?.slots) {
          for (const [slotId, productId] of Object.entries(it.configuration)) {
            const slot = it.product.bundle!.slots.find((s) => s.id === slotId)
            const choice = slot?.options?.find((p) => p.id === productId)
            const variantValue = it.configurationVariants?.[slotId]?.value
            if (slot && choice) {
              cfg.push({ slot: slot.name, choice: variantValue ? `${choice.name} (${variantValue})` : choice.name })
            }
          }
        }
        let title = it.product.name
        if (it.variantId && hasVariants(it.product)) {
          const variant = findVariant(it.product, it.variantId)
          if (variant) title = `${title} (${variant.value})`
        }
        return {
          title,
          quantity: it.quantity,
          unitPriceCents: it.totalPriceCents,
          depositCents: includeDeposit ? it.product.depositCents || undefined : undefined,
          configuration: cfg.length ? cfg : undefined,
        }
      })
      if (discount && discount.discountCents > 0) {
        lines.push({ title: discount.label, quantity: 1, unitPriceCents: -discount.discountCents })
      }
      return lines
    },
    [cart.items, pluginDiscount]
  )
  const generatePickupQr = useCallback((order: QueuedOrder) => {
    if (order.serverQrPayload) return order.serverQrPayload
    return `${window.location.origin}/o/${order.serverId}`
  }, [])

  useEffect(() => {
    const handler = (ev: Event) => {
      const synced = (ev as CustomEvent<QueuedOrder>).detail
      if (!synced?.serverId) return
      const entry = pendingPrintsRef.current.get(synced.localId)
      if (!entry) return
      pendingPrintsRef.current.delete(synced.localId)

      const finalReceipt: Receipt & { orderTimestamp?: number } = {
        ...entry.template,
        orderId: synced.serverId,
        pickupQr: generatePickupQr(synced),
      }
      try {
        getBridge()?.print?.(JSON.stringify(finalReceipt))
      } catch {}

      setJetonSummary((prev) => {
        if (!prev || prev.orderId !== synced.localId) return prev
        return { ...prev, orderId: synced.serverId, receiptPayload: finalReceipt }
      })
    }
    window.addEventListener("comanda:pos:order-server-id", handler as EventListener)
    return () => window.removeEventListener("comanda:pos:order-server-id", handler as EventListener)
  }, [generatePickupQr])

  useEffect(() => {
    const onLock = () => {
      setShowCheckout(false)
      setShowReceipt(false)
      setTender(null)
      setEditingItem(null)
      setPluginDiscount(null)
      setServerTotalCents(null)
      setCheckoutInFlight(false)
      setCheckoutOrderId(undefined)
    }
    window.addEventListener("pos:lock", onLock)
    return () => window.removeEventListener("pos:lock", onLock)
  }, [])

  // Auto-scroll to bottom when new items are added
  useEffect(() => {
    if (cart.items.length > prevItemCount.current && scrollRef.current) {
      scrollRef.current.scrollTo({ top: scrollRef.current.scrollHeight, behavior: "smooth" })
    }
    prevItemCount.current = cart.items.length
  }, [cart.items.length])

  const cartItemsKey = useMemo(() => cart.items.map((i) => `${i.id}:${i.quantity}`).join(","), [cart.items])
  useEffect(() => {
    setPluginDiscount(null)
    setServerTotalCents(null)
    setSoldOut(new Map())
  }, [cartItemsKey])

  // Listen for native print results from the Android WebView bridge
  useEffect(() => {
    const onPrintResult = (ev: Event) => {
      try {
        const ce = ev as CustomEvent<{ success?: boolean; error?: string }>
        const detail = ce.detail || {}
        if (showReceipt) {
          // Manual print dialog path
          setPrinting(false)
          if (detail.success) setPrinted(true)
          else setPrintError(detail.error || "Drucken fehlgeschlagen")
        } else if (showCard) {
          // Card success screen background printing progress
          setCardPrintInProgress(false)
          if (detail.success) {
            setCardPrintDone(true)
            setTimeout(() => setShowCard(false), 1200)
          } else {
            setPrintErrorDialog(detail.error || "Drucken fehlgeschlagen")
          }
        } else {
          // Background printing path — only surface errors (ignore "no_paired_printer" as it's expected in Jeton mode)
          if (!detail.success && detail.error !== "no_paired_printer") {
            setPrintErrorDialog(detail.error || "Drucken fehlgeschlagen")
          }
        }
      } catch {
        if (showReceipt) {
          setPrinting(false)
          setPrintError("Drucken fehlgeschlagen")
        } else if (showCard) {
          setCardPrintInProgress(false)
          setPrintErrorDialog("Drucken fehlgeschlagen")
        } else {
          setPrintErrorDialog("Drucken fehlgeschlagen")
        }
      }
    }
    window.addEventListener("comanda:print:result", onPrintResult as EventListener)
    return () => window.removeEventListener("comanda:print:result", onPrintResult as EventListener)
  }, [showReceipt, showCard])

  // Listen for SumUp results from the Android WebView bridge
  useEffect(() => {
    const onSumup = async (ev: Event) => {
      try {
        const ce = ev as CustomEvent<{
          success?: boolean
          error?: string
          txId?: string
          correlationId?: string
          cardLast4?: string
          cardType?: string
          entryMode?: string
        }>
        const d = ce.detail || {}
        if (cardRef && d.correlationId && d.correlationId !== cardRef) return
        if (!showCard) return

        if (d.success) {
          const itemsBody = buildOrderItems(cart.items)
          const printItems = buildPrintItems()
          const jetons = computeJetonTotals()

          const cardMeta: CardMeta = {
            brand: d.cardType || undefined,
            last4: d.cardLast4 || undefined,
            entryMode: d.entryMode || undefined,
            transactionId: d.txId || undefined,
          }
          const hasCardMeta = Object.values(cardMeta).some((v) => typeof v === "string" && v.length > 0)

          const queued = submitOrder(
            itemsBody,
            payableTotal,
            "card",
            { items: printItems, pickupQr: null },
            undefined,
            hasCardMeta ? cardMeta : undefined,
            undefined,
            takeCheckoutOrder()
          )
          setCardProcessing(false)
          setCardSuccess(true)

          if (shouldPrint && canPrint && queued) {
            setCardPrintInProgress(true)
            pendingPrintsRef.current.set(queued.localId, {
              template: {
                method: "card",
                totalCents: payableTotal,
                depositCents: depositCents > 0 ? depositCents : undefined,
                cardTransactionId: d.txId || undefined,
                cardLast4: d.cardLast4 || undefined,
                items: printItems,
                orderTimestamp: Date.now(),
                branding: receiptBranding,
              },
            })
          }

          if (jetonMode && queued) {
            setShowCard(false)
            setJetonSummary({ items: jetons, orderId: queued.localId, payment: "card", missingJeton: hasMissingJeton })
          }

          clearCart()
        } else {
          setCardProcessing(false)
          setCardSuccess(false)
          setCardError(d.error || "Kartenzahlung fehlgeschlagen")
        }
      } catch (e) {
        setCardProcessing(false)
        setCardSuccess(false)
        setCardError(e instanceof Error ? e.message : "Kartenzahlung fehlgeschlagen")
      }
    }
    window.addEventListener("comanda:sumup:result", onSumup as EventListener)
    return () => window.removeEventListener("comanda:sumup:result", onSumup as EventListener)
  }, [
    showCard,
    cardRef,
    clearCart,
    jetonMode,
    shouldPrint,
    computeJetonTotals,
    buildPrintItems,
    cart.items,
    submitOrder,
    canPrint,
    payableTotal,
    depositCents,
  ])

  useEffect(() => {
    try {
      type Bridge = {
        print?: (s: string) => void
        payWithCard?: (p: CardCheckoutPayload) => void
      }
      const g = globalThis as unknown as { PosBridge?: Bridge }
      const bridge = g.PosBridge
      setHasPosBridge(!!bridge)
      setCanPrint(!!(bridge && typeof bridge.print === "function"))
      setCanPayWithCard(!!(bridge && typeof bridge.payWithCard === "function"))
    } catch {
      setHasPosBridge(false)
      setCanPrint(false)
      setCanPayWithCard(false)
    }
  }, [])

  // Handlers & helpers
  const resetPrintState = useCallback(() => {
    setPrinting(false)
    setPrinted(false)
    setPrintError(null)
  }, [])

  const takeCheckoutOrder = useCallback((): PreCreatedOrder | undefined => {
    const o = checkoutOrderRef.current
    checkoutOrderRef.current = null
    setCheckoutInFlight(false)
    setCheckoutOrderId(undefined)
    setPluginDiscount(null)
    setServerTotalCents(null)
    return o ?? undefined
  }, [])

  // No-op once a tender has consumed the order, so abandon paths can call it freely.
  // A plugin booking on a discarded order is released by the server.
  const discardCheckoutOrder = useCallback(() => {
    const o = checkoutOrderRef.current
    checkoutOrderRef.current = null
    setCheckoutInFlight(false)
    setCheckoutOrderId(undefined)
    setPluginDiscount(null)
    setServerTotalCents(null)
    if (o) void discardOrder(o.serverId)
  }, [discardOrder])

  const openReceipt = useCallback(
    (next: Receipt) => {
      // This manual-receipt fallback records no payment, so release the hold.
      discardCheckoutOrder()
      setReceipt(next)
      resetPrintState()
      try {
        clearCart()
      } catch {}
      setShowCheckout(false)
      setShowReceipt(true)
    },
    [clearCart, resetPrintState, discardCheckoutOrder]
  )

  const closeReceipt = useCallback(() => {
    setShowReceipt(false)
    setReceipt(null)
    resetPrintState()
  }, [resetPrintState])

  const closeCheckout = useCallback(() => {
    setShowCheckout(false)
    setTender(null)
    setReceived("")
    setBusy(false)
    setError(null)
  }, [])

  const startCashPayment = useCallback(async () => {
    if (busy) return
    setBusy(true)
    setError(null)

    const items = buildOrderItems(cart.items)
    const printItems = buildPrintItems()
    const jetons = computeJetonTotals()

    const queued = submitOrder(
      items,
      payableTotal,
      "cash",
      { items: printItems, pickupQr: null },
      undefined,
      undefined,
      undefined,
      takeCheckoutOrder()
    )
    if (shouldPrint && canPrint && queued) {
      pendingPrintsRef.current.set(queued.localId, {
        template: {
          method: "cash",
          totalCents: payableTotal,
          depositCents: depositCents > 0 ? depositCents : undefined,
          items: printItems,
          orderTimestamp: Date.now(),
          branding: receiptBranding,
        },
      })
    }
    if (jetonMode && queued) {
      setJetonSummary({ items: jetons, orderId: queued.localId, payment: "cash", missingJeton: hasMissingJeton })
    }

    clearCart()
    setShowCheckout(false)
    setTender(null)
    setBusy(false)
  }, [
    busy,
    cart.items,
    payableTotal,
    depositCents,
    canPrint,
    jetonMode,
    shouldPrint,
    hasMissingJeton,
    computeJetonTotals,
    clearCart,
    buildPrintItems,
    submitOrder,
  ])

  const startTwintPayment = useCallback(async () => {
    if (busy) return
    setBusy(true)
    setError(null)

    const items = buildOrderItems(cart.items)
    const printItems = buildPrintItems()
    const jetons = computeJetonTotals()

    const queued = submitOrder(
      items,
      payableTotal,
      "twint",
      { items: printItems, pickupQr: null },
      undefined,
      undefined,
      undefined,
      takeCheckoutOrder()
    )
    if (shouldPrint && canPrint && queued) {
      pendingPrintsRef.current.set(queued.localId, {
        template: {
          method: "twint",
          totalCents: payableTotal,
          depositCents: depositCents > 0 ? depositCents : undefined,
          items: printItems,
          orderTimestamp: Date.now(),
          branding: receiptBranding,
        },
      })
    }
    if (jetonMode && queued) {
      setJetonSummary({ items: jetons, orderId: queued.localId, payment: "twint", missingJeton: hasMissingJeton })
    }

    clearCart()
    setShowCheckout(false)
    setTender(null)
    setBusy(false)
  }, [
    busy,
    jetonMode,
    hasMissingJeton,
    cart.items,
    computeJetonTotals,
    buildPrintItems,
    payableTotal,
    depositCents,
    canPrint,
    shouldPrint,
    clearCart,
    submitOrder,
  ])

  const startCardPayment = useCallback(() => {
    const bridge = getBridge()
    if (bridge && typeof bridge.payWithCard === "function") {
      const ref = `pos_${Date.now()}`
      // No title: SumUp then labels the charge with its own unique transaction
      // code (searchable in the dashboard). Products stay in the detail field.
      const { details } = buildCardCheckoutSummary(buildPrintItems())
      const payload: CardCheckoutPayload = {
        amountCents: payableTotal,
        currency: "CHF",
        reference: ref,
        items: details || undefined,
      }
      setCardRef(ref)
      setCardError(null)
      setCardSuccess(false)
      setCardProcessing(true)
      transferringRef.current = true
      setShowCheckout(false)
      setShowCard(true)
      try {
        // Prefer JSON string for Android JS bridge
        bridge.payWithCard(JSON.stringify(payload))
      } catch {
        // Fallback to object for other environments
        bridge.payWithCard(payload)
      }
    }
  }, [payableTotal, jetonMode, hasMissingJeton, buildPrintItems])

  const handlePrint = useCallback(() => {
    setPrinting(true)
    setPrintError(null)
    try {
      if (canPrint) {
        getBridge()?.print?.(JSON.stringify(receipt || {}))
      }
    } catch (e: unknown) {
      setPrintError(e instanceof Error ? e.message : "Drucken fehlgeschlagen")
      setPrinting(false)
      return
    }
  }, [canPrint, receipt])

  const handleSkip = useCallback(() => {
    setPrinting(false)
    setPrinted(true)
  }, [])

  const tenderTitle =
    tender === null
      ? "Bezahlen"
      : tender === "cash"
        ? "Barzahlung"
        : tender === "card"
          ? "Kartenzahlung"
          : tender === "twint"
            ? "TWINT-Zahlung"
            : "Gratis"
  const paymentMethodLabel = (method: PosPaymentMethod | ReceiptRefundMethod) => {
    switch (method) {
      case "cash-out":
        return "Cash-out"
      case "cash":
        return "Bar"
      case "card":
        return "Karte"
      case "twint":
        return "TWINT"
      case "gratis_guest":
        return "Gratis (Gast)"
      case "gratis_vip":
        return "Gratis (VIP)"
      case "gratis_staff":
        return "Gratis (Mitarbeiter)"
      case "gratis_plugin":
        return "Gratis"
      default:
        return method
    }
  }

  const completeGratisPayment = useCallback(
    // A discount applied in the same tick is passed in, as state still holds
    // the previous one.
    (
      paymentMethod: PosPaymentMethod,
      gratisInfo?: GratisInfo,
      amountCents = originalTotal,
      discount: PluginDiscount | null = null
    ) => {
      const items = buildOrderItems(cart.items)
      // Gratis comps stay product-only, so don't print a Depot line the flow
      // never collects.
      const printItems = buildPrintItems(false, discount)
      const jetons = computeJetonTotals()

      const queued = submitOrder(
        items,
        amountCents,
        paymentMethod,
        { items: printItems, pickupQr: null },
        gratisInfo,
        undefined,
        undefined,
        takeCheckoutOrder()
      )
      if (shouldPrint && canPrint && queued) {
        pendingPrintsRef.current.set(queued.localId, {
          template: {
            method: paymentMethod,
            totalCents: amountCents,
            items: printItems,
            orderTimestamp: Date.now(),
            branding: receiptBranding,
          },
        })
      }
      if (jetonMode && queued) {
        setJetonSummary({
          items: jetons,
          orderId: queued.localId,
          payment: paymentMethod,
          missingJeton: hasMissingJeton,
        })
      }

      clearCart()
      setShowCheckout(false)
      setTender(null)
    },
    [
      cart.items,
      originalTotal,
      jetonMode,
      shouldPrint,
      canPrint,
      hasMissingJeton,
      computeJetonTotals,
      buildPrintItems,
      submitOrder,
      clearCart,
    ]
  )

  const handleGratisTypeSelect = useCallback(
    (type: "guest" | "vip" | "staff") => {
      setShowGratisDialog(false)
      const paymentMethodMap: Record<"guest" | "vip" | "staff", PosPaymentMethod> = {
        guest: "gratis_guest",
        vip: "gratis_vip",
        staff: "gratis_staff",
      }
      completeGratisPayment(paymentMethodMap[type], { type })
    },
    [completeGratisPayment]
  )

  // A plugin books its discount on the pending order the checkout already holds.
  // If nothing is left to pay, the order is settled right away; otherwise the
  // tender grid opens with the server's total. Null returns without a discount.
  const handlePluginDiscount = useCallback(
    (discount: PluginDiscount | null) => {
      setShowGratisDialog(false)
      if (discount) {
        setPluginDiscount(discount)
        setServerTotalCents(discount.totalCents)
        if (discount.totalCents === 0) {
          completeGratisPayment("gratis_plugin", undefined, 0, discount)
          return
        }
      }
      setTender(null)
      setReceived("")
      setShowCheckout(true)
    },
    [completeGratisPayment]
  )

  const removePluginDiscount = useCallback(async () => {
    if (!pluginDiscount || removingDiscount) return
    setRemovingDiscount(true)
    setError(null)
    try {
      const fullTotal = await pluginDiscount.remove()
      setPluginDiscount(null)
      setServerTotalCents(fullTotal)
    } catch {
      setError(`${pluginDiscount.label} liess sich nicht entfernen. Bitte nochmals versuchen.`)
    } finally {
      setRemovingDiscount(false)
    }
  }, [pluginDiscount, removingDiscount])

  // Create the pending order online before any tender, so stock is held and a
  // sold-out shows at the counter (no payment taken) instead of failing at sync.
  const handleStartCheckout = useCallback(async () => {
    if (startingCheckout) return
    setError(null)
    setSoldOut(new Map())
    transferringRef.current = false
    setStartingCheckout(true)
    const result = await createOrder(buildOrderItems(cart.items))
    setStartingCheckout(false)
    if (!result.ok) {
      if (result.code === "out_of_stock") {
        setSoldOut(buildSoldOutMap(result.soldOut))
        setError(
          result.soldOut.some((it) => it.unavailable)
            ? "Ein Artikel ist nicht mehr verfügbar. Bitte Warenkorb anpassen."
            : "Nicht genügend Lager. Bitte Warenkorb anpassen."
        )
      } else if (result.code === "network") {
        setError("Keine Verbindung. Bitte erneut versuchen.")
      } else {
        setError(result.message || "Bestellung konnte nicht erstellt werden.")
      }
      return
    }
    checkoutOrderRef.current = {
      serverId: result.serverId,
      serverQrPayload: result.serverQrPayload,
      idempotencyKey: result.idempotencyKey,
    }
    setCheckoutInFlight(true)
    setCheckoutOrderId(result.serverId)
    setTender(null)
    setReceived("")
    setShowCheckout(true)
  }, [startingCheckout, jetonMode, hasMissingJeton, createOrder, cart.items])

  return (
    <>
      <aside className="bg-card border-border mx-3 flex h-full min-h-0 flex-col rounded-2xl border shadow-md md:sticky md:top-0 md:mr-3 md:mb-3 md:ml-0 md:h-[calc(100%-0.75rem)]">
        <div className="px-4 py-4">
          <h3 className="text-lg font-semibold">Warenkorb</h3>
        </div>
        <div ref={scrollRef} className="min-h-0 flex-1 space-y-3 overflow-y-auto px-4 pt-0 pb-4">
          {cart.items.length === 0 ? (
            <div className="flex h-full items-start justify-center">
              <div className="flex flex-col items-center justify-center py-8 text-center">
                <ShoppingCart className="text-muted-foreground mb-3 size-8" />
                <p className="text-muted-foreground text-sm font-medium">Warenkorb ist leer</p>
              </div>
            </div>
          ) : (
            (() => {
              const rows: React.ReactNode[] = []
              if (suggestion && contiguous && startIndex >= 0 && endIndex >= startIndex) {
                for (let i = 0; i < startIndex; i++) {
                  const item = cart.items[i]!
                  rows.push(
                    <div key={item.id} className={itemTileClass}>
                      <CartItemDisplay
                        item={item}
                        onUpdateQuantity={(q) => updateQuantity(item.id, q)}
                        onRemove={() => removeFromCart(item.id)}
                        onEdit={() => setEditingItem(item)}
                        isPOS
                        maxQuantity={getMaxQuantity(item)}
                        error={soldOutErrorForItem(soldOut, item)}
                      />
                    </div>
                  )
                }
                const grouped = cart.items.slice(startIndex, endIndex + 1)
                rows.push(
                  <div key={`group-${grouped.map((g) => g.id).join("-")}`}>
                    <InlineBundleGroup
                      suggestion={suggestion}
                      items={grouped}
                      onEditItem={(it) => setEditingItem(it)}
                      onDismiss={dismissSuggestion}
                      isPOS
                    />
                  </div>
                )
                for (let i = endIndex + 1; i < cart.items.length; i++) {
                  const item = cart.items[i]!
                  rows.push(
                    <div key={item.id} className={itemTileClass}>
                      <CartItemDisplay
                        item={item}
                        onUpdateQuantity={(q) => updateQuantity(item.id, q)}
                        onRemove={() => removeFromCart(item.id)}
                        onEdit={() => setEditingItem(item)}
                        isPOS
                        maxQuantity={getMaxQuantity(item)}
                        error={soldOutErrorForItem(soldOut, item)}
                      />
                    </div>
                  )
                }
              } else {
                for (const item of cart.items) {
                  rows.push(
                    <div key={item.id} className={itemTileClass}>
                      <CartItemDisplay
                        item={item}
                        onUpdateQuantity={(q) => updateQuantity(item.id, q)}
                        onRemove={() => removeFromCart(item.id)}
                        onEdit={() => setEditingItem(item)}
                        isPOS
                        maxQuantity={getMaxQuantity(item)}
                        error={soldOutErrorForItem(soldOut, item)}
                      />
                    </div>
                  )
                }
              }
              return rows
            })()
          )}
        </div>
        <div className="border-border flex flex-col gap-3 border-t p-4">
          {(depositCents > 0 || pluginDiscount) && (
            <div className="text-muted-foreground flex flex-col gap-1 pb-1 text-sm">
              <div className="flex items-center justify-between">
                <span>Zwischensumme</span>
                <span>{formatChf(originalTotal)}</span>
              </div>
              {depositCents > 0 && (
                <div className="flex items-center justify-between">
                  <span>Depot</span>
                  <span>{formatChf(depositCents)}</span>
                </div>
              )}
              {pluginDiscount && (
                <div className="flex items-center justify-between text-green-700">
                  <span>{pluginDiscount.label}</span>
                  <span>−{formatChf(pluginDiscount.discountCents)}</span>
                </div>
              )}
            </div>
          )}
          <div className="flex items-center justify-between pb-2">
            <div className="flex flex-col">
              <p className="text-base font-semibold">Total</p>
              <span className="text-muted-foreground text-xs">{cart.items.length} Produkte</span>
            </div>
            <p className="text-base font-semibold">{formatChf(payableTotal)}</p>
          </div>
          <div className="flex flex-col gap-2">
            <Button
              className="h-12 w-full rounded-xl text-sm"
              disabled={cartIsEmpty || startingCheckout}
              onClick={handleStartCheckout}
            >
              {startingCheckout ? "Wird erstellt…" : "Jetzt bezahlen"}
            </Button>
            {error && !showCheckout && <div className="text-sm text-red-600">{error}</div>}
            <Button
              variant="outline"
              className="h-10 w-full rounded-xl text-xs"
              onClick={clearCart}
              disabled={cartIsEmpty}
            >
              Leeren
            </Button>
          </div>
        </div>
      </aside>

      {editingItem && (
        <ProductConfigurationModal
          product={editingItem.product}
          isOpen={true}
          onClose={() => setEditingItem(null)}
          initialConfiguration={editingItem.configuration}
          initialConfigurationVariants={editingItem.configurationVariants}
          editingItemId={editingItem.id}
          isPOS
        />
      )}

      <Dialog
        open={showCheckout}
        onOpenChange={(v) => {
          setShowCheckout(v)
          if (!v) {
            // A user-initiated close abandons the checkout; a hand-off to the
            // card / gratis flow does not.
            if (transferringRef.current) transferringRef.current = false
            else discardCheckoutOrder()
            closeCheckout()
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{tenderTitle}</DialogTitle>
          </DialogHeader>

          {pluginDiscount && (
            <div className="flex items-center justify-between gap-3 rounded-xl bg-green-100 px-3 py-2 text-sm">
              <div className="flex flex-col">
                <span className="font-medium text-green-700">{pluginDiscount.label}</span>
                <span className="text-green-600">−{formatChf(pluginDiscount.discountCents)}</span>
              </div>
              <Button
                variant="ghost"
                size="sm"
                onClick={removePluginDiscount}
                disabled={removingDiscount || busy}
                className="h-8 px-2 text-xs text-red-600"
              >
                {removingDiscount ? "Wird entfernt…" : "Entfernen"}
              </Button>
            </div>
          )}
          {tender === null && error && (
            <div role="alert" className="text-sm text-red-600">
              {error}
            </div>
          )}

          {tender === null && (
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
              <Button
                className="flex h-24 flex-col items-center justify-center gap-2 rounded-xl sm:h-36"
                variant="outline"
                onClick={() => {
                  setError(null)
                  setReceived("")
                  setTender("cash")
                }}
                aria-label="Bar bezahlen"
              >
                <Banknote className="size-8 sm:size-12" />
                <span className="text-base font-medium">Bar</span>
              </Button>
              {!isMobile && (
                <Button
                  className="flex h-24 flex-col items-center justify-center gap-2 rounded-xl sm:h-36"
                  variant="outline"
                  onClick={() => {
                    setError(null)
                    if (canPayWithCard) {
                      startCardPayment()
                    } else {
                      setTender("card")
                    }
                  }}
                  aria-label="Mit Karte bezahlen"
                >
                  <CreditCard className="size-8 sm:size-12" />
                  <span className="text-base font-medium">Karte</span>
                </Button>
              )}
              <Button
                className="flex h-24 flex-col items-center justify-center gap-2 rounded-xl sm:h-36"
                variant="outline"
                onClick={() => {
                  setError(null)
                  setTender("twint")
                }}
                aria-label="Mit TWINT bezahlen"
              >
                <QrCode className="size-8 sm:size-12" />
                <span className="text-base font-medium">TWINT</span>
              </Button>
            </div>
          )}

          {tender === null && (
            <div className="mt-2 flex justify-end">
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  transferringRef.current = true
                  setShowCheckout(false)
                  setShowGratisDialog(true)
                }}
              >
                <Gift className="mr-2 size-4" />
                Gratis
              </Button>
            </div>
          )}

          {tender === "cash" && (
            <div className="mt-2 space-y-3">
              <div className="flex items-center justify-between">
                <span>Gesamt</span>
                <span>{formatChf(payableTotal)}</span>
              </div>
              <div className="grid gap-2">
                <Label htmlFor="received">Erhaltener Betrag</Label>
                <Input
                  id="received"
                  inputMode="decimal"
                  placeholder="z. B. 20.00"
                  value={received}
                  onChange={(e) => setReceived(e.target.value)}
                />
                <div className="grid grid-cols-3 gap-2">
                  {["7", "8", "9", "4", "5", "6", "1", "2", "3"].map((d) => (
                    <Button
                      key={d}
                      variant="outline"
                      onClick={() => setReceived((v) => (v || "") + d)}
                      className="h-12 text-base sm:h-16 sm:text-lg"
                    >
                      {d}
                    </Button>
                  ))}
                  <Button
                    variant="outline"
                    onClick={() => setReceived("")}
                    className="h-12 text-base sm:h-16 sm:text-lg"
                  >
                    C
                  </Button>
                  <Button
                    variant="outline"
                    onClick={() => setReceived((v) => (v || "") + "0")}
                    className="h-12 text-base sm:h-16 sm:text-lg"
                  >
                    0
                  </Button>
                  <Button
                    variant="outline"
                    onClick={() =>
                      setReceived((v) => {
                        const cur = v || ""
                        if (cur.includes(".") || cur.includes(",")) return cur
                        return cur + "."
                      })
                    }
                    className="h-12 text-base sm:h-16 sm:text-lg"
                  >
                    .
                  </Button>
                </div>
              </div>
              <div className="flex items-center justify-between">
                <span>Rückgeld</span>
                <span className="font-semibold">{formatChf(changeCents)}</span>
              </div>
              <div className="flex flex-col gap-2">
                <Button
                  className="h-12 w-full rounded-xl text-base"
                  disabled={receivedCents < payableTotal || busy}
                  onClick={startCashPayment}
                >
                  Barzahlung abschliessen
                </Button>
                <Button
                  variant="outline"
                  className="h-10 w-full rounded-xl text-xs"
                  disabled={busy}
                  onClick={startCashPayment}
                >
                  Überspringen
                </Button>
                {error && <div className="text-sm text-red-600">{error}</div>}
              </div>
            </div>
          )}

          {tender === "card" && (
            <div className="mt-2 space-y-3">
              <p className="text-muted-foreground text-sm">Zahlung am verbundenen SumUp-Terminal starten.</p>
              <Button className="w-full" onClick={startCardPayment} disabled={!canPayWithCard}>
                Mit Karte bezahlen
              </Button>
              {!canPayWithCard &&
                (mode === "JETON" ? (
                  <div className="text-muted-foreground text-xs">
                    Kartenzahlung ohne Terminal ist im Jeton-Modus deaktiviert.
                  </div>
                ) : (
                  <Button
                    variant="outline"
                    className="w-full"
                    onClick={() =>
                      openReceipt({
                        method: "card",
                        totalCents: payableTotal,
                        depositCents: depositCents > 0 ? depositCents : undefined,
                      })
                    }
                  >
                    Überspringen
                  </Button>
                ))}
              {!hasPosBridge && (
                <div className="text-muted-foreground text-xs">
                  Kartenzahlung ausserhalb der Android-App deaktiviert
                </div>
              )}
            </div>
          )}

          {tender === "twint" && (
            <div className="mt-2 space-y-3">
              <div className="flex items-center justify-between">
                <span>Gesamt</span>
                <span>{formatChf(payableTotal)}</span>
              </div>
              <div className="grid gap-2">
                <Button className="h-12 w-full rounded-xl text-base" disabled={busy} onClick={startTwintPayment}>
                  TWINT-Zahlung abschliessen
                </Button>
                {error && <div className="text-sm text-red-600">{error}</div>}
              </div>
            </div>
          )}
        </DialogContent>
      </Dialog>

      {/* Card payment screen */}
      <Dialog
        open={showCard}
        onOpenChange={(v) => {
          setShowCard(v)
          if (!v) {
            // Closing the card screen without a completed charge abandons the
            // order (no-op once the SumUp success handler consumed it).
            discardCheckoutOrder()
            setCardProcessing(false)
            setCardSuccess(false)
            setCardError(null)
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Kartenzahlung</DialogTitle>
          </DialogHeader>
          <div className="space-y-4">
            {cardProcessing && (
              <div className="flex flex-col items-center justify-center gap-6 py-4">
                <div className="relative h-48 w-48 sm:h-72 sm:w-72">
                  <div className="absolute inset-0 rounded-full bg-gradient-to-br from-blue-200/60 to-blue-400/40 blur-sm" />
                  <div className="absolute inset-5 rounded-full border-8 border-blue-300/60 sm:inset-8" />
                  <div className="absolute inset-10 rounded-full border-8 border-blue-400/50 sm:inset-16" />
                  <div className="absolute inset-16 flex items-center justify-center rounded-full bg-blue-500/80 sm:inset-24">
                    <CreditCard className="h-10 w-10 text-white sm:h-14 sm:w-14" />
                  </div>
                </div>
                <div className="text-xl font-semibold">Kartenzahlung läuft</div>
              </div>
            )}
            {cardSuccess && (
              <div className="flex flex-col items-center justify-center gap-6 py-4">
                <div className="relative h-48 w-48 sm:h-72 sm:w-72">
                  <div className="absolute inset-0 rounded-full bg-gradient-to-br from-green-200/60 to-green-400/40 blur-sm" />
                  <div className="absolute inset-5 rounded-full border-8 border-green-300/60 sm:inset-8" />
                  <div className="absolute inset-10 rounded-full border-8 border-green-400/50 sm:inset-16" />
                  <div className="absolute inset-16 flex items-center justify-center rounded-full bg-green-500/80 sm:inset-24">
                    <Check className="h-10 w-10 text-white sm:h-14 sm:w-14" />
                  </div>
                </div>
                <div className="text-xl font-semibold">Kartenzahlung erfolgreich</div>
                {cardPrintInProgress && (
                  <div className="text-muted-foreground -mt-2 text-sm">Beleg wird im Hintergrund gedruckt…</div>
                )}
                {cardPrintDone && <div className="text-muted-foreground -mt-2 text-sm">Beleg gedruckt</div>}
              </div>
            )}
            {!cardProcessing && cardError && (
              <div className="flex flex-col items-center justify-center gap-6 py-4">
                <div className="relative h-48 w-48 sm:h-72 sm:w-72">
                  <div className="absolute inset-0 rounded-full bg-gradient-to-br from-red-200/60 to-red-400/40 blur-sm" />
                  <div className="absolute inset-5 rounded-full border-8 border-red-300/60 sm:inset-8" />
                  <div className="absolute inset-10 rounded-full border-8 border-red-400/50 sm:inset-16" />
                  <div className="absolute inset-16 flex items-center justify-center rounded-full bg-red-500/80 sm:inset-24">
                    <XCircle className="h-10 w-10 text-white sm:h-14 sm:w-14" />
                  </div>
                </div>
                <div className="text-xl font-semibold">Kartenzahlung fehlgeschlagen</div>
                <div className="text-muted-foreground -mt-4 text-sm">
                  {cardError || "Bitte versuchen Sie es erneut."}
                </div>
                <div className="mt-2 grid w-full grid-cols-2 gap-3">
                  <Button
                    className="h-12 rounded-xl text-base"
                    onClick={() => {
                      setCardError(null)
                      startCardPayment()
                    }}
                  >
                    Erneut versuchen
                  </Button>
                  <Button
                    variant="outline"
                    className="h-12 rounded-xl text-base"
                    onClick={() => {
                      discardCheckoutOrder()
                      setShowCard(false)
                    }}
                  >
                    Schliessen
                  </Button>
                </div>
              </div>
            )}
          </div>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                discardCheckoutOrder()
                setShowCard(false)
              }}
            >
              Schliessen
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Background print error dialog (cash and card) */}
      <Dialog
        open={!!printErrorDialog}
        onOpenChange={(v) => {
          if (!v) setPrintErrorDialog(null)
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Drucken fehlgeschlagen</DialogTitle>
          </DialogHeader>
          <div className="text-sm">{printErrorDialog}</div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setPrintErrorDialog(null)}>
              OK
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Jeton summary dialog */}
      <Dialog
        open={!!jetonSummary}
        onOpenChange={(v) => {
          if (!v) setJetonSummary(null)
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Jetons ausgeben</DialogTitle>
          </DialogHeader>
          {jetonSummary && (
            <div className="mb-8 space-y-3">
              <div className="grid gap-3 sm:grid-cols-2">
                {jetonSummary.items.map((j) => (
                  <div
                    key={j.id}
                    className="flex items-center justify-between rounded-xl border px-4 py-3"
                    style={{ backgroundColor: j.color, color: textColorForBg(j.color) }}
                  >
                    <div className="text-base font-semibold">{j.name}</div>
                    <div className="text-lg font-bold">{j.count}</div>
                  </div>
                ))}
                {jetonSummary.items.length === 0 && (
                  <div className="text-muted-foreground text-sm">Keine Jetons berechnet.</div>
                )}
              </div>
              {jetonSummary.missingJeton && (
                <p className="text-muted-foreground text-sm">
                  Einzelne Artikel haben keinen Jeton und sind hier nicht aufgeführt.
                </p>
              )}
            </div>
          )}
          <DialogFooter className="w-full">
            {shouldPrint && jetonSummary?.receiptPayload && (
              <Button
                variant="outline"
                className="h-12 w-full rounded-xl text-base"
                onClick={() => {
                  try {
                    if (canPrint) getBridge()?.print?.(JSON.stringify(jetonSummary.receiptPayload))
                  } catch {}
                }}
                disabled={!canPrint}
              >
                <Printer className="mr-2 size-4" />
                Beleg erneut drucken
              </Button>
            )}
            <Button className="h-12 w-full rounded-xl text-base" onClick={() => setJetonSummary(null)}>
              Fertig
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Receipt printing screen */}
      <Dialog
        open={showReceipt}
        onOpenChange={(v) => {
          setShowReceipt(v)
          if (!v) {
            closeReceipt()
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Beleg drucken</DialogTitle>
          </DialogHeader>
          <div className="space-y-4">
            {printing && (
              <div className="flex flex-col items-center justify-center gap-6 py-4">
                <div className="relative h-48 w-48 sm:h-72 sm:w-72">
                  <div className="absolute inset-0 rounded-full bg-gradient-to-br from-blue-200/60 to-blue-400/40 blur-sm" />
                  <div className="absolute inset-5 rounded-full border-8 border-blue-300/60 sm:inset-8" />
                  <div className="absolute inset-10 rounded-full border-8 border-blue-400/50 sm:inset-16" />
                  <div className="absolute inset-16 flex items-center justify-center rounded-full bg-blue-500/80 sm:inset-24">
                    <Printer className="h-10 w-10 text-white sm:h-14 sm:w-14" />
                  </div>
                </div>
                <div className="text-xl font-semibold">Beleg wird gedruckt</div>
                {!canPrint && (
                  <Button
                    variant="outline"
                    className="h-10"
                    onClick={() => {
                      setPrinting(false)
                      setPrinted(true)
                    }}
                  >
                    Überspringen
                  </Button>
                )}
              </div>
            )}
            {printed && (
              <div className="flex flex-col items-center justify-center gap-6 py-4">
                <div className="relative h-48 w-48 sm:h-72 sm:w-72">
                  <div className="absolute inset-0 rounded-full bg-gradient-to-br from-green-200/60 to-green-400/40 blur-sm" />
                  <div className="absolute inset-5 rounded-full border-8 border-green-300/60 sm:inset-8" />
                  <div className="absolute inset-10 rounded-full border-8 border-green-400/50 sm:inset-16" />
                  <div className="absolute inset-16 flex items-center justify-center rounded-full bg-green-500/80 sm:inset-24">
                    <Check className="h-10 w-10 text-white sm:h-14 sm:w-14" />
                  </div>
                </div>
                <div className="text-xl font-semibold">Beleg gedruckt</div>
              </div>
            )}
            {receipt && (
              <div className="grid gap-1 text-sm">
                <div className="flex items-center justify-between">
                  <span>Gesamt</span>
                  <span className="font-medium">{formatChf(receipt.totalCents)}</span>
                </div>
                {receipt.orderId && (
                  <div className="flex items-center justify-between">
                    <span>Bestellung</span>
                    <code className="bg-muted rounded px-2 py-0.5 text-xs">{receipt.orderId}</code>
                  </div>
                )}
                <div className="flex items-center justify-between">
                  <span>Zahlart</span>
                  <span className="font-medium">{paymentMethodLabel(receipt.method)}</span>
                </div>
              </div>
            )}
            {!printing && !printed && (
              <div className="grid gap-2">
                <Button className="h-12 w-full rounded-xl text-base" onClick={handlePrint} disabled={printing}>
                  {printing ? "Drucken…" : "Beleg drucken"}
                </Button>
                <Button variant="outline" className="h-10 w-full" onClick={handleSkip}>
                  Überspringen
                </Button>
                {printError && <div className="text-sm text-red-600">{printError}</div>}
              </div>
            )}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setShowReceipt(false)}>
              Schliessen
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Gratis type selection dialog */}
      <GratisTypeDialog
        open={showGratisDialog}
        onOpenChange={(v) => {
          setShowGratisDialog(v)
          if (!v) discardCheckoutOrder()
        }}
        onSelect={handleGratisTypeSelect}
        cartItems={cart.items}
        orderId={checkoutOrderId}
        onApplyDiscount={handlePluginDiscount}
      />
    </>
  )
}
