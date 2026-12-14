import { useEffect, useRef, useState } from "react"

interface TurnstileAPI {
  render: (el: HTMLElement, opts: Record<string, unknown>) => string
  reset: (id: string) => void
  remove: (id: string) => void
}

declare global {
  interface Window {
    turnstile?: TurnstileAPI
  }
}

let turnstileScript: Promise<TurnstileAPI> | null = null

/** Loads Cloudflare Turnstile's script, once. */
function loadTurnstile(): Promise<TurnstileAPI> {
  turnstileScript ??= new Promise((resolve, reject) => {
    const el = document.createElement("script")
    el.src = "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit"
    el.async = true
    el.onload = () => (window.turnstile ? resolve(window.turnstile) : reject(new Error("no turnstile")))
    el.onerror = () => {
      turnstileScript = null
      reject(new Error("turnstile didn't load"))
    }
    document.head.appendChild(el)
  })
  return turnstileScript
}

/**
 * Cloudflare Turnstile's "Verify you are human", drawn in ref's element when
 * the server has a site key; token is the passed check's, for one request.
 */
export function useTurnstile(siteKey: string, language: string) {
  const ref = useRef<HTMLDivElement>(null)
  const widget = useRef<{ api: TurnstileAPI; id: string } | null>(null)
  const [token, setToken] = useState("")
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    if (!siteKey) return
    let gone = false
    loadTurnstile()
      .then((ts) => {
        if (gone || !ref.current) return
        const id = ts.render(ref.current, {
          sitekey: siteKey,
          theme: document.documentElement.classList.contains("dark") ? "dark" : "light",
          language: language === "zh" ? "zh-cn" : "en",
          callback: (tok: string) => setToken(tok),
          "expired-callback": () => setToken(""),
          "error-callback": () => setToken(""),
        })
        widget.current = { api: ts, id }
      })
      .catch(() => !gone && setFailed(true))
    return () => {
      gone = true
      if (widget.current) widget.current.api.remove(widget.current.id)
      widget.current = null
      setToken("")
    }
  }, [siteKey, language])

  const reset = () => {
    setToken("")
    if (widget.current) widget.current.api.reset(widget.current.id)
  }
  return { ref, token, failed, reset }
}
