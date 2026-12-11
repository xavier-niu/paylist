import { useCallback, useEffect, useRef, useState, type FormEvent, type ReactNode } from "react"
import { CalendarIcon, ChevronDownCircleIcon, CoinsIcon, CreditCardIcon, HashIcon, PencilIcon, PlusIcon, RepeatIcon, RotateCcwIcon, StickyNoteIcon, Trash2Icon, TypeIcon, Undo2Icon } from "lucide-react"
import { toast } from "sonner"

import { DatePicker } from "@/components/date-picker"
import { askRefundCancel, RefundChoice } from "@/components/refund-choice"
import { Segments } from "@/components/segments"
import { SubscriptionHistory } from "@/components/subscription-history"
import { parseAmount, settleAmount } from "@/lib/amount"
import { useConfirm } from "@/components/confirm"
import { ChoiceSelect, OptionSelect } from "@/components/option-select"
import { Checkbox } from "@/components/ui/checkbox"
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog"
import { Spinner } from "@/components/ui/spinner"
import { api, currencySymbol, dateLabel, money, monthName, today, type CycleUnit, type FxRate, type Entry, type LedgerRenewal, type Renewal, type Subscription } from "@/lib/api"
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

/** How a renewal is refunded: through its entry (the Refund form), or, paid from a balance, by itself; cancel, whether refund and cancel starts picked. */
export type Refunder = {
  refund: (of?: Entry, cancel?: boolean) => void
  refundBalance: (r: LedgerRenewal, cancel?: boolean) => void
}

/**
 * Whether ending it now is a refund: not due yet, and paid before. It stops
 * in the middle of what was paid for, so it ends by refunding its last
 * renewal, refund and cancel. Due, or never paid, it's a plain cancel.
 */
export const endsByRefund = (sub: Subscription) => sub.next_date > today() && !!sub.last_paid

/**
 * Cancelling a subscription, the same from everywhere (its forms, its rows).
 * Nothing is cancelled ahead: one that won't renew is cancelled when its
 * renewal comes to be confirmed, and ended the day it was due. Before then,
 * once paid, it's a refund: the refund form on its last renewal, refund and
 * cancel picked, which says what that does (and the form, once saved, ends
 * it). Otherwise it asks, and says so with Undo (resumed as it was, due on
 * the same day). done() once it's cancelled, and once it's resumed; closed()
 * once it's under way, for the form it was asked from.
 */
export function askCancel(ask: ReturnType<typeof useConfirm>[0], sub: Subscription, refund: Refunder, done: () => void, closed?: () => void) {
  if (endsByRefund(sub)) {
    closed?.()
    void refundLast(sub, refund, done)
    return
  }
  const due = sub.next_date <= today()
  ask({
    title: t("Cancel {name}?", { name: sub.name }),
    body: due ? undefined : t("It ends today."),
    action: t("Cancel subscription"),
    dismiss: t("Keep it"),
    run: async () => {
      if (await endSubscription(sub, due ? sub.next_date : today(), done)) closed?.()
    },
  })
}

/** Ended before it was due: the refund form on its last renewal, refund and cancel picked (none: it just ends today). */
async function refundLast(sub: Subscription, refund: Refunder, done: () => void) {
  try {
    const last = (await api.ledgerRenewals({ subscription: sub.id })).renewals.find((r) => !r.skipped && !r.extra_of)
    if (last) await refundRenewal(last, refund, true)
    else await endSubscription(sub, today(), done)
  } catch (e) {
    toast.error((e as Error).message)
  }
}

/** Ends it on that day; says so, with Undo (resumed as it was). Whether it did. */
async function endSubscription(sub: Subscription, on: string, done: () => void): Promise<boolean> {
  try {
    await api.updateSubscription(sub.id, { ended_on: on })
  } catch (e) {
    toast.error((e as Error).message)
    return false
  }
  toast.success(t("Cancelled {name}.", { name: sub.name }), {
    action: {
      label: t("Undo"),
      onClick: () => {
        api.updateSubscription(sub.id, { ended_on: "", next_date: sub.next_date }).then(done, (e) => toast.error((e as Error).message))
      },
    },
  })
  done()
  return true
}

/**
 * A paid renewal's refund: the Refund form on its entry; paid from a
 * balance, its own, back to the balance. Either asks, its subscription
 * running, whether to refund and cancel it or refund only (cancel: which
 * starts picked; refund only unless said).
 */
export async function refundRenewal(r: LedgerRenewal, { refund, refundBalance }: Refunder, cancel = false) {
  if (!r.entry_id) return refundBalance(r, cancel)
  if (!r.date) return
  const { entries } = await api.entries(r.date.slice(0, 7))
  const e = entries.find((x) => x.id === r.entry_id)
  if (e) refund(e, cancel)
}

/**
 * Resuming one cancelled, the same from everywhere (its form, its rows): it
 * renews next on that day; says so, with Undo (cancelled again, as it was).
 * done() once it's resumed, and once that's undone; closed() once it's
 * resumed, for the form it was asked from.
 */
export async function resumeSubscription(sub: Subscription, next: string, done: () => void, closed?: () => void) {
  try {
    await api.updateSubscription(sub.id, { ended_on: "", next_date: next })
  } catch (e) {
    toast.error((e as Error).message)
    return
  }
  toast.success(t("Resumed {name}.", { name: sub.name }), {
    action: {
      label: t("Undo"),
      onClick: () => {
        api.updateSubscription(sub.id, { ended_on: sub.ended_on, next_date: sub.next_date }).then(done, (e) => toast.error((e as Error).message))
      },
    },
  })
  done()
  closed?.()
}

/** Whether a paid renewal's row stands for its subscription, to cancel it or resume it from: its latest paid. */
export const latestPaid = (sub: Subscription, r: Pick<Renewal, "skipped" | "date" | "extra_of">) => !r.skipped && !r.extra_of && !!r.date && r.date === sub.last_paid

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
  const { ledger, options, reloadOptions, bumpTable, canWrite, refund, refundBalance } = useApp()
  const [ask, asking] = useConfirm()
  const [name, setName] = useState("")
  const [amount, setAmount] = useState("")
  const [cur, setCur] = useState(ledger.currency)
  const [every, setEvery] = useState("1")
  const [unit, setUnit] = useState<CycleUnit>("month")
  const [next, setNext] = useState("")
  // The day it started, kept; a new one's next renewal is worked out from it: a cycle on.
  const [started, setStarted] = useState("")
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
  const renewsNext = sub ? next : started && everyOk ? renewsNextFrom(started, everyN, unit) : ""
  const valid = name.trim() !== "" && Number.isFinite(n) && n >= 0 && Number.isInteger(everyN) && everyN >= 1 && everyN <= 366 && renewsNext !== ""
  // Required as well: its type, and what it's paid with (a card, or the balance).
  const ready = valid && type !== "" && (!inLedger || card !== "")
  const ended = !!sub?.ended_on
  const fields = () => ({ name: name.trim(), amount: n, currency: cur, every: everyN, unit, ...(sub ? { next_date: next } : {}), started_on: started, type, card, in_ledger: inLedger, note })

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
    askCancel(
      ask,
      sub,
      { refund, refundBalance },
      () => {
        void reloadOptions()
        bumpTable()
        onSaved()
      },
      onClose,
    )
  // Resumed, it renews next on the date in the form.
  const resume = () =>
    sub &&
    void resumeSubscription(
      sub,
      next,
      () => {
        void reloadOptions()
        bumpTable()
        onSaved()
      },
      onClose,
    )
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
  const anchor = !sub ? Number(started.slice(8, 10)) : next === sub.next_date && sub.anchor_day ? sub.anchor_day : Number(next.slice(8, 10))
  const following = renewsNext && valid ? nextRenewal(renewsNext, everyN, unit, anchor) : ""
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
              <input id="sub-name" autoFocus={!sub} value={name} onChange={(e) => setName(e.target.value)} maxLength={200} autoComplete="off" placeholder={t("Required")} className="h-[34px] w-full min-w-0 bg-transparent text-[14px] font-medium outline-none placeholder:font-normal placeholder:text-muted-foreground" />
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
              clearable={!!sub}
              placeholder={t("Not known")}
              className={cn("h-[34px] px-2 text-[14px]", box)}
            />
          </Line>
          {/* A new one renews a cycle on from when it started; an existing one's next renewal (a cancelled one's, when
              resumed) is put right here. */}
          {sub ? (
            <Line icon={<RepeatIcon />} label={t("Renews next")}>
              <DatePicker value={next} onChange={setNext} label={t("Renews next")} className={cn("h-[34px] px-2 text-[14px]", box)} />
            </Line>
          ) : (
            renewsNext && <Hint id="sub-next">{t("Renews next on {date}.", { date: dateLabel(renewsNext) })}</Hint>
          )}
          {following && (
            <Hint id="sub-following">
              {cycleLabel({ every: everyN, unit, next_date: renewsNext, anchor_day: anchor })} · {t("then {date}", { date: dateLabel(following) })}
            </Hint>
          )}
          {/* As the renewals': a card (each renewal an entry on it), or the balance at the end of the list (no entry). */}
          <Line icon={<CreditCardIcon />} label={t("Paid with")}>
            <OptionSelect
              kind="card"
              label={t("Paid with")}
              placeholder={t("Required")}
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
          <Line icon={<ChevronDownCircleIcon />} label={t("Type")}>
            <OptionSelect kind="type" label={t("Type")} placeholder={t("Required")} value={type} options={options.types} onChange={setType} className={box} />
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
                      {r.skipped ? t("Skipped") : r.extra_of ? (r.entry_id ? t("Extra") : t("Extra · Balance")) : r.entry_id ? t("Paid") : t("Paid · Balance")}
                    </span>
                    {!r.skipped && r.amount != null && (
                      <span className="flex items-baseline gap-2 tabular-nums">
                        {/* Part paid back: what it was before, struck through, as on the Subscriptions page. */}
                        {r.refunded ? (
                          <s className="text-[12px] text-muted-foreground">{money(r.amount + r.refunded, ledger.currency)}</s>
                        ) : (
                          r.orig_currency && r.orig_amount != null && <span className="text-[12px] text-muted-foreground">{money(r.orig_amount, r.orig_currency)}</span>
                        )}
                        {money(r.amount, ledger.currency)}
                      </span>
                    )}
                    {/* The latest renewal can be taken back (an extra cost is none). */}
                    {i === renewals.findIndex((x) => !x.extra_of) && canWrite && (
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
                  {endsByRefund(sub) ? t("Refund and end") : t("Cancel subscription")}
                </button>
              )}
            </>
          )}
          {canWrite && (
            <button type="submit" className="btn ml-auto" disabled={!ready || busy}>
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
  const { ledger, options, reloadOptions, bumpTable, refund, refundBalance } = useApp()
  const [ask, asking] = useConfirm()
  const open = !!sub
  const [date, setDate] = useState("")
  const [amount, setAmount] = useState("")
  const [inLedger, setInLedger] = useState(true)
  const [type, setType] = useState("")
  const [card, setCard] = useState("")
  // When the cycle it pays for started: the day it was due (paid early too), unless it really started another.
  const [start, setStart] = useState("")
  // Without a rate for its currency: what it came to in the ledger's, typed.
  const [inLedgerCur, setInLedgerCur] = useState("")
  const [busy, setBusy] = useState<"confirm" | null>(null)
  // An extra cost of the last cycle billed with it (calls past last cycle's allowance): the last cycle's renewal, and
  // what it came to, how it was paid, what for.
  const [last, setLast] = useState<LedgerRenewal | null>(null)
  const [withExtra, setWithExtra] = useState(false)
  const [extraAmount, setExtraAmount] = useState("")
  const [extraInLedger, setExtraInLedger] = useState(true)
  const [extraCard, setExtraCard] = useState("")
  const [extraNote, setExtraNote] = useState("")
  // The currencies paid in: the renewal's (the subscription's, unless another is picked), and the extra's (the last
  // renewal's); without a rate for the extra's, what it came to in the ledger's, typed.
  const [cur, setCur] = useState(ledger.currency)
  const [extraCur, setExtraCur] = useState(ledger.currency)
  const [extraInLedgerCur, setExtraInLedgerCur] = useState("")
  useEffect(() => {
    setLast(null)
    if (!sub?.last_paid) return
    let live = true
    api.ledgerRenewals({ subscription: sub.id }).then(
      ({ renewals }) => {
        if (!live) return
        const l = renewals.find((x) => !x.skipped && !x.extra_of) ?? null
        setLast(l)
        setExtraCur(l?.orig_currency || ledger.currency)
      },
      () => {},
    )
    return () => {
      live = false
    }
  }, [sub, ledger.currency])
  useEffect(() => {
    if (!sub) return
    setInLedgerCur("")
    setWithExtra(false)
    setExtraAmount("")
    setExtraNote("")
    setExtraInLedgerCur("")
    setCur(sub.currency)
    // Paid today. Early, its cycle still starts the day it was due; late, it starts today.
    setDate(today())
    setAmount(sub.amount.toFixed(2))
    setInLedger(sub.in_ledger)
    setType(sub.type)
    setCard(sub.card)
    setStart(sub.next_date < today() ? today() : sub.next_date)
  }, [sub])

  const foreign = cur !== ledger.currency
  const fx = useRate(open, cur, ledger.currency, date)
  const typed = parseAmount(amount)
  const noRate = foreign && !!fx?.error
  const n = !foreign ? typed : fx?.rate && Number.isFinite(typed) ? Math.round(typed * fx.rate.rate * 100) / 100 : noRate ? parseAmount(inLedgerCur) : NaN
  // What it costs from now on, in the subscription's currency, as the server takes it: paid in that (or, the
  // subscription in the ledger's, in any, converted); paid in another, its price stays.
  const price = !sub ? NaN : cur === sub.currency ? typed : sub.currency === ledger.currency ? n : sub.amount
  // The extra, converted at the renewal day's rate; without one, what it came to in the ledger's, typed.
  const extraForeign = extraCur !== ledger.currency
  const extraFx = useRate(open && withExtra, extraCur, ledger.currency, date)
  const extraTyped = parseAmount(extraAmount)
  const extraNoRate = extraForeign && !!extraFx?.error
  const extraN = !extraForeign
    ? extraTyped
    : extraFx?.rate && Number.isFinite(extraTyped)
      ? Math.round(extraTyped * extraFx.rate.rate * 100) / 100
      : extraNoRate
        ? parseAmount(extraInLedgerCur)
        : NaN
  const extraReady = !withExtra || (Number.isFinite(extraN) && extraN > 0 && (!extraForeign || (Number.isFinite(extraTyped) && extraTyped > 0)))
  // Where it goes: onto the last cycle's renewal, paid as that was (on a card, in the month it was paid); else its own.
  const extraOnto =
    !!last && extraInLedger === !!last.entry_id && (!extraInLedger || extraCard === last.card) && (extraForeign ? extraCur : "") === (last.orig_currency || "") && (!extraInLedger || last.date?.slice(0, 7) === date.slice(0, 7))
  // It renews next a cycle after its start: on the day it was due, as worked out; another day, on that day from then on.
  const moved = !!sub && start !== "" && start !== sub.next_date
  const anchor = moved ? Number(start.slice(8, 10)) : sub?.anchor_day
  const next = !sub || !start ? "" : moved ? nextRenewal(start, sub.every, sub.unit, anchor) : (sub.following ?? "")
  const ready = !!sub && Number.isFinite(n) && n >= 0 && date !== "" && next !== "" && next > sub.next_date && extraReady

  const finish = async () => {
    if (!sub) return
    setBusy("confirm")
    const lastWas = last
    try {
      const res = await api.renew(sub.id, {
        date,
        amount: n,
        ...(foreign ? { orig_amount: typed, orig_currency: cur } : {}),
        in_ledger: inLedger,
        type,
        card,
        ...(moved ? { cycle_start: start } : {}),
        ...(withExtra && last
          ? { extra: { amount: extraN, ...(extraForeign ? { orig_amount: extraTyped, orig_currency: extraCur } : {}), in_ledger: extraInLedger, ...(extraInLedger ? { card: extraCard } : {}), note: extraNote.trim() } }
          : {}),
      })
      const msg = t("Confirmed {name}; it renews next on {date}.", { name: sub.name, date: dateLabel(res.subscription.next_date) })
      toast.success(msg, {
        action: {
          label: t("Undo"),
          onClick: () => {
            // Its extra too: one of its own removed; one onto the last cycle's renewal, that put back as it was.
            const x = res.extra
            api
              .undoRenewal(sub.id, res.renewal.id)
              .then(async () => {
                if (!x) return
                if (x.id !== lastWas?.id) {
                  await api.undoRenewal(sub.id, x.id)
                  return
                }
                await api.updateRenewal(sub.id, lastWas.id, {
                  amount: lastWas.amount,
                  ...(lastWas.orig_currency ? { orig_amount: lastWas.orig_amount, orig_currency: lastWas.orig_currency } : {}),
                  note: lastWas.note ?? "",
                })
              })
              .then(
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

  // Not renewing at all: cancelled, as from anywhere (askCancel); either way it's no longer due.
  const cancelIt = () =>
    sub &&
    askCancel(
      ask,
      sub,
      { refund, refundBalance },
      () => {
        bumpTable()
        onDone()
      },
      onClose,
    )

  const note = sub ? shortMonthNote({ unit: sub.unit, anchor_day: anchor ?? 0 }, next) : ""
  return (
    <Sheet bare={bare} open={open} onClose={onClose} asking={asking}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          if (!ready || busy) return
          // Last cycle's extra as an entry of its own (on a card, a month on): asked first, saying where it goes.
          if (withExtra && last && extraInLedger && !extraOnto) {
            ask({
              title: t("Add last cycle's extra cost as a new entry?"),
              body: t("It's part of the cycle that renewed on {date}, but it goes into Spending as a new entry on {day}, the day it was paid. Change or remove it there, or from its row on the Subscriptions page.", {
                date: dateLabel(last.date ?? last.due_date),
                day: dateLabel(date),
              }),
              action: t("Confirm"),
              dismiss: t("Go back"),
              tone: "default",
              run: finish,
            })
            return
          }
          void finish()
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
          <Line icon={<RepeatIcon />} label={t("Cycle starts")}>
            <DatePicker value={start} onChange={setStart} label={t("Cycle starts")} className={cn("h-[34px] px-2 text-[14px]", box)} />
          </Line>
          {next && (
            <Hint id="renew-next" tone={next <= (sub?.next_date ?? "") ? "red" : undefined}>
              {next <= (sub?.next_date ?? "") ? t("It renews next after {date}, the renewal confirmed: pick a later start.", { date: dateLabel(sub!.next_date) }) : t("Renews next on {date}.", { date: dateLabel(next) })}
              {note && " " + note}
            </Hint>
          )}
          <Line icon={<HashIcon />} label={t("Amount")} htmlFor="renew-amount">
            <span className={cn("flex items-center gap-1.5 px-2", box)}>
              <span className="text-muted-foreground">{currencySymbol(cur)}</span>
              <input id="renew-amount" autoFocus inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} onBlur={() => setAmount(settleAmount)} placeholder="0.00" className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
              <Sum text={amount} />
            </span>
          </Line>
          <Line icon={<CoinsIcon />} label={t("Currency")}>
            <ChoiceSelect
              id="renew-currency"
              value={cur}
              choices={[...new Set([sub?.currency ?? ledger.currency, ledger.currency, ...CURRENCIES])]}
              onChange={setCur}
              label={t("Currency")}
              className={cn("h-[34px] w-fit cursor-pointer px-2 text-left text-[14px]", box)}
            />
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
          {sub && Number.isFinite(price) && Math.round(price * 100) !== Math.round(sub.amount * 100) && <Hint>{t("It costs this from now on.")}</Hint>}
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
          {/* Billed with it: what the last cycle came to beyond itself, recorded as that cycle's. */}
          {last && (
            <div className={row}>
              <span />
              <label className="flex cursor-pointer items-center gap-2 px-1 py-1.5 text-[13.5px]">
                <Checkbox
                  checked={withExtra}
                  onCheckedChange={(c) => {
                    setWithExtra(!!c)
                    // Paid as this renewal is, until said otherwise.
                    if (c) {
                      setExtraInLedger(inLedger)
                      setExtraCard(card)
                    }
                  }}
                />
                {t("Extra cost from last cycle")}
              </label>
            </div>
          )}
          {last && withExtra && (
            <>
              <Line icon={<PlusIcon />} label={t("Extra cost")} htmlFor="renew-extra-amount">
                <span className={cn("flex items-center gap-1.5 px-2", box)}>
                  <span className="text-muted-foreground">{currencySymbol(extraCur)}</span>
                  <input id="renew-extra-amount" autoFocus inputMode="decimal" value={extraAmount} onChange={(e) => setExtraAmount(e.target.value)} onBlur={() => setExtraAmount(settleAmount)} placeholder="0.00" className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
                  <Sum text={extraAmount} />
                </span>
              </Line>
              <Line icon={<CoinsIcon />} label={t("Currency")}>
                <ChoiceSelect
                  id="renew-extra-currency"
                  value={extraCur}
                  choices={[...new Set([ledger.currency, ...(last.orig_currency ? [last.orig_currency] : []), ...(cur !== ledger.currency ? [cur] : []), ...CURRENCIES])]}
                  onChange={setExtraCur}
                  label={t("Currency")}
                  className={cn("h-[34px] w-fit cursor-pointer px-2 text-left text-[14px]", box)}
                />
              </Line>
              {extraForeign && (
                <Hint id="renew-extra-converted" tone={extraFx?.error ? "red" : undefined}>
                  {!extraFx
                    ? t("Getting the rate…")
                    : extraFx.error
                      ? extraFx.error
                      : (Number.isFinite(extraN) ? "≈ " + money(extraN, ledger.currency) + " · " : "") + t("1 {from} = {rate} {to}", { from: extraCur, rate: String(+extraFx.rate!.rate.toPrecision(6)), to: ledger.currency })}
                </Hint>
              )}
              {extraNoRate && (
                <Line icon={<HashIcon />} label={t("In {currency}", { currency: ledger.currency })} htmlFor="renew-extra-ledger-amount">
                  <span className={cn("flex items-center gap-1.5 px-2", box)}>
                    <span className="text-muted-foreground">{currencySymbol(ledger.currency)}</span>
                    <input id="renew-extra-ledger-amount" inputMode="decimal" value={extraInLedgerCur} onChange={(e) => setExtraInLedgerCur(e.target.value)} onBlur={() => setExtraInLedgerCur(settleAmount)} placeholder={t("What it came to")} className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
                    <Sum text={extraInLedgerCur} />
                  </span>
                </Line>
              )}
              <Line icon={<CreditCardIcon />} label={t("Paid with")}>
                <OptionSelect
                  kind="card"
                  label={t("Paid with")}
                  placeholder={t("Empty")}
                  value={extraInLedger ? extraCard : ""}
                  options={options.cards}
                  onChange={(v) => {
                    setExtraCard(v)
                    setExtraInLedger(true)
                  }}
                  extra={{ label: t("Balance"), picked: !extraInLedger, onPick: () => setExtraInLedger(false) }}
                  className={box}
                />
              </Line>
              <Line icon={<StickyNoteIcon />} label={t("Note")} htmlFor="renew-extra-note">
                <span className={cn("flex items-center px-2", box)}>
                  <input id="renew-extra-note" autoComplete="off" value={extraNote} onChange={(e) => setExtraNote(e.target.value)} placeholder={t("Optional")} maxLength={500} className="h-[34px] w-full min-w-0 bg-transparent text-[14px] outline-none placeholder:text-muted-foreground" />
                </span>
              </Line>
            </>
          )}
        </div>
        <div className="sticky bottom-0 z-10 flex flex-wrap items-center gap-1.5 border-t border-rule bg-sheet px-5 py-3.5">
          <button type="button" className="btn ghost !text-red" onClick={cancelIt} disabled={!!busy}>
            {sub && endsByRefund(sub) ? t("Refund and end") : t("Cancel subscription")}
          </button>
          {/* Together at the right, on a line of their own when the footer wraps (a phone). */}
          <span className="ml-auto flex items-center gap-1.5">
            <button type="button" className="btn ghost" onClick={onClose}>
              {t("Close")}
            </button>
            <button type="submit" className="btn" disabled={!ready || !!busy}>
              {busy === "confirm" && <Spinner className="size-3.5" />}
              {t("Confirm")}
            </button>
          </span>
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
export function RenewalEditDialog({
  renewal,
  sub,
  onClose,
  onSaved,
  onExtra,
}: {
  renewal: LedgerRenewal | null
  sub?: Subscription
  onClose: () => void
  onSaved: (r: LedgerRenewal) => void
  /** Asked to add an extra cost to it (the form for that opens in this one's place). */
  onExtra?: (r: LedgerRenewal) => void
}) {
  const { ledger, bumpTable, options, refund, refundBalance } = useApp()
  const shown = useLast(renewal)
  const [date, setDate] = useState("")
  // What it came to, in the currency it was paid in (the ledger's, unless another); without a rate for that, what it
  // came to in the ledger's, typed.
  const [amount, setAmount] = useState("")
  const [cur, setCur] = useState(ledger.currency)
  const [inLedgerCur, setInLedgerCur] = useState("")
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
    const paidIn = renewal.orig_currency && renewal.orig_amount != null
    setCur(paidIn ? renewal.orig_currency! : ledger.currency)
    setAmount((paidIn ? renewal.orig_amount : renewal.amount)?.toFixed(2) ?? "")
    setInLedgerCur(renewal.amount != null ? renewal.amount.toFixed(2) : "")
    setNote(renewal.note ?? "")
    setAhead("this")
    setInLedger(!!renewal.entry_id)
    setCard(renewal.entry_id ? renewal.card : (sub?.card ?? ""))
    setType(renewal.type)
    // One paid from a balance offers its subscription's card, should it go on one.
  }, [renewal, ledger.currency])

  const r = shown
  const typed = parseAmount(amount)
  const foreign = cur !== ledger.currency
  // As it was (the same amount, currency and day): what it came to in the ledger's, kept; else converted at the day's rate.
  const kept = !!r && foreign && cur === r.orig_currency && date === (r.date ?? r.due_date) && r.orig_amount != null && Math.round(typed * 100) === Math.round(r.orig_amount * 100)
  const fx = useRate(!!renewal && foreign && !kept, cur, ledger.currency, date)
  const noRate = foreign && !kept && !!fx?.error
  const n = !foreign ? typed : kept ? (r?.amount ?? NaN) : fx?.rate && Number.isFinite(typed) ? Math.round(typed * fx.rate.rate * 100) / 100 : noRate ? parseAmount(inLedgerCur) : NaN
  const o = typed
  const ready = !!r && date !== "" && Number.isFinite(n) && n >= 0 && Number.isFinite(typed) && typed >= 0
  // What the renewals after would cost, in the subscription's currency, when it's running and that differs from its amount now.
  // (Not one refunded in part: what's left of it isn't what the next will cost.)
  const next = !r || !sub || sub.ended_on || r.refunded || r.extra_of ? NaN : cur === sub.currency ? o : sub.currency === ledger.currency ? n : NaN
  const offerAhead = !!sub && Number.isFinite(next) && next >= 0 && Math.round(next * 100) !== Math.round(sub.amount * 100)
  const save = async (e: FormEvent) => {
    e.preventDefault()
    if (!r || !ready || busy) return
    setBusy(true)
    try {
      const saved = await api.updateRenewal(r.subscription_id, r.id, {
        date,
        amount: n,
        // In another currency, what it was in that; back in the ledger's, none.
        ...(foreign ? { orig_amount: typed, orig_currency: cur } : r.orig_currency ? { orig_currency: "" } : {}),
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
              <PencilIcon aria-hidden="true" className="size-4" /> {r?.extra_of ? t("Change extra cost") : t("Change renewal")}
            </DialogTitle>
            <div className="mt-2 text-[17px] font-semibold">{r?.name}</div>
            <DialogDescription className="mt-0.5 text-[13px] text-ink-2">{r && t("Due {date}", { date: dateLabel(r.due_date) })}</DialogDescription>
          </div>
          <div className="grid gap-0.5 px-7 pt-3 pb-5">
            <Line icon={<CalendarIcon />} label={t("Paid on")}>
              <DatePicker value={date} onChange={setDate} label={t("Paid on")} className={cn("h-[34px] px-2 text-[14px]", box)} />
            </Line>
            <Line icon={<HashIcon />} label={t("Amount")} htmlFor="renewal-amount">
              <span className={cn("flex items-center gap-1.5 px-2", box)}>
                <span className="text-muted-foreground">{currencySymbol(cur)}</span>
                <input id="renewal-amount" name="amount" autoComplete="off" autoFocus inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} onBlur={() => setAmount(settleAmount)} placeholder="0.00" className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
                <Sum text={amount} />
              </span>
            </Line>
            <Line icon={<CoinsIcon />} label={t("Currency")}>
              <ChoiceSelect
                id="renewal-currency"
                value={cur}
                choices={[...new Set([ledger.currency, ...(r?.orig_currency ? [r.orig_currency] : []), ...(sub && sub.currency !== ledger.currency ? [sub.currency] : []), ...CURRENCIES])]}
                onChange={setCur}
                label={t("Currency")}
                className={cn("h-[34px] w-fit cursor-pointer px-2 text-left text-[14px]", box)}
              />
            </Line>
            {foreign && (
              <Hint id="renewal-converted" tone={fx?.error && !kept ? "red" : undefined}>
                {kept
                  ? "≈ " + money(n, ledger.currency)
                  : !fx
                    ? t("Getting the rate…")
                    : fx.error
                      ? fx.error
                      : (Number.isFinite(n) ? "≈ " + money(n, ledger.currency) + " · " : "") + t("1 {from} = {rate} {to}", { from: cur, rate: String(+fx.rate!.rate.toPrecision(6)), to: ledger.currency })}
              </Hint>
            )}
            {noRate && (
              <Line icon={<HashIcon />} label={t("In {currency}", { currency: ledger.currency })} htmlFor="renewal-ledger-amount">
                <span className={cn("flex items-center gap-1.5 px-2", box)}>
                  <span className="text-muted-foreground">{currencySymbol(ledger.currency)}</span>
                  <input id="renewal-ledger-amount" inputMode="decimal" value={inLedgerCur} onChange={(e) => setInLedgerCur(e.target.value)} onBlur={() => setInLedgerCur(settleAmount)} placeholder={t("What it came to")} className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
                  <Sum text={inLedgerCur} />
                </span>
              </Line>
            )}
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
          {/* Its own history: confirmed, put right, part refunded, extra costs. */}
          {r && sub && <SubscriptionHistory sub={sub} due={r.due_date} stamp={`${r.id} ${r.amount} ${r.date} ${r.note} ${r.entry_id}`} />}
          <div className="sticky bottom-0 z-10 flex flex-wrap items-center gap-1.5 border-t border-rule bg-sheet px-5 py-3.5">
            {/* An extra cost, paid another way than its renewal: removed, its entry with it. */}
            {renewal?.extra_of && (
              <button
                type="button"
                className="btn ghost !text-red"
                disabled={busy}
                onClick={() => {
                  const x = renewal
                  api.undoRenewal(x.subscription_id, x.id).then(
                    () => {
                      toast.success(t("Removed the extra cost."))
                      bumpTable()
                      onClose()
                    },
                    (e) => toast.error((e as Error).message),
                  )
                }}
              >
                <Trash2Icon /> {t("Remove")}
              </button>
            )}
            {/* What it came to beyond itself, this cycle: onto it, or an entry of its own. */}
            {renewal && !renewal.extra_of && onExtra && (
              <button type="button" className="btn ghost" onClick={() => onExtra(renewal)}>
                <PlusIcon /> {t("Extra cost")}
              </button>
            )}
            {/* What came back of it: part comes off it; all of the latest cancels its subscription. */}
            {renewal && !renewal.skipped && (
              <button
                type="button"
                className="btn ghost"
                onClick={() => {
                  const x = renewal
                  onClose()
                  void refundRenewal(x, { refund, refundBalance }).catch((e) => toast.error((e as Error).message))
                }}
              >
                <Undo2Icon /> {t("Refund")}
              </button>
            )}
            {/* Cancelled: resumed from here (when it would renew next is still to come). */}
            {renewal && sub && latestPaid(sub, renewal) && !!sub.ended_on && sub.next_date >= today() && (
              <button type="button" className="btn ghost" onClick={() => void resumeSubscription(sub, sub.next_date, bumpTable, onClose)}>
                <RotateCcwIcon /> {t("Resume")}
              </button>
            )}
            {/* Together at the right, on a line of their own when the footer wraps (a phone). */}
            <span className="ml-auto flex items-center gap-1.5">
              <button type="button" className="btn ghost" onClick={onClose}>
                {t("Close")}
              </button>
              <button type="submit" className="btn" disabled={!ready || busy}>
                {busy && <Spinner className="size-3.5" />}
                {t("Save")}
              </button>
            </span>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/**
 * An extra cost of a paid renewal: what it came to beyond itself in the cycle
 * it paid for (a phone plan's calls past its allowance). Paid as the renewal
 * was (from a balance; or on its card, in the month it was paid), it's added
 * onto it, and its entry; paid another way, or on a card in a later month,
 * it's an entry of its own, on its day. Either way the subscription's amount, and when it
 * renews next, stay as they are.
 */
export function RenewalExtraDialog({ renewal, onClose }: { renewal: LedgerRenewal | null; onClose: () => void }) {
  const { ledger, bumpTable, options } = useApp()
  const r = useLast(renewal)
  const [amount, setAmount] = useState("")
  const [inLedger, setInLedger] = useState(true)
  const [card, setCard] = useState("")
  const [date, setDate] = useState(today())
  const [note, setNote] = useState("")
  // In the renewal's currency, unless it was another; without a rate for it, what it came to in the ledger's, typed.
  const [cur, setCur] = useState(ledger.currency)
  const [inLedgerCur, setInLedgerCur] = useState("")
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (!renewal) return
    setAmount("")
    setInLedger(!!renewal.entry_id)
    setCard(renewal.card)
    setDate(today())
    setNote("")
    setCur(renewal.orig_currency || ledger.currency)
    setInLedgerCur("")
  }, [renewal, ledger.currency])

  // Paid as the renewal was, and in its currency: onto it. Another way: an entry of its own, which has its day.
  const sameWay = !!r && inLedger === !!r.entry_id && (!inLedger || card === r.card) && (cur === ledger.currency ? "" : cur) === (r.orig_currency || "")
  // On a card, in the renewal's month too: one paid in another keeps its entry there, and this is an entry of its own.
  const otherMonth = sameWay && inLedger && !!r?.date && r.date.slice(0, 7) !== date.slice(0, 7)
  const same = sameWay && !otherMonth
  const foreign = cur !== ledger.currency
  // Onto the renewal, at the rate of the day it was paid; of its own, of the day the extra was.
  const fx = useRate(!!renewal, cur, ledger.currency, same ? (r?.date ?? date) : date)
  const typed = parseAmount(amount)
  const noRate = foreign && !!fx?.error
  const n = !foreign ? typed : fx?.rate && Number.isFinite(typed) ? Math.round(typed * fx.rate.rate * 100) / 100 : noRate ? parseAmount(inLedgerCur) : NaN
  const ready = !!r && Number.isFinite(n) && n > 0 && date !== "" && (!foreign || (Number.isFinite(typed) && typed > 0))
  const save = async (e: FormEvent) => {
    e.preventDefault()
    if (!r || !ready || busy) return
    setBusy(true)
    try {
      await api.addRenewalExtra(r.subscription_id, r.id, {
        amount: n,
        ...(foreign ? { orig_amount: typed, orig_currency: cur } : {}),
        in_ledger: inLedger,
        ...(inLedger ? { card } : {}),
        date,
        note: note.trim(),
      })
      toast.success(t("Added an extra cost of {amount} to {name}.", { amount: foreign ? money(typed, cur) : money(n, ledger.currency), name: r.name }))
      bumpTable()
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
              <PlusIcon aria-hidden="true" className="size-4" /> {t("Extra cost")}
            </DialogTitle>
            <div className="mt-2 text-[17px] font-semibold">{r?.name}</div>
            <DialogDescription className="mt-0.5 text-[13px] text-ink-2">
              {r && r.amount != null && t("Paid {amount} on {date}", { amount: money(r.amount, ledger.currency), date: dateLabel(r.date ?? r.due_date) })}
            </DialogDescription>
          </div>
          <div className="grid gap-0.5 px-7 pt-3 pb-5">
            {/* Paid with it, on its renewal (in the same month, on a card); else an entry of its own, on this day. */}
            <Line icon={<CalendarIcon />} label={t("Paid on")}>
              <DatePicker value={date} onChange={setDate} label={t("Paid on")} className={cn("h-[34px] px-2 text-[14px]", box)} />
            </Line>
            <Line icon={<HashIcon />} label={t("Amount")} htmlFor="extra-amount">
              <span className={cn("flex items-center gap-1.5 px-2", box)}>
                <span className="text-muted-foreground">{currencySymbol(cur)}</span>
                <input id="extra-amount" name="amount" autoComplete="off" autoFocus inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} onBlur={() => setAmount(settleAmount)} placeholder="0.00" className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
                <Sum text={amount} />
              </span>
            </Line>
            <Line icon={<CoinsIcon />} label={t("Currency")}>
              <ChoiceSelect
                id="extra-currency"
                value={cur}
                choices={[...new Set([ledger.currency, ...(r?.orig_currency ? [r.orig_currency] : []), ...CURRENCIES])]}
                onChange={setCur}
                label={t("Currency")}
                className={cn("h-[34px] w-fit cursor-pointer px-2 text-left text-[14px]", box)}
              />
            </Line>
            {foreign && (
              <Hint id="extra-converted" tone={fx?.error ? "red" : undefined}>
                {!fx
                  ? t("Getting the rate…")
                  : fx.error
                    ? fx.error
                    : (Number.isFinite(n) ? "≈ " + money(n, ledger.currency) + " · " : "") + t("1 {from} = {rate} {to}", { from: cur, rate: String(+fx.rate!.rate.toPrecision(6)), to: ledger.currency })}
              </Hint>
            )}
            {noRate && (
              <Line icon={<HashIcon />} label={t("In {currency}", { currency: ledger.currency })} htmlFor="extra-ledger-amount">
                <span className={cn("flex items-center gap-1.5 px-2", box)}>
                  <span className="text-muted-foreground">{currencySymbol(ledger.currency)}</span>
                  <input id="extra-ledger-amount" inputMode="decimal" value={inLedgerCur} onChange={(e) => setInLedgerCur(e.target.value)} onBlur={() => setInLedgerCur(settleAmount)} placeholder={t("What it came to")} className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
                  <Sum text={inLedgerCur} />
                </span>
              </Line>
            )}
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
            {otherMonth && <Hint id="extra-own">{t("Its renewal was paid in {month}: this is a new entry in Spending.", { month: monthName(r!.date!.slice(0, 7)) })}</Hint>}
            <Line icon={<StickyNoteIcon />} label={t("Note")} htmlFor="extra-note">
              <span className={cn("flex items-center px-2", box)}>
                <input id="extra-note" name="note" autoComplete="off" value={note} onChange={(e) => setNote(e.target.value)} placeholder={t("Optional")} maxLength={500} className="h-[34px] w-full min-w-0 bg-transparent text-[14px] outline-none placeholder:text-muted-foreground" />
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
              {t("Add")}
            </button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/**
 * The refund of a renewal paid from a balance: back to that balance, so
 * nothing in the ledger, as paying it was. Part of it comes off it; all of
 * it removes it, and, when it was its subscription's latest, cancels the
 * subscription. Undo puts it back as it was.
 */
/** cancel: refund and cancel starts picked, rather than refund only (for a renewal, its subscription running). */
export function BalanceRefundDialog({ renewal, onClose, cancel = false }: { renewal: LedgerRenewal | null; onClose: () => void; cancel?: boolean }) {
  const { ledger, bumpTable } = useApp()
  const r = useLast(renewal)
  const [amount, setAmount] = useState("")
  // A renewal (not an extra cost) whose subscription runs: refund and cancel, or refund only.
  const [choosing, setChoosing] = useState(false)
  const [endIt, setEndIt] = useState(false)
  // Refund and cancel is asked again before it's saved.
  const [ask, asking] = useConfirm()
  const [busy, setBusy] = useState(false)
  // In what it was paid in: its own currency, when it was another than the ledger's.
  const cur = r?.orig_currency || ledger.currency
  const total = r ? (r.orig_currency ? (r.orig_amount ?? 0) : (r.amount ?? 0)) : 0
  useEffect(() => {
    if (!renewal) return
    setAmount(((renewal.orig_currency ? renewal.orig_amount : renewal.amount) ?? 0).toFixed(2))
    setChoosing(false)
    setEndIt(cancel)
    let live = true
    api.subscriptions().then(
      (list) => {
        const sub = list.subscriptions.find((x) => x.id === renewal.subscription_id)
        if (live) setChoosing(!renewal.extra_of && !!sub && !sub.ended_on)
      },
      () => {},
    )
    return () => {
      live = false
    }
  }, [renewal])

  const n = parseAmount(amount)
  const all = Number.isFinite(n) && Math.round(n * 100) === Math.round(total * 100)
  const ready = !!r && Number.isFinite(n) && n > 0 && Math.round(n * 100) <= Math.round(total * 100)
  const save = async (e?: FormEvent, sure = false) => {
    e?.preventDefault()
    if (!r || !ready || busy) return
    if (choosing && endIt && !sure) return askRefundCancel(ask, r.name, () => void save(undefined, true))
    setBusy(true)
    try {
      const was = r
      const res = await api.refundBalanceRenewal(was.subscription_id, was.id, all ? undefined : n, choosing ? endIt : undefined)
      if (res.removed) {
        toast.success(res.cancelled ? t("Refunded {name}: it's cancelled.", { name: was.name }) : t("Refunded {amount} of {name}.", { amount: money(total, cur), name: was.name }), {
          action: {
            label: t("Undo"),
            onClick: () => {
              api.restoreRenewal(was.subscription_id, was.id).then(bumpTable, (err) => toast.error((err as Error).message))
            },
          },
        })
      } else if (res.reduced) {
        const ended = res.cancelled
        toast.success(
          ended
            ? t("Refunded {amount} of {name}: it's cancelled.", { amount: money(n, cur), name: was.name })
            : t("Refunded {amount} of {name}: it's {left} now.", { amount: money(n, cur), name: was.name, left: money(res.reduced.amount ?? 0, ledger.currency) }),
          {
            action: {
              label: t("Undo"),
              // The amount back, and the subscription resumed as it was, when the refund ended it.
              onClick: () => {
                api
                  .updateRenewal(was.subscription_id, was.id, { amount: was.amount ?? 0, ...(was.orig_currency ? { orig_amount: was.orig_amount, orig_currency: was.orig_currency } : {}) })
                  .then(() => ended && api.updateSubscription(ended.id, { ended_on: "", next_date: ended.next_date }))
                  .then(bumpTable, (err) => toast.error((err as Error).message))
              },
            },
          },
        )
      }
      bumpTable()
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
        {asking}
        <form onSubmit={save} className="min-w-0">
          <div className="px-7 pt-6 pb-1">
            <DialogTitle className="flex items-center gap-2 text-[13px] font-normal text-ink-2">
              <Undo2Icon aria-hidden="true" className="size-4" /> {t("Refund")}
            </DialogTitle>
            <div className="mt-2 text-[17px] font-semibold">{r?.name}</div>
            <DialogDescription className="mt-0.5 text-[13px] text-ink-2">
              {r && t("Paid {amount} on {date}", { amount: money(total, cur), date: dateLabel(r.date ?? r.due_date) }) + " · " + t("Balance")}
            </DialogDescription>
          </div>
          <div className="grid gap-0.5 px-7 pt-3 pb-5">
            <Line icon={<Undo2Icon />} label={t("Refund")} htmlFor="balance-refund">
              <span className={cn("flex items-center gap-1.5 px-2", box)}>
                <span className="text-muted-foreground">{currencySymbol(cur)}</span>
                <input id="balance-refund" name="amount" autoComplete="off" autoFocus inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} onBlur={() => setAmount(settleAmount)} placeholder="0.00" className="h-[34px] w-full min-w-0 bg-transparent text-[14px] tabular-nums outline-none placeholder:text-muted-foreground" />
                <Sum text={amount} />
              </span>
            </Line>
            {choosing && <RefundChoice cancel={endIt} onChange={setEndIt} row={row} label={labelCls} />}
          </div>
          <div className="sticky bottom-0 z-10 flex items-center gap-1.5 border-t border-rule bg-sheet px-5 py-3.5">
            <span className="ml-auto flex items-center gap-1.5">
              <button type="button" className="btn ghost" onClick={onClose}>
                {t("Close")}
              </button>
              <button type="submit" className="btn" disabled={!ready || busy}>
                {busy && <Spinner className="size-3.5" />}
                {choosing && endIt ? t("Refund and cancel") : !all ? t("Refund part") : t("Refund")}
              </button>
            </span>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  )
}
