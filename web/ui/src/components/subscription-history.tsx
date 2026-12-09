import { useEffect, useState, type ReactNode } from "react"
import { ChevronRightIcon } from "lucide-react"

import { when, who } from "@/components/entry-history"
import { api, dateLabel, money, type Subscription, type SubscriptionEvent } from "@/lib/api"
import { t, tParts } from "@/lib/i18n"
import { useApp } from "@/lib/state"
import { cycleLabel } from "@/lib/subscriptions"
import { cn } from "@/lib/utils"

// A subscription's history, as an entry's: who added it and who changed
// what, each renewal confirmed, skipped, taken back or put right, each renewal's entry
// deleted, each extra cost, and its cancelling and resuming; through what, and when.

const FIELDS: Record<string, () => string> = {
  name: () => t("Name"),
  amount: () => t("Amount"),
  currency: () => t("Currency"),
  type: () => t("Type"),
  card: () => t("Card"),
  every: () => t("Renews every"),
  unit: () => t("Unit"),
  next_date: () => t("Renews next"),
  started_on: () => t("Started on"),
  in_ledger: () => t("Paid with"),
  note: () => t("Note"),
  ended_on: () => t("Ends on"),
}
const DATES = new Set(["next_date", "started_on", "ended_on", "date", "due_date"])

/** A value as read: the subscription's amounts in its currency, dates as dates, yes and no, nothing as —. */
function value(field: string, v: unknown, cur: string): string {
  if (v === null || v === undefined || v === "") return "—"
  if (field === "amount" && typeof v === "number") return money(v, cur)
  // Into the ledger, or not: paid with a card, or the balance.
  if (field === "in_ledger") return v ? t("Card") : t("Balance")
  if (typeof v === "boolean") return v ? t("Yes") : t("No")
  if (DATES.has(field) && typeof v === "string") return dateLabel(v)
  return String(v)
}

/**
 * Its history folded under the form: opened, it loads, and again when the
 * subscription changes (or stamp does). With due, one renewal's own: only
 * what happened to the renewal due that day (confirmed, put right, part
 * refunded, an extra cost added).
 */
export function SubscriptionHistory({ sub, due: only, stamp }: { sub: Subscription; due?: string; stamp?: string }) {
  const { ledger } = useApp()
  const [open, setOpen] = useState(false)
  const [events, setEvents] = useState<SubscriptionEvent[] | null>(null)
  useEffect(() => {
    if (!open) return
    setEvents(null)
    let live = true
    api
      .subscriptionHistory(sub.id)
      .then((h) => live && setEvents(only ? h.filter((ev) => (ev.changes?.due_date?.[1] ?? ev.changes?.due_date?.[0]) === only) : h))
      .catch(() => live && setEvents([]))
    return () => {
      live = false
    }
  }, [open, sub.id, sub.updated_at, only, stamp])

  const cur = sub.currency
  const paid = (c: SubscriptionEvent["changes"]) => {
    const amount = c?.paid?.[1] ?? c?.paid?.[0]
    const date = c?.date?.[1] ?? c?.date?.[0]
    const orig = (c?.orig?.[1] as string | undefined)?.split(" ")
    if (amount == null) return null
    return t("Paid {amount} on {date}", {
      amount: money(Number(amount), ledger.currency) + (orig ? ` (${money(Number(orig[0]), orig[1])})` : ""),
      date: date ? dateLabel(String(date)) : "—",
    })
  }
  const step = (ev: SubscriptionEvent): { head: ReactNode; lines: ReactNode[] } => {
    const c = ev.changes ?? {}
    const due = c.due_date ? dateLabel(String(c.due_date[1] ?? c.due_date[0])) : ""
    // The fields that changed, from what to what (but those the step's words already say).
    const changed = (skip: string[]) =>
      Object.entries(c)
        .filter(([f]) => !skip.includes(f))
        .map(([f, [before, after]]) => `${FIELDS[f]?.() ?? f}: ${value(f, before, cur)} → ${value(f, after, cur)}`)
    switch (ev.action) {
      case "created":
        return {
          head: tParts("{who} added it", { who: who(ev) }),
          lines: [
            [
              c.amount && value("amount", c.amount[1], String(c.currency?.[1] ?? cur)),
              c.every && c.unit && cycleLabel({ every: Number(c.every[1]), unit: c.unit[1] as Subscription["unit"], next_date: String(c.next_date?.[1] ?? sub.next_date), anchor_day: 0 }),
              c.next_date && t("renews next {date}", { date: dateLabel(String(c.next_date[1])) }),
            ]
              .filter(Boolean)
              .join(" · "),
            c.started_on && t("Started on {date}", { date: dateLabel(String(c.started_on[1])) }),
          ],
        }
      case "renewed":
        return { head: tParts("{who} confirmed the renewal due {date}", { who: who(ev), date: due }), lines: [paid(c), ...changed(["due_date", "date", "paid", "orig"])] }
      case "skipped":
        return { head: tParts("{who} skipped the renewal due {date}", { who: who(ev), date: due }), lines: changed(["due_date"]) }
      case "undone":
        return {
          head: tParts("{who} took back the renewal due {date}", { who: who(ev), date: due }),
          lines: [c.skipped ? t("It had been skipped.") : paid(c), ...changed(["due_date", "date", "paid", "orig", "skipped"])],
        }
      case "renewal_changed": {
        // What was paid, when, and in another currency: from what to what (paid in the ledger's currency).
        const lines = Object.entries(c)
          .filter(([f]) => f !== "due_date")
          .map(([f, [before, after]]) => {
            const v = (x: unknown) =>
              x === null || x === undefined || x === ""
                ? "—"
                : f === "paid" || f === "refunded" || f === "extra"
                  ? money(Number(x), ledger.currency)
                  : f === "date"
                    ? dateLabel(String(x))
                    : f === "paid_with"
                      ? x === "card" ? t("Card") : t("Balance")
                      : String(x)
            const labels: Record<string, string> = { paid: t("Paid"), date: t("Paid on"), orig: t("In another currency"), note: t("Note"), paid_with: t("Paid with"), card: t("Card"), type: t("Type"), refunded: t("Refunded"), extra: t("Extra cost") }
            const label = labels[f] ?? f
            return `${label}: ${v(before)} → ${v(after)}`
          })
        const head = c.refunded
          ? tParts("{who} refunded part of the renewal due {date}", { who: who(ev), date: due })
          : c.extra
            ? tParts("{who} added an extra cost to the renewal due {date}", { who: who(ev), date: due })
            : tParts("{who} changed the renewal due {date}", { who: who(ev), date: due })
        return { head, lines }
      }
      case "entry_deleted":
        return {
          head: c.refunded
            ? tParts("{who} refunded the entry of the renewal due {date} in full", { who: who(ev), date: due })
            : tParts("{who} deleted the entry of the renewal due {date}", { who: who(ev), date: due }),
          lines: [paid(c), c.gone ? t("The renewal went with it.") : t("The renewal stays recorded as paid.")],
        }
      case "entry_restored":
        return { head: tParts("{who} brought back the entry of the renewal due {date}", { who: who(ev), date: due }), lines: [paid(c)] }
      case "refunded":
        // One paid from a balance, all of it back to the balance.
        return { head: tParts("{who} refunded the renewal due {date} in full", { who: who(ev), date: due }), lines: [paid(c)] }
      case "restored":
        return { head: tParts("{who} took back the refund of the renewal due {date}", { who: who(ev), date: due }), lines: [paid(c)] }
      case "extra_added":
        // Paid another way than its renewal: an entry of its own.
        return {
          head: tParts("{who} added an extra cost to the renewal due {date}", { who: who(ev), date: due }),
          lines: [paid(c), c.card ? `${t("Paid with")}: ${String(c.card[1])}` : c.paid_with ? `${t("Paid with")}: ${t("Balance")}` : null, c.note ? `${t("Note")}: ${String(c.note[1])}` : null],
        }
      case "extra_removed":
        return {
          head: c.refunded
            ? tParts("{who} refunded an extra cost of the renewal due {date} in full", { who: who(ev), date: due })
            : tParts("{who} removed an extra cost of the renewal due {date}", { who: who(ev), date: due }),
          lines: [paid(c)],
        }
      case "cancelled":
        return { head: tParts("{who} cancelled it", { who: who(ev) }), lines: changed([]) }
      case "resumed":
        return { head: tParts("{who} resumed it", { who: who(ev) }), lines: changed(["ended_on"]) }
      default:
        return { head: tParts("{who} changed it", { who: who(ev) }), lines: changed([]) }
    }
  }

  const added = !!only || events?.some((e) => e.action === "created")
  return (
    <div className="border-t border-rule px-5 pt-2.5 pb-3">
      <button type="button" onClick={() => setOpen((o) => !o)} aria-expanded={open} className="flex items-center gap-1 rounded-md px-2 text-[12.5px] text-ink-2 hover:text-ink">
        <ChevronRightIcon className={cn("size-3.5 transition-transform", open && "rotate-90")} />
        {t("History")}
        {events && <span className="text-muted-foreground tabular-nums">· {events.length + (added ? 0 : 1)}</span>}
      </button>
      {open &&
        (!events ? (
          <p className="mt-2 px-2 text-[12.5px] text-muted-foreground">{t("Loading")}</p>
        ) : (
          <ol className="mt-2 grid max-h-64 gap-2.5 overflow-y-auto px-2 text-[12.5px]" aria-label={t("History")}>
            {/* From before its history was kept: when it was added. */}
            {!added && (
              <li className="grid gap-0.5">
                <span>{t("Added")}</span>
                <span className="text-muted-foreground">{when(sub.created_at)}</span>
              </li>
            )}
            {events.map((ev) => {
              const { head, lines } = step(ev)
              return (
                <li key={ev.id} className="grid gap-0.5">
                  <span className="text-ink">{head}</span>
                  {lines.filter(Boolean).map((l, i) => (
                    <span key={i} className="text-ink-2 tabular-nums">
                      {l}
                    </span>
                  ))}
                  <span className="text-muted-foreground">{when(ev.at)}</span>
                </li>
              )
            })}
          </ol>
        ))}
    </div>
  )
}
