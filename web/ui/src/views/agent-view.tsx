import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type FormEvent, type KeyboardEvent } from "react"
import { ArrowUpIcon, CheckIcon, ChevronDownIcon, ChevronRightIcon, FileTextIcon, HistoryIcon, LinkIcon, LockIcon, MessageSquareIcon, PaperclipIcon, Share2Icon, SparklesIcon, SquareIcon, SquarePenIcon, Trash2Icon, UploadIcon, UsersIcon, XIcon } from "lucide-react"
import { toast } from "sonner"

import { useConfirm } from "@/components/confirm"
import { PageHeader } from "@/components/month-picker"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Loading, Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import * as runs from "@/lib/agent-runs"
import { api, ApiError, type AgentEvent, type ChatMessage, type ChatSummary, type SavedModel, type SharedChat, type ToolCall, type ToolResult } from "@/lib/api"
import { ACCEPT, isImage, readAttachments, sizeLabel, type Attachment } from "@/lib/attachments"
import { renderMarkdown } from "@/lib/markdown"
import { modelLabel, PRESETS } from "@/lib/presets"
import { useApp } from "@/lib/state"
import { cn } from "@/lib/utils"
import { locale, t, tParts } from "@/lib/i18n"

type Item =
  | { kind: "user"; text: string; files?: Attachment[] }
  | { kind: "assistant"; text: string }
  | { kind: "tool"; call: ToolCall; result?: ToolResult }
  | { kind: "notice"; text: string }
  | { kind: "error"; text: string }

const TOOLS: Record<string, [running: string, done: string]> = {
  list_entries: ["looking up entries", "looked up entries"],
  add_entries: ["adding entries", "added entries"],
  update_entry: ["changing an entry", "changed an entry"],
  delete_entries: ["deleting entries", "deleted entries"],
  list_options: ["reading the types and cards", "read the types and cards"],
  manage_option: ["changing a type or card", "changed a type or card"],
  get_stats: ["reading the statistics", "read the statistics"],
  list_months: ["reading the months", "read the months"],
  suggest_entries: ["looking up names used before", "looked up names used before"],
  refund: ["recording a refund", "recorded a refund"],
  get_profile: ["reading the profile", "read the profile"],
}

const SUGGESTIONS = () => [
  t("Add lunch 35 and a metro ride 4.50 today, paid by card"),
  t("How much did I spend on food this month?"),
  t("Compare this month with last month, type by type"),
  t("What were my three biggest expenses this month?"),
  t("At this rate, what will I spend this month?"),
]

/** Saved messages as the items the page shows. */
function toItems(msgs: ChatMessage[]): Item[] {
  const items: Item[] = []
  const tools = new Map<string, Extract<Item, { kind: "tool" }>>()
  for (const m of msgs) {
    if (m.role === "user") items.push({ kind: "user", text: m.text ?? "", files: m.attachments })
    else if (m.role === "assistant") {
      if (m.text) items.push({ kind: "assistant", text: m.text })
      for (const c of m.tool_calls ?? []) {
        const it = { kind: "tool" as const, call: c }
        tools.set(c.id, it)
        items.push(it)
      }
    } else if (m.role === "tool") {
      for (const r of m.results ?? []) {
        const it = tools.get(r.id)
        if (it) it.result = r
      }
    }
  }
  return items
}

const reducedMotion = () => typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches

/**
 * Text as it streams, let out at a steady pace rather than in the bursts it
 * arrives in: a share of what's waiting each frame, so it never falls far
 * behind. Text that isn't streaming (finished, or loaded) shows whole.
 */
function useSmoothText(text: string, live: boolean): string {
  const [shown, setShown] = useState(live && !reducedMotion() ? 0 : text.length)
  const at = useRef(shown)
  // Once let out smoothly, it finishes so when the stream ends, rather than jumping to the end.
  const smooth = useRef(live)
  if (live) smooth.current = true
  useEffect(() => {
    if (!smooth.current || reducedMotion()) {
      at.current = text.length
      setShown(text.length)
      return
    }
    let frame = 0
    const tick = () => {
      const goal = text.length
      if (at.current >= goal) return
      let next = Math.min(goal, at.current + Math.max(1, Math.ceil((goal - at.current) / 10)))
      // Never between the halves of an emoji.
      const c = text.charCodeAt(next - 1)
      if (c >= 0xd800 && c <= 0xdbff && next < goal) next++
      at.current = next
      setShown(next)
      frame = requestAnimationFrame(tick)
    }
    frame = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(frame)
  }, [text, live])
  return text.slice(0, shown)
}

/** The cursor, put inside the reply's last block, right after its last word. */
function withCaret(html: string): string {
  const caret = '<span class="stream-caret" aria-hidden="true"></span>'
  const m = html.match(/((?:<\/[a-z0-9]+>\s*)+)$/i)
  return m ? html.slice(0, m.index) + caret + m[1] : html + caret
}

/** A reply of the agent's: let out smoothly while it streams, with the cursor after it. */
function Reply({ text, streaming }: { text: string; streaming: boolean }) {
  const shown = useSmoothText(text, streaming)
  const html = useMemo(() => {
    const h = renderMarkdown(shown)
    return streaming ? withCaret(h) : h
  }, [shown, streaming])
  return <div className="prose-chat text-[14.5px]" dangerouslySetInnerHTML={{ __html: html }} />
}

/** A tool call the agent made, as a small pill; open it for what went in and came back. */
function ToolLine({ call, result }: { call: ToolCall; result?: ToolResult }) {
  const [open, setOpen] = useState(false)
  const [running, done] = TOOLS[call.name]?.map((s) => t(s)) ?? [t("running {tool}", { tool: call.name }), t("ran {tool}", { tool: call.name })]
  const failed = result?.is_error
  let pretty = result?.content ?? ""
  try {
    pretty = JSON.stringify(JSON.parse(pretty), null, 2)
  } catch {
    /* plain text */
  }
  return (
    <div className="msg-in min-w-0">
      <button type="button" onClick={() => setOpen((o) => !o)} aria-expanded={open} className={cn("pill soft !h-7 max-w-full !px-3 text-[13px]", failed && "!text-red")}>
        {!result ? <Spinner className="size-3.5" /> : failed ? <XIcon className="badge-pop !size-3.5" /> : <CheckIcon className="badge-pop !size-3.5" />}
        <span className={cn("truncate", !result && "shimmer-text")}>{!result ? running : failed ? t("{step}: failed", { step: done }) : done}</span>
        <ChevronRightIcon className={cn("!size-3.5 text-ink-2 transition-transform", open && "rotate-90")} />
      </button>
      {open && (
        <div className="mt-2 grid gap-2 rounded-[14px] bg-side p-3 text-[12px] shadow-[inset_0_0_0_1px_var(--rule)]">
          <div className="text-ink-2">
            {tParts("{tool} through MCP", { tool: <code className="font-mono">{call.name}</code> })}
          </div>
          <div>
            <div className="label mb-1">{t("Sent")}</div>
            <pre className="max-h-48 overflow-auto font-mono text-[11.5px] leading-relaxed">{JSON.stringify(call.input ?? {}, null, 2)}</pre>
          </div>
          {result && (
            <div>
              <div className="label mb-1">{t("Returned")}</div>
              <pre className="max-h-64 overflow-auto font-mono text-[11.5px] leading-relaxed">{pretty}</pre>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

/** A conversation's messages: the user's, the agent's replies (the last let out as it streams while running), and its tool calls. */
function ChatItems({ items, running }: { items: Item[]; running: boolean }) {
  return (
    <>
      {items.map((it, i) => {
        switch (it.kind) {
          case "user":
            return (
              <div key={i} className="msg-in grid justify-items-end gap-1.5">
                {it.files && it.files.length > 0 && (
                  <div className="flex max-w-[85%] flex-wrap justify-end gap-1.5">
                    {it.files.map((f, j) =>
                      isImage(f) ? (
                        <img key={j} src={`data:${f.type};base64,${f.data}`} alt={f.name} title={f.name} className="max-h-44 max-w-60 rounded-[12px] object-cover shadow-[0_0_0_1px_var(--rule)]" />
                      ) : (
                        <span key={j} className="flex h-10 max-w-60 items-center gap-2 rounded-[12px] bg-sheet px-3 text-[13px] shadow-[inset_0_0_0_1px_var(--rule-2)]" title={f.name}>
                          <FileTextIcon className="size-4 shrink-0 text-ink-2" />
                          <span className="truncate">{f.name}</span>
                        </span>
                      ),
                    )}
                  </div>
                )}
                {it.text && <div className="max-w-[85%] rounded-[18px] bg-wash px-4 py-2.5 text-[14.5px] whitespace-pre-wrap">{it.text}</div>}
              </div>
            )
          case "assistant":
            return <Reply key={i} text={it.text} streaming={running && i === items.length - 1} />
          case "tool":
            return <ToolLine key={i} call={it.call} result={it.result} />
          case "notice":
            return (
              <p key={i} className="text-[13px] text-ink-2">
                {it.text}
              </p>
            )
          case "error":
            return (
              <p key={i} role="alert" className="rounded-[12px] bg-red-wash px-3.5 py-2.5 text-[13.5px] text-red">
                {it.text}
              </p>
            )
        }
      })}
    </>
  )
}

/** The model a conversation goes on with: the saved models, the default marked. */
function ModelPicker({ current, label, onPick }: { current: SavedModel; label: string; onPick: (id: string) => void }) {
  const { model } = useApp()
  const [open, setOpen] = useState(false)
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button type="button" className="pill soft !h-7 max-w-[60%] gap-1 !px-3 text-[12.5px] text-ink-2" aria-label={t("Model for this conversation")} title={modelLabel(current)}>
          <span className="truncate">{label}</span>
          <ChevronDownIcon className="size-3.5 shrink-0" />
        </button>
      </PopoverTrigger>
      <PopoverContent data-sheet align="start" side="top" sideOffset={8} className="w-80 gap-0 rounded-[14px] border border-rule-2 p-1.5 shadow-[0_16px_48px_rgb(0_0_0/.18)] ring-0">
        <div data-list className="max-h-80 overflow-y-auto" role="listbox" aria-label={t("Model for this conversation")}>
          {model.models.map((m) => (
            <button
              key={m.id}
              type="button"
              role="option"
              aria-selected={m.id === current.id}
              onClick={() => {
                onPick(m.id)
                setOpen(false)
              }}
              className={cn("flex w-full items-center gap-2 rounded-[10px] px-2.5 py-2 text-left hover:bg-wash", m.id === current.id && "bg-wash")}
            >
              <CheckIcon className={cn("size-3.5 shrink-0", m.id !== current.id && "invisible")} />
              <span className="grid min-w-0 flex-1">
                <span className="truncate text-[14px]">{modelLabel(m)}</span>
                <span className="truncate text-[12px] text-ink-2">{[t(PRESETS[m.preset]?.label ?? m.preset), m.model].filter(Boolean).join(" · ")}</span>
              </span>
              {m.id === model.default && <span className="shrink-0 text-[12px] text-muted-foreground">{t("Default")}</span>}
            </button>
          ))}
        </div>
        <a href="#/settings" onClick={() => setOpen(false)} className="mt-1 block border-t border-rule px-2.5 pt-2 pb-1 text-[13px] text-ink-2 hover:text-ink">
          {t("Manage models")}
        </a>
      </PopoverContent>
    </Popover>
  )
}

export function AgentView({ chatId }: { chatId: string }) {
  const { model } = useApp()
  const [chats, setChats] = useState<ChatSummary[]>([])
  const [items, setItems] = useState<Item[]>([])
  const [loading, setLoading] = useState(false)
  // The model picked for this conversation ("" for the default).
  const [picked, setPicked] = useState("")
  const current = model.models.find((m) => m.id === picked) ?? model.models.find((m) => m.id === model.default)
  const [running, setRunning] = useState(false)
  const [input, setInput] = useState("")
  // Files waiting to go with the next message; dragging some over the page shows where to drop them.
  const [files, setFiles] = useState<(Attachment & { size: number; key: string })[]>([])
  const [dragging, setDragging] = useState(false)
  const dragDepth = useRef(0)
  const pickerRef = useRef<HTMLInputElement>(null)
  const abortRef = useRef<AbortController | null>(null)
  const currentRef = useRef(chatId) // the conversation the page shows
  const scrollRef = useRef<HTMLDivElement>(null)
  const stickRef = useRef(true)
  const inputRef = useRef<HTMLTextAreaElement>(null)
  const [ask, confirmEl] = useConfirm()

  const loadChats = useCallback(() => {
    api
      .chats()
      .then((l) => {
        setChats(l)
        runs.sync(l)
      })
      .catch(() => {})
  }, [])
  useEffect(loadChats, [loadChats])

  // Leaving the page only stops following the turn: it runs on, on the server.
  useEffect(
    () => () => {
      abortRef.current?.abort()
      runs.setViewing("")
    },
    [],
  )

  // A turn's events, as it starts or as it's followed again.
  const apply = (ev: AgentEvent) => {
    switch (ev.type) {
      case "chat":
        if (currentRef.current !== ev.id) {
          currentRef.current = ev.id
          history.replaceState(null, "", `#/agent/${ev.id}`)
        }
        runs.setViewing(ev.id)
        runs.setLastChat(ev.id)
        runs.started(ev.id, ev.title)
        loadChats()
        break
      case "text":
        setItems((l) => {
          const last = l[l.length - 1]
          if (last?.kind === "assistant") return [...l.slice(0, -1), { ...last, text: last.text + ev.text }]
          return [...l, { kind: "assistant", text: ev.text }]
        })
        break
      case "tool_call":
        setItems((l) => [...l, { kind: "tool", call: ev.call }])
        break
      case "tool_result":
        setItems((l) => l.map((it) => (it.kind === "tool" && it.call.id === ev.result.id ? { ...it, result: ev.result } : it)))
        break
      case "notice":
        setItems((l) => [...l, { kind: "notice", text: ev.text }])
        break
      case "stopped":
        setItems((l) => [...l, { kind: "notice", text: t("Stopped.") }])
        break
      case "error":
        setItems((l) => [...l, { kind: "error", text: t(ev.error) }])
        break
    }
  }

  // The stream broke (the network, or a proxy) while the turn may run on: show the conversation as saved, and follow the turn again from its start. A few tries, then the error shows.
  const rejoin = async (id: string, tries: number) => {
    if (tries >= 3 || currentRef.current !== id) return false
    try {
      const c = await api.chat(id)
      if (currentRef.current !== id) return true
      if (c.running) {
        setItems(toItems(c.messages.slice(0, c.turn_start)))
        void follow(id, tries + 1)
      } else {
        setItems(toItems(c.messages))
        setRunning(false)
        runs.ended(id)
        loadChats()
      }
      return true
    } catch {
      return false
    }
  }

  // Follows the turn underway in a conversation opened mid-turn; when it ends, the saved conversation replaces what was pieced together.
  const follow = async (id: string, tries = 0) => {
    const ctrl = new AbortController()
    abortRef.current = ctrl
    setRunning(true)
    runs.started(id, chats.find((c) => c.id === id)?.title ?? "")
    let rejoined = false
    try {
      await api.chatStream(id, apply, ctrl.signal)
    } catch (e) {
      if (!ctrl.signal.aborted && !(e instanceof ApiError) && (rejoined = await rejoin(id, tries))) return
      if (!ctrl.signal.aborted) setItems((l) => [...l, { kind: "error", text: (e as Error).message }])
    } finally {
      if (abortRef.current === ctrl) abortRef.current = null
      // Aborted: the page went, or another conversation was opened; the turn runs on. Rejoined: the new follow goes on.
      if (!ctrl.signal.aborted && !rejoined) {
        setRunning(false)
        runs.ended(id)
        loadChats()
        api
          .chat(id)
          .then((c) => currentRef.current === id && setItems(toItems(c.messages)))
          .catch(() => {})
      }
    }
  }

  // Open the conversation in the address (or a new one): if a turn is underway in it, follow it from its start.
  useEffect(() => {
    runs.setViewing(chatId)
    runs.setLastChat(chatId)
    if (chatId === currentRef.current && (items.length > 0 || !chatId)) return
    currentRef.current = chatId
    abortRef.current?.abort()
    abortRef.current = null
    setRunning(false)
    setItems([])
    setPicked("")
    if (!chatId) return
    setLoading(true)
    api
      .chat(chatId)
      .then((c) => {
        if (currentRef.current !== chatId) return
        setPicked(c.chat.model ?? "")
        if (c.running) {
          setItems(toItems(c.messages.slice(0, c.turn_start)))
          void follow(chatId)
        } else {
          setItems(toItems(c.messages))
        }
      })
      .catch((e) => {
        toast.error((e as Error).message)
        runs.setLastChat("")
        location.hash = "#/agent"
      })
      .finally(() => setLoading(false))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [chatId])

  // Follow the reply as it grows (chunk by chunk, and as it's let out), unless the reader scrolled up.
  const contentRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const el = scrollRef.current
    const inner = contentRef.current
    if (!el || !inner) return
    const follow = () => {
      if (stickRef.current) el.scrollTop = el.scrollHeight
    }
    follow()
    const ro = new ResizeObserver(follow)
    ro.observe(inner)
    return () => ro.disconnect()
  }, [])

  const attach = async (list: FileList | File[] | null) => {
    if (!list || list.length === 0) return
    const { ok, errors } = await readAttachments([...list], files.map((f) => f.size))
    errors.forEach((e) => toast.error(e))
    if (ok.length) setFiles((l) => [...l, ...ok.map((f) => ({ ...f, key: `${f.name}-${f.size}-${Math.random()}` }))])
    inputRef.current?.focus()
  }

  // Dropping files anywhere on the page attaches them.
  const hasFiles = (e: DragEvent) => [...e.dataTransfer.types].includes("Files")
  const drag = {
    onDragEnter: (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      dragDepth.current++
      setDragging(true)
    },
    onDragOver: (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      e.dataTransfer.dropEffect = "copy"
    },
    onDragLeave: (e: DragEvent) => {
      if (!hasFiles(e)) return
      dragDepth.current = Math.max(0, dragDepth.current - 1)
      if (dragDepth.current === 0) setDragging(false)
    },
    onDrop: (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      dragDepth.current = 0
      setDragging(false)
      void attach(e.dataTransfer.files)
    },
  }

  const send = async (text: string, withFiles = files) => {
    text = text.trim()
    if ((!text && withFiles.length === 0) || running) return
    const attachments = withFiles.map(({ name, type, data }) => ({ name, type, data }))
    setInput("")
    setFiles([])
    stickRef.current = true
    setItems((l) => [...l, { kind: "user", text, files: attachments }])
    setRunning(true)
    const ctrl = new AbortController()
    abortRef.current = ctrl
    let rejoined = false
    try {
      await api.agentTurn({ chat_id: currentRef.current || undefined, model: current?.id, message: text, attachments: attachments.length ? attachments : undefined }, apply, ctrl.signal)
    } catch (e) {
      // Aborted: the page left, and the turn runs on without it. Broken mid-turn: follow it again.
      if (!ctrl.signal.aborted && !(e instanceof ApiError) && currentRef.current && (rejoined = await rejoin(currentRef.current, 0))) return
      if (!ctrl.signal.aborted) {
        const msg = (e as Error).message
        setItems((l) => [...l, { kind: "error", text: e instanceof ApiError && e.status === 401 && !current ? t("Choose a model in Settings first.") : msg }])
      }
    } finally {
      if (abortRef.current === ctrl) abortRef.current = null
      // Aborted: the page went, or another conversation was opened; the turn runs on. Rejoined: followed again.
      if (!ctrl.signal.aborted && !rejoined) {
        setRunning(false)
        // What it may have changed is reloaded where the app hears the turn ended.
        if (currentRef.current) runs.ended(currentRef.current)
        loadChats()
        inputRef.current?.focus()
      }
    }
  }

  // Stop asks the server: leaving the page doesn't stop a turn.
  const stop = () => {
    if (currentRef.current) void api.stopChat(currentRef.current).catch((e) => toast.error((e as Error).message))
    else abortRef.current?.abort()
  }

  const submit = (e: FormEvent) => {
    e.preventDefault()
    void send(input)
  }
  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      void send(input)
    }
  }

  const newChat = () => {
    abortRef.current?.abort()
    abortRef.current = null
    setRunning(false)
    currentRef.current = ""
    setPicked("")
    runs.setViewing("")
    runs.setLastChat("")
    setItems([])
    location.hash = "#/agent"
    inputRef.current?.focus()
  }

  const removeChat = (c: ChatSummary) =>
    ask({
      title: t("Delete “{name}”?", { name: c.title }),
      body: t("The conversation is deleted. What it changed in your ledger stays."),
      action: t("Delete"),
      run: async () => {
        await api.deleteChat(c.id).catch((e) => toast.error((e as Error).message))
        if (c.id === currentRef.current) newChat()
        loadChats()
      },
    })

  const providerLabel = current ? (current.kind === "fake" && !current.name ? t("Demo model") : current.name || current.model || t(PRESETS[current.preset]?.label ?? "") || current.kind) : ""
  const last = items[items.length - 1]
  const thinking = running && (!last || last.kind === "user" || (last.kind === "tool" && !!last.result))
  const active = currentRef.current || chatId
  const empty = !loading && items.length === 0
  const activeChat = active ? chats.find((c) => c.id === active) : undefined

  return (
    <div className="relative mx-auto flex h-[calc(100dvh-var(--bar,0px))] w-full max-w-[1200px] flex-col px-4 pt-5 sm:px-8" {...drag}>
      {dragging && (
        <div className="pointer-events-none absolute inset-3 z-20 grid place-items-center rounded-[20px] border-2 border-dashed border-ink/40 bg-paper/85 backdrop-blur-[2px]">
          <span className="grid justify-items-center gap-2 text-[14px] font-medium">
            <UploadIcon className="size-6" />
            {t("Drop to attach")}
          </span>
        </div>
      )}
      <PageHeader title={t("Agent")}>
        {activeChat && <ShareChat chat={activeChat} onChange={loadChats} />}
        <Popover>
          <PopoverTrigger asChild>
            <button type="button" className="pill">
              <HistoryIcon /> {t("History")}
            </button>
          </PopoverTrigger>
          <PopoverContent data-sheet align="end" sideOffset={8} className="w-80 gap-0 rounded-[14px] border border-rule-2 p-1.5 shadow-[0_16px_48px_rgb(0_0_0/.18)] ring-0">
            {chats.length === 0 && <p className="px-2.5 py-2 text-[13.5px] text-ink-2">{t("No conversations yet.")}</p>}
            <div data-list className="max-h-96 overflow-y-auto">
              {chats.map((c) => (
                <div key={c.id} className="group relative">
                  <a href={`#/agent/${c.id}`} className={cn("block rounded-[10px] py-2 pr-9 pl-2.5 hover:bg-wash", c.id === active && "bg-wash")} title={c.title}>
                    <span className="flex items-center gap-1.5">
                      <span className="truncate text-[14px]">{c.title}</span>
                      {c.share_id && <UsersIcon className="size-3 shrink-0 text-ink-2" aria-label={t("Shared")} />}
                      {c.running && <Spinner className="size-3 shrink-0 text-ink-2" aria-label={t("Working")} />}
                    </span>
                    <span className="block text-[12px] text-ink-2">{new Date(c.updated_at).toLocaleDateString(locale(), { day: "numeric", month: "short" })}</span>
                  </a>
                  <button type="button" aria-label={t("Delete {name}", { name: c.title })} onClick={() => removeChat(c)} className="absolute top-1/2 right-2 hidden -translate-y-1/2 rounded-md p-1.5 text-ink-2 group-hover:block hover:text-red focus-visible:block">
                    <Trash2Icon className="size-3.5" />
                  </button>
                </div>
              ))}
            </div>
          </PopoverContent>
        </Popover>
        <button type="button" className="pill" onClick={newChat}>
          <SquarePenIcon /> {t("New chat")}
        </button>
      </PageHeader>

      <div
        ref={scrollRef}
        onScroll={(e) => {
          const el = e.currentTarget
          stickRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 60
        }}
        className="min-h-0 flex-1 overflow-y-auto"
      >
        <div ref={contentRef} className="mx-auto grid max-w-[760px] grid-cols-[minmax(0,1fr)] gap-4 py-6">
          {loading && (
            // A conversation's shape: a question on the right, an answer's lines on the left.
            <Loading className="grid gap-4">
              <Skeleton className="ml-auto h-10 w-2/5 rounded-[18px]" />
              <span className="grid gap-2.5">
                <Skeleton className="w-4/5" />
                <Skeleton className="w-3/5" />
                <Skeleton className="w-2/3" />
              </span>
              <Skeleton className="h-7 w-44 rounded-full" />
            </Loading>
          )}
          {empty && (
            <div className="grid justify-items-center pt-[12vh] text-center">
              <span className="grid size-12 place-items-center rounded-[14px] bg-sheet shadow-[inset_0_0_0_1px_var(--rule-2)]">
                <SparklesIcon className="size-5" />
              </span>
              <h2 className="mt-4 text-[15px] font-semibold">{t("Ask about your spending, or tell me what to write down")}</h2>
              {!current && (
                <a href="#/settings" className="mt-1.5 text-[13px] text-ink-2 underline underline-offset-3 hover:text-ink">
                  {t("Choose a model in Settings")}
                </a>
              )}
            </div>
          )}
          <ChatItems items={items} running={running} />
          {thinking && (
            <p className="msg-in flex items-center gap-2 text-[13.5px]" role="status">
              <span className="stream-caret !ml-0" aria-hidden="true" />
              <span className="shimmer-text">{t("Working")}</span>
            </p>
          )}
        </div>
      </div>

      <form onSubmit={submit} className="mx-auto w-full max-w-[760px] pt-2 pb-4">
        {empty && current && (
          <div className="mb-3 flex flex-wrap gap-2">
            {SUGGESTIONS().map((s) => (
              <button key={s} type="button" className="pill !h-8 text-[13.5px]" onClick={() => void send(s, [])} disabled={running}>
                {s}
              </button>
            ))}
          </div>
        )}
        <div className="rounded-[16px] bg-sheet p-2 shadow-[inset_0_0_0_1px_var(--rule-2)] focus-within:shadow-[inset_0_0_0_1.5px_var(--ink)]">
          {files.length > 0 && (
            <ul className="flex flex-wrap gap-2 px-1.5 pt-1.5 pb-1" aria-label={t("Attached files")}>
              {files.map((f) => (
                <li key={f.key} className="group relative">
                  {isImage(f) ? (
                    <img src={`data:${f.type};base64,${f.data}`} alt={f.name} title={f.name} className="size-14 rounded-[10px] object-cover shadow-[0_0_0_1px_var(--rule)]" />
                  ) : (
                    <span className="flex h-14 w-48 items-center gap-2.5 rounded-[10px] bg-side px-3 shadow-[inset_0_0_0_1px_var(--rule)]" title={f.name}>
                      <FileTextIcon className="size-5 shrink-0 text-ink-2" />
                      <span className="grid min-w-0">
                        <span className="truncate text-[13px] font-medium">{f.name}</span>
                        <span className="text-[11.5px] text-ink-2 uppercase">
                          {f.name.includes(".") ? f.name.split(".").pop() : f.type.split("/").pop()} · {sizeLabel(f.size)}
                        </span>
                      </span>
                    </span>
                  )}
                  <button
                    type="button"
                    aria-label={t("Remove {name}", { name: f.name })}
                    onClick={() => setFiles((l) => l.filter((x) => x.key !== f.key))}
                    className="absolute -top-1.5 -right-1.5 grid size-5 place-items-center rounded-full bg-ink text-paper opacity-0 shadow-sm group-hover:opacity-100 focus-visible:opacity-100 max-md:opacity-100"
                  >
                    <XIcon className="size-3" />
                  </button>
                </li>
              ))}
            </ul>
          )}
          <textarea
            onPaste={(e) => {
              if (e.clipboardData.files.length > 0) {
                e.preventDefault()
                void attach(e.clipboardData.files)
              }
            }}
            ref={inputRef}
            id="agent-message"
            value={input}
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={onKey}
            rows={1}
            placeholder={current ? t("Ask anything, or tell me what to add…") : t("Choose a model in Settings first")}
            aria-label={t("Message")}
            maxLength={8000}
            className="max-h-40 min-h-10 w-full resize-none bg-transparent px-2.5 py-2 text-[14.5px] outline-none placeholder:text-muted-foreground [field-sizing:content]"
            autoFocus
          />
          <div className="flex items-center gap-1.5 px-1">
            <button type="button" aria-label={t("Attach files")} title={t("Attach files")} onClick={() => pickerRef.current?.click()} className="grid size-7 place-items-center rounded-full text-ink-2 hover:bg-wash hover:text-ink">
              <PaperclipIcon className="size-4" />
            </button>
            <input
              ref={pickerRef}
              type="file"
              multiple
              accept={ACCEPT}
              className="hidden"
              onChange={(e) => {
                void attach(e.target.files)
                e.target.value = ""
              }}
            />
            {current ? (
              <ModelPicker current={current} label={providerLabel} onPick={setPicked} />
            ) : (
              <a href="#/settings" className="pill soft !h-7 max-w-[60%] !px-3 text-[12.5px] text-ink-2">
                <span className="truncate">{t("No model")}</span>
              </a>
            )}
            <span className="flex-1" />
            {running ? (
              <button type="button" aria-label={t("Stop")} title={t("Stop")} onClick={stop} className="grid size-8 place-items-center rounded-full bg-ink text-paper">
                <SquareIcon className="size-3 fill-current" />
              </button>
            ) : (
              <button type="submit" aria-label={t("Send")} disabled={(!input.trim() && files.length === 0) || !current} className="grid size-8 place-items-center rounded-full bg-ink text-paper disabled:opacity-25">
                <ArrowUpIcon className="size-4" />
              </button>
            )}
          </div>
        </div>
      </form>
      {confirmEl}
    </div>
  )
}

/** The address that opens a shared conversation, for the members of its ledger. */
const shareLink = (share: string) => `${location.origin}${location.pathname}#/agent/shared/${share}`

/**
 * Share, for the conversation open: shares it with the people in the ledger
 * open, to read through a link, and copies the link; once shared, the link
 * again, and stop sharing.
 */
function ShareChat({ chat, onChange }: { chat: ChatSummary; onChange: () => void }) {
  const { ledger, ledgers } = useApp()
  const [busy, setBusy] = useState(false)
  const [copied, setCopied] = useState(false)
  const linkRef = useRef<HTMLInputElement>(null)
  const shared = !!chat.share_id
  const withName = ledgers.find((l) => l.id === chat.share_ledger)?.name ?? t("a ledger you've left")

  const copy = async (link: string) => {
    try {
      await navigator.clipboard.writeText(link)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
      return true
    } catch {
      linkRef.current?.select()
      toast.error(t("Copying isn't allowed here. Select the text and copy it."))
      return false
    }
  }
  const share = async () => {
    setBusy(true)
    try {
      const r = await api.shareChat(chat.id)
      onChange()
      if (await copy(shareLink(r.share_id))) toast.success(t("Link copied. The people in {ledger} can read this conversation.", { ledger: r.ledger.name }))
    } catch (e) {
      toast.error((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const stop = async () => {
    setBusy(true)
    try {
      await api.unshareChat(chat.id)
      onChange()
      toast.success(t("No longer shared. Its link opens nothing now."))
    } catch (e) {
      toast.error((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Popover>
      <PopoverTrigger asChild>
        <button type="button" className="pill">
          {shared ? <UsersIcon /> : <Share2Icon />} {shared ? t("Shared") : t("Share")}
        </button>
      </PopoverTrigger>
      <PopoverContent data-sheet align="end" sideOffset={8} className="w-[22rem] gap-3 rounded-[14px] border border-rule-2 p-4 shadow-[0_16px_48px_rgb(0_0_0/.18)] ring-0">
        {!shared ? (
          <>
            <div className="grid gap-1">
              <h2 className="text-[14px] font-semibold">{t("Share this conversation")}</h2>
              <p className="text-[13px] text-ink-2">{t("The people in {ledger} can read it through a link, signed in. They can't continue it, and no one else can open it.", { ledger: ledger.name })}</p>
              {ledger.members <= 1 && <p className="text-[13px] text-ink-2">{t("Only you are in {ledger} so far: share the ledger in its settings to let others in.", { ledger: ledger.name })}</p>}
            </div>
            <button type="button" className="btn justify-self-start" onClick={() => void share()} disabled={busy}>
              <LinkIcon /> {t("Share and copy link")}
            </button>
          </>
        ) : (
          <>
            <div className="grid gap-1">
              <h2 className="text-[14px] font-semibold">{t("Shared with {ledger}", { ledger: withName })}</h2>
              <p className="text-[13px] text-ink-2">{t("Its people can read it, as it goes on, but not continue it.")}</p>
            </div>
            <div className="flex gap-2">
              <input ref={linkRef} className="field min-w-0 flex-1 !text-[12.5px]" readOnly value={shareLink(chat.share_id!)} onFocus={(e) => e.currentTarget.select()} aria-label={t("Link")} />
              <button type="button" className="btn quiet !h-[34px] shrink-0" onClick={() => void copy(shareLink(chat.share_id!))}>
                {copied && <CheckIcon />} {copied ? t("Copied") : t("Copy")}
              </button>
            </div>
            <div className="flex flex-wrap gap-2">
              {chat.share_ledger !== ledger.id && (
                <button type="button" className="btn quiet" onClick={() => void share()} disabled={busy}>
                  {t("Share with {ledger} instead", { ledger: ledger.name })}
                </button>
              )}
              <button type="button" className="btn danger" onClick={() => void stop()} disabled={busy}>
                {t("Stop sharing")}
              </button>
            </div>
          </>
        )}
      </PopoverContent>
    </Popover>
  )
}

/**
 * A conversation shared with a ledger, opened from its link: to read, for
 * the people in the ledger. Someone who hasn't joined it is told so (403).
 */
export function SharedChatView({ share }: { share: string }) {
  const [data, setData] = useState<SharedChat | null>(null)
  const [failed, setFailed] = useState<{ status: number; message: string } | null>(null)
  useEffect(() => {
    let live = true
    api
      .sharedChat(share)
      .then((d) => live && setData(d))
      .catch((e) => live && setFailed({ status: e instanceof ApiError ? e.status : 0, message: (e as Error).message }))
    return () => {
      live = false
    }
  }, [share])
  const items = useMemo(() => (data ? toItems(data.messages) : []), [data])

  return (
    <div className="relative mx-auto flex h-[calc(100dvh-var(--bar,0px))] w-full max-w-[1200px] flex-col px-4 pt-5 sm:px-8">
      <PageHeader
        title={data ? data.chat.title : t("Shared conversation")}
        meta={data && (data.mine ? t("Yours, shared with {ledger}", { ledger: data.ledger.name }) : t("Shared by {name} with {ledger}", { name: data.owner, ledger: data.ledger.name }))}
      >
        {data?.mine && (
          <a href={`#/agent/${data.chat.id}`} className="pill">
            <MessageSquareIcon /> {t("Continue")}
          </a>
        )}
        <a href="#/agent" className="pill">
          <SquarePenIcon /> {t("New chat")}
        </a>
      </PageHeader>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto grid max-w-[760px] grid-cols-[minmax(0,1fr)] gap-4 py-6">
          {!data && !failed && (
            <Loading className="grid gap-4">
              <Skeleton className="ml-auto h-10 w-2/5 rounded-[18px]" />
              <span className="grid gap-2.5">
                <Skeleton className="w-4/5" />
                <Skeleton className="w-3/5" />
                <Skeleton className="w-2/3" />
              </span>
            </Loading>
          )}
          {failed && (
            <div role="alert" className="grid justify-items-center pt-[12vh] text-center">
              <span className="grid size-12 place-items-center rounded-[14px] bg-sheet shadow-[inset_0_0_0_1px_var(--rule-2)]">
                {failed.status === 403 ? <LockIcon className="size-5" /> : <LinkIcon className="size-5" />}
              </span>
              <h2 className="mt-4 text-[15px] font-semibold">
                {failed.status === 403 ? t("403 Forbidden") : failed.status === 404 ? t("Not found") : t("Can't open this conversation")}
              </h2>
              <p className="mt-1.5 max-w-[420px] text-[13.5px] text-ink-2">
                {failed.status === 403 ? `${failed.message} ${t("Ask its owner to add you to the ledger.")}` : failed.message}
              </p>
            </div>
          )}
          {data && <ChatItems items={items} running={false} />}
        </div>
      </div>
      {data && <p className="mx-auto w-full max-w-[760px] pt-2 pb-4 text-center text-[12.5px] text-ink-2">{t("Shared to read: it can't be continued here.")}</p>}
    </div>
  )
}
