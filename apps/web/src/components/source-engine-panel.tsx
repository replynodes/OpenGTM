/**
 * Source Engine panel (Workbook v2) — surfaces the live source engine in one place:
 *   • Source   — add an ICP source column and run it (live row sourcing)
 *   • Cost     — budget ceiling + spend-to-date (Pillar 2)
 *   • Living   — refresh cadence + signal triggers + "refresh now" (Pillar 3)
 *   • Entities — resolved companies with cross-source corroboration (Pillar 1)
 *   • Activity — the living-workbook event feed
 *
 * Self-contained: uses the workbook-api client + shadcn primitives only.
 */

import { useEffect, useState, useRef, useId } from "react"
import { useQuery } from "@tanstack/react-query"
import { toast } from "@/lib/notify"
import {
  Sheet, SheetContent, SheetHeader, SheetTitle, SheetDescription,
} from "@/components/ui/sheet"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Button as BudgetButton, Input as BudgetInput } from "@/design-system/primitives"
import { Checkbox } from "@/components/ui/checkbox"
import { NativeSelect } from "@/components/ui/native-select"
import { Badge } from "@/components/ui/badge"
import { Tabs, TabsList, TabsTrigger, TabsContent } from "@/components/ui/tabs"
import { Radar, Play, DollarSign, RefreshCw, Network, Activity, Loader2 } from "lucide-react"
import {
  addSourceColumn, runSourceColumn, fetchWorkbookCost, setWorkbookBudget,
  setRefreshPolicy, refreshWorkbook, fetchActivity, fetchEntities,
  type ActivityItem, type ColumnConfig, type CompanyEntity, type RefreshPolicy,
} from "@/lib/workbook-api"

export function SourceEnginePanel({
  workbookId, open, onOpenChange, onChanged, columns, refreshPolicy, initialTab = "source",
}: {
  workbookId: string
  open: boolean
  onOpenChange: (v: boolean) => void
  onChanged?: () => void
  columns: ColumnConfig[]
  refreshPolicy?: RefreshPolicy | null
  initialTab?: "source" | "cost"
}) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent style={{ width: "min(440px, 100vw)" }} className="max-w-full sm:max-w-[440px] overflow-y-auto">
        <SheetHeader>
          <SheetTitle className="flex items-center gap-2">
            <Radar className="h-4 w-4" /> Source Engine
          </SheetTitle>
          <SheetDescription>Find, enrich and refresh leads.</SheetDescription>
        </SheetHeader>

        <Tabs defaultValue={initialTab} className="mt-4 px-3 pb-6">
          <TabsList className="grid grid-cols-5 w-full">
            <TabsTrigger value="source" aria-label="Source" title="Source"><Radar aria-hidden="true" className="h-3.5 w-3.5" /></TabsTrigger>
            <TabsTrigger value="cost" aria-label="Budget" title="Budget"><DollarSign aria-hidden="true" className="h-3.5 w-3.5" /></TabsTrigger>
            <TabsTrigger value="living" aria-label="Refresh policy" title="Refresh policy"><RefreshCw aria-hidden="true" className="h-3.5 w-3.5" /></TabsTrigger>
            <TabsTrigger value="entities" aria-label="Entities" title="Entities"><Network aria-hidden="true" className="h-3.5 w-3.5" /></TabsTrigger>
            <TabsTrigger value="activity" aria-label="Activity" title="Activity"><Activity aria-hidden="true" className="h-3.5 w-3.5" /></TabsTrigger>
          </TabsList>

          <TabsContent value="source"><SourceTab key={workbookId} workbookId={workbookId} columns={columns} refreshPolicy={refreshPolicy} onChanged={onChanged} /></TabsContent>
          <TabsContent value="cost"><CostTab key={workbookId} workbookId={workbookId} /></TabsContent>
          <TabsContent value="living"><LivingTab workbookId={workbookId} /></TabsContent>
          <TabsContent value="entities"><EntitiesTab workbookId={workbookId} open={open} /></TabsContent>
          <TabsContent value="activity"><ActivityTab workbookId={workbookId} open={open} /></TabsContent>
        </Tabs>
      </SheetContent>
    </Sheet>
  )
}

// Ids the backend knows as channels.explicit_sources (internal/collect/datasets.go).
const SCAN_SOURCES = [
  { id: "hackernews", label: "Hacker News launches", hint: "New products from the last few days" },
  { id: "company_database", label: "ReplyNodes company database", hint: "Known companies that match your words" },
  { id: "web_search", label: "Web search", hint: "Search engines and directories, 10 credits per search" },
]

// The most a scan can read: list pages, launch sites, then up to three contact pages per company.
function maxCredits(sources: string[], companies: number) {
  let credits = 0
  if (sources.includes("hackernews")) credits += 6 + 25 * 3 + Math.min(companies, 25) * 6
  if (sources.includes("company_database")) credits += 10 + Math.min(companies, 30) * 9
  return credits
}

const sameSources = (a: string[], b: string[]) => a.length === b.length && a.every((id) => b.includes(id))

function SourceTab({ workbookId, columns, refreshPolicy, onChanged }: {
  workbookId: string
  columns: ColumnConfig[]
  refreshPolicy?: RefreshPolicy | null
  onChanged?: () => void
}) {
  // The last scan set up here, so that it can be repeated or changed.
  const [last] = useState(() => columns.filter((c) => c.type === "source" && c.channels?.explicit_sources?.length).at(-1))
  const [icp, setIcp] = useState(last?.icp?.description ?? "")
  const [sources, setSources] = useState<string[]>(last?.channels?.explicit_sources ?? ["hackernews", "company_database"])
  const [perScan, setPerScan] = useState(String(last?.target_rows ?? 10))
  const current = refreshPolicy?.enabled ? refreshPolicy.interval ?? "off" : "off"
  const [repeat, setRepeat] = useState<string>(current)
  const [busy, setBusy] = useState(false)
  const id = useId()

  const companies = Number(perScan)
  const valid = Number.isInteger(companies) && companies >= 1 && companies <= 100
  const web = sources.includes("web_search")
  const credits = maxCredits(sources, valid ? companies : 0)

  async function run() {
    const description = icp.trim()
    if (!description) { toast.error("Describe the companies to find"); return }
    if (!sources.length) { toast.error("Choose at least one source"); return }
    if (!valid) { toast.error("Enter 1 to 100 companies per scan"); return }
    setBusy(true)
    try {
      // The same scan again reuses its column: every source column runs on each repeat.
      const same = columns.find((c) => c.type === "source" && c.icp?.description === description &&
        c.target_rows === companies && sameSources(c.channels?.explicit_sources ?? [], sources))
      const column = same ?? (await addSourceColumn(workbookId, {
        name: "Source", icp: { description }, channels: { explicit_sources: sources }, target_rows: companies,
      })).column
      await runSourceColumn(workbookId, column.id)
      toast.success("Scan started")
      if (repeat !== current) {
        await setRefreshPolicy(workbookId, repeat === "off"
          ? { ...refreshPolicy, enabled: false }
          : { ...refreshPolicy, enabled: true, interval: repeat as RefreshPolicy["interval"] })
      }
    } catch (e: any) {
      toast.error(e.message || "Failed to start the scan")
    } finally {
      setBusy(false)
      onChanged?.()
    }
  }

  return (
    <div className="space-y-4 py-3">
      <div className="space-y-1.5">
        <label htmlFor={`${id}-icp`} className="text-xs font-medium text-muted-foreground">Find</label>
        <Input id={`${id}-icp`} placeholder="New AI agent startups"
          value={icp} onChange={(e) => setIcp(e.target.value)} />
      </div>
      <fieldset className="space-y-2">
        <legend className="mb-1.5 text-xs font-medium text-muted-foreground">Where</legend>
        {SCAN_SOURCES.map((s) => (
          <div key={s.id} className="flex items-start gap-2.5">
            <Checkbox id={`${id}-${s.id}`} className="mt-0.5" checked={sources.includes(s.id)}
              aria-describedby={`${id}-${s.id}-hint`}
              onCheckedChange={(on) => setSources((p) => on ? [...p, s.id] : p.filter((x) => x !== s.id))} />
            <div className="min-w-0">
              <label htmlFor={`${id}-${s.id}`} className="text-sm">{s.label}</label>
              <p id={`${id}-${s.id}-hint`} className="text-xs text-muted-foreground">{s.hint}</p>
            </div>
          </div>
        ))}
      </fieldset>
      <div className="grid grid-cols-2 gap-3">
        <div className="space-y-1.5">
          <label htmlFor={`${id}-n`} className="text-xs font-medium text-muted-foreground">New companies per scan</label>
          <Input id={`${id}-n`} type="number" min={1} max={100} value={perScan} aria-invalid={!valid}
            onChange={(e) => setPerScan(e.target.value)} />
        </div>
        <div className="space-y-1.5">
          <label htmlFor={`${id}-repeat`} className="text-xs font-medium text-muted-foreground">Repeat</label>
          <NativeSelect id={`${id}-repeat`} className="w-full" value={repeat} onChange={(e) => setRepeat(e.target.value)}>
            <option value="off">Off</option>
            {current === "hourly" && <option value="hourly">Hourly</option>}
            <option value="daily">Daily</option>
            <option value="weekly">Weekly</option>
          </NativeSelect>
        </div>
      </div>
      <Button onClick={run} disabled={busy} className="w-full">
        {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}
        Scan now
      </Button>
      <p className="text-xs text-muted-foreground">
        {credits > 0 && `Up to about ${credits} ReplyNodes credits per scan. `}
        {web && `Web search ${credits > 0 ? "adds to that" : "cost depends on the number of searches"}. `}
        Scans only add rows. Nobody is contacted.
        {repeat !== "off" && " Each repeat also refreshes outdated cells in this workbook."}
      </p>
    </div>
  )
}

function CostTab({ workbookId }: { workbookId: string }) {
  const { data: cost, isPending, isError, refetch } = useQuery({
    queryKey: ["workbook-cost", workbookId], queryFn: () => fetchWorkbookCost(workbookId), retry: false,
  })
  const [cap, setCap] = useState<string | null>(null)
  const [error, setError] = useState("")
  const [saving, setSaving] = useState(false)
  const pending = useRef(false)
  const inputId = useId()

  async function save() {
    if (pending.current || !cost) return
    const text = cap ?? String(cost.budget_max_usd)
    const amount = Number(text)
    if (!text.trim() || !Number.isFinite(amount) || amount < 0) {
      setError("Enter a nonnegative amount. Use 0 for unlimited.")
      return
    }
    pending.current = true; setSaving(true); setError("")
    try {
      await setWorkbookBudget(workbookId, amount)
      const updated = await refetch()
      if (updated.isError) setError("Budget saved, but balances could not refresh. Refresh before running.")
      else { setCap(null); toast.success("Budget updated") }
    } catch (e: any) { setError(e.message || "Budget save was not confirmed. Refresh before retrying.") }
    finally { pending.current = false; setSaving(false) }
  }
  return (
    <div className="space-y-3 py-3">
      {isPending && <p role="status" className="text-sm text-muted-foreground">Loading budget…</p>}
      {isError && <p role="alert" className="text-sm text-destructive">Budget balances could not be loaded.</p>}
      <BudgetButton disabled={saving || isPending} onClick={async () => {
        const updated = await refetch()
        if (!updated.isError) setError("")
      }}>Refresh balances</BudgetButton>
      {cost && (
        <div className="rounded-md border p-3 text-sm space-y-1">
          <div className="flex justify-between"><span className="text-muted-foreground">Accounted cost</span><span>${cost.budget_spent_usd.toFixed(4)}</span></div>
          <div className="flex justify-between"><span className="text-muted-foreground">Reserved</span><span>${cost.reserved_usd.toFixed(4)}</span></div>
          <div className="flex justify-between"><span className="text-muted-foreground">Uncertain exposure</span><span>${cost.uncertain_usd.toFixed(4)}</span></div>
          <div className="flex justify-between"><span className="text-muted-foreground">Ceiling</span><span>{cost.unlimited ? "unlimited" : `$${cost.budget_max_usd.toFixed(2)} limit${cost.ceiling_is_default ? " (default)" : ""}`}</span></div>
          {!cost.unlimited && <div className="flex justify-between"><span className="text-muted-foreground">Remaining</span><span>${(cost.remaining_usd ?? 0).toFixed(3)}</span></div>}
        </div>
      )}
      {cost && cost.uncertain_usd > 0 && <p role="status" className="text-sm">Uncertain provider charges reduce available budget. Check provider usage before approving new attempts.</p>}
      <label htmlFor={inputId} className="text-xs text-muted-foreground">Spend ceiling (USD per workbook, 0 = unlimited)</label>
      <div className="flex gap-2">
        <BudgetInput id={inputId} type="number" min="0" step="0.01" disabled={saving || !cost || isError} aria-invalid={!!error} aria-describedby={error ? `${inputId}-error` : undefined} value={cap ?? String(cost?.budget_max_usd ?? "")} onChange={(e) => setCap(e.target.value)} />
        <BudgetButton disabled={saving || !cost || isError} onClick={save}>{saving ? "Saving…" : "Save"}</BudgetButton>
      </div>
      {error && <p id={`${inputId}-error`} role="alert" className="text-sm text-destructive">{error}</p>}
      <p className="text-xs text-muted-foreground">Ceiling: tracked costs only. Reservations cover queued enrichment and agent calls. Unpriced providers and other charges can exceed this limit.</p>
    </div>
  )
}

function LivingTab({ workbookId }: { workbookId: string }) {
  const [interval, setInterval] = useState<RefreshPolicy["interval"]>("weekly")
  const [signals, setSignals] = useState<string[]>([])
  const SIGS = ["hiring", "funding", "tech_change", "news"]

  async function save() {
    try {
      await setRefreshPolicy(workbookId, { enabled: true, interval, on_signal: signals })
      toast.success(`Living: refresh ${interval}${signals.length ? ` + on ${signals.join(", ")}` : ""}`)
    } catch (e: any) { toast.error(e.message) }
  }
  async function now() {
    try { await refreshWorkbook(workbookId); toast.success("Refreshing now") } catch (e: any) { toast.error(e.message) }
  }
  return (
    <div className="space-y-3 py-3">
      <label className="text-xs text-muted-foreground">Refresh cadence</label>
      <div className="flex gap-1">
        {(["hourly", "daily", "weekly"] as const).map((i) => (
          <Button key={i} size="sm" variant={interval === i ? "default" : "outline"} onClick={() => setInterval(i)}>{i}</Button>
        ))}
      </div>
      <label className="text-xs text-muted-foreground">Trigger on signals</label>
      <div className="flex flex-wrap gap-1">
        {SIGS.map((s) => (
          <Badge key={s} variant={signals.includes(s) ? "default" : "outline"} className="cursor-pointer"
            onClick={() => setSignals((p) => p.includes(s) ? p.filter((x) => x !== s) : [...p, s])}>{s}</Badge>
        ))}
      </div>
      <div className="flex gap-2 pt-1">
        <Button onClick={save} className="flex-1">Make living</Button>
        <Button variant="outline" onClick={now}><RefreshCw className="h-4 w-4" /></Button>
      </div>
    </div>
  )
}

function EntitiesTab({ workbookId, open }: { workbookId: string; open: boolean }) {
  const [ents, setEnts] = useState<CompanyEntity[]>([])
  useEffect(() => { if (open) fetchEntities({ min_corroboration: 1 }).then((r) => setEnts(r.entities)).catch(() => {}) }, [open, workbookId])
  return (
    <div className="space-y-2 py-3">
      {ents.length === 0 && <p className="text-xs text-muted-foreground">Source leads to see matched companies.</p>}
      {ents.map((e) => (
        <div key={e.id} className="rounded-md border p-2 text-sm flex items-center justify-between">
          <div className="min-w-0">
            <div className="truncate font-medium">{e.canonical_name}</div>
            <div className="truncate text-xs text-muted-foreground">{e.primary_domain || "—"}</div>
          </div>
          <Badge variant={e.corroboration_count > 1 ? "default" : "outline"} title="distinct sources corroborating this company">
            {e.corroboration_count}× sources
          </Badge>
        </div>
      ))}
    </div>
  )
}

function ActivityTab({ workbookId, open }: { workbookId: string; open: boolean }) {
  const [items, setItems] = useState<ActivityItem[]>([])
  useEffect(() => { if (open) fetchActivity(workbookId).then((r) => setItems(r.activity)).catch(() => {}) }, [open, workbookId])
  return (
    <div className="space-y-2 py-3">
      {items.length === 0 && <p className="text-xs text-muted-foreground">No activity yet.</p>}
      {items.map((a) => (
        <div key={a.id} className="text-xs py-0.5">
          <span className="font-medium">{a.kind}</span> · {a.message}
        </div>
      ))}
    </div>
  )
}
