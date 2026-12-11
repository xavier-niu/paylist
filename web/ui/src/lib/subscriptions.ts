// Subscriptions: when one renews, and how to say so.
import { dateLabel, money, today, type CycleUnit, type MonthRenewal, type Subscription } from "@/lib/api"
import { lang, t, tc, tn } from "@/lib/i18n"

const parse = (d: string) => {
  const [y, m, day] = d.split("-").map(Number)
  return new Date(y, m - 1, day)
}
const format = (d: Date) => today(d)

/**
 * When a subscription renewing on date renews after: every days, weeks,
 * months or years later; by months or years, on the anchor day, or the
 * month's last day when it's shorter (as the server works it out).
 */
export function nextRenewal(date: string, every: number, unit: CycleUnit, anchor?: number): string {
  const d = parse(date)
  const n = Math.max(1, every || 1)
  if (unit === "day" || unit === "week") {
    d.setDate(d.getDate() + n * (unit === "week" ? 7 : 1))
    return format(d)
  }
  const months = unit === "year" ? 12 * n : n
  const day = anchor && anchor > 0 ? anchor : d.getDate()
  const first = new Date(d.getFullYear(), d.getMonth() + months, 1)
  const last = new Date(first.getFullYear(), first.getMonth() + 1, 0).getDate()
  return format(new Date(first.getFullYear(), first.getMonth(), Math.min(day, last)))
}

/** 1st, 2nd, 3rd, 4th… */
function nth(n: number): string {
  if (lang() === "zh") return String(n)
  const s = n % 100 >= 11 && n % 100 <= 13 ? "th" : ({ 1: "st", 2: "nd", 3: "rd" } as Record<number, string>)[n % 10] ?? "th"
  return n + s
}

/** How often it renews: "Monthly on the 31st", "Every 2 weeks", "Yearly on Mar 5". */
export function cycleLabel(s: Pick<Subscription, "every" | "unit" | "anchor_day" | "next_date">): string {
  const n = s.every || 1
  const day = s.anchor_day || Number(s.next_date.slice(8, 10))
  switch (s.unit) {
    case "day":
      return n === 1 ? t("Every day") : t("Every {n} days", { n })
    case "week":
      return n === 1 ? t("Every week") : t("Every {n} weeks", { n })
    case "year": {
      // On its anchor day, in a leap year (2000) so Feb 29 is a date: only the month and day are shown.
      const on = dateLabel("2000" + s.next_date.slice(4, 8) + String(day).padStart(2, "0"), { month: "short", day: "numeric" })
      return n === 1 ? t("Yearly on {date}", { date: on }) : t("Every {n} years on {date}", { n, date: on })
    }
    default:
      return n === 1 ? t("Monthly on the {nth}", { nth: nth(day), d: day }) : t("Every {n} months on the {nth}", { n, nth: nth(day), d: day })
  }
}

/** How often it renews, in short: "Weekly", "Monthly", "Every 3 months". */
export function cycleName(s: Pick<Subscription, "every" | "unit">): string {
  const n = s.every || 1
  if (n === 1) return tc("cycle", { day: "Daily", week: "Weekly", month: "Monthly", year: "Yearly" }[s.unit])
  return { day: t("Every {n} days", { n }), week: t("Every {n} weeks", { n }), month: t("Every {n} months", { n }), year: t("Every {n} years", { n }) }[s.unit]
}

/** Days from today to date: 0 today, negative before. */
export function daysUntil(date: string): number {
  return Math.round((parse(date).getTime() - parse(today()).getTime()) / 86400000)
}

/** How soon a renewal still to come is, short, for where room is tight: "Today", "5d"; nothing for one already past. */
export function soonLabel(date: string): string {
  const n = daysUntil(date)
  if (n < 0) return ""
  return n === 0 ? t("Today") : t("{n}d", { n })
}

/** When, from today: "Today", "Tomorrow", "In 5 days", "3 days ago". */
export function whenLabel(date: string): string {
  const n = daysUntil(date)
  if (n === 0) return t("Today")
  if (n === 1) return t("Tomorrow")
  if (n === -1) return t("Yesterday")
  return n > 0 ? tn(n, "In {n} day", "In {n} days") : tn(-n, "{n} day ago", "{n} days ago")
}

/**
 * Why a renewal falls before its day: "The 31st isn't in February: its
 * last day." ("" when it falls on it).
 */
export function shortMonthNote(s: Pick<Subscription, "unit" | "anchor_day">, date: string): string {
  if ((s.unit !== "month" && s.unit !== "year") || !s.anchor_day || !date) return ""
  const d = Number(date.slice(8, 10))
  if (d >= s.anchor_day) return ""
  return t("{month} has no {nth}: its last day instead.", { month: dateLabel(date, { month: "long" }), nth: nth(s.anchor_day), d: s.anchor_day })
}

/** What became of a renewal, or what it waits for, in words. */
export const renewalStatus = (r: MonthRenewal) =>
  ({ paid: t("Paid"), skipped: t("Skipped"), due: t("To confirm"), upcoming: t("Upcoming") })[r.status]

// The colours a subscription can be drawn in on the timeline and the
// calendar: the options' own, but gray, so each works in light and dark.
const NAME_COLORS = ["blue", "orange", "green", "purple", "red", "yellow", "pink", "brown"]

/** A subscription's colour, from its name: the same name, the same colour, wherever it's drawn. */
export function nameColor(name: string): string {
  let h = 5381
  for (const c of name.trim().toLowerCase()) h = (Math.imul(h, 33) + c.codePointAt(0)!) >>> 0
  return NAME_COLORS[h % NAME_COLORS.length]
}

/** What a subscription costs as it's charged: "¥72 a month", "$99 a year", "¥30 every 3 months". */
export function priceLabel(s: Pick<Subscription, "amount" | "currency" | "every" | "unit">): string {
  const amount = money(s.amount, s.currency)
  if (s.every === 1) return { day: t("{amount} a day", { amount }), week: t("{amount} a week", { amount }), month: t("{amount} a month", { amount }), year: t("{amount} a year", { amount }) }[s.unit]
  const vars = { amount, n: s.every }
  return { day: t("{amount} every {n} days", vars), week: t("{amount} every {n} weeks", vars), month: t("{amount} every {n} months", vars), year: t("{amount} every {n} years", vars) }[s.unit]
}

/** When one started on start renews next: a cycle on from it, the first such day from today, on its day of the month (as the server works it out). */
export function renewsNextFrom(start: string, every: number, unit: CycleUnit): string {
  const anchor = Number(start.slice(8, 10))
  const from = today()
  let d = nextRenewal(start, every, unit, anchor)
  while (d < from) d = nextRenewal(d, every, unit, anchor)
  return d
}

/** Since when it runs, by month: "Since Mar 2021"; "" when that isn't known. */
export function sinceLabel(s: Pick<Subscription, "started_on">): string {
  return s.started_on ? t("Since {date}", { date: dateLabel(s.started_on, { month: "short", year: "numeric" }) }) : ""
}

/** How many days ahead a subscription opens to have its renewal confirmed, not to be edited. */
export const SOON_DAYS = 14

/** Whether a subscription opens to have its renewal confirmed: it's running, and due or renewing within SOON_DAYS. */
export function opensToRenew(s: Pick<Subscription, "due" | "ended_on" | "next_date">): boolean {
  return !s.ended_on && (s.due || daysUntil(s.next_date) <= SOON_DAYS)
}
