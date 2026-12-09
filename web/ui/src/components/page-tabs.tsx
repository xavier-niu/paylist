import type { ReactNode } from "react"

import { cn } from "@/lib/utils"

/**
 * A page's parts, below its title: links (each has its own address), the one
 * shown underlined, on a rule across the page. Whatever the part shown is
 * controlled by sits at the rule's right end.
 */
export function PageTabs({ label, tabs, current, children }: { label: string; tabs: { href: string; text: ReactNode; key: string }[]; current: string; children?: ReactNode }) {
  return (
    // Wide: the tabs, and the controls at the rule's right end. Phones: the controls below the rule.
    <div className="mt-3 grid grid-cols-1 items-end sm:grid-cols-[minmax(0,1fr)_auto] sm:gap-x-4">
      <nav aria-label={label} className="relative z-10 -mb-px flex min-w-0 gap-6 overflow-x-auto">
        {tabs.map((tab) => (
          <a
            key={tab.key}
            href={tab.href}
            aria-current={tab.key === current ? "page" : undefined}
            className={cn(
              "flex h-10 items-center gap-1.5 border-b-2 text-[14px] whitespace-nowrap transition-[color,border-color] duration-150",
              "rounded-t-[4px] outline-none focus-visible:ring-2 focus-visible:ring-ink/25",
              tab.key === current ? "border-ink font-semibold text-ink" : "border-transparent text-ink-2 hover:border-rule-2 hover:text-ink",
            )}
          >
            {tab.text}
          </a>
        ))}
      </nav>
      <div aria-hidden="true" className="col-span-full h-px bg-rule sm:row-start-2" />
      {children && <div className="mt-3 flex flex-wrap items-center gap-2 sm:col-start-2 sm:row-start-1 sm:mt-0 sm:pb-2">{children}</div>}
    </div>
  )
}
