import { useCallback, useEffect, useRef, useState } from "react"
import { ChevronDownIcon, PlusIcon, RepeatIcon } from "lucide-react"
import { toast } from "sonner"

import { Tag } from "@/components/option-select"
import { SubscriptionDialog, SubscriptionPopup, type SubscriptionView } from "@/components/subscription-dialogs"
import { Loading, Skeleton } from "@/components/ui/skeleton"
import { api, dateLabel, money, thisMonth, today, type Subscription, type SubscriptionList } from "@/lib/api"
import { t } from "@/lib/i18n"
import { optionColor, useApp } from "@/lib/state"
import { cycleLabel, daysUntil, sinceLabel, whenLabel } from "@/lib/subscriptions"
import { cn } from "@/lib/utils"
import { RenewalCalendar } from "@/views/subscriptions-calendar"
import { RenewalTimeline } from "@/views/subscriptions-timeline"
import { SubscriptionCosts } from "@/views/subscriptions-costs"
import { Segments } from "@/components/segments"

type RunningView = "list" | "timeline" | "calendar"
const VIEW_KEY = "paylist.subscriptions.view"

/**
 * The ledger's subscriptions, as Overview's Subscriptions tab shows them:
 * what they come to, those whose renewal has come and waits to be confirmed,
 * those running by when they renew next, and those cancelled. New ones are
 * added on the Subscriptions page (or here, when there are none yet).
 */
export function SubscriptionsOverview() {
  const [adding, setAdding] = useState(false)
  const { ledger, canWrite, tableVersion, options } = useApp()
  const [list, setList] = useState<SubscriptionList | null>(null)
  // The one open, to be confirmed or edited (as it opens unless said).
  const [opened, setOpened] = useState<{ sub: Subscription; view?: SubscriptionView } | null>(null)
  const open = (sub: Subscription, view?: SubscriptionView) => setOpened({ sub, view })
  const [showEnded, setShowEnded] = useState(false)
  // Running ones on a timeline (at first), as a list or a calendar, as last chosen on this device.
  const [view, setView] = useState<RunningView>(() => {
    try {
      const v = localStorage.getItem(VIEW_KEY)
      return v === "list" || v === "calendar" ? v : "timeline"
    } catch {
      return "timeline"
    }
  })
  const pickView = (v: RunningView) => {
    setView(v)
    try {
      localStorage.setItem(VIEW_KEY, v)
    } catch {
      /* no storage: for this visit */
    }
  }

  // Each load counts: one answering after a later one (another ledger's) is dropped.
  const seq = useRef(0)
  const load = useCallback(() => {
    const mine = ++seq.current
    api
      // With this month: the renewals month by month, for Cost each month.
      .subscriptions(thisMonth())
      .then((l) => mine === seq.current && setList(l))
      .catch((e) => toast.error((e as Error).message))
  }, [])
  useEffect(() => {
    load()
    return () => {
      seq.current++
    }
  }, [load, tableVersion, ledger.id])

  const subs = list?.subscriptions ?? []
  const due = subs.filter((s) => s.due)
  const running = subs.filter((s) => !s.due && !s.ended_on)
  const ended = subs.filter((s) => s.ended_on)
  const cur = ledger.currency

  const row = (s: Subscription) => {
    const days = daysUntil(s.next_date)
    const foreign = s.currency !== cur
    return (
      <li key={s.id}>
        <div className={cn("flex min-h-14 items-center gap-3 rounded-[12px] px-3 py-2 text-[14px]", canWrite && "hover:bg-wash")}>
          <button type="button" onClick={() => open(s)} className="flex min-w-0 flex-1 items-center gap-3 text-left" aria-label={t("Open {name}", { name: s.name })}>
            <span className="dot" data-color={s.type ? optionColor(options, "type", s.type) : "gray"} />
            <span className="grid min-w-0 flex-1">
              <span className="flex min-w-0 items-center gap-2">
                <span className="truncate font-medium">{s.name}</span>
              </span>
              <span className="truncate text-[12.5px] text-ink-2">
                {cycleLabel(s)}
                {/* What it's paid with: its card, or the balance, which the ledger doesn't show. */}
                {!s.in_ledger ? <> · {t("Balance")}</> : s.card && <> · {s.card}</>}
                {s.started_on && <> · {sinceLabel(s)}</>}
              </span>
            </span>
            {s.type && <Tag name={s.type} color={optionColor(options, "type", s.type)} className="w-32 shrink-0 !bg-transparent !px-0 text-[13px] text-ink-2 !shadow-none max-md:hidden" />}
            <span className="grid w-32 shrink-0 text-right max-sm:hidden">
              {s.ended_on ? (
                <span className="text-[13px] text-ink-2">
                  {/* Cancelled at the end of its cycle: it runs until then. */}
                  {t(s.ended_on > today() ? "Ends {date}" : "Cancelled {date}", { date: dateLabel(s.ended_on, { month: "short", day: "numeric" }) })}
                </span>
              ) : (
                <>
                  <span className={cn("text-[13px] tabular-nums", s.due ? "font-medium text-blue" : days <= 7 && "text-ink")}>{whenLabel(s.next_date)}</span>
                  <span className="text-[12px] text-ink-2 tabular-nums">{dateLabel(s.next_date, { month: "short", day: "numeric", weekday: "short" })}</span>
                </>
              )}
            </span>
            <span className="grid w-28 shrink-0 text-right">
              <span className="tabular-nums">{money(s.amount, s.currency)}</span>
              {(foreign || s.unit !== "month" || s.every !== 1) && s.monthly != null && (
                <span className="text-[12px] text-ink-2 tabular-nums" title={t("Monthly cost, in {currency}", { currency: cur })}>
                  {t("{amount}/mo", { amount: money(s.monthly, cur) })}
                </span>
              )}
            </span>
          </button>
          {s.due && canWrite && (
            <button type="button" className="pill dark !h-8 shrink-0 !px-3.5 text-[13px]" onClick={() => open(s, "renew")}>
              {t("Confirm")}
            </button>
          )}
        </div>
      </li>
    )
  }

  return (
    <>
      {!list ? (
        <Loading className="mt-5 grid gap-4">
          <section className="card grid grid-cols-3 gap-6 p-6">
            {[0, 1, 2].map((i) => (
              <span key={i} className="grid gap-2">
                <Skeleton className="w-20" />
                <Skeleton className="h-6 w-28" />
              </span>
            ))}
          </section>
          <section className="card grid gap-4 p-6">
            {[60, 45, 52].map((w, i) => (
              <Skeleton key={i} className="h-4" style={{ width: `${w}%` }} />
            ))}
          </section>
        </Loading>
      ) : subs.length === 0 ? (
        <section className="card mt-5 grid place-items-center gap-3 px-6 py-14 text-center">
          <RepeatIcon className="size-7 text-ink-2" />
          <h2 className="text-[16px] font-semibold">{t("No subscriptions yet")}</h2>
          <p className="max-w-[440px] text-[13.5px] text-ink-2">
            {t("Add what you pay for again and again. When one renews, Paylist asks you to confirm what was actually paid, and adds it to the ledger, unless it was paid from a balance.")}
          </p>
          {canWrite && (
            <button type="button" className="btn mt-2" onClick={() => setAdding(true)}>
              <PlusIcon /> {t("New subscription")}
            </button>
          )}
        </section>
      ) : (
        <div className="mt-5 grid grid-cols-1 gap-4">
          {due.length > 0 && (
            <section className="card overflow-hidden p-2 shadow-[inset_0_0_0_1px_color-mix(in_srgb,var(--blue)_35%,transparent)]">
              <div className="px-3 pt-2.5 pb-1">
                <h2 className="card-title">{t("Waiting to be confirmed")}</h2>
                <p className="text-[12.5px] text-ink-2">{t("Their renewal day has come. Confirm what was paid.")}</p>
              </div>
              <ul>{due.map(row)}</ul>
            </section>
          )}

          {running.length > 0 && (
            <section className="card p-2">
              <div className="flex items-center gap-3 px-3 pt-1.5 pb-1">
                <h2 className="card-title flex-1">{t("Running")}</h2>
                <Segments
                  label={t("Show as")}
                  value={view}
                  onChange={pickView}
                  items={[
                    ["timeline", t("Timeline")],
                    ["list", t("List")],
                    ["calendar", t("Calendar")],
                  ]}
                />
              </div>
              {view === "timeline" ? (
                <RenewalTimeline subs={subs} onOpen={open} />
              ) : view === "list" ? (
                <ul>{running.map(row)}</ul>
              ) : (
                <RenewalCalendar subs={subs} onOpen={open} />
              )}
            </section>
          )}

          <SubscriptionCosts list={list} />

          {ended.length > 0 && (
            <section className="card p-2">
              <button type="button" className="flex w-full items-center gap-2 rounded-[10px] px-3 py-2.5 text-left hover:bg-wash" aria-expanded={showEnded} onClick={() => setShowEnded((v) => !v)}>
                <h2 className="card-title flex-1">{t("Cancelled")} <span className="font-normal text-ink-2">· {ended.length}</span></h2>
                <ChevronDownIcon className={cn("size-4 text-ink-2 transition-transform", showEnded && "rotate-180")} />
              </button>
              {showEnded && <ul className="text-ink-2">{ended.map(row)}</ul>}
            </section>
          )}
        </div>
      )}

      <SubscriptionDialog open={adding} onClose={() => setAdding(false)} onSaved={load} />
      <SubscriptionPopup sub={opened?.sub ?? null} view={opened?.view} onClose={() => setOpened(null)} onDone={load} />
    </>
  )
}
