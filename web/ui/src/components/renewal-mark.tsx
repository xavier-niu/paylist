import { RepeatIcon } from "lucide-react"

import type { Entry } from "@/lib/api"
import { t } from "@/lib/i18n"
import { cn } from "@/lib/utils"

/** An extra cost of a subscription's renewal, in a row: a word, not the renewal's mark. */
export function ExtraBadge({ title, className }: { title?: string; className?: string }) {
  return (
    <span title={title} className={cn("inline-flex h-[18px] shrink-0 items-center rounded-[5px] bg-wash px-1.5 text-[11.5px] leading-none font-medium text-ink-2", className)}>
      {t("Extra")}
    </span>
  )
}

/** Beside an entry's name, when a subscription's renewal added it: which one, on hover. An extra cost of one says so in a word. */
export function RenewalMark({ entry, className }: { entry: Entry; className?: string }) {
  if (!entry.subscription) return null
  if (entry.subscription.extra) return <ExtraBadge title={t("An extra cost of {name}", { name: entry.subscription.name })} className={className} />
  const said = t("From a renewal of {name}", { name: entry.subscription.name })
  return (
    <span title={said} className={cn("inline-grid shrink-0 place-items-center text-ink-2", className)}>
      <RepeatIcon className="size-3.5" aria-hidden />
      <span className="sr-only">{said}</span>
    </span>
  )
}
