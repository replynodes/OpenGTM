import { useCallback, useEffect, useId, useState } from "react"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { ErrorState } from "@/design-system/patterns/workbench"
import { toast } from "@/lib/notify"

type Crawler = "opengtm" | "replynodes"
interface CrawlerState { crawler: Crawler; replynodes_key: boolean; active: Crawler }

/**
 * Which crawler fetches web pages: OpenGTM's own or ReplyNodes. `keySaved`
 * changes when the ReplyNodes key below is saved, so the state is read again.
 */
export function CrawlerSettings({ keySaved }: { keySaved: string }) {
  const id = useId()
  const [state, setState] = useState<CrawlerState | null>(null)
  const [failed, setFailed] = useState(false)
  const [saving, setSaving] = useState(false)

  const load = useCallback(async () => {
    try {
      const res = await fetch("/api/settings/crawler")
      if (!res.ok) throw new Error()
      const data = await res.json()
      if (data?.active !== "opengtm" && data?.active !== "replynodes") throw new Error()
      setState(data)
      setFailed(false)
    } catch { setFailed(true) }
  }, [])

  useEffect(() => { void load() }, [load, keySaved])

  const choose = async (crawler: Crawler) => {
    setSaving(true)
    try {
      const res = await fetch("/api/settings/crawler", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ crawler }),
      })
      if (!res.ok) throw new Error(res.status === 403 ? "Only an administrator can change the crawler" : "Could not save the crawler")
      toast.success("Crawler saved")
      await load()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : "Could not save the crawler")
    }
    setSaving(false)
  }

  if (failed) return <ErrorState title="Could not load the crawler setting" retry={() => void load()} />
  if (!state) return null

  const options: { value: Crawler; name: string; help: string; disabled: boolean }[] = [
    { value: "opengtm", name: "OpenGTM (built-in)", help: "Runs on this server. No credits.", disabled: false },
    {
      value: "replynodes",
      name: "ReplyNodes",
      help: state.replynodes_key
        ? "Spends ReplyNodes credits: $0.006 per page, $0.01 per site map, $0.02 per search."
        : "Add a ReplyNodes API key below to use it.",
      disabled: !state.replynodes_key,
    },
  ]

  return (
    <Card>
      <CardHeader>
        <CardTitle>Crawler</CardTitle>
        <CardDescription>Which crawler reads web pages and searches the web. If it fails you see the error; the other one is not tried.</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        <fieldset className="space-y-1" disabled={saving}>
          <legend className="sr-only">Crawler</legend>
          {options.map(option => (
            <label key={option.value} className="flex min-h-11 items-center gap-3">
              <input type="radio" name={`${id}-crawler`} value={option.value} checked={state.active === option.value}
                disabled={option.disabled} onChange={() => void choose(option.value)}
                aria-labelledby={`${id}-${option.value}`} aria-describedby={`${id}-${option.value}-help`} />
              <span>
                <span id={`${id}-${option.value}`} className="block font-medium">{option.name}</span>
                <span id={`${id}-${option.value}-help`} className="block text-muted-foreground">{option.help}</span>
              </span>
            </label>
          ))}
        </fieldset>
        <p className="text-xs text-muted-foreground">
          Always built-in: Google Maps and LinkedIn discovery, tech stack detection, company data read from page code, news feeds and source health checks.
        </p>
      </CardContent>
    </Card>
  )
}
