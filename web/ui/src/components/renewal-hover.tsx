import { useEffect, useState, type FocusEvent, type MouseEvent } from "react"
import { createPortal } from "react-dom"

import { dateLabel, money, type MonthRenewal, type Subscription } from "@/lib/api"
import { t } from "@/lib/i18n"
import { useApp } from "@/lib/state"
import { cycleLabel, daysUntil, nameColor, opensToRenew, renewalStatus, whenLabel } from "@/lib/subscriptions"
import { cn } from "@/lib/utils"

// The card that shows over a renewal (a timeline's tile, a calendar's
// chip) while the pointer is on it, or it has the focus: what it was or
// will be, when, how it's paid, and what a click does. Drawn over the page,
// not inside what scrolls, so nothing clips it; gone on any scroll.

const WIDTH = 248

type Hover = { r: MonthRenewal; rect: DOMRect }

export function useRenewalHover(subs: Map<number, Subscription>) {
  const [hover, setHover] = useState<Hover | null>(null)
  useEffect(() => {
    if (!hover) return
    const hide = () => setHover(null)
    window.addEventListener("scroll", hide, true)
    window.addEventListener("resize", hide)
    return () => {
      window.removeEventListener("scroll", hide, true)
      window.removeEventListener("resize", hide)
    }
  }, [hover])

  const show = (r: MonthRenewal) => (e: MouseEvent<HTMLElement> | FocusEvent<HTMLElement>) => setHover({ r, rect: e.currentTarget.getBoundingClientRect() })
  const hide = () => setHover(null)
  const bind = (r: MonthRenewal) => ({ onMouseEnter: show(r), onFocus: show(r), onMouseLeave: hide, onBlur: hide })
  const card = hover ? createPortal(<RenewalCard hover={hover} sub={subs.get(hover.r.subscription_id)} />, document.body) : null
  return { bind, card, hide }
}

function RenewalCard({ hover: { r, rect }, sub }: { hover: Hover; sub?: Subscription }) {
  const { ledger, canWrite } = useApp()
  const cur = ledger.currency
  // Above the item, unless there's no room: then under it. Kept on the screen.
  const above = rect.top > 190
  const left = Math.min(Math.max(rect.left + rect.width / 2, WIDTH / 2 + 8), window.innerWidth - WIDTH / 2 - 8)
  const color = nameColor(r.name)
  const paidWith = !r.in_ledger ? t("Balance") : r.card || sub?.card || ""

  return (
    <div
      role="tooltip"
      className={cn(
        "pointer-events-none fixed z-50 -translate-x-1/2 rounded-[12px] border border-rule-2 bg-sheet p-3 text-[13px] shadow-[0_12px_32px_rgb(0_0_0/.18)] duration-100 animate-in fade-in-0 zoom-in-95 motion-reduce:animate-none",
        above ? "-translate-y-full" : "",
      )}
      style={{ width: WIDTH, left, top: above ? rect.top - 8 : rect.bottom + 8 }}
    >
      <div className="flex items-center gap-2">
        <span className="dot" data-color={color} />
        <span className="min-w-0 flex-1 truncate font-semibold">{r.name}</span>
        <span className={cn("shrink-0 text-[12px]", r.status === "due" ? "font-medium text-blue" : "text-ink-2")}>{renewalStatus(r)}</span>
      </div>
      <div className={cn("mt-1.5 text-[18px] font-semibold tabular-nums", r.status === "skipped" && "text-ink-2 line-through")}>
        {money(r.amount, cur)}
        {r.orig_currency && r.orig_amount != null && <span className="ml-1.5 text-[12.5px] font-normal text-ink-2">{money(r.orig_amount, r.orig_currency)}</span>}
      </div>
      <dl className="mt-1.5 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-[12.5px]">
        <dt className="text-ink-2">{r.status === "paid" ? t("Paid on") : t("Renews")}</dt>
        <dd className="truncate tabular-nums">
          {dateLabel(r.date, { weekday: "short", month: "short", day: "numeric", year: "numeric" })}
          {/* And how soon, for one to come: "In 5 days" */}
          {(r.status === "upcoming" || r.status === "due") && daysUntil(r.date) >= 0 && <span className="text-ink-2"> · {whenLabel(r.date)}</span>}
        </dd>
        {sub && (
          <>
            <dt className="text-ink-2">{t("Renews every")}</dt>
            <dd className="truncate">{cycleLabel(sub)}</dd>
          </>
        )}
        {sub?.started_on && (
          <>
            <dt className="text-ink-2">{t("Started on")}</dt>
            <dd className="truncate tabular-nums">{dateLabel(sub.started_on, { month: "short", day: "numeric", year: "numeric" })}</dd>
          </>
        )}
        {paidWith && (
          <>
            <dt className="text-ink-2">{t("Paid with")}</dt>
            <dd className="truncate">{paidWith}</dd>
          </>
        )}
        {r.type && (
          <>
            <dt className="text-ink-2">{t("Type")}</dt>
            <dd className="truncate">{r.type}</dd>
          </>
        )}
      </dl>
      {sub && <div className="mt-2 border-t border-rule pt-1.5 text-[12px] text-ink-2">{canWrite && opensToRenew(sub) ? t("Click to confirm it, or edit it.") : t("Click to open the subscription.")}</div>}
    </div>
  )
}

