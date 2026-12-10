"use client"

import { useCallback, useEffect, useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { getCSRFToken } from "@/lib/csrf"
import type { PlatformFetch, PlatformPluginConfigProps } from "@/plugins/slots"

interface IntegrationKey {
  id: string
  name: string
  prefix: string
  scope: string
  plugin: string | null
  createdAt: string
  lastUsedAt: string | null
  revokedAt: string | null
}

function postJSON(fetchAuth: PlatformFetch, url: string, body?: unknown) {
  return fetchAuth(url, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-CSRF": getCSRFToken() || "" },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
}

const dateTime = (iso: string) => new Date(iso).toLocaleString("de-CH")

// How Comanda reaches the club (its address and key), and the keys the club's
// system uses to create shop coupons on Comanda.
export default function Club100PlatformConfig({
  tenantId,
  fetchAuth,
  config,
  secretsConfiguredAt,
  onSave,
  saving,
}: PlatformPluginConfigProps) {
  const savedBaseUrl = typeof config.baseUrl === "string" ? config.baseUrl : ""
  const [baseUrl, setBaseUrl] = useState(savedBaseUrl)
  const [apiKey, setApiKey] = useState("")
  const [testing, setTesting] = useState(false)
  const [testResult, setTestResult] = useState<{ ok: boolean; message: string } | null>(null)

  useEffect(() => setBaseUrl(savedBaseUrl), [savedBaseUrl])

  const changed = baseUrl.trim() !== savedBaseUrl || apiKey.trim() !== ""

  async function handleSave() {
    const patch: Parameters<typeof onSave>[0] = {}
    if (baseUrl.trim() !== savedBaseUrl) patch.config = { ...config, baseUrl: baseUrl.trim() }
    if (apiKey.trim()) patch.secrets = { apiKey: apiKey.trim() }
    await onSave(patch)
    setApiKey("")
    setTestResult(null)
  }

  async function handleTest() {
    setTesting(true)
    setTestResult(null)
    try {
      const res = await postJSON(fetchAuth, `/api/v1/platform/tenants/${tenantId}/plugins/club100/connection-test`)
      const body = (await res.json().catch(() => ({}))) as { result?: string; message?: string }
      setTestResult({
        ok: res.ok && body.result === "ok",
        message: body.message || "Der Test hat nicht geklappt.",
      })
    } catch {
      setTestResult({ ok: false, message: "Der Test hat nicht geklappt." })
    } finally {
      setTesting(false)
    }
  }

  return (
    <div className="space-y-6">
      <div className="space-y-3">
        <div className="space-y-1">
          <Label htmlFor="club100-base-url">Adresse des Clubs</Label>
          <Input
            id="club100-base-url"
            autoComplete="off"
            inputMode="url"
            placeholder="https://api.club.ch"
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
            placeholder={secretsConfiguredAt ? "Gespeichert – zum Ändern neu eingeben" : "Nicht gespeichert"}
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            disabled={saving}
          />
        </div>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" onClick={handleSave} disabled={saving || !changed}>
            Zugang speichern
          </Button>
          <Button size="sm" variant="outline" onClick={handleTest} disabled={testing || saving || changed}>
            {testing ? "Wird getestet…" : "Verbindung testen"}
          </Button>
        </div>
        {testResult && (
          <p role="status" className={testResult.ok ? "text-sm text-green-700" : "text-destructive text-sm"}>
            {testResult.message}
          </p>
        )}
      </div>

      <IntegrationKeys tenantId={tenantId} fetchAuth={fetchAuth} />
    </div>
  )
}

function IntegrationKeys({ tenantId, fetchAuth }: { tenantId: string; fetchAuth: PlatformFetch }) {
  const base = `/api/v1/platform/tenants/${tenantId}/integration-keys`
  const [keys, setKeys] = useState<IntegrationKey[]>([])
  const [name, setName] = useState("100er Club")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [newKey, setNewKey] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)

  const load = useCallback(async () => {
    try {
      const res = await fetchAuth(base)
      if (!res.ok) throw new Error()
      const body = (await res.json()) as { items?: IntegrationKey[] }
      setKeys((body.items ?? []).filter((k) => k.plugin === "club100"))
    } catch {
      setError("Die Schlüssel liessen sich nicht laden.")
    }
  }, [base, fetchAuth])

  useEffect(() => {
    void load()
  }, [load])

  async function create() {
    setBusy(true)
    setError(null)
    setCopied(false)
    try {
      const res = await postJSON(fetchAuth, base, { name: name.trim(), scope: "coupons:create", plugin: "club100" })
      if (!res.ok) throw new Error()
      const body = (await res.json()) as { key: string; integrationKey: IntegrationKey }
      setNewKey(body.key)
      setKeys((list) => [body.integrationKey, ...list])
    } catch {
      setError("Der Schlüssel liess sich nicht erstellen.")
    } finally {
      setBusy(false)
    }
  }

  async function revoke(id: string) {
    setBusy(true)
    setError(null)
    try {
      const res = await postJSON(fetchAuth, `${base}/${encodeURIComponent(id)}/revoke`)
      if (!res.ok) throw new Error()
      const updated = (await res.json()) as IntegrationKey
      setKeys((list) => list.map((k) => (k.id === id ? updated : k)))
    } catch {
      setError("Der Schlüssel liess sich nicht widerrufen.")
    } finally {
      setBusy(false)
    }
  }

  async function copy(key: string) {
    try {
      await navigator.clipboard.writeText(key)
      setCopied(true)
    } catch {
      setCopied(false)
    }
  }

  return (
    <div className="space-y-3">
      <div>
        <div className="font-medium">Comanda-Schlüssel für den Club</div>
        <p className="text-muted-foreground text-xs">
          Damit legt das System des Clubs Gratis-Links im Shop an. Zum Wechseln zuerst einen neuen Schlüssel erstellen,
          den Club umstellen lassen und erst dann den alten widerrufen.
        </p>
      </div>

      {error && (
        <p role="alert" className="text-destructive text-sm">
          {error}
        </p>
      )}

      {keys.length > 0 && (
        <ul className="divide-y text-sm">
          {keys.map((k) => (
            <li key={k.id} className="flex items-center justify-between gap-3 py-2">
              <div className="min-w-0">
                <div className="font-medium">
                  {k.name} <code className="text-muted-foreground text-xs">{k.prefix}…</code>
                </div>
                <div className="text-muted-foreground text-xs">
                  {k.revokedAt
                    ? `Widerrufen am ${dateTime(k.revokedAt)}`
                    : k.lastUsedAt
                      ? `Zuletzt gebraucht am ${dateTime(k.lastUsedAt)}`
                      : "Noch nie gebraucht"}
                </div>
              </div>
              {!k.revokedAt && (
                <Button size="sm" variant="outline" onClick={() => revoke(k.id)} disabled={busy}>
                  Widerrufen
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}

      <div className="flex gap-2">
        <Input
          aria-label="Name des Schlüssels"
          value={name}
          maxLength={60}
          onChange={(e) => setName(e.target.value)}
          disabled={busy}
        />
        <Button size="sm" onClick={create} disabled={busy || !name.trim()}>
          Schlüssel erstellen
        </Button>
      </div>

      {newKey && (
        <div role="status" className="bg-muted space-y-2 rounded-lg p-3 text-sm">
          <p className="font-medium">Neuer Schlüssel</p>
          <code className="block break-all select-all">{newKey}</code>
          <div className="flex items-center gap-2">
            <Button size="sm" variant="outline" onClick={() => copy(newKey)}>
              {copied ? "Kopiert" : "Kopieren"}
            </Button>
            <p className="text-muted-foreground text-xs">
              Nur jetzt sichtbar. Sicher an den Club übergeben; Comanda speichert nur einen Fingerabdruck davon.
            </p>
          </div>
        </div>
      )}
    </div>
  )
}
