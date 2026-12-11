import { Fragment, useCallback, useEffect, useMemo, useRef, useState, type ComponentType } from "react"
import { ArrowUpDownIcon, BanIcon, StickyNoteIcon, CircleDashedIcon, CreditCardIcon, CalendarXIcon, CircleXIcon, CircleAlertIcon, DownloadIcon, EllipsisIcon, ListFilterIcon, CircleCheckIcon, CirclePlusIcon, PencilIcon, PlusIcon, RepeatIcon, RotateCcwIcon, Undo2Icon, WalletIcon } from "lucide-react"
import { toast } from "sonner"

import { useConfirm } from "@/components/confirm"
import { FilterLine, isActive, passes, SortLine, ToolbarSearch, ToolbarToggle, type Filter } from "@/components/ledger-filters"
import { MonthHeading } from "@/components/month-picker"
import { Tag } from "@/components/option-select"
import { askCancel, endsByRefund, latestPaid, refundRenewal, RenewalEditDialog, RenewalExtraDialog, resumeSubscription, SubscriptionDialog, SubscriptionPopup, type SubscriptionView } from "@/components/subscription-dialogs"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Loading, Skeleton } from "@/components/ui/skeleton"
import { api, currencySymbol, dateLabel, money, monthLabel, plainAmount, thisMonth, today, type LedgerOrder, type LedgerRenewal, type RenewalInput, type RenewalTable, type Subscription } from "@/lib/api"
import { t, tn } from "@/lib/i18n"
import { Money, Original } from "@/lib/money"
import { optionColor, useApp } from "@/lib/state"
import { matches } from "@/lib/search"
import { cycleName } from "@/lib/subscriptions"
import { cn } from "@/lib/utils"
import { AmountCell, DateCell, HeaderFigure } from "@/views/ledger-view"

// The Subscriptions page: the renewals of a month, as the ledger lists its
// entries (the month in the address, #/subscriptions/2026-11): which
// subscription, its type, what it came to, when it was paid, its card, and
// whether it went into the ledger. One charged wrongly, however long ago, is
// put right here: its amount and date in the row (as an entry's), or all of
// it, what it was in another currency too, in its dialog. Its entry changes
// with it. What the subscriptions come to, and those to confirm, are
// Overview's.

/**
 * A row: a renewal confirmed (or skipped), or one of the month's still to
 * happen (pending): waiting to be confirmed (due), or not come yet
 * (upcoming); or the day a subscription cancelled ends, or ended (ended):
 * no renewal, but where it says so, and is resumed from.
 */
type Row = LedgerRenewal & { pending?: "due" | "upcoming" | "ended" }

/** What became of a renewal: paid or skipped; or what's still to happen. */
function status(r: Row): { icon: ComponentType<{ className?: string }>; text: string } {
  if (r.pending === "due") return { icon: CircleAlertIcon, text: t("To confirm") }
  if (r.pending === "upcoming") return { icon: CircleDashedIcon, text: t("Planned") }
  if (r.pending === "ended") return { icon: CircleXIcon, text: t("Cancelled") }
  if (r.skipped) return { icon: BanIcon, text: t("Skipped") }
  // An extra cost of a renewal, paid another way than it: an entry of its own.
  if (r.extra_of) return { icon: CirclePlusIcon, text: t("Extra") }
  // Paid: with a card, into the ledger, or from a balance (its payment method, which the ledger doesn't show).
  return { icon: CircleCheckIcon, text: t("Paid") }
}

/** The day a renewal counts on: when it was paid, or due, for one skipped. */
const dayOf = (r: Row) => r.date || r.due_date
/** Paid from a balance: confirmed, not skipped, and no entry in the ledger. */
const byBalance = (r: Row) => !r.pending && !r.skipped && !r.entry_id

/** month: the month shown (YYYY-MM). openId: a subscription to open as the page loads (#/subscriptions/{id}, from an entry's history). due: how many wait to be confirmed. */
export function SubscriptionsView({ month, setMonth, openId, due = 0 }: { month: string; setMonth: (m: string) => void; openId?: number; due?: number }) {
  const { ledger, canWrite, tableVersion, options, user, setUser, refund, refundBalance, bumpTable } = useApp()
  const [ask, asking] = useConfirm()
  const currency = ledger.currency
  // Search, filters and the sort, as the ledger's (components/ledger-filters).
  const [query, setQuery] = useState("")
  const [filters, setFilters] = useState<Filter[]>([])
  const [showFilters, setShowFilters] = useState(false)
  const [openFilter, setOpenFilter] = useState<string | null>(null)
  const [addingFilter, setAddingFilter] = useState(false)
  const savedOrder: LedgerOrder = user.prefs.renewal_order ?? "date-asc"
  const [order, setOrder] = useState<LedgerOrder>(savedOrder)
  const [showSort, setShowSort] = useState(false)
  const [sortOpen, setSortOpen] = useState(false)
  const saveOrder = async () => {
    try {
      const prefs = await api.savePrefs({ renewal_order: order })
      setUser({ ...user, prefs })
      toast.success(t("Saved as the default sort."))
    } catch (e) {
      toast.error((e as Error).message)
    }
  }
  const activeFilters = filters.filter(isActive).length
  // What the line under the toolbar shows; while it folds away it keeps showing what it last did.
  const lineOpen = showSort || showFilters
  const lastLine = useRef({ sort: false, filters: false })
  if (lineOpen) lastLine.current = { sort: showSort, filters: showFilters }
  const lineSort = lineOpen ? showSort : lastLine.current.sort
  const lineFilters = lineOpen ? showFilters : lastLine.current.filters
  const [table, setTable] = useState<RenewalTable | null>(null)
  const [subs, setSubs] = useState<Subscription[] | null>(null)
  const [adding, setAdding] = useState(false)
  const [opened, setOpened] = useState<{ sub: Subscription; view?: SubscriptionView } | null>(null)
  // The month's renewals still to happen: waiting to be confirmed, or not come yet.
  const [pending, setPending] = useState<Row[]>([])
  const [editing, setEditing] = useState<LedgerRenewal | null>(null)
  // The paid renewal an extra cost is being added to.
  const [extraFor, setExtraFor] = useState<LedgerRenewal | null>(null)

  // Each load counts: one answering after a later one (another month's, another ledger's) is dropped.
  const seq = useRef(0)
  const load = useCallback(() => {
    const mine = ++seq.current
    api
      .ledgerRenewals({ month })
      .then((r) => mine === seq.current && setTable(r))
      .catch((e) => toast.error((e as Error).message))
  }, [month])
  useEffect(() => {
    setTable(null)
  }, [month, ledger.id])
  useEffect(() => {
    load()
  }, [load, tableVersion, ledger.id])
  useEffect(() => {
    let live = true
    setPending([])
    api
      .subscriptions(month)
      .then((l) => {
        if (!live) return
        setSubs(l.subscriptions)
        setPending(
          (l.month?.renewals ?? [])
            .filter((r) => r.status === "due" || r.status === "upcoming")
            .map((r, i) => ({
              id: -(i + 1),
              subscription_id: r.subscription_id,
              due_date: r.date,
              amount: r.amount,
              orig_amount: r.orig_amount,
              orig_currency: r.orig_currency,
              created_at: "",
              name: r.name,
              type: r.type,
              card: r.card,
              pending: r.status as "due" | "upcoming",
            })),
        )
      })
      .catch((e) => toast.error((e as Error).message))
    return () => {
      live = false
    }
  }, [month, tableVersion, ledger.id])

  // Asked for by the address: opened once loaded, and the address back to the page's own.
  useEffect(() => {
    if (!openId || !subs) return
    const s = subs.find((x) => x.id === openId)
    if (s) setOpened({ sub: s })
    location.replace("#/subscriptions")
  }, [openId, subs])

  // As the ledger lists a month: sorted, filtered and searched the same way.
  const rows = useMemo<Row[] | null>(() => {
    if (!table) return null
    const q = query.trim().toLowerCase()
    const amount = (r: Row) => (r.skipped ? 0 : (r.amount ?? 0))
    const by: Record<LedgerOrder, (a: Row, b: Row) => number> = {
      "date-asc": (a, b) => dayOf(a).localeCompare(dayOf(b)) || a.id - b.id,
      "date-desc": (a, b) => dayOf(b).localeCompare(dayOf(a)) || b.id - a.id,
      "amount-desc": (a, b) => amount(b) - amount(a) || a.id - b.id,
      "amount-asc": (a, b) => amount(a) - amount(b) || a.id - b.id,
      name: (a, b) => a.name.localeCompare(b.name) || dayOf(a).localeCompare(dayOf(b)),
    }
    // Those cancelled that end (or ended) this month: a row on that day, in place of the renewal that won't come;
    // unless their latest paid renewal is this month's, which says so itself (endNote), not a row of its own.
    const ended: Row[] = (subs ?? [])
      .filter((s) => s.ended_on?.slice(0, 7) === month && !table.renewals.some((r) => r.subscription_id === s.id && latestPaid(s, r)))
      .map((s) => ({ id: -(100000 + s.id), subscription_id: s.id, due_date: s.ended_on!, created_at: "", name: s.name, type: s.type, card: "", pending: "ended" }))
    return [...(table.renewals as Row[]), ...pending, ...ended]
      .sort(by[order])
      .filter((r) => passes({ name: r.name, type: r.type, card: r.card, amount: amount(r), date: dayOf(r) }, filters) && (!q || [r.name, r.type, r.card].some((f) => matches(f, q))))
  }, [table, pending, subs, month, query, filters, order])
  const filtered = !!query.trim() || activeFilters > 0
  const byDay = order === "date-asc" || order === "date-desc"
  // Those shown (the footer's), and the month's (the header's), as the ledger's.
  const paid = useMemo(() => (rows ?? []).filter((r) => !r.skipped && !r.pending), [rows])
  const total = useMemo(() => paid.reduce((sum, r) => sum + (r.amount ?? 0), 0), [paid])
  const toCome = useMemo(() => (rows ?? []).filter((r) => r.pending).reduce((sum, r) => sum + (r.amount ?? 0), 0), [rows])
  const monthPaid = useMemo(() => (table?.renewals ?? []).filter((r) => !r.skipped), [table])
  const monthTotal = useMemo(() => monthPaid.reduce((sum, r) => sum + (r.amount ?? 0), 0), [monthPaid])
  const subOf = (id: number) => subs?.find((s) => s.id === id)

  // The columns' widths: each its own (the amount's wider beside what was paid in another currency; the name, what the
  // others leave), or as the user gave it. Once the name has one, an empty column before the buttons takes what's left.
  const tableRef = useRef<HTMLTableElement>(null)
  const [widths, setWidths] = useState<Partial<Record<Col, number>>>(() => user.prefs.renewal_columns ?? {})
  const widthsRef = useRef(widths)
  widthsRef.current = widths
  // The status icon's is its own, whatever was kept for it before it couldn't be given one.
  const width = (k: Col): number | undefined => (k === "status" ? undefined : widths[k]) ?? (k === "amount" && rows?.some((r) => r.orig_currency) ? 200 : COL_WIDTH[k])
  const filler = widths.name !== undefined
  const setWidth = (k: Col, w: number) => {
    const next = { ...widthsRef.current, [k]: Math.round(Math.min(Math.max(w, COL_MIN[k] ?? 60), k === "name" ? 800 : 480)) }
    widthsRef.current = next
    setWidths(next)
    return next
  }
  const saveWidths = () => {
    api.savePrefs({ renewal_columns: widthsRef.current }).then(
      (prefs) => setUser({ ...user, prefs }),
      (e) => toast.error((e as Error).message),
    )
  }
  // As wide as its widest: each of its cells laid out on its own, at its natural width, out of sight.
  const fit = (k: Col) => {
    const table = tableRef.current
    if (!table) return
    const probe = document.createElement("table")
    probe.className = "grid-table"
    probe.style.cssText = "position:absolute;left:0;top:0;width:auto;table-layout:auto;visibility:hidden;pointer-events:none"
    const body = document.createElement("tbody")
    table.querySelectorAll<HTMLElement>(`[data-col="${k}"]`).forEach((cell) => {
      const tr = document.createElement("tr")
      const copy = cell.cloneNode(true) as HTMLElement
      copy.querySelector("[data-grip]")?.remove()
      // A field is as wide as it's told, not as what's in it: its text instead, dressed as it.
      const fields = cell.querySelectorAll("input")
      copy.querySelectorAll("input").forEach((input, i) => {
        const text = document.createElement("span")
        text.className = input.className
        text.style.display = "inline-flex"
        text.textContent = fields[i]?.value ?? ""
        input.replaceWith(text)
      })
      tr.appendChild(copy)
      body.appendChild(tr)
    })
    probe.appendChild(body)
    table.parentElement!.appendChild(probe)
    const w = probe.getBoundingClientRect().width
    probe.remove()
    setWidth(k, Math.ceil(w) + 2)
    saveWidths()
  }
  // On a cancelled subscription's latest paid renewal: when it ends, or ended. On a line of its own (cap), or after the status.
  const endNote = (r: Row, cap = false) => {
    const sub = subOf(r.subscription_id)
    if (r.pending || !sub?.ended_on || !latestPaid(sub, r)) return ""
    const key = sub.ended_on > today() ? (cap ? "Ends {date}" : "ends {date}") : cap ? "Cancelled {date}" : "cancelled {date}"
    return t(key, { date: dateLabel(sub.ended_on, { month: "short", day: "numeric" }) })
  }
  const color = (type: string) => (type ? optionColor(options, "type", type) : "gray")
  const replace = (saved: LedgerRenewal) =>
    setTable((tb) => {
      if (!tb) return tb
      // Moved to another month: off this one's list.
      if (!dayOf(saved).startsWith(month)) return { ...tb, renewals: tb.renewals.filter((x) => x.id !== saved.id) }
      return { ...tb, renewals: tb.renewals.map((x) => (x.id === saved.id ? saved : x)) }
    })

  const update = async (r: LedgerRenewal, input: RenewalInput) => {
    try {
      const saved = await api.updateRenewal(r.subscription_id, r.id, input)
      replace(saved)
      if (!dayOf(saved).startsWith(month)) {
        const to = dayOf(saved).slice(0, 7)
        toast.success(t("Moved {name}'s renewal to {month}.", { name: saved.name, month: monthLabel(to) }), {
          action: to <= thisMonth() ? { label: t("Go there"), onClick: () => setMonth(to) } : undefined,
        })
      }
      return true
    } catch (e) {
      toast.error((e as Error).message)
      return false
    }
  }
  const editable = (r: Row) => canWrite && !r.skipped && !r.pending
  // One still to come that its subscription renews for next: confirmed now (paid early, when not due yet).
  const renewable = (r: Row) => canWrite && (r.pending === "due" || r.pending === "upcoming") && subOf(r.subscription_id)?.next_date === r.due_date
  // The rows its subscription can be cancelled from: the one due or planned next. One paid for is cancelled
  // by refunding its latest renewal (refunds).
  const cancels = (r: Row) => {
    const sub = subOf(r.subscription_id)
    return canWrite && !!sub && !sub.ended_on && !!r.pending && renewable(r)
  }
  // A paid one: what came back of it, through its entry or, paid from a balance, back to it
  // (part comes off it; all of the latest cancels its subscription).
  const refunds = (r: Row) => editable(r)
  // And, cancelled, resumed from: the day it ends, and the latest paid.
  const resumes = (r: Row) => {
    const sub = subOf(r.subscription_id)
    return canWrite && !!sub && !!sub.ended_on && (r.pending === "ended" || (!r.pending && latestPaid(sub, r)))
  }
  // Resumed as it was, when it would renew next is still to come; else from its form, which asks when.
  const resume = (r: Row) => {
    const sub = subOf(r.subscription_id)
    if (!sub) return
    if (sub.next_date >= today()) void resumeSubscription(sub, sub.next_date, bumpTable)
    else setOpened({ sub, view: "edit" })
  }
  const open = (r: Row, view?: SubscriptionView) => {
    const sub = subOf(r.subscription_id)
    if (sub) setOpened({ sub, view })
  }
  const nameCell = (r: Row) => (
    <button
      type="button"
      onClick={() => open(r)}
      className="flex max-w-full min-w-0 items-center gap-2 rounded-md px-1 py-1 text-left outline-none hover:underline hover:decoration-ink/30 hover:underline-offset-2 focus-visible:ring-2 focus-visible:ring-ink/25"
      title={t("Open {name}", { name: r.name })}
    >
      <RepeatIcon aria-hidden="true" className="size-3.5 shrink-0 text-ink-2" />
      {/* Cancelled: its name struck through. */}
      <span className={cn("truncate font-medium", r.note && "max-w-full shrink-0", r.pending === "ended" && "line-through decoration-1")} translate="no">
        {r.name}
      </span>
      {/* The note: what's left beside the name, cut short first. */}
      {r.note && (
        <span className="flex min-w-0 items-center gap-1 text-[12.5px] font-normal text-muted-foreground" title={r.note}>
          <StickyNoteIcon aria-label={t("Note")} className="size-3 shrink-0" />
          <span className="truncate">{r.note}</span>
        </span>
      )}
    </button>
  )
  // What became of it, as an icon before its name; what it says (and when it was due, when it ends) on hover.
  const statusIcon = (r: Row) => {
    const { icon: Icon, text } = status(r)
    const late = !r.skipped && !r.pending && r.date && r.date !== r.due_date
    const short = (d: string) => dateLabel(d, { month: "short", day: "numeric" })
    const label = [
      text,
      // Cancelled: nothing paid, so its day is here rather than under Paid on.
      r.pending === "ended" ? short(r.due_date) : "",
      late ? t("Due {date}", { date: short(r.due_date) }) : "",
      endNote(r, true),
    ]
      .filter(Boolean)
      .join(" · ")
    return (
      <span role="img" aria-label={label} title={label} className={cn("grid size-7 place-items-center", r.pending === "due" ? "text-ink" : "text-ink-2")}>
        <Icon aria-hidden="true" className="size-4" />
      </span>
    )
  }
  // What can be done with it, at the end of its row.
  const actionsCell = (r: Row) => {
    return (
      <span className="flex items-center justify-end gap-1">
        {/* Its subscription ended from its row, due or planned (the next): due, a cancel; planned, once paid, a refund (askCancel). */}
        {cancels(r) && (
          <button
            type="button"
            onClick={() => askCancel(ask, subOf(r.subscription_id)!, { refund, refundBalance }, bumpTable)}
            className="pick grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground outline-none hover:bg-wash hover:text-red focus-visible:ring-2 focus-visible:ring-ink/25"
            aria-label={endsByRefund(subOf(r.subscription_id)!) ? t("Refund") : t("Cancel subscription")}
            title={endsByRefund(subOf(r.subscription_id)!) ? t("Refund") : t("Cancel subscription")}
          >
            {endsByRefund(subOf(r.subscription_id)!) ? <Undo2Icon aria-hidden="true" className="size-3.5" /> : <CalendarXIcon aria-hidden="true" className="size-3.5" />}
          </button>
        )}
        {refunds(r) && (
          <button
            type="button"
            onClick={() => void refundRenewal(r, { refund, refundBalance }).catch((e) => toast.error((e as Error).message))}
            className="pick grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground outline-none hover:bg-wash hover:text-ink focus-visible:ring-2 focus-visible:ring-ink/25"
            aria-label={t("Refund")}
            title={t("Refund")}
          >
            <Undo2Icon aria-hidden="true" className="size-3.5" />
          </button>
        )}
        {/* Cancelled: resumed from the same place. */}
        {resumes(r) && (
          <button
            type="button"
            onClick={() => resume(r)}
            className="pick grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground outline-none hover:bg-wash hover:text-ink focus-visible:ring-2 focus-visible:ring-ink/25"
            aria-label={t("Resume")}
            title={t("Resume")}
          >
            <RotateCcwIcon aria-hidden="true" className="size-3.5" />
          </button>
        )}
        {r.pending === "due" && renewable(r) && (
          <button type="button" onClick={() => open(r, "renew")} className="pill dark !h-7 shrink-0 !px-3 text-[12.5px]">
            {t("Confirm")}
          </button>
        )}
        {/* Not due yet, but next: it can be paid early. */}
        {r.pending === "upcoming" && renewable(r) && (
          <button
            type="button"
            onClick={() => open(r, "renew")}
            className="pick grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground outline-none hover:bg-wash hover:text-ink focus-visible:ring-2 focus-visible:ring-ink/25"
            aria-label={t("Renew early")}
            title={t("Renew early")}
          >
            <CreditCardIcon aria-hidden="true" className="size-3.5" />
          </button>
        )}
        {/* What it came to beyond itself, this cycle (calls past a plan's allowance): an extra cost. */}
        {editable(r) && !r.extra_of && (
          <button
            type="button"
            onClick={() => setExtraFor(r)}
            className="pick grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground outline-none hover:bg-wash hover:text-ink focus-visible:ring-2 focus-visible:ring-ink/25"
            aria-label={t("Extra cost")}
            title={t("Extra cost")}
          >
            <PlusIcon aria-hidden="true" className="size-3.5" />
          </button>
        )}
        {editable(r) && (
          <button
            type="button"
            onClick={() => setEditing(r)}
            className="pick grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground outline-none hover:bg-wash hover:text-ink focus-visible:ring-2 focus-visible:ring-ink/25"
            aria-label={r.extra_of ? t("Change extra cost") : t("Change renewal")}
            title={r.extra_of ? t("Change extra cost") : t("Change renewal")}
          >
            <PencilIcon aria-hidden="true" className="size-3.5" />
          </button>
        )}
      </span>
    )
  }

  const empty = filtered && table && table.renewals.length > 0 ? t("No renewals match.") : t("No renewals in {month}.", { month: monthLabel(month) })
  const count = (n: number) => (filtered ? tn(n, "{n} renewal shown", "{n} renewals shown") : tn(n, "{n} renewal", "{n} renewals"))
  const none = subs && subs.length === 0
  return (
    <div className="mx-auto w-full max-w-[1200px] px-4 pt-7 pb-16 sm:px-8 sm:pt-11">
      {asking}
      {/* The month and its two figures, as the ledger's: one row on wide screens; the figures drop below on phones. */}
      <header className="flex flex-wrap items-center justify-between gap-x-8 gap-y-3">
        <MonthHeading month={month} onChange={setMonth} />
        <dl className="flex items-stretch gap-6">
          <HeaderFigure label={t("Total")}>{rows ? money(monthTotal, currency) : <Skeleton className="loading-in my-[3px] h-4 w-28" />}</HeaderFigure>
          <div aria-hidden="true" className="w-px bg-rule" />
          <HeaderFigure label={t("Renewals")}>{rows ? monthPaid.filter((r) => !r.extra_of).length : <Skeleton className="loading-in my-[3px] h-4 w-10" />}</HeaderFigure>
        </dl>
      </header>

      {/* Those waiting (confirmed in Overview); then, as the ledger's: Filter, Sort, Search, more, Refund, New. */}
      <div className="-mb-2 mt-3 flex min-h-12 flex-wrap items-center gap-2 py-2">
        {due > 0 && (
          <a href="#/overview/subscriptions" className="inline-flex h-8 items-center gap-1.5 rounded-full bg-blue-wash px-3 text-[13px] font-medium text-blue outline-none hover:underline focus-visible:ring-2 focus-visible:ring-blue/40">
            <span aria-hidden="true" className="size-1.5 rounded-full bg-blue" />
            {tn(due, "{n} renewal to confirm", "{n} renewals to confirm")}
          </a>
        )}
        <span className="flex-1" />
        <ToolbarToggle
          icon={ListFilterIcon}
          label={t("Filter")}
          count={activeFilters}
          on={showFilters}
          active={activeFilters > 0}
          onClick={() => {
            const open = !showFilters
            setShowFilters(open)
            // Nothing to show yet: go straight to choosing what to filter by.
            if (open && filters.length === 0) setTimeout(() => setAddingFilter(true), 0)
          }}
        />
        <ToolbarToggle
          icon={ArrowUpDownIcon}
          label={t("Sort")}
          on={showSort}
          active={order !== savedOrder}
          onClick={() => {
            const open = !showSort
            setShowSort(open)
            if (open) setTimeout(() => setSortOpen(true), 0)
          }}
        />
        <ToolbarSearch value={query} onChange={setQuery} />
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <button type="button" className="pill !w-8 justify-center !px-0" aria-label={t("More actions")}>
              <EllipsisIcon aria-hidden="true" />
            </button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-auto min-w-44 rounded-[12px] border border-rule-2 shadow-[0_16px_48px_rgb(0_0_0/.18)] ring-0">
            <DropdownMenuItem asChild>
              <a href={api.renewalsExportURL(month)} download>
                <DownloadIcon /> {t("Export as CSV")}
              </a>
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        {canWrite && (
          <>
            <button type="button" className="pill shrink-0" onClick={() => refund()} title={t("Refund")}>
              <Undo2Icon aria-hidden="true" /> {t("Refund")}
            </button>
            <button type="button" className="pill dark shrink-0" onClick={() => setAdding(true)} aria-label={t("New subscription")} title={t("New subscription")}>
              <PlusIcon aria-hidden="true" /> {t("New")}
            </button>
          </>
        )}
      </div>

      {/* The line the Filter and Sort buttons open: the sort, then the filters. It unfolds and folds away. */}
      <div
        className={cn("grid transition-[grid-template-rows,opacity,margin] duration-250 ease-[cubic-bezier(.32,.72,0,1)] motion-reduce:transition-none", lineOpen ? "mt-2.5 grid-rows-[1fr] opacity-100" : "mt-0 grid-rows-[0fr] opacity-0")}
        inert={!lineOpen}
      >
        <div className="min-h-0 overflow-hidden">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2 p-0.5">
            {lineSort && <SortLine order={order} setOrder={setOrder} savedOrder={savedOrder} onSetDefault={() => void saveOrder()} open={sortOpen} setOpen={setSortOpen} />}
            {lineSort && lineFilters && <span aria-hidden="true" className="chip-in h-4 w-px bg-rule-2" />}
            {lineFilters && (
              <FilterLine
                filters={filters}
                setFilters={setFilters}
                types={options.types}
                cards={options.cards}
                month={month}
                openID={openFilter}
                setOpenID={setOpenFilter}
                adding={addingFilter}
                setAdding={setAddingFilter}
              />
            )}
          </div>
        </div>
      </div>

      {none ? (
        <section className="card mt-3 grid place-items-center gap-3 px-6 py-14 text-center">
          <RepeatIcon aria-hidden="true" className="size-7 text-ink-2" />
          <h2 className="text-[16px] font-semibold text-balance">{t("No subscriptions yet")}</h2>
          <p className="max-w-[440px] text-[13.5px] text-pretty text-ink-2">
            {t("Add what you pay for again and again. When one renews, Paylist asks you to confirm what was actually paid, and adds it to Spending, unless it was paid from a balance.")}
          </p>
          {canWrite && (
            <button type="button" className="btn mt-2" onClick={() => setAdding(true)}>
              <PlusIcon aria-hidden="true" /> {t("New subscription")}
            </button>
          )}
        </section>
      ) : (
        <>
          {/* The table, from tablets up */}
          <div className="card mt-3 hidden overflow-x-auto px-2 pt-1 pb-1 md:block">
            {/* Fixed columns: a long name or note is cut short, not the dates beside it. */}
            {/* The name, left to fill, is at least NAME_MIN: the table scrolls before it's narrower. */}
            <table ref={tableRef} className="grid-table table-fixed" style={{ minWidth: COLS.reduce((sum, k) => sum + (width(k) ?? NAME_MIN), 0) }}>
              <colgroup>
                {COLS.map((k) => (
                  <Fragment key={k}>
                    {k === "actions" && filler && <col />}
                    <col style={{ width: width(k) }} />
                  </Fragment>
                ))}
              </colgroup>
              <thead>
                {/* The columns' edges shown while the pointer is on the header row. */}
                <tr className="group/head">
                  {COLS.map((k, i) => (
                    <Fragment key={k}>
                      {k === "actions" && filler && <th />}
                      {/* Its edge dragged for another width, or the name double-clicked to fit the widest; kept with the account. */}
                      <th
                        data-col={k}
                        className={cn("relative select-none", k === "status" && "!px-0", k === "name" && "!pl-3", k === "amount" && "!text-right")}
                        onDoubleClick={k === "status" ? undefined : () => fit(k)}
                      >
                        {k === "amount" ? (
                          <>
                            {t("Amount")} <span className="text-muted-foreground">{currencySymbol(currency)}</span>
                          </>
                        ) : k === "status" || k === "actions" ? (
                          <span className="sr-only">{k === "status" ? t("Status") : t("Actions")}</span>
                        ) : (
                          { name: t("Subscription"), type: t("Type"), cycle: t("Cycle"), date: t("Paid on"), card: t("Paid with") }[k]
                        )}
                        {k !== "status" && <ColGrip last={i === COLS.length - 1} onChange={(w) => setWidth(k, w)} onDone={saveWidths} onFit={() => fit(k)} />}
                      </th>
                    </Fragment>
                  ))}
                </tr>
              </thead>
              <tbody>
                {rows === null && <SkeletonRows filler={filler} />}
                {rows?.map((r, i) => {
                  const day = dayOf(r)
                  // The day greyed when the row above shows it already (one cancelled shows none).
                  const faded = byDay && i > 0 && dayOf(rows[i - 1]) === day && rows[i - 1].pending !== "ended"
                  return (
                    <tr key={r.id} className={cn("row group/row", (r.skipped || r.pending) && "text-muted-foreground")}>
                      <td data-col="status" className="!px-0 text-center">{statusIcon(r)}</td>
                      <td data-col="name" className="pl-0">{nameCell(r)}</td>
                      <td data-col="type" className="px-3">{r.type && <Tag name={r.type} color={color(r.type)} className="!bg-transparent !px-0 !shadow-none" />}</td>
                      <td data-col="amount">
                        {r.skipped || r.amount == null ? (
                          <span className="block px-3 text-right">—</span>
                        ) : r.refunded ? (
                          // Part paid back: what's left, and what it was before, struck through.
                          <span
                            className={cn("flex items-baseline justify-end gap-2 tabular-nums", canWrite ? "px-2" : "px-3")}
                            title={t("{amount} refunded", { amount: money(r.refunded, currency) })}
                          >
                            <s className="text-[12px] text-muted-foreground">{plainAmount(r.amount + r.refunded)}</s>
                            {plainAmount(r.amount)}
                          </span>
                        ) : editable(r) ? (
                          r.orig_currency ? (
                            <span className="flex items-center justify-end">
                              <Original entry={r} />
                              <AmountCell fit value={r.amount} onSave={(amount) => update(r, { amount })} />
                            </span>
                          ) : (
                            <AmountCell value={r.amount} onSave={(amount) => update(r, { amount })} />
                          )
                        ) : (
                          <span className={cn("flex items-baseline justify-end gap-2 tabular-nums", canWrite ? "px-2" : "px-3")}>
                            <Original entry={r} />
                            {plainAmount(r.amount)}
                          </span>
                        )}
                      </td>
                      {/* How often its subscription renews: Weekly, Monthly, Every 3 months. */}
                      <td data-col="cycle" className="px-3 text-[13px] text-ink-2">{subOf(r.subscription_id) && <span className="block truncate">{cycleName(subOf(r.subscription_id)!)}</span>}</td>
                      <td data-col="date">
                        {r.pending === "ended" ? (
                          <span className={cn("block", canWrite ? "px-2" : "px-3")}>—</span>
                        ) : editable(r) ? (
                          <DateCell value={day} faded={faded} label={t("Paid on")} onChange={(d) => d !== day && void update(r, { date: d })} />
                        ) : (
                          <span className={cn("block tabular-nums", canWrite ? "px-2" : "px-3", faded && "opacity-45")}>
                            {dateLabel(day, { month: "short", day: "numeric" })} <span className="text-[12px] text-muted-foreground">{dateLabel(day, { weekday: "short" })}</span>
                          </span>
                        )}
                      </td>
                      <td data-col="card" className="px-3">
                        {byBalance(r) ? (
                          <span className="flex items-center gap-1.5 text-ink-2" title={t("Not shown in Spending.")}>
                            <WalletIcon aria-hidden="true" className="size-3.5 shrink-0 opacity-70" />
                            {t("Balance")}
                          </span>
                        ) : (
                          r.card && <Tag name={r.card} color={optionColor(options, "card", r.card)} className="!bg-transparent !px-0 !shadow-none" />
                        )}
                      </td>
                      {filler && <td />}
                      <td data-col="actions" className="pr-2">{actionsCell(r)}</td>
                    </tr>
                  )
                })}
              </tbody>
              {rows && rows.length > 0 && (
                <tfoot>
                  <tr className="border-t border-rule">
                    <td colSpan={3} className="h-11 px-3 text-[13px] text-ink-2">
                      {count(paid.filter((r) => !r.extra_of).length)}
                      {toCome > 0 && <span className="text-muted-foreground"> · {t("{amount} to come", { amount: money(toCome, currency) })}</span>}
                    </td>
                    <td className="px-3 text-right text-[14px] font-semibold tabular-nums">{money(total, currency)}</td>
                    <td colSpan={filler ? 5 : 4} />
                  </tr>
                </tfoot>
              )}
            </table>
            {rows && rows.length === 0 && <p className="px-3 pt-1 pb-3 text-[13.5px] text-ink-2">{empty}</p>}
          </div>

          {/* Phones: a list; tap a renewal to change it. */}
          <div className="card mt-3 px-4 pb-1 md:hidden">
            {rows === null && (
              <Loading className="grid gap-4 py-4">
                {[62, 45, 70, 52].map((w, i) => (
                  <div key={i} className="flex items-center gap-3">
                    <span className="grid flex-1 gap-2">
                      <Skeleton style={{ width: `${w}%` }} />
                      <Skeleton className="h-3 w-24" />
                    </span>
                    <Skeleton className="w-16" />
                  </div>
                ))}
              </Loading>
            )}
            {rows && rows.length === 0 && <p className="py-6 text-[13.5px] text-muted-foreground">{empty}</p>}
            {rows?.map((r, i) => {
              const day = dayOf(r)
              return (
                <Fragment key={r.id}>
                  {(i === 0 || dayOf(rows[i - 1]) !== day) && <div className="pt-3 pb-1 text-[12px] text-ink-2">{dateLabel(day)}</div>}
                  <button
                    type="button"
                    disabled={!editable(r) && !r.pending}
                    onClick={() => (r.pending ? open(r, renewable(r) ? "renew" : undefined) : setEditing(r))}
                    className={cn("flex w-full items-center gap-3 border-b border-rule py-2.5 text-left enabled:active:bg-wash", r.pending && "text-muted-foreground")}
                  >
                    <span className="min-w-0 flex-1">
                      <span className="flex items-center gap-1.5 text-[15px] font-medium">
                        <span className="dot shrink-0" data-color={color(r.type)} />
                        <span className={cn("truncate", r.pending === "ended" && "line-through decoration-1")} translate="no">
                          {r.name}
                        </span>
                      </span>
                      <span className="mt-0.5 block truncate text-[12.5px] text-ink-2">
                        {status(r).text}
                        {endNote(r) && <> · {endNote(r)}</>}
                        {subOf(r.subscription_id) && <> · {cycleName(subOf(r.subscription_id)!)}</>}
                        {byBalance(r) ? <> · {t("Balance")}</> : r.card && <> · {r.card}</>}
                        {r.note && <> · {r.note}</>}
                      </span>
                    </span>
                    {!r.skipped && r.amount != null && (
                      <span className="grid justify-items-end">
                        <span className="text-[15px] tabular-nums">{money(r.amount, currency)}</span>
                        {r.refunded ? <s className="text-[12px] text-muted-foreground tabular-nums">{money(r.amount + r.refunded, currency)}</s> : <Original entry={r} />}
                      </span>
                    )}
                  </button>
                </Fragment>
              )
            })}
            {rows && rows.length > 0 && (
              <div className="flex items-baseline justify-between py-3 text-[13px] text-ink-2">
                <span>
                  {count(paid.filter((r) => !r.extra_of).length)}
                  {toCome > 0 && <span className="text-muted-foreground"> · {t("{amount} to come", { amount: money(toCome, currency) })}</span>}
                </span>
                <Money value={total} currency={currency} className="text-[17px] font-semibold text-ink" />
              </div>
            )}
          </div>
        </>
      )}

      <SubscriptionDialog open={adding} onClose={() => setAdding(false)} onSaved={load} />
      <SubscriptionPopup sub={opened?.sub ?? null} view={opened?.view} onClose={() => setOpened(null)} onDone={load} />
      <RenewalExtraDialog renewal={extraFor} onClose={() => setExtraFor(null)} />
      <RenewalEditDialog
        renewal={editing}
        sub={editing ? subOf(editing.subscription_id) : undefined}
        onClose={() => setEditing(null)}
        onSaved={replace}
        onExtra={(r) => {
          setEditing(null)
          setExtraFor(r)
        }}
      />
    </div>
  )
}

/**
 * The table's columns, each but the status icon's can be given a width; their own widths
 * (the name, none: it takes what's left), and the narrowest each can be
 * (60 unless said). None is wider than 480, the name 800.
 */
const COLS = ["status", "name", "type", "amount", "cycle", "date", "card", "actions"] as const
type Col = (typeof COLS)[number]
const COL_WIDTH: Record<Col, number | undefined> = { status: 40, name: undefined, type: 130, amount: 130, cycle: 120, date: 110, card: 120, actions: 140 }
const COL_MIN: Partial<Record<Col, number>> = { actions: 40, name: 120 }
const NAME_MIN = 210

/**
 * A column's right edge, a line in its header shown with every other while
 * the pointer is on the header row (group/head), to drag for another width
 * (or ← → once focused); onDone once let go, to keep it.
 * Double-clicked, onFit: as wide as its widest. The last column's sits
 * inside the table, not past it.
 */
function ColGrip({ last, onChange, onDone, onFit }: { last?: boolean; onChange: (w: number) => void; onDone: () => void; onFit: () => void }) {
  const from = useRef<{ x: number; w: number; moved: boolean } | null>(null)
  const [dragging, setDragging] = useState(false)
  // The column's width as it's laid out: the name, left to fill, has no other.
  const measure = (el: HTMLElement) => el.parentElement!.getBoundingClientRect().width
  return (
    <span
      data-grip
      role="separator"
      aria-orientation="vertical"
      aria-label={t("Column width")}
      title={t("Drag to resize; double-click to fit")}
      tabIndex={0}
      data-dragging={dragging || undefined}
      className={cn(
        "absolute top-0 z-10 h-full w-2 cursor-col-resize touch-none outline-none",
        "after:absolute after:inset-y-2.5 after:left-1/2 after:w-px after:-translate-x-1/2 after:bg-rule-2 after:opacity-0 after:transition-[opacity,background-color]",
        "group-hover/head:after:opacity-100 hover:after:bg-ink-2 focus-visible:after:bg-blue focus-visible:after:opacity-100 data-dragging:after:bg-ink-2 data-dragging:after:opacity-100",
        last ? "right-0" : "-right-1",
      )}
      onPointerDown={(e) => {
        e.preventDefault()
        e.currentTarget.setPointerCapture(e.pointerId)
        from.current = { x: e.clientX, w: measure(e.currentTarget), moved: false }
        setDragging(true)
      }}
      onPointerMove={(e) => {
        if (!from.current || e.clientX === from.current.x) return
        from.current.moved = true
        onChange(from.current.w + e.clientX - from.current.x)
      }}
      onPointerUp={() => {
        const moved = from.current?.moved
        from.current = null
        setDragging(false)
        if (moved) onDone()
      }}
      onPointerCancel={() => {
        from.current = null
        setDragging(false)
      }}
      onDoubleClick={(e) => {
        e.stopPropagation()
        onFit()
      }}
      onKeyDown={(e) => {
        if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return
        e.preventDefault()
        onChange(measure(e.currentTarget) + (e.key === "ArrowRight" ? 10 : -10))
      }}
      onKeyUp={(e) => (e.key === "ArrowLeft" || e.key === "ArrowRight") && onDone()}
    />
  )
}

/** Rows in the table's shape while the month loads. */
function SkeletonRows({ filler }: { filler: boolean }) {
  return (
    <>
      {[55, 40, 62, 48, 36].map((w, i) => (
        <tr key={i}>
          <td className="px-2">
            <Skeleton className="mx-auto size-4 rounded-full" />
          </td>
          <td className="px-3">
            <Skeleton style={{ width: `${w}%` }} />
          </td>
          <td className="px-3">
            <Skeleton className="w-20" />
          </td>
          <td className="px-3">
            <Skeleton className="ml-auto w-14" />
          </td>
          <td className="px-3">
            <Skeleton className="w-14" />
          </td>
          <td className="px-3">
            <Skeleton className="w-16" />
          </td>
          <td className="px-3">
            <Skeleton className="w-16" />
          </td>
          {filler && <td />}
          <td className="px-3">
            <Skeleton className="w-24" />
          </td>
        </tr>
      ))}
    </>
  )
}
