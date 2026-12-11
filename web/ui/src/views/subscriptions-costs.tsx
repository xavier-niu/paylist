import { useMemo } from "react"

import { ColumnChart, Donut } from "@/components/charts"
import { money, monthLabel, type GroupTotal, type SubscriptionList } from "@/lib/api"
import { t, tn } from "@/lib/i18n"
import { useApp } from "@/lib/state"
import { nameColor, priceLabel } from "@/lib/subscriptions"
import { cn } from "@/lib/utils"

// Overview's Subscriptions tab, on cost, in one card: what each running one
// really came to a month over the last twelve, as paid, extra costs and
// refunds counted (a pie, by subscription; at its price, before it's paid); and what the renewals cost in
// each of the last twelve months, with what they come to a month and a year,
// and this month's beside what it's expected to come to.

/** A figure under its name. */
function Figure({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0">
      <dt className="text-[12px] text-ink-2">{label}</dt>
      <dd className="mt-0.5 truncate text-[18px] font-semibold tabular-nums">{value}</dd>
    </div>
  )
}

export function SubscriptionCosts({ list }: { list: SubscriptionList }) {
  const { ledger } = useApp()
  const cur = ledger.currency
  const fmt = (v: number) => money(v, cur)
  const fmtTick = (v: number, compact: boolean) => (compact ? money(v, cur, true) : money(v, cur).replace(/[.,]00(?=\D*$)/, ""))
  const running = useMemo(() => list.subscriptions.filter((s) => !s.ended_on && (s.cost != null || s.monthly != null)), [list])
  // One slice each (by name, should two share one): what it really came to a month, or its price spread over one.
  const bySub = useMemo<GroupTotal[]>(() => {
    const out = new Map<string, GroupTotal>()
    for (const s of running) {
      const g = out.get(s.name) ?? { name: s.name, color: nameColor(s.name), total: 0, count: 0 }
      g.total = Math.round((g.total + (s.cost?.monthly ?? s.monthly!)) * 100) / 100
      g.count++
      out.set(s.name, g)
    }
    return [...out.values()].sort((a, b) => b.total - a.total)
  }, [running])
  // Its price, and what beyond it the last twelve months had: extra costs, refunds.
  const charged = (name: string) =>
    running
      .filter((s) => s.name === name)
      .map((s) =>
        [
          priceLabel(s),
          s.cost?.extra ? t("{amount} extra", { amount: fmt(s.cost.extra) }) : "",
          s.cost?.refunded ? t("{amount} refunded", { amount: fmt(s.cost.refunded) }) : "",
        ]
          .filter(Boolean)
          .join(" · "),
      )
      .join(" + ")
  const m = list.month
  const charts = running.length > 0 || !!m

  if (!charts) return null
  // The months before this one's average, from the first with a renewal: the line across.
  const done = m ? m.months.filter((mt) => mt.month < m.month) : []
  const since = done.findIndex((mt) => mt.total > 0)
  const counted = since < 0 ? [] : done.slice(since)
  const average = counted.length > 1 ? Math.round((counted.reduce((sum, mt) => sum + mt.total, 0) / counted.length) * 100) / 100 : null
  const estimate = m && m.to_come > 0 ? Math.round(((m.months.find((mt) => mt.month === m.month)?.total ?? 0) + m.to_come) * 100) / 100 : null

  return (
    <section className="card @container p-6 sm:p-7">
      <div className="grid grid-cols-1 gap-x-10 gap-y-8 @min-[760px]:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
        {running.length > 0 && (
          <div className="min-w-0">
            <h3 className="text-[13px] font-medium text-ink-2" title={t("What each one really came to a month over the last twelve months, as paid: extra costs counted, refunds taken off. One not paid yet, at its price.")}>
              {t("Monthly cost by subscription")}
            </h3>
            <div className="mt-3">
              <Donut data={bySub} format={fmt} label={t("Monthly cost by subscription")} noun={(n) => tn(n, "{n} subscription", "{n} subscriptions")} detail={(p) => charged(p.name)} stacked />
            </div>
          </div>
        )}
        {m && (
          <div className={cn("min-w-0", running.length > 0 && "@min-[760px]:border-l @min-[760px]:border-rule @min-[760px]:pl-10")}>
            <h3 className="text-[13px] font-medium text-ink-2">
              {t("Cost each month")}
            </h3>
            {/* What the running ones come to, a month and a year. */}
            <dl className="mt-3 flex flex-wrap gap-x-8 gap-y-2" title={t("What the running ones come to a month; another currency at today's rate.")}>
              <Figure label={t("Monthly cost")} value={money(list.monthly, cur)} />
              <Figure label={t("Yearly cost")} value={money(list.yearly, cur)} />
            </dl>
            {list.unconverted && list.unconverted.length > 0 && (
              <p className="mt-1 text-[12.5px] text-ink-2">{t("Left out: no exchange rate for {currencies}.", { currencies: list.unconverted.join(", ") })}</p>
            )}
            {(estimate !== null || average !== null) && (
              <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-[12px] text-ink-2">
                {estimate !== null && (
                  <>
                    <span className="flex items-center gap-1.5"><span aria-hidden="true" className="size-2.5 rounded-[2px] bg-[var(--viz-series)]" /> {t("Renewed so far")}</span>
                    <span className="flex items-center gap-1.5"><span aria-hidden="true" className="size-2.5 rounded-[2px] estimate-swatch" /> {t("Expected this month")}</span>
                  </>
                )}
                {average !== null && (
                  <span className="flex items-center gap-1.5" title={tn(counted.length, "The month before", "The {n} months before this one")}>
                    <span aria-hidden="true" className="w-4 border-t-[1.5px] border-dashed border-[var(--viz-context)]" /> {t("Average")} <span className="font-medium text-ink tabular-nums">{fmt(average)}</span>
                  </span>
                )}
              </div>
            )}
            <div className="mt-3">
              <ColumnChart
                label={t("Renewals in each of the last twelve months")}
                height={260}
                data={m.months.map((mt) => ({
                  key: mt.month,
                  tick: monthLabel(mt.month, "short"),
                  label: monthLabel(mt.month),
                  value: mt.total,
                  detail: tn(mt.count, "{n} renewal", "{n} renewals"),
                  soft: mt.month !== m.month,
                  estimate: mt.month === m.month && estimate !== null ? { value: estimate, label: t("Expected this month") } : undefined,
                }))}
                format={fmt}
                formatTick={fmtTick}
                average={average !== null ? { value: average, label: t("Average") } : undefined}
              />
            </div>
          </div>
        )}
      </div>
    </section>
  )
}
