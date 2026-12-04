import { RepeatIcon } from "lucide-react"

import type { Entry } from "@/lib/api"
import { t } from "@/lib/i18n"
import { cn } from "@/lib/utils"

/** Beside an entry's name, when a subscription's renewal added it: which one, on hover. */
export function RenewalMark({ entry, className }: { entry: Entry; className?: string }) {
  if (!entry.subscription) return null
  const said = t("From a renewal of {name}", { name: entry.subscription.name })
  return (
    <span title={said} className={cn("inline-grid shrink-0 place-items-center text-ink-2", className)}>
      <RepeatIcon className="size-3.5" aria-hidden />
      <span className="sr-only">{said}</span>
    </span>
  )
}
