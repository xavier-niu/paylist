import { useState } from "react"

/**
 * The value, or while it's null the last one it was: what a window shows
 * as it closes (it animates away for a moment after what it showed is gone,
 * and should still show it, not go blank).
 */
export function useLast<T>(value: T | null | undefined): T | null {
  const [last, setLast] = useState<T | null>(value ?? null)
  if (value != null && value !== last) setLast(value)
  return value ?? last
}
