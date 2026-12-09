import { useEffect, useMemo, useState } from "react"
import { toast } from "sonner"

import { CalendarHeat, Donut, PaceChart, type DonutPick } from "@/components/charts"
import { EntryList } from "@/components/entry-list"
import { MonthSwitch } from "@/components/month-picker"
import { PageTabs } from "@/components/page-tabs"
import { Loading, Skeleton } from "@/components/ui/skeleton"
import { api, compareLabel, dateLabel, money, monthLabel, monthName, shiftMonth, thisMonth, type Entry, type Stats } from "@/lib/api"
import { Delta, Money } from "@/lib/money"
import { useApp } from "@/lib/state"
import { t, tn } from "@/lib/i18n"
import { cn } from "@/lib/utils"
import { MonthlyCard, UsualCard, YearCard } from "@/views/overview-trends"
import { SubscriptionsOverview } from "@/views/subscriptions-overview"

/** A part of a chart whose entries are listed: a day (key: its date), or a type or card (key: the donut's). */
type Pick = { kind: "day" | "type" | "card"; key: string; names: string[]; label: string; color?: string }

export type OverviewTab = "spending" | "subscriptions"

/**
 * Overview: the spending of a month, and, when the ledger has them on, its
 * subscriptions, each a tab (#/overview, #/overview/subscriptions).
 */
/** due: how many subscriptions wait to be confirmed, counted on their tab. */
export function OverviewView({ tab, subsOn, due }: { tab: OverviewTab; subsOn: boolean; due: number }) {
  const [month, setMonth] = useState(thisMonth())
  const shown = subsOn ? tab : "spending"
  // The month to show, on Spending; Subscriptions has none.
  const controls = shown === "spending" && <MonthSwitch month={month} onChange={setMonth} />
  return (
    <div className="mx-auto w-full max-w-[1200px] px-4 pt-7 pb-16 sm:px-8 sm:pt-10">
      <h1 className="text-[24px] leading-tight font-semibold tracking-[-0.015em] text-balance sm:text-[28px]">{t("Overview")}</h1>
      {subsOn ? (
        <PageTabs
          label={t("Show")}
          current={shown}
          tabs={[
            { key: "spending", href: "#/overview", text: t("Spending") },
            {
              key: "subscriptions",
              href: "#/overview/subscriptions",
              text: (
                <>
                  {t("Subscriptions")}
                  {due > 0 && (
                    <span className="grid h-[18px] min-w-[18px] place-items-center rounded-full bg-blue px-1 text-[11px] font-semibold text-white tabular-nums" title={tn(due, "{n} renewal to confirm", "{n} renewals to confirm")}>
                      {due}
                    </span>
                  )}
                </>
              ),
            },
          ]}
        >
          {controls}
        </PageTabs>
      ) : (
        <div className="mt-3 flex justify-end">{controls}</div>
      )}
      {shown === "spending" ? <SpendingOverview month={month} /> : <SubscriptionsOverview />}
    </div>
  )
}

/** A month's spending: the figure and its pace, day by day, by type and by card, against the usual, month by month, the year. */
function SpendingOverview({ month }: { month: string }) {
  const { tableVersion, ledger, user, setUser } = useApp()
  const currency = ledger.currency
  const [stats, setStats] = useState<Stats | null>(null)
  const [prevStats, setPrevStats] = useState<Stats | null>(null)
  // What's picked in a chart, whose entries are listed under it.
  const [pick, setPick] = useState<Pick | null>(null)
  const [entries, setEntries] = useState<Entry[] | null>(null)
  // A month picked in Monthly spending, and its entries (null while loading).
  const [listMonth, setListMonth] = useState<string | null>(null)
  const [monthEntries, setMonthEntries] = useState<Entry[] | null>(null)
  useEffect(() => setPick(null), [month])
  const wantEntries = pick !== null
  useEffect(() => {
    if (!wantEntries) return
    let live = true
    setEntries(null)
    api
      .entries(month)
      .then((r) => live && setEntries(r.entries))
      .catch((e) => toast.error((e as Error).message))
    return () => {
      live = false
    }
  }, [wantEntries, month, tableVersion])

  useEffect(() => {
    let live = true
    Promise.all([api.stats(month, 12), api.stats(shiftMonth(month, -1), 1)])
      .then(([s, p]) => {
        if (!live) return
        setStats(s)
        setPrevStats(p)
      })
      .catch((e) => toast.error((e as Error).message))
    return () => {
      live = false
    }
  }, [month, tableVersion])

  useEffect(() => {
    if (!listMonth) return
    let live = true
    setMonthEntries(null)
    api
      .entries(listMonth)
      .then((r) => live && setMonthEntries(r.entries))
      .catch((e) => toast.error((e as Error).message))
    return () => {
      live = false
    }
  }, [listMonth, tableVersion])

  const fmt = (v: number) => money(v, currency)
  const fmtTick = (v: number, compact: boolean) => (compact ? money(v, currency, true) : money(v, currency).replace(/[.,]00(?=\D*$)/, ""))
  // The month on screen: the one asked for once it has loaded; until then the one before, dimmed.
  const shown = stats?.month ?? month
  const stale = shown !== month
  const name = monthName(shown)
  const prevName = monthName(shiftMonth(shown, -1))
  const isThisMonth = shown === thisMonth()

  // What the month's running total is drawn against: last month's, or the usual month's; kept with the account.
  const against = user.prefs.pace_against === "usual" ? "usual" : "last"
  const pickAgainst = (v: "last" | "usual") => {
    const before = user.prefs
    setUser({ ...user, prefs: { ...before, pace_against: v } })
    api
      .savePrefs({ pace_against: v })
      .then((prefs) => setUser({ ...user, prefs }))
      .catch((e) => {
        setUser({ ...user, prefs: before })
        toast.error((e as Error).message)
      })
  }
  const hasUsual = (stats?.usual_days?.length ?? 0) > 1
  const usualShown = hasUsual && against === "usual"
  // The line under the total says how the month compares with the same.
  const usualLine = usualShown && !!stats && stats.avg_months > 0 && stats.usual_to_date > 0
  const pace = useMemo(() => {
    const cum = (s: Stats | null) => {
      let t = 0
      return (s?.days ?? []).map((d) => (t += d.total))
    }
    return { current: cum(stats), previous: cum(prevStats) }
  }, [stats, prevStats])

  const picked = (p: Pick) => (entries ?? []).filter((e) => (p.kind === "day" ? e.date === p.key : p.names.includes(p.kind === "type" ? e.type : e.card)))
  const toggleDay = (date: string) => setPick((p) => (p?.kind === "day" && p.key === date ? null : { kind: "day", key: date, names: [], label: dateLabel(date, { weekday: "short", month: "short", day: "numeric" }) }))
  const fromDonut = (kind: "type" | "card") => (d: DonutPick | null) => setPick(d && { kind, key: d.key, names: d.names, label: d.label, color: d.color })
  const list = (p: Pick) => {
    return (
      <EntryList
        title={p.label}
        color={p.color}
        entries={entries && picked(p)}
        show={{ date: p.kind !== "day", type: p.kind !== "type" || p.names.length > 1, card: p.kind !== "card" || p.names.length > 1 }}
        onClose={() => setPick(null)}
      />
    )
  }
  const shortDate = (d: string) => dateLabel(d, { month: "short", day: "numeric" })

  return (
    <>
      {!stats ? (
        <OverviewSkeleton />
      ) : (
        <div className={cn("mt-5 grid grid-cols-1 gap-4", stale && "stale")} aria-busy={stale}>
          {/* The month at a glance */}
          <section className="card @container p-6 sm:p-7">
            <div className="grid gap-8 @min-[720px]:grid-cols-[minmax(0,1fr)_372px]">
            <div className="min-w-0">
              <div className="text-[14px] text-ink-2">{isThisMonth ? t("This month's spending") : t("Spending in {month}", { month: monthLabel(shown) })}</div>
              <Money value={stats.total} currency={currency} className="mt-1 block text-[34px] leading-tight font-semibold tracking-[-0.01em]" />
              {/* Against what the chart draws it against: last month, or the usual. */}
              {!usualLine && (
                <div className="mt-1.5 flex min-h-[22px] items-center gap-2 text-[13.5px] text-ink-2">
                  {stats.prev_to_date ? (
                    <>
                      {t("Compared with last month")}
                      <Delta now={stats.to_date} before={stats.prev_to_date} currency={currency} title={t("vs. {when}", { when: compareLabel(stats) })} />
                    </>
                  ) : (
                    <>{t("Nothing recorded in {when}", { when: compareLabel(stats) })}</>
                  )}
                </div>
              )}
              {usualLine && (
                <div className="mt-1.5 flex min-h-[22px] items-center gap-2 text-[13.5px] text-ink-2">
                  {t("Compared with usual")}
                  <Delta
                    now={stats.to_date}
                    before={stats.usual_to_date}
                    currency={currency}
                    title={stats.compare_day ? tn(stats.avg_months, "The month before, days 1–{d}", "The median of the {n} months before, days 1–{d} of each", { d: stats.compare_day }) : tn(stats.avg_months, "The month before", "The median of the {n} months before")}
                  />
                </div>
              )}
              <div className="mt-4">
                <PaceChart
                  current={pace.current}
                  previous={usualShown ? stats.usual_days : pace.previous}
                  daysInMonth={stats.days.length}
                  todayIndex={isThisMonth ? new Date().getDate() - 1 : stats.days.length - 1}
                  format={fmt}
                  formatTick={fmtTick}
                  labels={[name, usualShown ? t("Usual") : prevName]}
                  compact={{ start: shortDate(stats.days[0].date), end: shortDate(stats.days[stats.days.length - 1].date) }}
                  height={230}
                  choices={
                    hasUsual
                      ? [
                          { key: "last", label: prevName, picked: !usualShown, onPick: () => pickAgainst("last") },
                          { key: "usual", label: t("Usual"), picked: usualShown, onPick: () => pickAgainst("usual") },
                        ]
                      : undefined
                  }
                />
              </div>
            </div>
            <div className="mx-auto w-full max-w-[460px] min-w-0 @min-[720px]:mx-0 @min-[720px]:max-w-none @min-[720px]:border-l @min-[720px]:border-rule @min-[720px]:pl-8">
              <CalendarHeat title={t("Day by day")} days={stats.days} format={fmt} onPick={toggleDay} picked={pick?.kind === "day" ? pick.key : null} />
            </div>
            </div>

            {/* Where it went, and how it was paid */}
            <div className="mt-7 grid gap-x-10 gap-y-8 border-t border-rule pt-6 @min-[900px]:grid-cols-2">
              <div className="min-w-0">
                <h2 className="card-title mb-4">{t("By type")}</h2>
                <Donut
                  data={stats.by_type}
                  format={fmt}
                  label={t("Spending by type")}
                  noun={(n) => tn(n, "{n} type", "{n} types")}
                  picked={pick?.kind === "type" ? pick.key : null}
                  onPick={fromDonut("type")}
                />
              </div>
              <div className="min-w-0 @min-[900px]:border-l @min-[900px]:border-rule @min-[900px]:pl-10">
                <h2 className="card-title mb-4">{t("By card")}</h2>
                <Donut
                  data={stats.by_card}
                  format={fmt}
                  label={t("Spending by card")}
                  noun={(n) => tn(n, "{n} card", "{n} cards")}
                  picked={pick?.kind === "card" ? pick.key : null}
                  onPick={fromDonut("card")}
                />
              </div>
            </div>
          </section>

          {/* Each type against its usual month: where the spending grew */}
          <UsualCard stats={stats} currency={currency} onPickType={(name, color) => setPick({ kind: "type", key: name, names: [name], label: name || t("No type"), color: name ? color : "gray" })} />

          {/* Month by month */}
          <MonthlyCard stats={stats} month={month} currency={currency} onSelect={setListMonth} />

          {/* The year against the one before */}
          <YearCard year={stats.year} currency={currency} />
        </div>
      )}
      {pick && list(pick)}
      {listMonth && <EntryList title={monthLabel(listMonth)} entries={monthEntries} show={{ date: true, type: true, card: true }} onClose={() => setListMonth(null)} />}
    </>
  )
}

/** The overview's shape while it first loads: the figure, the chart, the calendar, two donuts, the months. */
function OverviewSkeleton() {
  return (
    <Loading className="mt-5 grid grid-cols-1 gap-4">
      <section className="card @container p-6 sm:p-7">
        <div className="grid gap-8 @min-[720px]:grid-cols-[minmax(0,1fr)_372px]">
          <div className="min-w-0">
            <Skeleton className="w-36" />
            <Skeleton className="mt-3 h-9 w-56" />
            <Skeleton className="mt-2.5 h-5 w-40" />
            <Skeleton className="mt-5 h-3 w-44" />
            <Skeleton className="mt-4 h-[230px] w-full rounded-[10px]" />
          </div>
          <div className="mx-auto w-full max-w-[460px] min-w-0 @min-[720px]:mx-0 @min-[720px]:max-w-none @min-[720px]:border-l @min-[720px]:border-rule @min-[720px]:pl-8">
            <Skeleton className="h-4 w-24" />
            <div className="mt-4 grid grid-cols-7 gap-[3px]">
              {Array.from({ length: 35 }, (_, i) => (
                <Skeleton key={i} className="aspect-square h-auto rounded-[5px]" style={{ animationDelay: `${(i % 7) * 40}ms` }} />
              ))}
            </div>
          </div>
        </div>
        <div className="mt-7 grid gap-x-10 gap-y-8 border-t border-rule pt-6 @min-[900px]:grid-cols-2">
          {[0, 1].map((k) => (
            <div key={k} className={cn("min-w-0", k === 1 && "@min-[900px]:border-l @min-[900px]:border-rule @min-[900px]:pl-10")}>
              <Skeleton className="h-4 w-20" />
              <div className="mt-4 grid items-center gap-x-7 gap-y-4 sm:grid-cols-[168px_minmax(0,1fr)]">
                <span className="relative mx-auto block size-[168px]">
                  <Skeleton className="absolute inset-0 h-auto rounded-full" />
                  <span className="absolute inset-[26px] rounded-full bg-sheet" />
                </span>
                <div className="grid gap-3.5">
                  {[70, 55, 62, 48, 58, 40].map((w, i) => (
                    <Skeleton key={i} className="h-3" style={{ width: `${w}%` }} />
                  ))}
                </div>
              </div>
            </div>
          ))}
        </div>
      </section>
      <section className="card @container p-6 sm:p-7">
        <Skeleton className="h-4 w-36" />
        <Skeleton className="mt-5 h-[200px] w-full rounded-[10px]" />
      </section>
    </Loading>
  )
}
