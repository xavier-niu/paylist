import { useState } from "react"
import { toast } from "sonner"

import type { useConfirm } from "@/components/confirm"
import { Checkbox } from "@/components/ui/checkbox"
import { api, type Entry } from "@/lib/api"
import { t, tn } from "@/lib/i18n"

// Entries leaving the ledger (deleted, or refunded in full), some of which
// a subscription's renewal added: asked whether to take those renewals
// back too (the subscription due again, as if never confirmed) or to leave
// them recorded, the entry alone gone. Only a subscription's latest renewal
// can be taken back; taking it back deletes its entry with it.

/**
 * The choice for entries about to leave the ledger: how many a renewal
 * added (none: nothing to ask), what to show in the question, and, once
 * it's answered, taking back the renewals ticked: the ids of the entries
 * gone with them.
 */
export function renewalChoice(list: Entry[]) {
  const linked = list.filter((e) => e.subscription)
  const back = linked.filter((e) => e.subscription!.latest)
  const kept = linked.filter((e) => !e.subscription!.latest)
  // The choice, as it stands when the action is pressed: taking them back unless unticked.
  const choice = { takeBack: back.length > 0 }
  return {
    linked: linked.length,
    extra: linked.length > 0 ? <RenewalChoice back={back} kept={kept} onChange={(v) => (choice.takeBack = v)} /> : undefined,
    takeBack: async () => {
      const undone = new Set<number>()
      if (!choice.takeBack) return undone
      // Each taken back with its entry; one that can't be (since overtaken) is left to the rest.
      for (const e of back) {
        try {
          await api.undoRenewal(e.subscription!.id, e.subscription!.renewal_id)
          undone.add(e.id)
        } catch (err) {
          toast.error((err as Error).message)
        }
      }
      return undone
    },
  }
}

/**
 * Says these entries were deleted, with Undo: they come back as they were
 * (their id, their history, the renewal that added one), then restored()
 * (the table reloaded, say).
 */
export function toastDeleted(list: Entry[], restored: () => void) {
  if (list.length === 0) return
  toast.success(list.length === 1 ? t("Deleted {name}.", { name: list[0].name }) : tn(list.length, "Deleted {n} entry.", "Deleted {n} entries."), {
    action: {
      label: t("Undo"),
      onClick: () => {
        api.restoreEntries(list.map((e) => e.id)).then(restored, (err) => toast.error((err as Error).message))
      },
    },
  })
}

/**
 * Asks to delete these entries (with ask, from useConfirm); done once
 * they're deleted, with whether renewals were taken back. Those deleted
 * (not taken back with a renewal) can be brought back with Undo, then
 * restored() is called.
 */
export function askDeleteEntries(ask: ReturnType<typeof useConfirm>[0], list: Entry[], done: (tookBack: boolean) => void, restored: () => void) {
  const r = renewalChoice(list)
  ask({
    title: tn(list.length, "Delete this entry?", "Delete {n} entries?"),
    body: r.linked === 0 ? undefined : tn(r.linked, "It was added by confirming a subscription's renewal.", "{n} of them were added by confirming a subscription's renewal."),
    extra: r.extra,
    action: t("Delete"),
    run: async () => {
      try {
        const undone = await r.takeBack()
        const rest = list.filter((e) => !undone.has(e.id))
        if (rest.length > 0) await api.deleteEntries(rest.map((e) => e.id))
        toastDeleted(rest, restored)
        if (undone.size > 0) toast.success(tn(undone.size, "Deleted, and took back the renewal: it's to be confirmed again.", "Deleted, and took back {n} renewals: they're to be confirmed again."))
        done(undone.size > 0)
      } catch (err) {
        toast.error((err as Error).message)
      }
    },
  })
}

function RenewalChoice({ back, kept, onChange }: { back: Entry[]; kept: Entry[]; onChange: (takeBack: boolean) => void }) {
  const [on, setOn] = useState(true)
  const names = (l: Entry[]) => [...new Set(l.map((e) => e.subscription!.name))].join(", ")
  return (
    <div className="grid gap-2 text-[13.5px]">
      {back.length > 0 && (
        <label className="flex cursor-pointer items-start gap-2.5 rounded-[10px] bg-wash px-3 py-2.5">
          <Checkbox
            checked={on}
            onCheckedChange={(v) => {
              setOn(v === true)
              onChange(v === true)
            }}
            className="mt-0.5"
          />
          <span className="grid gap-0.5">
            <span className="font-medium">{tn(back.length, "Also take back the renewal of {names}", "Also take back the renewals of {names}", { names: names(back) })}</span>
            <span className="text-[12.5px] text-ink-2">
              {on ? t("It'll be due again, to be confirmed when it's paid.") : t("Left as it is: the renewal stays recorded as paid, without its entry.")}
            </span>
          </span>
        </label>
      )}
      {kept.length > 0 && (
        <p className="text-[12.5px] text-ink-2">
          {t("The renewal of {names} stays recorded as paid: only a subscription's latest renewal can be taken back.", { names: names(kept) })}
        </p>
      )}
    </div>
  )
}
