import { toast } from "sonner"

import { api, type Entry } from "@/lib/api"
import { t, tn } from "@/lib/i18n"

// Entries leaving the ledger. One a subscription's renewal added takes that
// renewal with it, gone from the list (not charged after all; the subscription
// isn't due again); Undo brings both back.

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
