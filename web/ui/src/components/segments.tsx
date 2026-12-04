import { cn } from "@/lib/utils"

/** A few choices side by side, the pill sliding to the one picked (as Paid with does). */
export function Segments<T extends string>({ label, value, onChange, items }: { label: string; value: T; onChange: (v: T) => void; items: [T, string][] }) {
  const at = items.findIndex(([v]) => v === value)
  return (
    <span role="radiogroup" aria-label={label} className="relative grid w-fit auto-cols-fr grid-flow-col rounded-[9px] bg-wash p-0.5">
      <span
        aria-hidden
        className="absolute inset-y-0.5 left-0.5 rounded-[7px] bg-sheet shadow-[0_1px_2px_rgb(0_0_0/.14)] transition-transform duration-250 ease-[cubic-bezier(.32,.72,0,1)] motion-reduce:transition-none"
        style={{ width: `calc((100% - 4px) / ${items.length})`, transform: `translateX(${at * 100}%)` }}
      />
      {items.map(([v, text]) => (
        <button
          key={v}
          type="button"
          role="radio"
          aria-checked={value === v}
          onClick={() => onChange(v)}
          className={cn("relative h-7 rounded-[7px] px-3 text-[13px] whitespace-nowrap transition-colors duration-200", value === v ? "font-medium text-ink" : "text-ink-2 hover:text-ink")}
        >
          {text}
        </button>
      ))}
    </span>
  )
}
