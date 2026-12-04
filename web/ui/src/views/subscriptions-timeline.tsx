import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react"
import { CheckIcon } from "lucide-react"

import { shiftDay } from "@/components/date-picker"
import { Skeleton } from "@/components/ui/skeleton"
import { api, dateLabel, money, monthLabel, shiftMonth, thisMonth, today, type MonthRenewal, type Subscription } from "@/lib/api"
import { t } from "@/lib/i18n"
import { useApp } from "@/lib/state"
import { cn } from "@/lib/utils"
import { nameColor, renewalStatus, soonLabel, whenLabel } from "@/lib/subscriptions"
import { useRenewalHover } from "@/components/renewal-hover"

// The subscriptions' renewals along a line of days, today in the middle:
// those confirmed in the months before, greyed, and those to come after,
// each a flag with its name standing on its day, stacked when they'd touch. Scrolls sideways;
// Today brings it back. A click on one opens its subscription, to be
// confirmed or edited.

const DAY = 22 // px a day
const FLAG = 24 // a flag's height
const ROW = FLAG + 5 // and the step from one row of them to the next
const GAP = 6 // between flags side by side
const POLE = 6 // the flag starts this far left of its stem
const MAX_FLAG = 128 // longer names are cut short
const RISE = 18 // from the line to the lowest flags

// How wide a name's flag is: its padding, dot and name, as drawn (12px,
// medium), and after the name how soon it renews, for one to come.
const flagWidth = (() => {
  let ctx: CanvasRenderingContext2D | null = null
  return (name: string, soon: string) => {
    if (!ctx) {
      ctx = document.createElement("canvas").getContext("2d")
      if (ctx) ctx.font = `500 12px ${getComputedStyle(document.body).fontFamily}`
    }
    const measure = (s: string) => (ctx ? ctx.measureText(s).width : s.length * 7)
    return Math.min(MAX_FLAG, Math.ceil(measure(name)) + 8 + 6 + 5 + 9) + (soon ? Math.ceil(measure(soon)) + 5 : 0)
  }
})()

/** How soon one still to come renews, on its flag: waiting to be confirmed, or ahead. */
const soonOf = (r: MonthRenewal) => (r.status === "upcoming" || r.status === "due" ? soonLabel(r.date) : "")
const BELOW = 46 // under the line: ticks, months, Today
const BEFORE = 2 // months shown before this one
const AFTER = 3 // and after

const daysBetween = (a: string, b: string) => Math.round((new Date(b + "T00:00").getTime() - new Date(a + "T00:00").getTime()) / 86400000)

export function RenewalTimeline({ subs, onOpen }: { subs: Subscription[]; onOpen: (s: Subscription) => void }) {
  const { ledger, tableVersion } = useApp()
  const now = today()
  const months = useMemo(() => Array.from({ length: BEFORE + AFTER + 1 }, (_, i) => shiftMonth(thisMonth(), i - BEFORE)), [])
  const start = `${months[0]}-01`
  const last = months[months.length - 1]
  const end = shiftDay(`${shiftMonth(last, 1)}-01`, -1)
  const span = daysBetween(start, end) + 1
  const width = span * DAY
  const xOf = (date: string) => daysBetween(start, date) * DAY + DAY / 2

  const [renewals, setRenewals] = useState<MonthRenewal[] | null>(null)
  useEffect(() => {
    let live = true
    Promise.all(months.map((m) => api.subscriptions(m)))
      .then((ls) => live && setRenewals(ls.flatMap((l) => l.month?.renewals ?? [])))
      .catch(() => {})
    return () => {
      live = false
    }
  }, [months, tableVersion, ledger.id])

  // Each renewal's row: the lowest where its flag clears the one before it.
  const placed = useMemo(() => {
    const ends: number[] = []
    return [...(renewals ?? [])]
      .sort((a, b) => a.date.localeCompare(b.date) || a.name.localeCompare(b.name))
      .map((r) => {
        const x = daysBetween(start, r.date) * DAY + DAY / 2
        const w = flagWidth(r.name, soonOf(r))
        let row = ends.findIndex((e) => e + GAP <= x - POLE)
        if (row < 0) row = ends.length
        ends[row] = x - POLE + w
        return { r, x, w, row }
      })
  }, [renewals, start])
  const rows = Math.max(2, ...placed.map((p) => p.row + 1))
  const axis = 8 + rows * ROW + RISE
  const height = axis + BELOW

  // What was paid in the 30 days up to today, and what's to come in the 30 after (those waiting too).
  const past = shiftDay(now, -30)
  const ahead = shiftDay(now, 30)
  const paid = (renewals ?? []).filter((r) => r.status === "paid" && r.date > past && r.date <= now).reduce((s, r) => s + r.amount, 0)
  const toCome = (renewals ?? []).filter((r) => r.status === "due" || (r.status === "upcoming" && r.date <= ahead)).reduce((s, r) => s + r.amount, 0)

  // Today in the middle, as it opens and on Today.
  const scroller = useRef<HTMLDivElement>(null)
  const centre = (smooth: boolean) => {
    const el = scroller.current
    if (el) el.scrollTo({ left: xOf(now) - el.clientWidth / 2, behavior: smooth ? "smooth" : "auto" })
  }
  // Once, as soon as the line is wider than its box (it's laid out, and can
  // scroll): before then there's nothing to scroll, and centring does nothing.
  const centred = useRef(false)
  useLayoutEffect(() => {
    const el = scroller.current
    if (!el || centred.current) return
    const tryCentre = () => {
      if (centred.current || el.scrollWidth <= el.clientWidth) return
      centre(false)
      centred.current = true
      ro.disconnect()
    }
    const ro = new ResizeObserver(tryCentre)
    ro.observe(el)
    tryCentre()
    return () => ro.disconnect()
  }, [renewals])

  const byId = useMemo(() => new Map(subs.map((s) => [s.id, s])), [subs])
  const { bind, card } = useRenewalHover(byId)
  // A click opens its subscription: to be confirmed, or edited (SubscriptionPopup).
  const open = (r: MonthRenewal) => {
    const s = byId.get(r.subscription_id)
    if (s) onOpen(s)
  }

  const cur = ledger.currency
  const days = Array.from({ length: span }, (_, i) => shiftDay(start, i))
  const todayX = xOf(now)

  return (
    <div className="min-w-0 px-1 pb-1">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-2 pt-1 pb-2">
        <span className="flex-1 text-[13px] text-ink-2 tabular-nums">
          {renewals && (
            <>
              {t("Past 30 days")} <span className="font-medium text-ink">{money(paid, cur)}</span>
              <span className="mx-2">·</span>
              {t("Next 30 days")} <span className="font-medium text-ink">{money(toCome, cur)}</span>
            </>
          )}
        </span>
        <button type="button" className="pill soft !h-7 !px-3 text-[13px]" onClick={() => centre(true)}>
          {t("Today")}
        </button>
      </div>

      {!renewals ? (
        <Skeleton className="mx-2 h-[150px] rounded-[10px]" />
      ) : (
        <div
          ref={scroller}
          className="overflow-x-auto overscroll-x-contain [scrollbar-width:thin]"
          style={{ maskImage: "linear-gradient(to right, transparent, #000 28px, #000 calc(100% - 28px), transparent)" }}
          role="region"
          aria-label={t("Renewals, from {from} to {to}", { from: dateLabel(start), to: dateLabel(end) })}
          tabIndex={0}
        >
          <div className="relative" style={{ width, height }}>
            <svg width={width} height={height} className="absolute inset-0 text-ink-2" aria-hidden>
              {/* Today */}
              <line x1={todayX} x2={todayX} y1={0} y2={axis + 10} className="stroke-ink" strokeWidth={1} />
              {/* The line, a tick a day: longer at a week's start, longest at a month's */}
              <line x1={0} x2={width} y1={axis + 0.5} y2={axis + 0.5} stroke="currentColor" strokeOpacity={0.45} />
              {days.map((d, i) => {
                const monthStart = d.endsWith("-01")
                const weekStart = new Date(d + "T00:00").getDay() === 1
                const h = monthStart ? 12 : weekStart ? 7 : 4
                const x = i * DAY + DAY / 2
                return <line key={d} x1={x} x2={x} y1={axis} y2={axis + h} stroke="currentColor" strokeOpacity={monthStart ? 0.9 : 0.45} />
              })}
              {/* Each renewal's stem, from its day up to its tile */}
              {placed.map(({ r, x, row }, i) => (
                <g key={i} className={r.date < now && r.status !== "due" ? "opacity-50" : undefined}>
                  <line x1={x} x2={x} y1={axis} y2={axis - RISE - row * ROW} stroke="currentColor" strokeOpacity={0.5} />
                  <circle cx={x} cy={axis} r={3.5} className={r.status === "due" ? "fill-blue stroke-blue" : "fill-sheet"} stroke="currentColor" />
                </g>
              ))}
            </svg>

            {/* The months, under the line: a new year by its number */}
            {days
              .filter((d) => d.endsWith("-01"))
              .map((d) => (
                <span key={d} className="absolute -translate-x-1/2 text-[12.5px] whitespace-nowrap text-ink-2" style={{ left: xOf(d), top: axis + 16 }}>
                  {d.slice(5, 7) === "01" ? dateLabel(d, { year: "numeric" }) : monthLabel(d.slice(0, 7), "short")}
                </span>
              ))}
            <span className="absolute -translate-x-1/2 rounded-full bg-ink px-2 text-[12px] leading-5 font-medium text-paper" style={{ left: todayX, top: axis + 15 }}>
              {t("Today")}
            </span>

            {/* The flags: the type's colour and the name, standing on the stem at their left */}
            {placed.map(({ r, x, w, row }, i) => {
              const done = r.date < now && r.status !== "due"
              return (
                <button
                  key={i}
                  type="button"
                  onClick={() => open(r)}
                  {...bind(r)}
                  aria-label={`${r.name}, ${dateLabel(r.date)}${soonOf(r) ? `, ${whenLabel(r.date)}` : ""}, ${renewalStatus(r)}`}
                  data-color={nameColor(r.name)}
                  className={cn(
                    "tint absolute flex items-center gap-[5px] rounded-[7px] pr-[9px] pl-2 text-left text-[12px] leading-none font-medium whitespace-nowrap hover:z-10",
                    // Done: faded; waiting to be confirmed: ringed in blue.
                    done && "opacity-55 hover:opacity-100",
                    r.status === "due" && "font-semibold ring-2 ring-blue ring-offset-1 ring-offset-sheet",
                    r.status === "skipped" && "line-through",
                  )}
                  style={{ left: x - POLE, top: axis - RISE - row * ROW - FLAG, width: w, height: FLAG }}
                >
                  {r.status === "paid" ? <CheckIcon className="size-3 shrink-0 text-(--sw)" /> : <span className="dot !size-1.5" />}
                  <span className="min-w-0 truncate">{r.name}</span>
                  {/* How soon: "5d", "Today" */}
                  {soonOf(r) && <span className="shrink-0 font-normal tabular-nums opacity-70">{soonOf(r)}</span>}
                </button>
              )
            })}
          </div>
        </div>
      )}
      {card}
    </div>
  )
}
