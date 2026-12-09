import { useState } from "react"
import { ChevronDownIcon, ChevronUpIcon, RepeatIcon } from "lucide-react"

import { SubscriptionPopup } from "@/components/subscription-dialogs"
import { dateLabel, money, type Subscription } from "@/lib/api"
import { t, tn } from "@/lib/i18n"
import { optionColor, useApp } from "@/lib/state"
import { whenLabel } from "@/lib/subscriptions"
import { cn } from "@/lib/utils"

// The card floating over the top of the pages (not Overview or Subscriptions) while
// renewals wait to be confirmed, taking no room from the page under it: the
// first few, each with its Confirm (for those who can write), and the way to
// the rest. It stays until they're confirmed or cancelled; folded, it's only
// their count, to see what it covers.

const SHOWN = 3

/** startFolded: only their count at first. */
export function RenewalBar({ due, startFolded = false }: { due: Subscription[]; startFolded?: boolean }) {
  const { canWrite, options } = useApp()
  const [renewing, setRenewing] = useState<Subscription | null>(null)
  const [folded, setFolded] = useState(startFolded)

  return (
    <>
      {due.length > 0 && (
        // No height of its own: held under the top bar as the page scrolls, the card over the page.
        <div className="pointer-events-none sticky top-(--bar) z-20 h-0">
          <section
            aria-label={t("Renewals to confirm")}
            className={cn(
              "pointer-events-auto absolute top-3 right-3 left-3 mx-auto rounded-[14px] border border-blue/25 bg-sheet shadow-[0_10px_30px_rgb(0_0_0/.16)] duration-300 animate-in fade-in-0 slide-in-from-top-2 motion-reduce:animate-none",
              folded ? "w-fit" : "max-w-[560px]",
            )}
          >
            <div className={cn("flex items-center gap-2 bg-blue-wash py-2 pr-1.5 pl-3.5", folded ? "rounded-[13px]" : "rounded-t-[13px]")}>
              <RepeatIcon className="size-4 shrink-0 text-blue" />
              <h2 className="min-w-0 flex-1 truncate text-[13.5px] font-semibold text-blue">{tn(due.length, "{n} renewal to confirm", "{n} renewals to confirm")}</h2>
              <button
                type="button"
                className="grid size-7 shrink-0 place-items-center rounded-md text-blue hover:bg-blue/10"
                aria-expanded={!folded}
                aria-label={folded ? t("Show them") : t("Fold it")}
                title={folded ? t("Show them") : t("Fold it")}
                onClick={() => setFolded(!folded)}
              >
                {folded ? <ChevronDownIcon className="size-4" /> : <ChevronUpIcon className="size-4" />}
              </button>
            </div>
            {!folded && (
              <div className="px-3.5 pt-1 pb-2">
                <ul className="grid gap-0.5">
                  {due.slice(0, SHOWN).map((s) => (
                    <li key={s.id} className="flex min-h-9 items-center gap-3 text-[13.5px]">
                      <span className="dot shrink-0" data-color={s.type ? optionColor(options, "type", s.type) : "gray"} />
                      <span className="min-w-0 truncate font-medium">{s.name}</span>
                      <span className="shrink-0 text-ink-2 tabular-nums" title={whenLabel(s.next_date)}>
                        {money(s.amount, s.currency)} · {dateLabel(s.next_date, { month: "short", day: "numeric" })}
                      </span>
                      {canWrite && (
                        <button type="button" className="pill dark ml-auto !h-7 shrink-0 !px-3 text-[13px]" onClick={() => setRenewing(s)}>
                          {t("Confirm")}
                        </button>
                      )}
                    </li>
                  ))}
                </ul>
                {due.length > SHOWN && (
                  <a href="#/overview/subscriptions" className="mt-0.5 ml-5 inline-block text-[13px] font-medium text-blue hover:underline">
                    {tn(due.length - SHOWN, "{n} more", "{n} more")}
                  </a>
                )}
              </div>
            )}
          </section>
        </div>
      )}
      <SubscriptionPopup sub={renewing} view="renew" onClose={() => setRenewing(null)} onDone={() => {}} />
    </>
  )
}
