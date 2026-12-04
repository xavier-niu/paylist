import { useMemo } from "react"

import { ColumnChart, Donut } from "@/components/charts"
import { money, monthLabel, type GroupTotal, type SubscriptionList } from "@/lib/api"
import { t, tn } from "@/lib/i18n"
import { optionColor, useApp } from "@/lib/state"
import { nameColor, priceLabel } from "@/lib/subscriptions"

// The Subscriptions page's two cards on cost: what the running ones come to
// a month, by subscription and by type; and what the renewals cost in each
// of the last twelve months.

/**
 * What the running ones come to a month, as two pies side by side: by
 * subscription (each in its own colour, its tooltip what it's charged) and
 * by type.
 */
export function MonthlyCost({ list }: { list: SubscriptionList }) {
  const { ledger, options } = useApp()
  const cur = ledger.currency
  const fmt = (v: number) => money(v, cur)
  const running = useMemo(() => list.subscriptions.filter((s) => !s.ended_on && s.monthly != null), [list])
  // By subscription: one slice each (by name, should two share one).
  const bySub = useMemo<GroupTotal[]>(() => {
    const out = new Map<string, GroupTotal>()
    for (const s of running) {
      const g = out.get(s.name) ?? { name: s.name, color: nameColor(s.name), total: 0, count: 0 }
      g.total = Math.round((g.total + s.monthly!) * 100) / 100
      g.count++
      out.set(s.name, g)
    }
    return [...out.values()].sort((a, b) => b.total - a.total)
  }, [running])
  const byType = useMemo<GroupTotal[]>(() => {
    const out = new Map<string, GroupTotal>()
    for (const s of running) {
      const g = out.get(s.type) ?? { name: s.type, color: s.type ? optionColor(options, "type", s.type) : "gray", total: 0, count: 0 }
      g.total = Math.round((g.total + s.monthly!) * 100) / 100
      g.count++
      out.set(s.type, g)
    }
    return [...out.values()].sort((a, b) => b.total - a.total)
  }, [running, options])
  const charged = (name: string) =>
    running
      .filter((s) => s.name === name)
      .map(priceLabel)
      .join(" + ")
  if (running.length === 0) return null

  return (
    <section className="card @container p-6 sm:p-7">
      <h2 className="card-title">{t("Monthly cost")}</h2>
      <p className="mt-1 text-[13px] text-ink-2">{t("Each one's price spread over a month: a yearly one counts a twelfth; another currency at today's rate.")}</p>
      <div className="mt-5 grid grid-cols-1 gap-x-10 gap-y-8 @min-[600px]:grid-cols-2">
        <div className="min-w-0">
          <h3 className="mb-3 text-[13px] font-medium text-ink-2">{t("By subscription")}</h3>
          <Donut data={bySub} format={fmt} label={t("Monthly cost by subscription")} noun={(n) => tn(n, "{n} subscription", "{n} subscriptions")} detail={(p) => charged(p.name)} stacked />
        </div>
        <div className="min-w-0 @min-[600px]:border-l @min-[600px]:border-rule @min-[600px]:pl-10">
          <h3 className="mb-3 text-[13px] font-medium text-ink-2">{t("By type")}</h3>
          <Donut data={byType} format={fmt} label={t("Monthly cost by type")} noun={(n) => tn(n, "{n} type", "{n} types")} counts={(n) => tn(n, "{n} subscription", "{n} subscriptions")} stacked />
        </div>
      </div>
    </section>
  )
}

export function CostEachMonth({ list }: { list: SubscriptionList }) {
  const { ledger } = useApp()
  const m = list.month
  if (!m) return null
  const cur = ledger.currency
  const fmt = (v: number) => money(v, cur)
  const fmtTick = (v: number, compact: boolean) => (compact ? money(v, cur, true) : money(v, cur).replace(/[.,]00(?=\D*$)/, ""))
  return (
    <section className="card @container p-6 sm:p-7">
      <h2 className="card-title">{t("Cost each month")}</h2>
      <p className="mt-1 text-[13px] text-ink-2">{t("Last 12 months")}</p>
      <div className="mt-5">
        <ColumnChart
          label={t("Renewals in each of the last twelve months")}
          height={200}
          data={m.months.map((mt) => ({
            key: mt.month,
            tick: monthLabel(mt.month, "short"),
            label: monthLabel(mt.month),
            value: mt.total,
            detail: [tn(mt.count, "{n} renewal", "{n} renewals"), mt.month === m.month && m.to_come > 0 ? t("{amount} to come", { amount: fmt(m.to_come) }) : ""].filter(Boolean).join(" · "),
            soft: mt.month !== m.month,
          }))}
          format={fmt}
          formatTick={fmtTick}
        />
      </div>
    </section>
  )
}
