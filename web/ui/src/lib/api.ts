// The Paylist HTTP API. Every call sends the session cookie; errors throw
// ApiError with the server's message.
import type { Attachment } from "@/lib/attachments"
import { lang, locale, t, type LangPref } from "@/lib/i18n"


/** How the ledger sorts a month. */
export type LedgerOrder = "date-asc" | "date-desc" | "amount-desc" | "amount-asc" | "name"

/** A ledger as the signed-in user sees it: their role in it decides what they can do. */
export interface Ledger {
  id: number
  name: string
  currency: string
  role: "owner" | "editor" | "viewer"
  owner: string
  members: number
  created_at: string
  /** Subscriptions turned off for the ledger by its owner: no page, reminders or tools for them there. */
  subscriptions_off: boolean
}

export interface FxRate {
  from: string
  to: string
  rate: number
  /** The day the rate was published. */
  date: string
  source: string
}

export interface LedgerMember {
  user_id: number
  email: string
  name: string
  role: "owner" | "editor" | "viewer"
}

// The ledger requests work on, sent with each one (X-Paylist-Ledger).
let currentLedger = 0
export function setCurrentLedger(id: number) {
  currentLedger = id
}
const ledgerHeaders = (): Record<string, string> => (currentLedger ? { "X-Paylist-Ledger": String(currentLedger) } : {})

export interface Prefs {
  currency: string
  theme: "system" | "light" | "dark"
  language: LangPref
  ledger_order: LedgerOrder
  ledger_id?: number
  /** How the Subscriptions page sorts a month, as ledger_order. */
  renewal_order?: LedgerOrder
  /** The widths the user gave the Subscriptions page's columns; one left out has its own. */
  renewal_columns?: Partial<Record<"name" | "type" | "amount" | "cycle" | "date" | "card" | "actions", number>>
  /** What Overview draws a month's running total against: the month before, or the usual month. */
  pace_against?: "last" | "usual"
}

export interface User {
  id: number
  email: string
  name: string
  is_admin: boolean
  prefs: Prefs
  created_at: string
}

export interface ProviderConf {
  kind: "anthropic" | "openai" | "fake"
  base_url: string
  model: string
  /** Through OpenRouter: what to prefer among the model's providers, which to try first, which never to use (by slug). */
  routing?: Routing
}

export interface Routing {
  sort?: "" | "price" | "throughput" | "latency"
  order?: string[]
  ignore?: string[]
}

/** One of the user's saved AI models: preset is the service it was set up from; name "" shows as "{service}:{model}". */
export interface SavedModel extends ProviderConf {
  id: string
  preset: string
  name: string
  has_key: boolean
}

/** The user's saved models, and the default's id: the one used unless another is picked on the agent page ("" for none). */
export interface ModelSettings {
  default: string
  models: SavedModel[]
}

/** A model as saved: api_key left out keeps the stored key, "" removes it. */
export interface ModelInput extends ProviderConf {
  preset: string
  name: string
  api_key?: string
}

export interface Config {
  allow_fake: boolean
  needs_setup: boolean
  colors: string[]
  /** Cloudflare Turnstile's site key: sign-in asks "Verify you are human" with it ("" when it doesn't). */
  turnstile_site_key: string
}

/** The server's settings an admin keeps; locked: set by the server's environment, which wins. */
export interface ServerSettings {
  public_url: { value: string; locked: boolean }
  allow_private_urls: { value: boolean; locked: boolean }
  /** The secret is never sent: only whether there is one. */
  turnstile: { site_key: string; has_secret: boolean; locked: boolean }
}

export interface ServerSettingsInput {
  public_url?: string
  allow_private_urls?: boolean
  /** On, or new keys: with a token from the widget drawn with site_key. */
  turnstile?: { off: true } | { site_key: string; secret?: string; token: string }
}

export interface Entry {
  id: number
  name: string
  type: string
  amount: number
  date: string
  card: string
  created_at: string
  updated_at: string
  /** Paid in another currency: how much there, and which (amount is the ledger's). */
  orig_amount?: number
  orig_currency?: string
  /** Added by confirming a subscription's renewal: which one. */
  /** The subscription whose renewal added it; extra: an extra cost of one, not what the renewal itself came to. */
  subscription?: { id: number; name: string; renewal_id: number; latest: boolean; ended_on?: string; extra?: boolean }
}

/** A step in an entry's history: created, changed, or part refunded; changes holds each field's before and after. */
export interface EntryEvent {
  id: number
  action: "created" | "changed" | "refunded" | "deleted" | "refunded_in_full" | "restored"
  changes?: Record<string, [unknown, unknown]>
  user_id?: number
  /** Their name or email; "" when unknown. */
  by: string
  /** Their name (names are unique), and email. */
  by_name?: string
  by_email?: string
  /** "" for the app, or "agent", "mcp". */
  via?: string
  at: string
}

/** A step in a subscription's history: as an entry's, its own actions. */
export type SubscriptionEvent = Omit<EntryEvent, "action"> & {
  action: "created" | "changed" | "renewed" | "skipped" | "undone" | "renewal_changed" | "entry_deleted" | "entry_restored" | "extra_added" | "extra_removed" | "refunded" | "restored" | "cancelled" | "resumed"
}

/** What a refund did: deleted a purchase, added a negative amount, or found several to pick from. */
export interface RefundResult {
  refunded?: Entry
  /** The subscription that ended with it (refund and cancel). */
  cancelled?: Subscription
  /** Part refunded: the purchase as it now is. */
  reduced?: Entry
  added?: Entry
  matches?: Entry[]
}

/** A name used before, with how it was last entered (the New entry and Refund forms' suggestions). */
export interface Suggestion {
  name: string
  type: string
  card: string
  amount: number
  date: string
  uses: number
  /** Paid in another currency last time: what it was there. */
  orig_amount?: number
  orig_currency?: string
}

/** An entry's fields to set; an empty orig_currency clears what was paid elsewhere. */
export type EntryInput = Partial<Pick<Entry, "name" | "type" | "amount" | "date" | "card" | "orig_amount" | "orig_currency">>

export interface Option {
  id: number
  kind: "type" | "card"
  name: string
  color: string
  uses: number
  /** The latest date an entry has it (YYYY-MM-DD); none when unused. */
  last_used?: string
}

export interface Options {
  types: Option[]
  cards: Option[]
}

export interface GroupTotal {
  name: string
  color: string
  total: number
  count: number
  /** In `type_usual` and `type_avg` only: how many of the `avg_months` months it was spent in. */
  months?: number
}

export interface Stats {
  month: string
  total: number
  count: number
  prev_total: number
  to_date: number
  prev_to_date: number
  compare_day: number
  daily_avg: number
  days: { date: string; total: number; count: number }[]
  by_type: GroupTotal[]
  by_card: GroupTotal[]
  monthly: MonthTotal[]
  /** Each type over the same months as `monthly`. */
  type_monthly: { name: string; color: string; totals: number[] }[]
  /**
   * The usual: the median month of the `avg_months` months before, counted
   * like `to_date`, which a month far off the others doesn't move; and their
   * average, which it does. In `type_usual` and `type_avg`, `months` is how
   * many of them each type was spent in.
   */
  avg_months: number
  usual_to_date: number
  type_usual: GroupTotal[]
  avg_to_date: number
  type_avg: GroupTotal[]
  /** The usual month day by day: each day's running total, the median of the same months'. Empty without them. */
  usual_days: number[]
  /** `by_type` counted like `to_date`. */
  by_type_to_date: GroupTotal[]
  year: YearStats
}

/** A year, against the year before: up to `compare_date` in the current year, whole years otherwise. */
export interface YearStats {
  year: number
  total: number
  count: number
  to_date: number
  prev_to_date: number
  compare_date: string
  months: MonthTotal[]
  prev_months: MonthTotal[]
  by_type: GroupTotal[]
}

export interface MonthTotal {
  month: string
  total: number
  count: number
}

/** Somewhere Paylist sends messages: a webhook, or a chat or push service. */
export interface Channel {
  id: number
  kind: string
  name: string
  url: string
  /** The names of the headers it sends; their values are never shown. */
  headers: string[]
  last_at?: string
  last_error?: string
  created_at: string
}

/** A new channel, or what to change of one; a header without a value keeps it. */
export interface ChannelInput {
  kind?: string
  name?: string
  url?: string
  headers?: { name: string; value: string }[]
}

export type ReportPeriod = "daily" | "weekly" | "monthly"

/** What can be sent: a report on spending, or a reminder of renewals. */
export type ReportKind = ReportPeriod | "renewals"

/** Which of a ledger's reports you get, when, in which language, on which channels. */
export interface Reports {
  daily: boolean
  weekly: boolean
  monthly: boolean
  time: string
  timezone: string
  language: string
  /** Your AI model writes the note, when you have one (ai_ready). */
  ai: boolean
  ai_ready: boolean
  channels: number[]
  /** A reminder of the subscriptions renewing within renewal_days (0: that day), every day from renewal_days before a renewal to its day. */
  renewals: boolean
  renewal_days: number
}

/** A report, as it would be sent. */
export interface Report {
  period: ReportKind
  from: string
  to: string
  title: string
  text: string
}

export type CycleUnit = "day" | "week" | "month" | "year"

/** Something paid for every so often. Its amount is in its own currency; it renews next on next_date, and is due once that has come. */
export interface Subscription {
  id: number
  name: string
  amount: number
  currency: string
  type: string
  card: string
  every: number
  unit: CycleUnit
  /** The day of the month it renews on (months and years): a shorter month's last day when the month hasn't it. */
  anchor_day?: number
  next_date: string
  /** When it started, as the user said; absent when not known. */
  started_on?: string
  /** The renewal after the next, as Paylist works it out. */
  following?: string
  /** A renewal adds an entry; off for one paid from a balance. */
  in_ledger: boolean
  note?: string
  /** Cancelled on this day. */
  ended_on?: string
  created_at: string
  updated_at: string
  due: boolean
  renewals: number
  /** What its renewals came to, in the ledger's currency. */
  paid: number
  last_paid?: string
  /** What it comes to a month in the ledger's currency (another at today's rate). */
  monthly?: number
  /** What it really came to over the last twelve months, as paid: a month (over months of them), its extra costs and what was refunded. None before a renewal is confirmed. */
  cost?: { monthly: number; months: number; extra?: number; refunded?: number }
}

export type SubscriptionInput = Partial<Pick<Subscription, "name" | "amount" | "currency" | "type" | "card" | "every" | "unit" | "next_date" | "in_ledger" | "note">> & {
  /** When it started, kept ("" forgets it); a new one given it without next_date renews next a cycle on from it, the first such day from today. */
  started_on?: string
  /** Cancels it on this day; "" resumes it. */
  ended_on?: string
}

/** A renewal: confirmed (with the entry it added, if any) or skipped. */
export interface Renewal {
  id: number
  subscription_id: number
  due_date: string
  date?: string
  amount?: number
  orig_amount?: number
  orig_currency?: string
  entry_id?: number
  skipped?: boolean
  note?: string
  /** What was paid back of it, in part: amount is what's left. */
  refunded?: number
  /** An extra cost of a renewal, paid another way than it: that renewal's id. No renewal itself. */
  extra_of?: number
  created_at: string
}

/** A renewal in the ledger's table of them: its subscription's name, and the type and card it went into the ledger with (its entry's). */
export interface LedgerRenewal extends Renewal {
  name: string
  type: string
  card: string
}

/** The ledger's renewals across its subscriptions, the latest first; and the years it has any in. */
export interface RenewalTable {
  renewals: LedgerRenewal[]
  years: number[]
}

/** Puts a confirmed renewal right (its entry changes with it): as an entry's, an amount alone clears what it was in another currency. */
export interface RenewalInput {
  date?: string
  amount?: number
  orig_amount?: number
  orig_currency?: string
  /** The renewal's note, such as why it was put right; "" clears it. */
  note?: string
  /** What it came to becomes its subscription's amount, for the renewals after; else only it changes. */
  from_now_on?: boolean
  /** How it was paid: with a card, an entry in the ledger (added when it had none); from a balance, none (its entry deleted). */
  in_ledger?: boolean
  /** Its entry's type and card. */
  type?: string
  card?: string
}

/** A renewal in a month: paid or skipped, or still to come (due, or upcoming). Amount is the ledger's; for one to come in another currency, at today's rate. */
export interface MonthRenewal {
  subscription_id: number
  name: string
  type: string
  card: string
  date: string
  status: "paid" | "skipped" | "due" | "upcoming"
  amount: number
  orig_amount?: number
  orig_currency?: string
  in_ledger: boolean
}

export interface SubscriptionList {
  currency: string
  subscriptions: Subscription[]
  running: number
  due: number
  monthly: number
  yearly: number
  unconverted?: string[]
  /**
   * With a month: its renewals, and what those confirmed came to in each of the twelve months up to it;
   * and what of the ledger's spending in it the subscriptions' entries came to (renewals from a balance add none).
   */
  month?: { month: string; paid: number; to_come: number; renewals: MonthRenewal[]; months: MonthTotal[]; spending: number; from_subscriptions: number }
  /** What the running ones are to renew for in each of the twelve months from this one, at what they cost now; which, the most first. */
  ahead: { month: string; total: number; count: number; names: string[] }[]
}

/** Confirms a renewal (amount in the ledger's currency, with what it was in another). */
export interface RenewInput {
  date?: string
  amount?: number
  orig_amount?: number
  orig_currency?: string
  in_ledger?: boolean
  type?: string
  card?: string
  /** When the cycle it pays for started, when not the day it was due: it renews next a cycle on, on that day from then on. */
  cycle_start?: string
  /** An extra cost of the last cycle, billed with this renewal: in the ledger's currency (and what it was in another), how it was paid, what for. */
  extra?: { amount: number; orig_amount?: number; orig_currency?: string; in_ledger?: boolean; card?: string; note?: string }
}

export interface AgentToken {
  id: number
  name: string
  hint: string
  created_at: string
  last_used_at: string | null
}

export interface ToolCall {
  id: string
  name: string
  input: unknown
}

export interface ToolResult {
  id: string
  name: string
  content: string
  is_error?: boolean
}

export interface ChatMessage {
  role: "user" | "assistant" | "tool"
  text?: string
  attachments?: Attachment[]
  tool_calls?: ToolCall[]
  results?: ToolResult[]
}

export interface ChatSummary {
  id: string
  title: string
  created_at: string
  updated_at: string
  /** A turn is underway (it runs on when the page goes). */
  running?: boolean
  /** Shared with the members of a ledger, to read: the link's id (#/agent/shared/{id}), and the ledger. */
  share_id?: string
  share_ledger?: number
  /** The saved model it was last continued with (only when one conversation is fetched). */
  model?: string
}

/** A conversation shared with a ledger, as one of its members reads it. */
export interface SharedChat {
  chat: ChatSummary
  messages: ChatMessage[]
  /** Whose it is: their name, or email. */
  owner: string
  /** It's the reader's own (chat.id is there, to continue it). */
  mine: boolean
  ledger: { id: number; name: string }
}

export type AgentEvent =
  | { type: "chat"; id: string; title: string }
  | { type: "text"; text: string }
  | { type: "tool_call"; call: ToolCall }
  | { type: "tool_result"; result: ToolResult }
  | { type: "notice"; text: string }
  | { type: "error"; error: string; status: number }
  | { type: "stopped" }
  | { type: "done" }

export class ApiError extends Error {
  status: number
  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

/** Called when a request finds the session gone, so the app can show sign-in. */
let onSignedOut: () => void = () => {}
export function setSignedOutHandler(fn: () => void) {
  onSignedOut = fn
}

/** A request to the server, on the ledger open unless it names another. */
async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal, ledger?: number): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: { ...(ledger ? { "X-Paylist-Ledger": String(ledger) } : ledgerHeaders()), ...(body === undefined ? {} : { "Content-Type": "application/json" }) },
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: "same-origin",
    signal,
  })
  if (!res.ok) {
    let msg = t("Request failed ({status}).", { status: res.status })
    try {
      const j = await res.json()
      if (j?.error) msg = j.error
    } catch {
      /* not JSON */
    }
    if (res.status === 401 && !path.startsWith("/api/auth/") && !path.startsWith("/api/agent/")) onSignedOut()
    throw new ApiError(t(msg), res.status)
  }
  return res.json() as Promise<T>
}

const q = (params: Record<string, string | number | undefined>) => {
  const s = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== "") s.set(k, String(v))
  const str = s.toString()
  return str ? "?" + str : ""
}

export const api = {
  config: () => request<Config>("GET", "/api/config"),
  me: () => request<{ user: User; model: ModelSettings }>("GET", "/api/me"),
  login: (email: string, password: string, turnstile = "") => request<{ user: User }>("POST", "/api/auth/login", { email, password, turnstile }),
  setup: (email: string, name: string, password: string, turnstile = "") =>
    request<{ user: User }>("POST", "/api/auth/setup", { email, name, password, turnstile }),
  logout: () => request<{ ok: boolean }>("POST", "/api/auth/logout", {}),
  savePrefs: (p: Partial<Prefs>) => request<Prefs>("PUT", "/api/me/prefs", p),
  /** Your name, as others see you (unique; empty shows your email). */
  setName: (name: string) => request<User>("PUT", "/api/me/name", { name }),
  changePassword: (current: string, next: string) => request<{ ok: boolean }>("PUT", "/api/me/password", { current, new: next }),
  addModel: (body: ModelInput) => request<ModelSettings>("POST", "/api/me/models", body),
  editModel: (id: string, body: ModelInput) => request<ModelSettings>("PUT", `/api/me/models/${encodeURIComponent(id)}`, body),
  setDefaultModel: (id: string) => request<ModelSettings>("POST", `/api/me/models/${encodeURIComponent(id)}/default`, {}),
  deleteModel: (id: string) => request<ModelSettings>("DELETE", `/api/me/models/${encodeURIComponent(id)}`),

  channels: () => request<Channel[]>("GET", "/api/channels"),
  addChannel: (c: ChannelInput) => request<Channel>("POST", "/api/channels", c),
  updateChannel: (id: number, c: ChannelInput) => request<Channel>("PUT", `/api/channels/${id}`, c),
  deleteChannel: (id: number) => request<{ ok: boolean }>("DELETE", `/api/channels/${id}`),
  /** Sends a channel a short message; it comes back with how that went. */
  testChannel: (id: number, language: string) => request<Channel>("POST", `/api/channels/${id}/test`, { language }),
  /** Your reports of a ledger. */
  reports: (ledger: number) => request<Reports>("GET", "/api/reports", undefined, undefined, ledger),
  saveReports: (ledger: number, r: Reports) => request<Reports>("PUT", "/api/reports", r, undefined, ledger),
  /** Held open while the AI suggestion is written (minutes, with a slow model): a failure comes in the answer, as {error, status}. */
  sendReport: async (ledger: number, period: ReportKind, timezone: string, language: string) => {
    const res = await request<{ report: Report; channels: Channel[] } | { error: string; status: number }>("POST", "/api/reports/send", { period, timezone, language }, undefined, ledger)
    if ("error" in res) throw new ApiError(t(res.error), res.status)
    return res
  },
  tokens: () => request<AgentToken[]>("GET", "/api/me/tokens"),
  createToken: (name: string) => request<{ token: string; info: AgentToken; endpoint: string }>("POST", "/api/me/tokens", { name }),
  deleteToken: (id: number) => request<{ ok: boolean }>("DELETE", `/api/me/tokens/${id}`),

  users: () => request<User[]>("GET", "/api/admin/users"),
  createUser: (u: { email: string; name: string; password: string; is_admin: boolean }) => request<User>("POST", "/api/admin/users", u),
  /** An admin naming an account (unique; empty shows the email). */
  setUserName: (id: number, name: string) => request<User>("PUT", `/api/admin/users/${id}/name`, { name }),
  resetPassword: (id: number, password: string) => request<{ ok: boolean }>("PUT", `/api/admin/users/${id}/password`, { password }),
  serverSettings: () => request<ServerSettings>("GET", "/api/admin/settings"),
  saveServerSettings: (body: ServerSettingsInput) => request<ServerSettings>("PUT", "/api/admin/settings", body),
  deleteUser: (id: number) => request<{ ok: boolean }>("DELETE", `/api/admin/users/${id}`),

  entries: (month: string) => request<{ month: string; entries: Entry[] }>("GET", "/api/entries" + q({ month })),
  /** The purchases a refund would undo (see store.RefundMatches), newest first. */
  refundMatches: (name: string, amount: number | null) =>
    request<Entry[]>("GET", "/api/refund/matches" + q({ name, amount: amount ?? undefined, today: today() })),
  /** Applies a refund: a picked purchase by id, or its name and amount (with what to record it under if nothing matches). */
  refund: (body: { id?: number; name?: string; amount?: number; type?: string; card?: string; date?: string; orig_amount?: number; orig_currency?: string; new?: boolean; cancel?: boolean }) => request<RefundResult>("POST", "/api/refund", { ...body, today: today() }),
  /** Names used before that hold the text, one per name with how it was last entered. */
  /** With refunds, refunds added as their own entries (negative amounts) come too, as the Refund form offers them. */
  suggest: (text: string, limit?: number, refunds?: boolean) => request<Suggestion[]>("GET", "/api/entries/suggest" + q({ q: text, limit, refunds: refunds ? 1 : undefined })),
  createEntry: (e: EntryInput) => request<Entry>("POST", "/api/entries", e),
  updateEntry: (id: number, e: EntryInput) => request<Entry>("PUT", `/api/entries/${id}`, e),
  /** A subscription's history, oldest first: changes, renewals confirmed, skipped and taken back, and the rest. */
  subscriptionHistory: (id: number) => request<SubscriptionEvent[]>("GET", `/api/subscriptions/${id}/history`),
  /** An entry's history, oldest first. */
  entryHistory: (id: number) => request<EntryEvent[]>("GET", `/api/entries/${id}/history`),
  deleteEntries: (ids: number[]) => request<{ deleted: number }>("POST", "/api/entries/delete", { ids }),
  /** Brings back entries deleted (or refunded in full) in the last 30 days, as they were: their id, history and renewal. */
  restoreEntries: (ids: number[]) => request<{ entries: Entry[] }>("POST", "/api/entries/restore", { ids }),
  exportURL: (month: string) => "/api/export.csv" + q({ month, ledger: currentLedger || undefined }),
  /** A month's renewals, as the Subscriptions page lists them, to download. */
  renewalsExportURL: (month: string) => "/api/renewals.csv" + q({ month, ledger: currentLedger || undefined }),

  /** The ledger's subscriptions as they stand today; with a month, its renewals too. */
  subscriptions: (month?: string) => request<SubscriptionList>("GET", "/api/subscriptions" + q({ month, today: today() })),
  createSubscription: (s: SubscriptionInput) => request<Subscription>("POST", "/api/subscriptions", { ...s, today: today() }),
  updateSubscription: (id: number, s: SubscriptionInput) => request<Subscription>("PUT", `/api/subscriptions/${id}`, { ...s, today: today() }),
  deleteSubscription: (id: number) => request<{ ok: boolean }>("DELETE", `/api/subscriptions/${id}`),
  /** A subscription's renewals, the latest first. */
  renewals: (id: number) => request<Renewal[]>("GET", `/api/subscriptions/${id}/renewals`),
  /** With extra: an extra cost of the last cycle billed with it, recorded as the renewal before's (onto it, or an entry of its own: extra). */
  renew: (id: number, r: RenewInput) => request<{ renewal: Renewal; subscription: Subscription; extra?: LedgerRenewal }>("POST", `/api/subscriptions/${id}/renew`, { ...r, today: today() }),
  /** The ledger's renewals, the latest first: of a month or a year, of one subscription, when given. */
  ledgerRenewals: ({ month, year, subscription }: { month?: string; year?: number; subscription?: number } = {}) => {
    const q = new URLSearchParams()
    if (month) q.set("month", month)
    if (year) q.set("year", String(year))
    if (subscription) q.set("subscription", String(subscription))
    return request<RenewalTable>("GET", `/api/renewals?${q}`)
  },
  /** Puts a confirmed renewal right: when it was paid, what it came to. Its entry changes with it. */
  /** An extra cost of a renewal: added onto it when paid as it was (the renewal comes back), or an entry of its own (that extra comes back). */
  /** Refunds a renewal paid from a balance: part (amount, in its currency), or all of it. */
  /** cancel: whether its subscription ends with it (refund and cancel), or runs on (refund only). */
  refundBalanceRenewal: (subscription: number, id: number, amount: number | undefined, cancel?: boolean) =>
    request<{ reduced?: LedgerRenewal; removed?: Renewal; cancelled?: Subscription }>("POST", `/api/subscriptions/${subscription}/renewals/${id}/refund`, { amount, cancel, today: today() }),
  /** Takes back a balance renewal's refund in full. */
  restoreRenewal: (subscription: number, id: number) => request<LedgerRenewal>("POST", `/api/subscriptions/${subscription}/renewals/${id}/restore`, { today: today() }),
  addRenewalExtra: (subscription: number, id: number, r: { amount: number; orig_amount?: number; orig_currency?: string; in_ledger?: boolean; card?: string; date?: string; note?: string }) =>
    request<LedgerRenewal>("POST", `/api/subscriptions/${subscription}/renewals/${id}/extra`, { ...r, today: today() }),
  updateRenewal: (subscription: number, id: number, r: RenewalInput) => request<LedgerRenewal>("PUT", `/api/subscriptions/${subscription}/renewals/${id}`, r),
  /** Takes back the latest renewal, deleting the entry it added; with renewal, only if that one is still the latest. */
  undoRenewal: (id: number, renewal?: number) => request<{ renewal: Renewal; subscription: Subscription }>("POST", `/api/subscriptions/${id}/undo`, { renewal_id: renewal, today: today() }),

  ledgers: () => request<{ ledgers: Ledger[]; current: number }>("GET", "/api/ledgers"),
  createLedger: (name: string, currency: string) => request<Ledger>("POST", "/api/ledgers", { name, currency }),
  updateLedger: (id: number, change: { name?: string; currency?: string; subscriptions_off?: boolean }) => request<Ledger>("PUT", `/api/ledgers/${id}`, change),
  deleteLedger: (id: number) => request<{ ok: boolean }>("DELETE", `/api/ledgers/${id}`),
  ledgerMembers: (id: number) => request<LedgerMember[]>("GET", `/api/ledgers/${id}/members`),
  addLedgerMember: (id: number, email: string, role: "editor" | "viewer") => request<LedgerMember>("POST", `/api/ledgers/${id}/members`, { email, role }),
  setLedgerMemberRole: (id: number, userID: number, role: "editor" | "viewer") => request<{ ok: boolean }>("PUT", `/api/ledgers/${id}/members/${userID}`, { role }),
  removeLedgerMember: (id: number, userID: number) => request<{ ok: boolean }>("DELETE", `/api/ledgers/${id}/members/${userID}`),

  // Types and cards, of the ledger open or the one given.
  options: (ledger?: number) => request<Options>("GET", "/api/options", undefined, undefined, ledger),
  createOption: (kind: "type" | "card", name: string, color?: string, ledger?: number) => request<Option>("POST", "/api/options", { kind, name, color }, undefined, ledger),
  updateOption: (id: number, o: { name?: string; color?: string }, ledger?: number) => request<Option>("PUT", `/api/options/${id}`, o, undefined, ledger),
  /** Puts the ledger's types (or cards) in this order; the options as they now are come back. */
  reorderOptions: (kind: "type" | "card", ids: number[], ledger?: number) => request<Options>("PUT", "/api/options/order", { kind, ids }, undefined, ledger),
  deleteOption: (id: number, ledger?: number) => request<{ cleared: number }>("DELETE", `/api/options/${id}`, undefined, undefined, ledger),

  /** How much one `from` is worth in `to` on a day: to convert an amount paid in another currency. */
  fx: (from: string, to: string, date: string) => request<FxRate>("GET", "/api/fx" + q({ from, to, date })),
  stats: (month: string, months = 12) => request<Stats>("GET", "/api/stats" + q({ month, months, today: today() })),
  /** Every month with entries up to this one, newest first. */
  months: () => request<MonthTotal[]>("GET", "/api/months" + q({ upto: thisMonth() })),

  chats: () => request<ChatSummary[]>("GET", "/api/chats"),
  /** A conversation; while a turn is underway, `turn_start` is where its replies begin (follow them with chatStream). */
  chat: (id: string) => request<{ chat: ChatSummary; messages: ChatMessage[]; running?: boolean; turn_start?: number }>("GET", `/api/chats/${id}`),
  deleteChat: (id: string) => request<{ ok: boolean }>("DELETE", `/api/chats/${id}`),
  /** Shares a conversation with the members of the ledger open, to read; again from another ledger, with that one instead. */
  shareChat: (id: string) => request<{ share_id: string; ledger: { id: number; name: string; members: number } }>("POST", `/api/chats/${id}/share`, {}),
  unshareChat: (id: string) => request<{ ok: boolean }>("DELETE", `/api/chats/${id}/share`),
  /** A conversation shared with a ledger: 403 for someone who hasn't joined it, 404 when it isn't shared. */
  sharedChat: (share: string) => request<SharedChat>("GET", `/api/shared-chats/${encodeURIComponent(share)}`),
  /** Stops the turn underway in a conversation. */
  stopChat: (id: string) => request<{ ok: boolean }>("POST", `/api/chats/${id}/stop`, {}),

  /** Starts an agent turn and follows it, calling onEvent for each event. It runs on if this stops following (signal). */
  agentTurn(body: { chat_id?: string; model?: string; message: string; attachments?: Attachment[] }, onEvent: (e: AgentEvent) => void, signal: AbortSignal) {
    return readEvents(
      fetch("/api/agent/chat", {
        method: "POST",
        headers: { ...ledgerHeaders(), "Content-Type": "application/json" },
        body: JSON.stringify({ ...body, today: today() }),
        credentials: "same-origin",
        signal,
      }),
      onEvent,
    )
  },
  /** Follows the turn underway in a conversation, from its start. */
  chatStream(id: string, onEvent: (e: AgentEvent) => void, signal: AbortSignal) {
    return readEvents(fetch(`/api/chats/${id}/stream`, { credentials: "same-origin", signal }), onEvent)
  },
}

/** Reads a stream of agent events (NDJSON), one call each. */
async function readEvents(response: Promise<Response>, onEvent: (e: AgentEvent) => void) {
  const res = await response
  if (!res.ok || !res.body) {
    let msg = t("Request failed ({status}).", { status: res.status })
    try {
      const j = await res.json()
      if (j?.error) msg = j.error
    } catch {
      /* not JSON */
    }
    throw new ApiError(t(msg), res.status)
  }
  const reader = res.body.getReader()
  const dec = new TextDecoder()
  let buf = ""
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    buf += dec.decode(value, { stream: true })
    let nl: number
    while ((nl = buf.indexOf("\n")) >= 0) {
      const line = buf.slice(0, nl).trim()
      buf = buf.slice(nl + 1)
      if (line) onEvent(JSON.parse(line) as AgentEvent)
    }
  }
}

/** The browser's date, YYYY-MM-DD. */
export function today(d = new Date()): string {
  const p = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

export function thisMonth(): string {
  return today().slice(0, 7)
}

export function shiftMonth(month: string, by: number): string {
  const [y, m] = month.split("-").map(Number)
  const d = new Date(y, m - 1 + by, 1)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}`
}

const dateFormats = new Map<string, Intl.DateTimeFormat>()
/** toLocaleDateString, keeping its formatters: making one is slow, and a page shows hundreds of dates. */
function formatDate(d: Date, opts: Intl.DateTimeFormatOptions): string {
  if (Number.isNaN(d.getTime())) return d.toLocaleDateString() // "Invalid Date", where format() throws
  const key = locale() + JSON.stringify(opts)
  let f = dateFormats.get(key)
  if (!f) dateFormats.set(key, (f = new Intl.DateTimeFormat(locale(), opts)))
  return f.format(d)
}

export function monthLabel(month: string, style: "long" | "short" = "long"): string {
  const [y, m] = month.split("-").map(Number)
  return formatDate(new Date(y, m - 1, 1), style === "long" ? { year: "numeric", month: "long" } : { month: "short" })
}

/** The month's name alone: "November", or "11月". */
export function monthName(month: string): string {
  const [y, m] = month.split("-").map(Number)
  return formatDate(new Date(y, m - 1, 1), { month: lang() === "zh" ? "short" : "long" })
}

/** A date as "Nov 24, 2026" or "2026年11月24日"; pass options for another shape. */
export function dateLabel(date: string, opts: Intl.DateTimeFormatOptions = { month: "short", day: "numeric", year: "numeric" }): string {
  return formatDate(new Date(date + "T00:00"), opts)
}

const plainFormats = new Map<string, Intl.NumberFormat>()
/** An amount without the currency: 1,234.50. */
export function plainAmount(n: number): string {
  let f = plainFormats.get(locale())
  if (!f) plainFormats.set(locale(), (f = new Intl.NumberFormat(locale(), { minimumFractionDigits: 2, maximumFractionDigits: 2 })))
  return f.format(n)
}

const fmtCache = new Map<string, Intl.NumberFormat>()
export function money(amount: number, currency: string, compact = false): string {
  const key = locale() + currency + (compact ? ":c" : "")
  let f = fmtCache.get(key)
  if (!f) {
    try {
      f = new Intl.NumberFormat(locale(), compact
        ? { style: "currency", currency, notation: "compact", maximumFractionDigits: 1 }
        : { style: "currency", currency, minimumFractionDigits: 2, maximumFractionDigits: 2 })
    } catch {
      f = new Intl.NumberFormat(locale(), { minimumFractionDigits: 2, maximumFractionDigits: 2 })
    }
    fmtCache.set(key, f)
  }
  return f.format(amount)
}

/** The currency's symbol, such as ¥ or $. */
export function currencySymbol(currency: string): string {
  try {
    return new Intl.NumberFormat(locale(), { style: "currency", currency, currencyDisplay: "narrowSymbol" }).formatToParts(0).find((p) => p.type === "currency")?.value ?? currency
  } catch {
    return currency
  }
}

/** What month-over-month compares against: "Oct 1–24" (10月1日–24日), or "October" for whole months. */
export function compareLabel(st: Stats): string {
  const prevMonth = shiftMonth(st.month, -1)
  if (!st.compare_day) return monthName(prevMonth)
  const [y, m] = st.month.split("-").map(Number)
  const day = Math.min(st.compare_day, new Date(y, m - 1, 0).getDate())
  if (lang() === "zh") return `${monthName(prevMonth)}1日–${day}日`
  return `${monthLabel(prevMonth, "short")} 1–${day}`
}
