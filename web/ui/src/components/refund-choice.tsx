import type { useConfirm } from "@/components/confirm"
import { Segments } from "@/components/segments"
import { t } from "@/lib/i18n"

/**
 * A subscription renewal's refund, in its refund form: whether the
 * subscription runs on (refund only, even all of it back) or ends with it
 * (refund and cancel: today, whatever came back, its planned renewals gone).
 * row and label are the form's classes for a line and its name. Saved with
 * refund and cancel, the form asks first, saying what that does
 * (askRefundCancel).
 */
export function RefundChoice({ cancel, onChange, row, label }: { cancel: boolean; onChange: (cancel: boolean) => void; row: string; label: string }) {
  return (
    <div className={row}>
      <span className={label}>{t("Subscription")}</span>
      <Segments
        label={t("Subscription")}
        value={cancel ? "cancel" : "only"}
        onChange={(v) => onChange(v === "cancel")}
        items={[
          ["only", t("Refund only")],
          ["cancel", t("Refund and cancel")],
        ]}
      />
    </div>
  )
}

/**
 * Refund and cancel, asked again as it's saved: what it does, and a warning
 * off it for one that runs until its next renewal and just won't renew
 * (cancelled when that renewal comes up, not refunded). run() once sure.
 */
export function askRefundCancel(ask: ReturnType<typeof useConfirm>[0], name: string, run: () => void) {
  ask({
    title: t("Refund and cancel {name}?", { name }),
    body: (
      <>
        <span className="block">{t("It ends today, and its planned renewals are removed.")}</span>
        <span className="mt-2.5 block font-medium text-ink">{t("Only if it stops now: one that runs until its next renewal and just won't renew is cancelled when that renewal comes up.")}</span>
      </>
    ),
    action: t("Refund and cancel"),
    dismiss: t("Go back"),
    run,
  })
}
