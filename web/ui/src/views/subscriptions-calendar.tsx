import { useEffect, useMemo, useState } from "react"
import { CheckIcon } from "lucide-react"

import { column, shiftDay } from "@/components/date-picker"
import { MonthSwitch } from "@/components/month-picker"
import { Skeleton } from "@/components/ui/skeleton"
import { api, dateLabel, money, shiftMonth, thisMonth, today, type MonthRenewal, type Subscription } from "@/lib/api"
import { locale, t } from "@/lib/i18n"
import { useApp } from "@/lib/state"
import { confirmsOnClick, nameColor, renewalStatus } from "@/lib/subscriptions"
import { cn } from "@/lib/utils"
import { useRenewalHover } from "@/components/renewal-hover"

// The subscriptions' renewals as a month's calendar: those confirmed (paid
// or skipped) on the day they were, and those to come on the day they're
// due, from the months before up to a year ahead. A due one opens to be
// confirmed; any other, its subscription.

export function RenewalCalendar({ subs, onEdit, onRenew }: { subs: Subscription[]; onEdit: (s: Subscription) => void; onRenew: (s: Subscription) => void }) {
  const { ledger, canWrite, tableVersion } = useApp()
  const [month, setMonth] = useState(thisMonth)
  const [data, setData] = useState<{ month: string; renewals: MonthRenewal[]; paid: number; toCome: number } | null>(null)
  useEffect(() => {
    let live = true
    api
      .subscriptions(month)
      .then((l) => live && l.month && setData({ month, renewals: l.month.renewals, paid: l.month.paid, toCome: l.month.to_come }))
      .catch(() => {})
    return () => {
      live = false
    }
  }, [month, tableVersion, ledger.id])

  const cur = ledger.currency
  const now = today()
  const byId = useMemo(() => new Map(subs.map((s) => [s.id, s])), [subs])
  const { bind, card } = useRenewalHover(byId)
  // The month's days, from the start of its first week to the end of its last.
  const first = `${month}-01`
  const lead = column(first)
  const days = new Date(Number(month.slice(0, 4)), Number(month.slice(5, 7)), 0).getDate()
  const cells = Array.from({ length: Math.ceil((lead + days) / 7) * 7 }, (_, i) => shiftDay(first, i - lead))
  const onDay = useMemo(() => {
    const out = new Map<string, MonthRenewal[]>()
    if (data?.month !== month) return out
    for (const r of data.renewals) out.set(r.date, [...(out.get(r.date) ?? []), r])
    return out
  }, [data, month])
  const ready = data?.month === month

  const open = (r: MonthRenewal) => {
    const s = byId.get(r.subscription_id)
    if (!s) return
    // Due, or the next and soon: to be confirmed (paid early); any other, its subscription.
    if (canWrite && confirmsOnClick(r, s)) onRenew(s)
    else onEdit(s)
  }
  const chip = (r: MonthRenewal, i: number) => (
    <button
      key={`${r.subscription_id}-${i}`}
      type="button"
      onClick={() => open(r)}
      {...bind(r)}
      data-color={nameColor(r.name)}
      className={cn(
        "tint flex w-full min-w-0 items-center gap-1 rounded-[5px] px-1 py-px text-left text-[12px] leading-[18px]",
        (r.status === "paid" || r.status === "skipped") && "opacity-55 hover:opacity-100",
        r.status === "due" && "font-semibold ring-2 ring-blue",
        r.status === "skipped" && "line-through",
      )}
    >
      {r.status === "paid" ? <CheckIcon className="size-3 shrink-0 text-(--sw)" /> : <span className="dot !size-1.5" />}
      <span className="truncate">{r.name}</span>
    </button>
  )

  return (
    <div className="@container px-1 pb-1">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-2 pt-1 pb-3">
        <MonthSwitch month={month} onChange={setMonth} max={shiftMonth(thisMonth(), 12)} />
        {ready && (
          <span className="text-[13px] text-ink-2 tabular-nums">
            {[data.paid > 0 && t("Paid {amount}", { amount: money(data.paid, cur) }), data.toCome > 0 && t("{amount} to come", { amount: money(data.toCome, cur) })].filter(Boolean).join(" · ") || t("Nothing renews this month.")}
          </span>
        )}
      </div>

      <div className="grid grid-cols-7 border-t border-l border-rule" role="grid" aria-label={t("Renewals in {month}", { month: dateLabel(first, { month: "long", year: "numeric" }) })}>
        {cells.slice(0, 7).map((d) => (
          <div key={d} role="columnheader" className="border-r border-b border-rule px-1.5 py-1 text-[11.5px] text-ink-2">
            {new Date(d + "T00:00").toLocaleDateString(locale(), { weekday: "short" })}
          </div>
        ))}
        {cells.map((d) => {
          const inMonth = d.slice(0, 7) === month
          const list = inMonth ? (onDay.get(d) ?? []) : []
          return (
            <div key={d} role="gridcell" className={cn("min-h-12 min-w-0 border-r border-b border-rule p-1 @min-[640px]:min-h-[92px]", !inMonth && "bg-wash/50")}>
              <div className={cn("mb-0.5 grid size-5 place-items-center rounded-full text-[11.5px] tabular-nums", !inMonth ? "text-ink-2/50" : d === now ? "bg-ink font-semibold text-paper" : "text-ink-2")}>
                {Number(d.slice(8))}
              </div>
              {ready && list.length > 0 && (
                <>
                  {/* Wide: each by name. Narrow: a dot each, the list under the calendar names them. */}
                  <div className="hidden gap-0.5 @min-[640px]:grid">{list.map(chip)}</div>
                  <div className="flex flex-wrap gap-0.5 px-0.5 @min-[640px]:hidden">
                    {list.map((r, i) => (
                      <span key={i} className={cn("size-1.5 rounded-full", r.status === "due" ? "bg-blue" : r.status === "upcoming" ? "bg-ink/60" : "bg-ink/25")} />
                    ))}
                  </div>
                </>
              )}
            </div>
          )
        })}
      </div>

      {!ready && <Skeleton className="mt-3 h-4 w-40" />}
      {/* Narrow: the month's renewals by day. */}
      {ready && data.renewals.length > 0 && (
        <ul className="mt-2 grid @min-[640px]:hidden">
          {data.renewals.map((r, i) => (
            <li key={i}>
              <button type="button" onClick={() => open(r)} className={cn("flex min-h-10 w-full items-center gap-3 rounded-[10px] px-2 text-left text-[13.5px] hover:bg-wash", r.status === "skipped" && "line-through")}>
                <span className="w-12 shrink-0 text-ink-2 tabular-nums">{dateLabel(r.date, { month: "short", day: "numeric" })}</span>
                <span className="dot" data-color={nameColor(r.name)} />
                <span className="min-w-0 flex-1 truncate">{r.name}</span>
                <span className={cn("shrink-0 text-[12.5px]", r.status === "due" ? "font-medium text-blue" : "text-ink-2")}>{renewalStatus(r)}</span>
                <span className="w-20 shrink-0 text-right tabular-nums">{money(r.amount, cur)}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {card}
    </div>
  )
}
