import { useCallback, useEffect, useRef, useState, type FormEvent, type ReactNode } from "react"
import { CalendarIcon, ChevronDownCircleIcon, CoinsIcon, CreditCardIcon, HashIcon, PencilIcon, PlusIcon, RepeatIcon, RotateCcwIcon, StickyNoteIcon, Trash2Icon, TypeIcon, Undo2Icon } from "lucide-react"
import { toast } from "sonner"

import { DatePicker } from "@/components/date-picker"
import { Segments } from "@/components/segments"
import { SubscriptionHistory } from "@/components/subscription-history"
import { parseAmount, settleAmount } from "@/lib/amount"
import { useConfirm } from "@/components/confirm"
import { ChoiceSelect, OptionSelect } from "@/components/option-select"
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog"
import { Spinner } from "@/components/ui/spinner"
import { api, currencySymbol, dateLabel, money, today, type CycleUnit, type FxRate, type Entry, type LedgerRenewal, type Renewal, type Subscription } from "@/lib/api"
import { CURRENCIES } from "@/lib/currencies"
import { Sum } from "@/lib/money"
import { t, tn } from "@/lib/i18n"
import { useApp } from "@/lib/state"
import { useLast } from "@/lib/use-last"
import { cycleLabel, nextRenewal, opensToRenew, renewsNextFrom, shortMonthNote } from "@/lib/subscriptions"
import { cn } from "@/lib/utils"

// The forms for a subscription: adding or changing one (with its renewals
// so far), and confirming a renewal when it comes.

// Laid out as the entry form is: a label, then its field, on each line.
const row = "grid grid-cols-[132px_minmax(0,1fr)] items-center gap-2 min-h-[34px]"
const labelCls = "flex items-center gap-1.5 whitespace-nowrap text-[14px] text-muted-foreground [&_svg]:size-4 [&_svg]:shrink-0"
const box =
  "rounded-[8px] bg-transparent outline-none [&:not(:focus-within,[data-state=open])]:hover:bg-wash " +
  "focus-within:bg-sheet focus-within:shadow-[inset_0_0_0_1.5px_color-mix(in_srgb,var(--blue)_55%,transparent)] " +
  "data-[state=open]:bg-sheet data-[state=open]:shadow-[inset_0_0_0_1.5px_color-mix(in_srgb,var(--blue)_55%,transparent)]"
// No taller than the screen (a phone's, the keyboard up): what doesn't fit scrolls.
const sheet = "flex max-h-[calc(100dvh-2rem)] flex-col gap-0 overflow-y-auto overscroll-contain rounded-[20px] border border-rule-2 bg-sheet p-0 shadow-[0_16px_48px_rgb(0_0_0/.3)] ring-0 sm:max-w-[520px]"

function Line({ icon, label, children, htmlFor }: { icon: ReactNode; label: string; children: ReactNode; htmlFor?: string }) {
  return (
    <div className={row}>
      <label htmlFor={htmlFor} className={labelCls}>{icon} {label}</label>
      {children}
    </div>
  )
}

/**
 * A note under a field, lined up with it: tucked up under a box, or, spaced,
 * with room around it under a control that fills its line (Paid with).
 */
function Hint({ children, id, tone, spaced }: { children: ReactNode; id?: string; tone?: "red"; spaced?: boolean }) {
  return (
    <div className={row}>
      <span />
      <span id={id} role="status" className={cn("px-2 text-[12.5px] text-ink-2 tabular-nums", spaced ? "pt-1.5 pb-1" : "-mt-1", tone === "red" && "text-red")}>{children}</span>
    </div>
  )
}

/** The rate from a currency to the ledger's on a day, while open; null while it's on its way. */
function useRate(open: boolean, from: string, to: string, date: string) {
  const [rate, setRate] = useState<{ key: string; rate?: FxRate; error?: string } | null>(null)
  const key = `${from}|${to}|${date}`
  const foreign = from !== to
  useEffect(() => {
    if (!open || !foreign || !date) return
    let live = true
    api
      .fx(from, to, date)
      .then((r) => live && setRate({ key, rate: r }))
      .catch((e) => live && setRate({ key, error: (e as Error).message }))
    return () => {
      live = false
    }
  }, [open, foreign, key])
  return foreign && rate?.key === key ? rate : null
}

const unitName = (u: CycleUnit, n: number) =>
  ({ day: tn(n, "day", "days"), week: tn(n, "week", "weeks"), month: tn(n, "month", "months"), year: tn(n, "year", "years") })[u]

/**
 * How a subscription is cancelled: at the end of the cycle paid for, with no
 * refund (the usual way: it runs until it would have renewed, and ends then);
 * or now, its last renewal refunded.
 */
type CancelWay = "end" | "now"

/** The day it ends, cancelled that way: when it would renew next, or today. */
const endsOn = (sub: Subscription, way: CancelWay) => (way === "end" ? sub.next_date : today())

function CancelChoice({ choice, sub }: { choice: { current: CancelWay }; sub: Subscription }) {
  const [way, setWay] = useState<CancelWay>(choice.current)
  const pick = (w: CancelWay) => {
    choice.current = w
    setWay(w)
  }
  const ends = sub.next_date
  const items: [CancelWay, string, string][] = [
    ["end", t("At the end of this cycle"), ends > today() ? t("Until {date}, no refund", { date: dateLabel(ends, { month: "short", day: "numeric" }) }) : t("No refund")],
    ["now", t("Now, with a refund"), ""],
  ]
  return (
    <div role="radiogroup" aria-label={t("When it ends")} className="grid gap-2">
      {items.map(([w, title, note]) => (
        <button
          key={w}
          type="button"
          role="radio"
          aria-checked={way === w}
          onClick={() => pick(w)}
          className={cn(
            "flex items-start gap-3 rounded-[12px] px-3.5 py-3 text-left outline-none transition-shadow focus-visible:ring-2 focus-visible:ring-ink/25",
            way === w ? "shadow-[inset_0_0_0_1.5px_var(--ink)]" : "shadow-[inset_0_0_0_1px_var(--rule)] hover:bg-wash",
          )}
        >
          <span aria-hidden="true" className={cn("mt-0.5 grid size-4 shrink-0 place-items-center rounded-full border", way === w ? "border-ink" : "border-rule-2")}>
            {way === w && <span className="size-2 rounded-full bg-ink" />}
          </span>
          <span className="grid gap-0.5">
            <span className="text-[14px] font-medium">{title}</span>
            {note && <span className="text-[13px] text-ink-2">{note}</span>}
          </span>
        </button>
      ))}
    </div>
  )
}

/** Asks before cancelling a subscription, and how: at the end of this cycle (the default), or now, with a refund. */
function askCancel(ask: ReturnType<typeof useConfirm>[0], sub: Subscription, run: (way: CancelWay) => void | Promise<void>) {
  const choice = { current: "end" as CancelWay }
  ask({
    title: t("Cancel {name}?", { name: sub.name }),
    extra: <CancelChoice choice={choice} sub={sub} />,
    action: t("Cancel subscription"),
    dismiss: t("Keep it"),
    run: () => run(choice.current),
  })
}

/** Cancelled now: the refund form, filled in from its last renewal's entry (none from a balance: nothing to record). */
async function refundLast(sub: Subscription, refund: (of?: Entry) => void) {
  const last = (await api.renewals(sub.id)).find((r) => !r.skipped && r.entry_id)
  if (!last?.entry_id || !last.date) return
  const { entries } = await api.entries(last.date.slice(0, 7))
  const e = entries.find((x) => x.id === last.entry_id)
  if (e) refund(e)
}

/** What a toast says once it's cancelled: ending now, or on the day it would have renewed. */
const cancelledText = (sub: Subscription, way: CancelWay) =>
  way === "end" && sub.next_date > today() ? t("Cancelled {name}: it ends on {date}.", { name: sub.name, date: dateLabel(sub.next_date) }) : t("Cancelled {name}.", { name: sub.name })

/** A date worked out, not typed: shown in a field's place, greyed. */
function ReadOnlyDate({ date }: { date: string }) {
  return (
    <span className="flex h-[34px] min-w-0 items-center rounded-[8px] bg-wash px-2 text-[14px] text-ink-2 tabular-nums" aria-readonly>
      <span className="truncate">{date ? dateLabel(date, { weekday: "short", month: "short", day: "numeric", year: "numeric" }) : "—"}</span>
    </span>
  )
}

/** A form's dialog; bare, the form alone, in a dialog around it. */
function Sheet({ bare, open, onClose, asking, children }: { bare?: boolean; open: boolean; onClose: () => void; asking: ReactNode; children: ReactNode }) {
  if (bare)
    return (
      <>
        {children}
        {asking}
      </>
    )
  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className={sheet}>{children}</DialogContent>
      {asking}
    </Dialog>
  )
}

export type SubscriptionView = "renew" | "edit"

/**
 * A subscription, to confirm its renewal or to edit it, the switch at the
 * top going from one to the other: one due or renewing within two weeks
 * opens to be confirmed, any other to be edited (unless view says). One
 * cancelled, or for those who can only view, is only edited (or viewed).
 */
export function SubscriptionPopup({ sub: opened, view, onClose, onDone }: { sub: Subscription | null; view?: SubscriptionView; onClose: () => void; onDone: () => void }) {
  const { canWrite } = useApp()
  // While it closes, still the subscription it showed.
  const sub = useLast(opened)
  const [shown, setShown] = useState<SubscriptionView>("edit")
  // Which way the side shown came in: from the right going to Edit, from the left back to Renew.
  const [from, setFrom] = useState<"left" | "right" | null>(null)
  const renewable = !!sub && !sub.ended_on && canWrite
  useEffect(() => {
    if (!sub) return
    setShown(renewable ? (view ?? (opensToRenew(sub) ? "renew" : "edit")) : "edit")
    setFrom(null)
    // Only as it opens (a subscription, or another).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sub?.id])
  const pick = (v: SubscriptionView) => {
    if (v === shown) return
    setFrom(v === "edit" ? "right" : "left")
    setShown(v)
  }

  // Its height follows the side shown, eased from one to the other: watched
  // from when the dialog puts it on the page (a moment after it opens).
  const [height, setHeight] = useState<number | undefined>(undefined)
  const watching = useRef<ResizeObserver | null>(null)
  const inner = useCallback((el: HTMLDivElement | null) => {
    watching.current?.disconnect()
    watching.current = null
    if (!el) return setHeight(undefined)
    watching.current = new ResizeObserver(() => setHeight(el.offsetHeight))
    watching.current.observe(el)
  }, [])

  const renew = !!sub && shown === "renew" && renewable
  return (
    <Dialog open={!!opened} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className={sheet}>
        {/* Which one, and when it renews; under it, the switch: these stay as the side below changes. */}
        {renewable && sub && (
          <div className="shrink-0 px-7 pt-6">
            <div className="truncate text-[17px] font-semibold">{sub.name}</div>
            <div className="mt-0.5 truncate text-[13px] text-ink-2">
              {sub.due
                ? t("Due {date} · {cycle}", { date: dateLabel(sub.next_date), cycle: cycleLabel(sub) })
                : t("Renews {date} · {cycle}", { date: dateLabel(sub.next_date), cycle: cycleLabel(sub) })}
            </div>
            <div className="mt-3.5">
              <Segments
                label={t("Renew or edit")}
                value={shown}
                onChange={pick}
                items={[
                  ["renew", t("Renew")],
                  ["edit", t("Edit")],
                ]}
              />
            </div>
          </div>
        )}
        {/* The side shown, scrolling under the name and the switch when it's taller than the screen. */}
        <div className="min-h-0 overflow-x-hidden overflow-y-auto overscroll-contain transition-[height] duration-300 ease-[cubic-bezier(.32,.72,0,1)] motion-reduce:transition-none" style={{ height }}>
          <div ref={inner}>
            <div
              key={shown}
              className={cn(
                "duration-300 ease-[cubic-bezier(.32,.72,0,1)] motion-reduce:animate-none",
                from && "animate-in fade-in-0",
                from === "right" && "slide-in-from-right-6",
                from === "left" && "slide-in-from-left-6",
              )}
            >
              {renew ? (
                <RenewDialog bare hideTitle sub={sub} onClose={onClose} onDone={onDone} />
              ) : (
                <SubscriptionDialog bare hideTitle={renewable} open={!!sub} sub={sub} onClose={onClose} onSaved={onDone} />
              )}
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}

/** Adds a subscription, or changes one: its renewals so far, cancelling, resuming and deleting it too. */
export function SubscriptionDialog({
  open,
  sub,
  onClose,
  onSaved,
  bare,
  hideTitle,
}: {
  open: boolean
  /** The one to change; none for a new one. */
  sub?: Subscription | null
  onClose: () => void
  onSaved: () => void
  /** Only the form, for a dialog around it (SubscriptionPopup's). */
  bare?: boolean
  /** Its title only for screen readers: SubscriptionPopup's switch stands above it. */
  hideTitle?: boolean
}) {
  const { ledger, options, reloadOptions, bumpTable, canWrite, refund } = useApp()
  const [ask, asking] = useConfirm()
  const [name, setName] = useState("")
  const [amount, setAmount] = useState("")
  const [cur, setCur] = useState(ledger.currency)
  const [every, setEvery] = useState("1")
  const [unit, setUnit] = useState<CycleUnit>("month")
  const [next, setNext] = useState("")
  // The day it started, kept; a new one's next renewal is worked out from it (unless given exactly).
  const [started, setStarted] = useState("")
  // When it renews next: worked out (a new one's from when it started, an
  // existing one's as Paylist keeps it), or a date given exactly.
  const [exact, setExact] = useState(false)
  const [type, setType] = useState("")
  const [card, setCard] = useState("")
  const [inLedger, setInLedger] = useState(true)
  const [note, setNote] = useState("")
  const [busy, setBusy] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [renewals, setRenewals] = useState<Renewal[] | null>(null)

  useEffect(() => {
    if (!open) return
    setConfirmDelete(false)
    setName(sub?.name ?? "")
    setAmount(sub ? sub.amount.toFixed(2) : "")
    setCur(sub?.currency ?? ledger.currency)
    setEvery(String(sub?.every ?? 1))
    setUnit(sub?.unit ?? "month")
    setNext(sub?.next_date ?? "")
    setStarted(sub ? (sub.started_on ?? "") : today())
    setExact(false)
    setType(sub?.type ?? "")
    setCard(sub?.card ?? "")
    setInLedger(sub?.in_ledger ?? true)
    setNote(sub?.note ?? "")
    setRenewals(null)
    if (sub) {
      let live = true
      api
        .renewals(sub.id)
        .then((r) => live && setRenewals(r))
        .catch((e) => toast.error((e as Error).message))
      return () => {
        live = false
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, sub])

  const n = parseAmount(amount)
  const everyN = Number(every)
  const everyOk = Number.isInteger(everyN) && everyN >= 1 && everyN <= 366
  // When it renews next: a new one's, worked out from when it started; an existing one's, as it is (or as changed).
  const renewsNext = sub || exact ? next : started && everyOk ? renewsNextFrom(started, everyN, unit) : ""
  const ready = name.trim() !== "" && Number.isFinite(n) && n >= 0 && Number.isInteger(everyN) && everyN >= 1 && everyN <= 366 && renewsNext !== ""
  const ended = !!sub?.ended_on
  const fields = () => ({ name: name.trim(), amount: n, currency: cur, every: everyN, unit, ...(sub || exact ? { next_date: next } : {}), started_on: started, type, card, in_ledger: inLedger, note })

  const run = async (what: () => Promise<unknown>, done: string) => {
    setBusy(true)
    try {
      await what()
      toast.success(done)
      void reloadOptions()
      // What's due changed: the sidebar's count and the overview follow.
      bumpTable()
      onSaved()
      onClose()
    } catch (e) {
      toast.error((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const save = (e: FormEvent) => {
    e.preventDefault()
    if (!ready || busy) return
    void run(() => (sub ? api.updateSubscription(sub.id, fields()) : api.createSubscription(fields())), sub ? t("Saved {name}.", { name: name.trim() }) : t("Added {name}.", { name: name.trim() }))
  }
  const cancelIt = () =>
    sub &&
    askCancel(ask, sub, async (way) => {
      await run(() => api.updateSubscription(sub.id, { ended_on: endsOn(sub, way) }), cancelledText(sub, way))
      if (way === "now") void refundLast(sub, refund).catch((e) => toast.error((e as Error).message))
    })
  // Resumed, it renews next on the date in the form.
  const resume = () => sub && void run(() => api.updateSubscription(sub.id, { ended_on: "", next_date: next }), t("Resumed {name}.", { name: sub.name }))
  const remove = () => {
    if (!sub) return
    if (!confirmDelete) return setConfirmDelete(true)
    void run(() => api.deleteSubscription(sub.id), t("Deleted {name}.", { name: sub.name }))
  }
  const undo = async () => {
    if (!sub) return
    setBusy(true)
    try {
      await api.undoRenewal(sub.id)
      toast.success(t("Took back the latest renewal of {name}.", { name: sub.name }))
      bumpTable()
      onSaved()
      onClose()
    } catch (e) {
      toast.error((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  // The day of the month it renews on: kept while the date is, else the new date's day (as the server does).
  const anchor = !sub && !exact ? Number(started.slice(8, 10)) : !sub ? Number(next.slice(8, 10)) : next === sub.next_date && sub.anchor_day ? sub.anchor_day : Number(next.slice(8, 10))
  const following = renewsNext && ready ? nextRenewal(renewsNext, everyN, unit, anchor) : ""
  return (
    <Sheet bare={bare} open={open} onClose={onClose} asking={asking}>
      <form onSubmit={save} className="min-w-0">
        <div className={cn("px-7 pb-1", hideTitle ? "pt-2" : "pt-6")}>
          <DialogTitle className={cn("flex items-center gap-2 text-[13px] font-normal text-ink-2", hideTitle && "sr-only")}>
            {sub ? <PencilIcon className="size-4" /> : <PlusIcon className="size-4" />}
            {sub ? t("Edit subscription") : t("New subscription")}
          </DialogTitle>
          <DialogDescription className="sr-only">{t("The subscription's name, amount, how often it renews, and when next.")}</DialogDescription>
        </div>
        <fieldset disabled={!canWrite} className="grid gap-0.5 px-7 pt-2 pb-5">
          <Line icon={<TypeIcon />} label={t("Name")} htmlFor="sub-name">
            <span className={cn("flex items-center px-2", box)}>
              <input id="sub-name" autoFocus={!sub} value={name} onChange={(e) => setName(e.target.value)} maxLength={200} autoComplete="off" className="h-[34px] w-full min-w-0 bg-transparent text-[14px] font-medium outline-none placeholder:font-normal placeholder:text-muted-foreground" />
            </span>
          </Line>
          <Line icon={<HashIcon />} label={t("Amount")} htmlFor="sub-amount">
            <span className={cn("flex items-center gap-1.5 px-2", box)}>
              <span className="text-muted-foreground">{currencySymbol(cur)}</span>
              <input id="sub-amount" inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} onBlur={() => setAmount(settleAmount)} placeholder="0.00" className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
              <Sum text={amount} />
            </span>
          </Line>
          <Line icon={<CoinsIcon />} label={t("Currency")}>
            <ChoiceSelect id="sub-currency" value={cur} choices={[ledger.currency, ...CURRENCIES.filter((c) => c !== ledger.currency)]} onChange={setCur} label={t("Currency")} className={cn("h-[34px] w-fit cursor-pointer px-2 text-left text-[14px]", box)} />
          </Line>
          {/* How many, then of what, on the line under it. */}
          <Line icon={<RepeatIcon />} label={t("Renews every")} htmlFor="sub-every">
            <span className={cn("flex items-center px-2", box)}>
              <input id="sub-every" inputMode="numeric" value={every} onChange={(e) => setEvery(e.target.value.replace(/\D/g, ""))} aria-label={t("How many")} className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none" />
            </span>
          </Line>
          <div className={row}>
            <span />
            <select value={unit} onChange={(e) => setUnit(e.target.value as CycleUnit)} aria-label={t("Unit")} className={cn("h-[34px] w-full cursor-pointer px-2 text-[14px]", box)}>
              {(["day", "week", "month", "year"] as CycleUnit[]).map((u) => (
                <option key={u} value={u}>{unitName(u, everyN || 1)}</option>
              ))}
            </select>
          </div>
          {/* Needed for a new one's estimate; otherwise, should it be known. */}
          <Line icon={<CalendarIcon />} label={t("Started on")}>
            <DatePicker
              value={started}
              onChange={setStarted}
              label={t("Started on")}
              max={today()}
              clearable={!!sub || exact}
              placeholder={t("Not known")}
              className={cn("h-[34px] px-2 text-[14px]", box)}
            />
          </Line>
          {!ended && (
            <div className={row}>
              <span />
              <Segments
                label={t("When it renews next")}
                value={exact ? "exact" : "estimate"}
                onChange={(v) => {
                  // To exact: from the date as it was worked out, to change from there.
                  if (v === "exact" && renewsNext) setNext(renewsNext)
                  if (v === "estimate" && sub) setNext(sub.next_date)
                  setExact(v === "exact")
                }}
                items={[
                  ["estimate", t("Estimate")],
                  ["exact", t("Exact date")],
                ]}
              />
            </div>
          )}
          <Line icon={<RepeatIcon />} label={exact || ended || sub ? t("Renews next") : t("Est. renews next")}>
            {exact || ended ? (
              // Given exactly; or, cancelled, the day it's to renew when resumed.
              <DatePicker value={next} onChange={setNext} label={t("Renews next")} className={cn("h-[34px] px-2 text-[14px]", box)} />
            ) : (
              // Worked out, not typed: from when it started and the cycle, or as it stands.
              <ReadOnlyDate date={renewsNext} />
            )}
          </Line>
          {following && (
            <Hint id="sub-following">
              {cycleLabel({ every: everyN, unit, next_date: renewsNext, anchor_day: anchor })} · {t("then {date}", { date: dateLabel(following) })}
            </Hint>
          )}
          <Line icon={<ChevronDownCircleIcon />} label={t("Type")}>
            <OptionSelect kind="type" label={t("Type")} placeholder={t("Empty")} value={type} options={options.types} onChange={setType} className={box} />
          </Line>
          {/* As the renewals': a card (each renewal an entry on it), or the balance at the end of the list (no entry). */}
          <Line icon={<CreditCardIcon />} label={t("Paid with")}>
            <OptionSelect
              kind="card"
              label={t("Paid with")}
              placeholder={t("Empty")}
              value={inLedger ? card : ""}
              options={options.cards}
              onChange={(v) => {
                setCard(v)
                setInLedger(true)
              }}
              extra={{ label: t("Balance"), picked: !inLedger, onPick: () => setInLedger(false) }}
              className={box}
            />
          </Line>
          <Line icon={<StickyNoteIcon />} label={t("Note")} htmlFor="sub-note">
            <span className={cn("flex items-center px-2", box)}>
              <input id="sub-note" value={note} onChange={(e) => setNote(e.target.value)} placeholder={t("Optional")} maxLength={500} className="h-[34px] w-full min-w-0 bg-transparent text-[14px] outline-none placeholder:text-muted-foreground" />
            </span>
          </Line>
        </fieldset>

        {sub && (
          // Its renewals so far, the latest first; the latest can be taken back.
          <div className="border-t border-rule px-5 pt-3 pb-3">
            <div className="flex items-center justify-between px-2 pb-1 text-[12.5px] text-ink-2">
              <span>
                {t("Renewals")}
                {sub.renewals > 0 && <> · {money(sub.paid, ledger.currency)}</>}
              </span>
              {ended && <span>{sub.ended_on! > today() ? t("Ends on {date}", { date: dateLabel(sub.ended_on!) }) : t("Cancelled on {date}", { date: dateLabel(sub.ended_on!) })}</span>}
            </div>
            {renewals === null ? (
              <div className="px-2 py-2"><Spinner className="size-4 text-ink-2" /></div>
            ) : renewals.length === 0 ? (
              <p className="px-2 py-1.5 text-[13px] text-ink-2">{t("None confirmed yet.")}</p>
            ) : (
              <ul className="max-h-[188px] overflow-y-auto">
                {renewals.slice(0, 24).map((r, i) => (
                  <li key={r.id} className="flex h-9 items-center gap-3 rounded-[8px] px-2 text-[13.5px] hover:bg-wash">
                    <span className="w-28 shrink-0 text-ink-2 tabular-nums">{dateLabel(r.skipped ? r.due_date : r.date!)}</span>
                    <span className="min-w-0 flex-1 truncate text-[12.5px] text-ink-2">
                      {r.skipped ? t("Skipped") : r.entry_id ? t("Paid") : t("Paid · Balance")}
                    </span>
                    {!r.skipped && r.amount != null && (
                      <span className="flex items-baseline gap-2 tabular-nums">
                        {r.orig_currency && r.orig_amount != null && <span className="text-[12px] text-muted-foreground">{money(r.orig_amount, r.orig_currency)}</span>}
                        {money(r.amount, ledger.currency)}
                      </span>
                    )}
                    {i === 0 && canWrite && (
                      <button type="button" onClick={() => void undo()} disabled={busy} className="grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-sheet hover:text-ink" aria-label={t("Undo this renewal")} title={t("Undo this renewal")}>
                        <Undo2Icon className="size-3.5" />
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
        {/* Its history: changes, renewals, cancelling and resuming, by whom. */}
        {sub && <SubscriptionHistory sub={sub} />}

        <div className="sticky bottom-0 z-10 flex flex-wrap items-center gap-1.5 border-t border-rule bg-sheet px-5 py-3.5">
          {sub && canWrite && (
            <>
              <button type="button" className="btn ghost !text-red" onClick={remove} disabled={busy}>
                <Trash2Icon /> {confirmDelete ? t("Click again to delete") : t("Delete")}
              </button>
              {ended ? (
                <button type="button" className="btn ghost" onClick={resume} disabled={busy || !next}>
                  <RotateCcwIcon /> {t("Resume")}
                </button>
              ) : (
                <button type="button" className="btn ghost !text-red" onClick={cancelIt} disabled={busy}>
                  {t("Cancel subscription")}
                </button>
              )}
            </>
          )}
          <span className="flex-1" />
          {canWrite && (
            <button type="submit" className="btn" disabled={!ready || busy}>
              {busy && <Spinner className="size-3.5" />}
              {sub ? t("Save") : t("Add")}
            </button>
          )}
        </div>
      </form>
    </Sheet>
  )
}

/**
 * Confirms a subscription's next renewal: when it was paid and how much
 * (the day it was due, and its amount, until said otherwise), whether it
 * goes into the ledger, and when it renews after. Or cancels it.
 */
export function RenewDialog({
  sub,
  onClose,
  onDone,
  bare,
  hideTitle,
}: {
  sub: Subscription | null
  onClose: () => void
  onDone: () => void
  /** Only the form, for a dialog around it (SubscriptionPopup's). */
  bare?: boolean
  /** Its title only for screen readers: SubscriptionPopup's switch stands above it. */
  hideTitle?: boolean
}) {
  const { ledger, options, reloadOptions, bumpTable, refund } = useApp()
  const [ask, asking] = useConfirm()
  const open = !!sub
  const [date, setDate] = useState("")
  const [amount, setAmount] = useState("")
  const [inLedger, setInLedger] = useState(true)
  const [type, setType] = useState("")
  const [card, setCard] = useState("")
  const [next, setNext] = useState("")
  // When it renews after: worked out from the day it was due and how often it renews, or a date given exactly.
  const [exact, setExact] = useState(false)
  // Without a rate for its currency: what it came to in the ledger's, typed.
  const [inLedgerCur, setInLedgerCur] = useState("")
  const [busy, setBusy] = useState<"confirm" | "cancel" | null>(null)
  useEffect(() => {
    if (!sub) return
    setInLedgerCur("")
    // Paid on the day it was due, unless that hasn't come yet: then today, paid early.
    setDate(sub.next_date > today() ? today() : sub.next_date)
    setAmount(sub.amount.toFixed(2))
    setInLedger(sub.in_ledger)
    setType(sub.type)
    setCard(sub.card)
    setNext(sub.following ?? "")
    setExact(false)
  }, [sub])

  const cur = sub?.currency ?? ledger.currency
  const foreign = cur !== ledger.currency
  const fx = useRate(open, cur, ledger.currency, date)
  const typed = parseAmount(amount)
  const noRate = foreign && !!fx?.error
  const n = !foreign ? typed : fx?.rate && Number.isFinite(typed) ? Math.round(typed * fx.rate.rate * 100) / 100 : noRate ? parseAmount(inLedgerCur) : NaN
  const ready = !!sub && Number.isFinite(n) && n >= 0 && date !== "" && next !== "" && next > sub.next_date

  const finish = async () => {
    if (!sub) return
    setBusy("confirm")
    try {
      const res = await api.renew(
        sub.id,
        { date, amount: n, ...(foreign ? { orig_amount: typed, orig_currency: cur } : {}), in_ledger: inLedger, type, card, ...(exact ? { next_date: next } : {}) },
      )
      const msg = t("Confirmed {name}; it renews next on {date}.", { name: sub.name, date: dateLabel(res.subscription.next_date) })
      toast.success(msg, {
        action: {
          label: t("Undo"),
          onClick: () => {
            api.undoRenewal(sub.id, res.renewal.id).then(
              () => {
                bumpTable()
                onDone()
              },
              (e) => toast.error((e as Error).message),
            )
          },
        },
      })
      bumpTable()
      void reloadOptions()
      onDone()
      onClose()
    } catch (e) {
      toast.error((e as Error).message)
    } finally {
      setBusy(null)
    }
  }

  // Not renewing at all: it ends at the end of this cycle (the day it was
  // due), or now, with a refund; either way it's no longer due. Undo
  // resumes it as it was, due on the same day.
  const cancelIt = async (way: CancelWay) => {
    if (!sub) return
    setBusy("cancel")
    try {
      await api.updateSubscription(sub.id, { ended_on: endsOn(sub, way) })
      if (way === "now") void refundLast(sub, refund).catch((e) => toast.error((e as Error).message))
      toast.success(cancelledText(sub, way), {
        action: {
          label: t("Undo"),
          onClick: () => {
            api.updateSubscription(sub.id, { ended_on: "", next_date: sub.next_date }).then(
              () => {
                bumpTable()
                onDone()
              },
              (e) => toast.error((e as Error).message),
            )
          },
        },
      })
      bumpTable()
      onDone()
      onClose()
    } catch (e) {
      toast.error((e as Error).message)
    } finally {
      setBusy(null)
    }
  }

  const note = sub ? shortMonthNote(sub, next) : ""
  return (
    <Sheet bare={bare} open={open} onClose={onClose} asking={asking}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          if (ready && !busy) void finish()
        }}
        className="min-w-0"
      >
        <div className={cn("px-7 pb-1", hideTitle ? "pt-2" : "pt-6")}>
          <DialogTitle className={cn("flex items-center gap-2 text-[13px] font-normal text-ink-2", hideTitle && "sr-only")}>
            <RepeatIcon className="size-4" /> {t("Confirm renewal")}
          </DialogTitle>
          {/* Hidden: SubscriptionPopup's header says it. */}
          <div className={cn("mt-2 text-[17px] font-semibold", hideTitle && "sr-only")}>{sub?.name}</div>
          <DialogDescription className={cn("mt-0.5 text-[13px] text-ink-2", hideTitle && "sr-only")}>
            {sub && t("Due {date} · {cycle}", { date: dateLabel(sub.next_date), cycle: cycleLabel(sub) })}
          </DialogDescription>
        </div>
        <div className="grid gap-0.5 px-7 pt-3 pb-5">
          <Line icon={<CalendarIcon />} label={t("Paid on")}>
            <DatePicker value={date} onChange={setDate} label={t("Paid on")} className={cn("h-[34px] px-2 text-[14px]", box)} />
          </Line>
          {sub && date !== "" && date < sub.next_date && <Hint>{t("Paid early: the next renewal still counts from {date}, the day it was due.", { date: dateLabel(sub.next_date) })}</Hint>}
          <Line icon={<HashIcon />} label={t("Amount")} htmlFor="renew-amount">
            <span className={cn("flex items-center gap-1.5 px-2", box)}>
              <span className="text-muted-foreground">{currencySymbol(cur)}</span>
              <input id="renew-amount" autoFocus inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} onBlur={() => setAmount(settleAmount)} placeholder="0.00" className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
              <Sum text={amount} />
            </span>
          </Line>
          {foreign && (
            <Hint id="renew-converted" tone={fx?.error ? "red" : undefined}>
              {!fx
                ? t("Getting the rate…")
                : fx.error
                  ? fx.error
                  : (Number.isFinite(n) ? "≈ " + money(n, ledger.currency) + " · " : "") + t("1 {from} = {rate} {to}", { from: cur, rate: String(+fx.rate!.rate.toPrecision(6)), to: ledger.currency })}
            </Hint>
          )}
          {noRate && (
            <Line icon={<HashIcon />} label={t("In {currency}", { currency: ledger.currency })} htmlFor="renew-ledger-amount">
              <span className={cn("flex items-center gap-1.5 px-2", box)}>
                <span className="text-muted-foreground">{currencySymbol(ledger.currency)}</span>
                <input id="renew-ledger-amount" inputMode="decimal" value={inLedgerCur} onChange={(e) => setInLedgerCur(e.target.value)} onBlur={() => setInLedgerCur(settleAmount)} placeholder={t("What it came to")} className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
                <Sum text={inLedgerCur} />
              </span>
            </Line>
          )}
          {sub && Number.isFinite(typed) && Math.round(typed * 100) !== Math.round(sub.amount * 100) && <Hint>{t("It costs this from now on.")}</Hint>}
          {/* As Change renewal's: a card (an entry in the ledger, with its type), or the balance at the end of the list (none). */}
          <Line icon={<CreditCardIcon />} label={t("Paid with")}>
            <OptionSelect
              kind="card"
              label={t("Paid with")}
              placeholder={t("Empty")}
              value={inLedger ? card : ""}
              options={options.cards}
              onChange={(v) => {
                setCard(v)
                setInLedger(true)
              }}
              extra={{ label: t("Balance"), picked: !inLedger, onPick: () => setInLedger(false) }}
              className={box}
            />
          </Line>
          {inLedger && (
            <Line icon={<ChevronDownCircleIcon />} label={t("Type")}>
              <OptionSelect kind="type" label={t("Type")} placeholder={t("Empty")} value={type} options={options.types} onChange={setType} className={box} />
            </Line>
          )}
          <div className={row}>
            <span />
            <Segments
              label={t("When it renews next")}
              value={exact ? "exact" : "estimate"}
              onChange={(v) => {
                // Back to the estimate: the date as worked out.
                if (v === "estimate" && sub) setNext(sub.following ?? "")
                setExact(v === "exact")
              }}
              items={[
                ["estimate", t("Estimate")],
                ["exact", t("Exact date")],
              ]}
            />
          </div>
          <Line icon={<RepeatIcon />} label={exact ? t("Renews next") : t("Est. renews next")}>
            {exact ? (
              <DatePicker value={next} onChange={setNext} label={t("Renews next")} min={sub?.next_date} className={cn("h-[34px] px-2 text-[14px]", box)} />
            ) : (
              // Worked out: a cycle on from the day it was due, not the day it was paid.
              <ReadOnlyDate date={next} />
            )}
          </Line>
          {note && <Hint>{note}</Hint>}
        </div>
        <div className="sticky bottom-0 z-10 flex flex-wrap items-center gap-1.5 border-t border-rule bg-sheet px-5 py-3.5">
          <button type="button" className="btn ghost !text-red" onClick={() => sub && askCancel(ask, sub, cancelIt)} disabled={!!busy}>
            {busy === "cancel" && <Spinner className="size-3.5" />}
            {t("Cancel subscription")}
          </button>
          <span className="flex-1" />
          <button type="button" className="btn ghost" onClick={onClose}>
            {t("Close")}
          </button>
          <button type="submit" className="btn" disabled={!ready || !!busy}>
            {busy === "confirm" && <Spinner className="size-3.5" />}
            {t("Confirm")}
          </button>
        </div>
      </form>
    </Sheet>
  )
}

/**
 * Puts a confirmed renewal right: when it was paid and what it came to (and
 * what it was in another currency, when it was). Its entry, when it added
 * one, changes with it; the subscription's own amount stays.
 */
/** sub: the renewal's subscription, to offer what it came to for the renewals after. */
export function RenewalEditDialog({ renewal, sub, onClose, onSaved }: { renewal: LedgerRenewal | null; sub?: Subscription; onClose: () => void; onSaved: (r: LedgerRenewal) => void }) {
  const { ledger, bumpTable, options } = useApp()
  const shown = useLast(renewal)
  const [date, setDate] = useState("")
  const [amount, setAmount] = useState("")
  const [orig, setOrig] = useState("")
  const [note, setNote] = useState("")
  // How it was paid: with a card (an entry in the ledger, its card and type), or from a balance (none).
  const [inLedger, setInLedger] = useState(true)
  const [card, setCard] = useState("")
  const [type, setType] = useState("")
  const [ahead, setAhead] = useState<"this" | "ahead">("this")
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (!renewal) return
    setDate(renewal.date ?? renewal.due_date)
    setAmount(renewal.amount != null ? renewal.amount.toFixed(2) : "")
    setOrig(renewal.orig_amount != null ? renewal.orig_amount.toFixed(2) : "")
    setNote(renewal.note ?? "")
    setAhead("this")
    setInLedger(!!renewal.entry_id)
    setCard(renewal.entry_id ? renewal.card : (sub?.card ?? ""))
    setType(renewal.type)
    // One paid from a balance offers its subscription's card, should it go on one.
  }, [renewal])

  const r = shown
  const n = parseAmount(amount)
  const o = parseAmount(orig)
  const foreign = !!r?.orig_currency
  const ready = !!r && date !== "" && Number.isFinite(n) && n >= 0 && (!foreign || (Number.isFinite(o) && o >= 0))
  // What the renewals after would cost, in the subscription's currency, when it's running and that differs from its amount now.
  const next = !r || !sub || sub.ended_on ? NaN : foreign ? (r.orig_currency === sub.currency ? o : NaN) : sub.currency === ledger.currency ? n : NaN
  const offerAhead = !!sub && Number.isFinite(next) && next >= 0 && Math.round(next * 100) !== Math.round(sub.amount * 100)
  const save = async (e: FormEvent) => {
    e.preventDefault()
    if (!r || !ready || busy) return
    setBusy(true)
    try {
      const saved = await api.updateRenewal(r.subscription_id, r.id, {
        date,
        amount: n,
        ...(foreign ? { orig_amount: o, orig_currency: r.orig_currency } : {}),
        note: note.trim(),
        from_now_on: offerAhead && ahead === "ahead",
        in_ledger: inLedger,
        ...(inLedger ? { card, type } : {}),
      })
      toast.success(t("Changed the renewal of {name} due {date}.", { name: r.name, date: dateLabel(r.due_date) }))
      bumpTable()
      onSaved(saved)
      onClose()
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open={!!renewal} onOpenChange={(v) => !v && onClose()}>
      <DialogContent className={sheet}>
        <form onSubmit={save} className="min-w-0">
          <div className="px-7 pt-6 pb-1">
            <DialogTitle className="flex items-center gap-2 text-[13px] font-normal text-ink-2">
              <PencilIcon aria-hidden="true" className="size-4" /> {t("Change renewal")}
            </DialogTitle>
            <div className="mt-2 text-[17px] font-semibold">{r?.name}</div>
            <DialogDescription className="mt-0.5 text-[13px] text-ink-2">{r && t("Due {date}", { date: dateLabel(r.due_date) })}</DialogDescription>
          </div>
          <div className="grid gap-0.5 px-7 pt-3 pb-5">
            <Line icon={<CalendarIcon />} label={t("Paid on")}>
              <DatePicker value={date} onChange={setDate} label={t("Paid on")} className={cn("h-[34px] px-2 text-[14px]", box)} />
            </Line>
            {foreign && r && (
              <Line icon={<CoinsIcon />} label={t("Paid in {currency}", { currency: r.orig_currency! })} htmlFor="renewal-orig">
                <span className={cn("flex items-center gap-1.5 px-2", box)}>
                  <span className="text-muted-foreground">{currencySymbol(r.orig_currency!)}</span>
                  <input id="renewal-orig" name="orig_amount" autoComplete="off" inputMode="decimal" value={orig} onChange={(e) => setOrig(e.target.value)} onBlur={() => setOrig(settleAmount)} placeholder="0.00" className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
                  <Sum text={orig} />
                </span>
              </Line>
            )}
            <Line icon={<HashIcon />} label={foreign ? t("In {currency}", { currency: ledger.currency }) : t("Amount")} htmlFor="renewal-amount">
              <span className={cn("flex items-center gap-1.5 px-2", box)}>
                <span className="text-muted-foreground">{currencySymbol(ledger.currency)}</span>
                <input id="renewal-amount" name="amount" autoComplete="off" autoFocus inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} onBlur={() => setAmount(settleAmount)} placeholder="0.00" className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
                <Sum text={amount} />
              </span>
            </Line>
            {offerAhead && sub && (
              <>
                <Line icon={<RepeatIcon />} label={t("Next renewals")}>
                  <Segments
                    label={t("Next renewals")}
                    value={ahead}
                    onChange={setAhead}
                    items={[
                      ["this", t("Only this one")],
                      ["ahead", t("This and the next")],
                    ]}
                  />
                </Line>
                <Hint>
                  {ahead === "ahead"
                    ? t("{name} renews for {amount} from now on.", { name: sub.name, amount: money(next, sub.currency) })
                    : t("{name} still renews for {amount}.", { name: sub.name, amount: money(sub.amount, sub.currency) })}
                </Hint>
              </>
            )}
            {/* How it was paid: a card, its entry in the ledger; or the balance, at the end of the list, which the ledger doesn't show. */}
            <Line icon={<CreditCardIcon />} label={t("Paid with")}>
              <OptionSelect
                kind="card"
                label={t("Paid with")}
                placeholder={t("Empty")}
                value={inLedger ? card : ""}
                options={options.cards}
                onChange={(v) => {
                  setCard(v)
                  setInLedger(true)
                }}
                extra={{ label: t("Balance"), picked: !inLedger, onPick: () => setInLedger(false) }}
                className={box}
              />
            </Line>
            {inLedger && (
              <Line icon={<ChevronDownCircleIcon />} label={t("Type")}>
                <OptionSelect kind="type" label={t("Type")} placeholder={t("Empty")} value={type} options={options.types} onChange={setType} className={box} />
              </Line>
            )}
            <Line icon={<StickyNoteIcon />} label={t("Note")} htmlFor="renewal-note">
              <span className={cn("flex items-center px-2", box)}>
                <input id="renewal-note" name="note" autoComplete="off" value={note} onChange={(e) => setNote(e.target.value)} placeholder={t("Optional")} maxLength={500} className="h-[34px] w-full min-w-0 bg-transparent text-[14px] outline-none placeholder:text-muted-foreground" />
              </span>
            </Line>
          </div>
          <div className="sticky bottom-0 z-10 flex items-center gap-1.5 border-t border-rule bg-sheet px-5 py-3.5">
            <span className="flex-1" />
            <button type="button" className="btn ghost" onClick={onClose}>
              {t("Close")}
            </button>
            <button type="submit" className="btn" disabled={!ready || busy}>
              {busy && <Spinner className="size-3.5" />}
              {t("Save")}
            </button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  )
}
