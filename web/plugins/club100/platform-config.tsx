"use client"

import { useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import type { PlatformPluginConfigProps } from "@/plugins/slots"

// A key the club's system uses to create shop coupons. Comanda keeps only its
// SHA-256, so it is shown once, right after saving.
async function newCouponKey(): Promise<{ key: string; hash: string }> {
  const bytes = crypto.getRandomValues(new Uint8Array(32))
  const binary = Array.from(bytes, (b) => String.fromCharCode(b)).join("")
  const key = "cmd_" + btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "")
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(key))
  const hash = Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, "0")).join("")
  return { key, hash }
}

export default function Club100PlatformConfig({ secretsConfiguredAt, onSave, saving }: PlatformPluginConfigProps) {
  const [baseUrl, setBaseUrl] = useState("")
  const [apiKey, setApiKey] = useState("")
  const [couponKey, setCouponKey] = useState<string | null>(null)

  const placeholder = secretsConfiguredAt ? "Konfiguriert – zum Ändern neu eingeben" : "Nicht konfiguriert"

  // Secrets are stored as one map, so everything is written together, with a
  // fresh coupon key each time.
  async function handleSave() {
    const coupon = await newCouponKey()
    await onSave({ secrets: { baseUrl: baseUrl.trim(), apiKey: apiKey.trim(), couponKeyHash: coupon.hash } })
    setBaseUrl("")
    setApiKey("")
    setCouponKey(coupon.key)
  }

  return (
    <div className="space-y-3">
      <div className="space-y-1">
        <Label htmlFor="club100-base-url">Adresse des Clubs</Label>
        <Input
          id="club100-base-url"
          autoComplete="off"
          inputMode="url"
          placeholder={placeholder}
          value={baseUrl}
          onChange={(e) => setBaseUrl(e.target.value)}
          disabled={saving}
        />
        <p className="text-muted-foreground text-xs">
          Ohne <code>/comanda/…</code> – das hängt Comanda an. Nur https.
        </p>
      </div>
      <div className="space-y-1">
        <Label htmlFor="club100-api-key">Schlüssel des Clubs</Label>
        <Input
          id="club100-api-key"
          type="password"
          autoComplete="off"
          placeholder={placeholder}
          value={apiKey}
          onChange={(e) => setApiKey(e.target.value)}
          disabled={saving}
        />
      </div>
      <p className="text-muted-foreground text-xs">
        Beim Speichern entsteht ein neuer Gutschein-Schlüssel für den Club; ein früherer gilt dann nicht mehr.
      </p>
      <Button size="sm" onClick={handleSave} disabled={saving || !baseUrl.trim() || !apiKey.trim()}>
        Zugang speichern
      </Button>
      {couponKey && (
        <div role="status" className="bg-muted space-y-1 rounded-lg p-3 text-sm">
          <p className="font-medium">Gutschein-Schlüssel für den Club</p>
          <code className="block break-all">{couponKey}</code>
          <p className="text-muted-foreground text-xs">
            Nur jetzt sichtbar. Sicher an den Club übergeben; damit legt er Gutscheine im Shop an.
          </p>
        </div>
      )}
    </div>
  )
}
