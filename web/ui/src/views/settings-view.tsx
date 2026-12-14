import { useEffect, useState, type FormEvent, type ReactNode } from "react"
import { CheckIcon, CircleAlertIcon, PencilIcon, PlusIcon, SendIcon, Trash2Icon } from "lucide-react"
import { toast } from "sonner"

import { useConfirm } from "@/components/confirm"
import { PageHeader } from "@/components/month-picker"
import { ChannelDialog, kindName } from "@/components/channel-dialog"
import { Checkbox } from "@/components/ui/checkbox"
import { Spinner } from "@/components/ui/spinner"
import { useTurnstile } from "@/components/turnstile"
import { api, type AgentToken, type Channel, type SavedModel, type ServerSettings, type User } from "@/lib/api"
import { modelLabel, PRESETS } from "@/lib/presets"
import { applyTheme, useApp } from "@/lib/state"
import { cn } from "@/lib/utils"
import { lang, locale, setLanguage, t, tParts, useLang, type LangPref } from "@/lib/i18n"

/** One group of settings: its name above, the controls in a card. */
function Section({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section id={id} className="scroll-mt-6">
      <h2 className="px-1 pb-2 text-[13px] text-ink-2">{title}</h2>
      <div className="settings-card p-4 sm:p-5">{children}</div>
    </section>
  )
}

function Field({ label, htmlFor, children }: { label: string; htmlFor?: string; children: ReactNode }) {
  return (
    <div className="grid content-start gap-1">
      <label htmlFor={htmlFor} className="label">{label}</label>
      {children}
    </div>
  )
}

function CopyButton({ text, label = t("Copy") }: { text: string; label?: string }) {
  const [done, setDone] = useState(false)
  return (
    <button
      type="button"
      className="btn quiet shrink-0"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text)
          setDone(true)
          setTimeout(() => setDone(false), 1500)
        } catch {
          toast.error(t("Copying isn't allowed here. Select the text and copy it."))
        }
      }}
    >
      {done ? <CheckIcon /> : null}
      {done ? t("Copied") : label}
    </button>
  )
}

// ---------------------------------------------------------------- AI model

function ModelSection() {
  const { model, setModel } = useApp()
  // The form: a model being edited, a new one, or none open.
  const [editing, setEditing] = useState<SavedModel | "new" | null>(model.models.length ? null : "new")
  const [busy, setBusy] = useState("")
  const [ask, confirmEl] = useConfirm()
  const iconBtn = "grid size-8 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-wash hover:text-ink disabled:opacity-40"

  const makeDefault = async (m: SavedModel) => {
    setBusy(m.id)
    try {
      setModel(await api.setDefaultModel(m.id))
      toast.success(t("{model} is now the default.", { model: modelLabel(m) }))
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setBusy("")
    }
  }

  return (
    <Section id="model" title={t("AI model")}>
      <div className="grid gap-2">
        {model.models.length > 0 && (
          <ul>
            {model.models.map((m) => {
              const isDefault = model.default === m.id
              return (
                <li key={m.id} className={cn("flex min-h-12 items-center gap-3 border-b border-rule py-1.5 pl-1.5", editing !== "new" && editing?.id === m.id && "bg-wash")}>
                  <span className="grid min-w-0 flex-1">
                    <span className="truncate text-[14px] font-medium">{modelLabel(m)}</span>
                    <span className="truncate text-[12px] text-ink-2">
                      {[t(PRESETS[m.preset]?.label ?? m.preset), m.model, m.has_key ? t("key saved") : ""].filter(Boolean).join(" · ")}
                    </span>
                  </span>
                  {isDefault ? (
                    <span className="w-28 text-center text-[12.5px] font-medium text-good">{t("Default")}</span>
                  ) : (
                    <button type="button" className="btn quiet w-28 !h-[30px] justify-center" disabled={!!busy} onClick={() => void makeDefault(m)}>
                      {busy === m.id ? <Spinner className="size-3.5" /> : t("Make default")}
                    </button>
                  )}
                  <button type="button" className={iconBtn} aria-label={t("Edit")} title={t("Edit")} onClick={() => setEditing(m)}>
                    <PencilIcon className="size-4" />
                  </button>
                  <button
                    type="button"
                    className={cn(iconBtn, "hover:text-red")}
                    aria-label={t("Delete")}
                    title={t("Delete")}
                    onClick={() =>
                      ask({
                        title: t("Delete {name}?", { name: modelLabel(m) }),
                        body: isDefault && model.models.length > 1 ? t("Its API key is deleted with it, and the next model becomes the default.") : t("Its API key is deleted with it."),
                        action: t("Delete"),
                        run: async () => {
                          try {
                            const next = await api.deleteModel(m.id)
                            setModel(next)
                            if (editing !== "new" && editing?.id === m.id) setEditing(next.models.length ? null : "new")
                            else if (!next.models.length) setEditing("new")
                          } catch (err) {
                            toast.error((err as Error).message)
                          }
                        },
                      })
                    }
                  >
                    <Trash2Icon className="size-4" />
                  </button>
                </li>
              )
            })}
          </ul>
        )}
        {editing ? (
          <ModelForm
            key={editing === "new" ? "new" : editing.id}
            saved={editing === "new" ? undefined : editing}
            onCancel={model.models.length ? () => setEditing(null) : undefined}
            onSaved={() => setEditing(null)}
          />
        ) : (
          <button type="button" className="btn quiet justify-self-start" disabled={model.models.length >= 20} onClick={() => setEditing("new")}>
            <PlusIcon /> {t("Add model")}
          </button>
        )}
      </div>
      {confirmEl}
    </Section>
  )
}

/** A saved model's setup, or a new model's. */
function ModelForm({ saved, onCancel, onSaved }: { saved?: SavedModel; onCancel?: () => void; onSaved: () => void }) {
  const { setModel, config } = useApp()
  const presets = Object.entries(PRESETS).filter(([, p]) => !p.devOnly || config.allow_fake)
  const [preset, setPreset] = useState(saved?.preset ?? "anthropic")
  const p = PRESETS[preset] ?? PRESETS.custom
  const [label, setLabel] = useState(saved?.name ?? "")
  const [baseURL, setBaseURL] = useState(saved?.base_url ?? p.base_url)
  const [name, setName] = useState(saved?.model ?? p.model)
  // Through OpenRouter: how it picks among the model's providers.
  const [sort, setSort] = useState(saved?.routing?.sort ?? "")
  const [order, setOrder] = useState((saved?.routing?.order ?? []).join(", "))
  const [ignore, setIgnore] = useState((saved?.routing?.ignore ?? []).join(", "))
  const [key, setKey] = useState("")
  const [busy, setBusy] = useState(false)
  const hasKey = !!saved?.has_key
  const openRouter = p.kind === "openai" && baseURL.includes("openrouter.ai")

  const choose = (id: string) => {
    setPreset(id)
    // Back to the service it was saved with: its saved setup; else the service's own.
    const s = saved?.preset === id ? saved : undefined
    setBaseURL(s?.base_url ?? PRESETS[id].base_url)
    setName(s?.model ?? PRESETS[id].model)
    setSort(s?.routing?.sort ?? "")
    setOrder((s?.routing?.order ?? []).join(", "))
    setIgnore((s?.routing?.ignore ?? []).join(", "))
  }

  const save = async (e: FormEvent, removeKey = false) => {
    e.preventDefault()
    setBusy(true)
    try {
      const slugs = (s: string) => s.split(/[,\s]+/).filter(Boolean)
      const routing = openRouter ? { sort, order: slugs(order), ignore: slugs(ignore) } : undefined
      const body = { preset, name: label.trim(), kind: p.kind, base_url: baseURL.trim(), model: name.trim(), routing, ...(removeKey ? { api_key: "" } : key.trim() ? { api_key: key.trim() } : {}) }
      const next = saved ? await api.editModel(saved.id, body) : await api.addModel(body)
      setModel(next)
      setKey("")
      if (removeKey) {
        toast.success(t("Removed the key."))
      } else {
        toast.success(t("Saved {model}.", { model: modelLabel(body) }))
        onSaved()
      }
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <form onSubmit={save} className="mt-2 grid gap-5 rounded-[12px] p-3.5 shadow-[inset_0_0_0_1px_var(--rule-2)] sm:p-4">
      <p className="text-[13.5px] font-semibold">{saved ? t("Edit {name}", { name: modelLabel(saved) }) : t("New model")}</p>
      <div className="overflow-hidden rounded-[12px] shadow-[inset_0_0_0_1px_var(--rule)]" role="radiogroup" aria-label={t("Provider")}>
        {presets.map(([id, pr]) => (
          <button
            key={id}
            type="button"
            role="radio"
            aria-checked={preset === id}
            onClick={() => choose(id)}
            className={cn("flex w-full items-center gap-3 border-b border-rule px-3.5 py-2.5 text-left last:border-b-0 hover:bg-wash", preset === id && "bg-wash")}
          >
            <span className={cn("grid size-4 shrink-0 place-items-center rounded-full border", preset === id ? "border-ink" : "border-rule-2")}>
              {preset === id && <span className="size-2 rounded-full bg-ink" />}
            </span>
            <span className="min-w-0 flex-1 truncate text-[14px] font-medium">{t(pr.label)}</span>
            <span className="hidden text-[12.5px] text-muted-foreground sm:inline">
              {pr.kind === "anthropic" ? "Anthropic API" : pr.kind === "fake" ? t("offline") : t("OpenAI-compatible")}
            </span>
          </button>
        ))}
      </div>
      {p.note && <p className="-mt-2 text-[13px] text-ink-2">{t(p.note)}</p>}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t("Name")} htmlFor="model-label">
          <input id="model-label" className="field" value={label} onChange={(e) => setLabel(e.target.value)} placeholder={modelLabel({ name: "", preset, model: name.trim() })} maxLength={60} />
        </Field>
        {p.kind !== "fake" && (
          <>
            <Field label={t("Model")} htmlFor="model-name">
              <input id="model-name" className="field" list="model-list" value={name} onChange={(e) => setName(e.target.value)} placeholder={t("Model name")} required={p.kind === "openai"} />
              <datalist id="model-list">
                {p.models.map((m) => (
                  <option key={m} value={m} />
                ))}
              </datalist>
            </Field>
            <Field label={t("Base URL")} htmlFor="model-base">
              <input id="model-base" className="field" value={baseURL} onChange={(e) => setBaseURL(e.target.value)} placeholder={p.kind === "anthropic" ? "https://api.anthropic.com" : "https://…/v1"} />
            </Field>
            {/* A model several providers serve: which one OpenRouter picks. */}
            {openRouter && (
              <>
                <Field label={t("Provider routing")} htmlFor="model-sort">
                  <select id="model-sort" className="field" value={sort} onChange={(e) => setSort(e.target.value as typeof sort)}>
                    <option value="">{t("Balanced (OpenRouter's choice)")}</option>
                    <option value="price">{t("Lowest price")}</option>
                    <option value="throughput">{t("Fastest output")}</option>
                    <option value="latency">{t("Quickest to start")}</option>
                  </select>
                </Field>
                <Field label={t("Try first")} htmlFor="model-order">
                  <input id="model-order" className="field" value={order} onChange={(e) => setOrder(e.target.value)} placeholder={t("Provider slugs, such as deepinfra, novita")} />
                </Field>
                <Field label={t("Never use")} htmlFor="model-ignore">
                  <input id="model-ignore" className="field" value={ignore} onChange={(e) => setIgnore(e.target.value)} placeholder={t("Optional")} />
                </Field>
                <p className="self-end pb-2 text-[12.5px] text-ink-2 sm:col-span-1">
                  {t("Should a provider fail, the next is used. Each conversation stays with one provider, so its cached turns are reused.")}
                </p>
              </>
            )}
            <div className="sm:col-span-2">
              <Field label={t("API key")} htmlFor="model-key">
                <div className="flex gap-2">
                  <input id="model-key" className="field" type="password" autoComplete="off" value={key} onChange={(e) => setKey(e.target.value)} placeholder={hasKey ? "••••••••••••" : p.keyOptional ? t("Optional") : t("Paste your key")} />
                  {hasKey && (
                    <button type="button" className="btn danger !h-[34px]" onClick={(e) => void save(e, true)} disabled={busy}>
                      {t("Remove key")}
                    </button>
                  )}
                </div>
              </Field>
            </div>
          </>
        )}
      </div>
      <div className="flex gap-2">
        <button type="submit" className="btn" disabled={busy}>
          {busy && <Spinner className="size-3.5" />} {t("Save")}
        </button>
        {onCancel && (
          <button type="button" className="btn quiet" onClick={onCancel} disabled={busy}>
            {t("Cancel")}
          </button>
        )}
      </div>
    </form>
  )
}

// ---------------------------------------------------------------- MCP access

function AgentAccessSection() {
  const [tokens, setTokens] = useState<AgentToken[] | null>(null)
  const [name, setName] = useState("")
  const [fresh, setFresh] = useState<{ token: string; endpoint: string } | null>(null)
  const [ask, confirmEl] = useConfirm()
  const endpoint = `${location.origin}/mcp`

  useEffect(() => {
    api.tokens().then(setTokens).catch((e) => toast.error((e as Error).message))
  }, [])

  const create = async (e: FormEvent) => {
    e.preventDefault()
    try {
      const res = await api.createToken(name || t("Agent"))
      setFresh({ token: res.token, endpoint: res.endpoint })
      setTokens((l) => [res.info, ...(l ?? [])])
      setName("")
    } catch (err) {
      toast.error((err as Error).message)
    }
  }
  const command = fresh ? `claude mcp add --transport http paylist ${fresh.endpoint} --header "Authorization: Bearer ${fresh.token}"` : ""

  return (
    <Section id="mcp" title={t("Agent access")}>
      <div className="grid gap-5">
        <Field label={t("Server address")}>
          <div className="flex gap-2">
            <code className="field flex items-center overflow-x-auto !bg-side font-mono text-[12.5px] whitespace-nowrap">{endpoint}</code>
            <CopyButton text={endpoint} />
          </div>
        </Field>
        <form onSubmit={create} className="grid gap-1">
          <label htmlFor="token-name" className="label">{t("New token")}</label>
          <div className="flex gap-2">
            <input id="token-name" className="field" value={name} onChange={(e) => setName(e.target.value)} placeholder={t("Name it after the agent, such as Claude Code")} maxLength={60} />
            <button type="submit" className="btn shrink-0 !h-[34px]">{t("Create token")}</button>
          </div>
        </form>
        {fresh && (
          <div className="grid gap-3 rounded-[12px] bg-side p-4 shadow-[inset_0_0_0_1px_var(--rule-2)]">
            <p className="text-[13.5px] font-semibold">{t("Copy this token now. It won't be shown again.")}</p>
            <div className="flex gap-2">
              <code className="field flex items-center overflow-x-auto !bg-sheet font-mono text-[12.5px] whitespace-nowrap">{fresh.token}</code>
              <CopyButton text={fresh.token} />
            </div>
            <p className="text-[13px] text-ink-2">{t("To connect Claude Code, run:")}</p>
            <div className="flex items-start gap-2">
              <code className="min-w-0 flex-1 rounded-[10px] bg-sheet px-3 py-2 font-mono text-[12px] break-all shadow-[inset_0_0_0_1px_var(--rule-2)]">{command}</code>
              <CopyButton text={command} />
            </div>
            <p className="text-[12.5px] text-muted-foreground">{tParts("Other agents take the same address, with the header {header} and the token.", { header: <code className="font-mono">Authorization: Bearer</code> })}</p>
          </div>
        )}
        {tokens && tokens.length > 0 && (
          <table className="w-full text-[13.5px]">
            <thead>
              <tr className="border-b border-rule">
                <th className="label py-1.5 text-left font-normal">{t("Token")}</th>
                <th className="label hidden py-1.5 text-left font-normal sm:table-cell">{t("Last used")}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {tokens.map((tk) => (
                <tr key={tk.id} className="border-b border-rule">
                  <td className="py-2">
                    <div className="font-medium">{tk.name}</div>
                    <div className="figure text-[12px] text-muted-foreground">{tk.hint}</div>
                  </td>
                  <td className="figure hidden py-2 text-[12.5px] text-ink-2 sm:table-cell">{tk.last_used_at ? new Date(tk.last_used_at).toLocaleString(locale()) : t("never")}</td>
                  <td className="py-2 text-right">
                    <button
                      type="button"
                      className="text-[13px] font-medium text-red hover:underline"
                      onClick={() =>
                        ask({
                          title: t("Revoke {name}?", { name: tk.name }),
                          body: t("Agents using this token lose access at once."),
                          action: t("Revoke"),
                          run: async () => {
                            await api.deleteToken(tk.id).catch((e) => toast.error((e as Error).message))
                            setTokens((l) => (l ?? []).filter((x) => x.id !== tk.id))
                          },
                        })
                      }
                    >
                      {t("Revoke")}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      {confirmEl}
    </Section>
  )
}

// ---------------------------------------------------------------- channels

/** Where Paylist sends you messages, such as your ledgers' reports. */
function ChannelsSection() {
  const [channels, setChannels] = useState<Channel[] | null>(null)
  const [editing, setEditing] = useState<Channel | null>(null)
  const [adding, setAdding] = useState(false)
  const [testing, setTesting] = useState(0)
  const [ask, confirmEl] = useConfirm()

  const load = () =>
    api
      .channels()
      .then(setChannels)
      .catch((e) => toast.error((e as Error).message))
  useEffect(() => {
    void load()
  }, [])

  const test = async (c: Channel) => {
    setTesting(c.id)
    try {
      const after = await api.testChannel(c.id, lang())
      setChannels((l) => (l ?? []).map((x) => (x.id === c.id ? after : x)))
      toast.success(t("Sent."))
    } catch (e) {
      toast.error((e as Error).message)
      void load()
    } finally {
      setTesting(0)
    }
  }

  const iconBtn = "grid size-8 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-wash hover:text-ink disabled:opacity-40"
  return (
    <Section id="channels" title={t("Channels")}>
      <div className="grid gap-2">
        {channels && channels.length > 0 && (
          <ul>
            {channels.map((c) => (
              <li key={c.id} className="flex min-h-12 items-center gap-3 border-b border-rule py-1.5 pl-1.5">
                <span className="grid min-w-0 flex-1">
                  <span className="flex min-w-0 items-baseline gap-2">
                    <span className="truncate text-[14px] font-medium">{c.name}</span>
                    <span className="shrink-0 text-[12px] text-muted-foreground">{kindName(c.kind)}</span>
                  </span>
                  <span className="truncate font-mono text-[12px] text-ink-2" title={c.url}>{c.url}</span>
                  {c.last_error ? (
                    <span className="flex items-start gap-1 text-[12px] text-red">
                      <CircleAlertIcon className="mt-[2px] size-3 shrink-0" />
                      <span className="break-words">{c.last_error}</span>
                    </span>
                  ) : c.last_at ? (
                    <span className="figure text-[12px] text-muted-foreground">{t("Sent {time}", { time: new Date(c.last_at).toLocaleString(locale(), { dateStyle: "short", timeStyle: "short" }) })}</span>
                  ) : null}
                </span>
                <button type="button" className={iconBtn} disabled={testing === c.id} aria-label={t("Test")} title={t("Test")} onClick={() => void test(c)}>
                  {testing === c.id ? <Spinner className="size-4" /> : <SendIcon className="size-4" />}
                </button>
                <button type="button" className={iconBtn} aria-label={t("Edit")} title={t("Edit")} onClick={() => setEditing(c)}>
                  <PencilIcon className="size-4" />
                </button>
                <button
                  type="button"
                  className={cn(iconBtn, "hover:text-red")}
                  aria-label={t("Remove")}
                  title={t("Remove")}
                  onClick={() =>
                    ask({
                      title: t("Remove {name}?", { name: c.name }),
                      body: t("Reports sent on it stop."),
                      action: t("Remove"),
                      run: async () => {
                        await api.deleteChannel(c.id).catch((e) => toast.error((e as Error).message))
                        setChannels((l) => (l ?? []).filter((x) => x.id !== c.id))
                      },
                    })
                  }
                >
                  <Trash2Icon className="size-4" />
                </button>
              </li>
            ))}
          </ul>
        )}
        <button type="button" className="btn quiet justify-self-start" onClick={() => setAdding(true)}>
          <PlusIcon /> {t("Add channel")}
        </button>
      </div>
      <ChannelDialog
        open={adding || !!editing}
        channel={editing}
        onClose={() => {
          setAdding(false)
          setEditing(null)
        }}
        onSaved={(c) => setChannels((l) => (l ?? []).some((x) => x.id === c.id) ? (l ?? []).map((x) => (x.id === c.id ? c : x)) : [...(l ?? []), c])}
      />
      {confirmEl}
    </Section>
  )
}

// ---------------------------------------------------------------- preferences, password, members

function PreferencesSection() {
  const { user, setUser } = useApp()
  const save = async (p: Partial<User["prefs"]>) => {
    try {
      const prefs = await api.savePrefs(p)
      setUser({ ...user, prefs })
      if (p.theme) applyTheme(p.theme)
      if (p.language) setLanguage(p.language)
    } catch (e) {
      toast.error((e as Error).message)
    }
  }
  return (
    <Section id="prefs" title={t("Display")}>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t("Theme")} htmlFor="pref-theme">
          <select id="pref-theme" className="field" value={user.prefs.theme} onChange={(e) => void save({ theme: e.target.value as User["prefs"]["theme"] })}>
            <option value="system">{t("Same as the device")}</option>
            <option value="light">{t("Light")}</option>
            <option value="dark">{t("Dark")}</option>
          </select>
        </Field>
        <Field label={t("Language")} htmlFor="pref-language">
          <select id="pref-language" className="field" value={user.prefs.language} onChange={(e) => void save({ language: e.target.value as LangPref })}>
            <option value="system">{t("Same as the browser")}</option>
            <option value="en" lang="en">English</option>
            <option value="zh" lang="zh-CN">中文</option>
          </select>
        </Field>
      </div>
    </Section>
  )
}

/** Who you are to others: your email, and the name they see you by (in history, shared ledgers). */
function AccountSection() {
  const { user, setUser } = useApp()
  const [name, setName] = useState(user.name)
  useEffect(() => setName(user.name), [user.name])
  const save = async () => {
    if (name.trim() === user.name) return
    try {
      const u = await api.setName(name)
      setUser({ ...user, name: u.name })
      setName(u.name)
      toast.success(u.name ? t("You're {name} now.", { name: u.name }) : t("Others see your email now."))
    } catch (e) {
      toast.error((e as Error).message)
      setName(user.name)
    }
  }
  return (
    <Section id="account" title={t("Your account")}>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t("Name")} htmlFor="account-name">
          <input
            id="account-name"
            className="field"
            value={name}
            maxLength={60}
            placeholder={t("How others see you")}
            onChange={(e) => setName(e.target.value)}
            onBlur={() => void save()}
            onKeyDown={(e) => e.key === "Enter" && (e.target as HTMLInputElement).blur()}
          />
        </Field>
        <Field label={t("Email")}>
          <span className="flex h-[34px] items-center truncate px-1 text-[14px] text-ink-2">{user.email}</span>
        </Field>
      </div>
    </Section>
  )
}

function PasswordSection() {
  const [current, setCurrent] = useState("")
  const [next, setNext] = useState("")
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    try {
      await api.changePassword(current, next)
      setCurrent("")
      setNext("")
      toast.success(t("Changed your password. Your other devices are signed out."))
    } catch (err) {
      toast.error((err as Error).message)
    }
  }
  return (
    <Section id="password" title={t("Password")}>
      <form onSubmit={submit} className="grid gap-4 sm:grid-cols-2">
        <Field label={t("Current password")} htmlFor="pw-current">
          <input id="pw-current" className="field" type="password" autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} required />
        </Field>
        <Field label={t("New password")} htmlFor="pw-new">
          <input id="pw-new" className="field" type="password" autoComplete="new-password" minLength={8} value={next} onChange={(e) => setNext(e.target.value)} required />
        </Field>
        <div>
          <button type="submit" className="btn quiet">{t("Change password")}</button>
        </div>
      </form>
    </Section>
  )
}

/** An account's name in the admin's list, changed in place: unique, and empty shows the email. */
function AccountName({ u, onSaved }: { u: User; onSaved: (name: string) => void }) {
  const [name, setName] = useState(u.name)
  useEffect(() => setName(u.name), [u.name])
  const save = async () => {
    if (name.trim() === u.name) return
    try {
      const saved = await api.setUserName(u.id, name)
      onSaved(saved.name)
    } catch (e) {
      toast.error((e as Error).message)
      setName(u.name)
    }
  }
  return (
    <input
      value={name}
      maxLength={60}
      placeholder={t("Add a name")}
      aria-label={t("Name of {email}", { email: u.email })}
      onChange={(e) => setName(e.target.value)}
      onBlur={() => void save()}
      onKeyDown={(e) => e.key === "Enter" && (e.target as HTMLInputElement).blur()}
      className="h-8 w-full max-w-64 rounded-md bg-transparent px-1.5 text-[14px] font-medium outline-none placeholder:font-normal placeholder:text-muted-foreground hover:bg-wash focus:bg-sheet focus:shadow-[inset_0_0_0_1.5px_var(--ink)]"
    />
  )
}

function MembersSection() {
  const { user, setUser } = useApp()
  const [users, setUsers] = useState<User[]>([])
  const [form, setForm] = useState({ email: "", name: "", password: "", is_admin: false })
  const [resetFor, setResetFor] = useState<{ id: number; pw: string } | null>(null)
  const [ask, confirmEl] = useConfirm()
  const load = () => api.users().then(setUsers).catch((e) => toast.error((e as Error).message))
  useEffect(() => {
    void load()
  }, [])
  const add = async (e: FormEvent) => {
    e.preventDefault()
    try {
      await api.createUser(form)
      setForm({ email: "", name: "", password: "", is_admin: false })
      toast.success(t("Created the account. Give them the email and password."))
      void load()
    } catch (err) {
      toast.error((err as Error).message)
    }
  }
  const reset = async (e: FormEvent) => {
    e.preventDefault()
    if (!resetFor) return
    try {
      await api.resetPassword(resetFor.id, resetFor.pw)
      setResetFor(null)
      toast.success(t("Changed their password."))
    } catch (err) {
      toast.error((err as Error).message)
    }
  }
  return (
    <Section id="accounts" title={t("Accounts")}>
      <div className="grid gap-6">
        <table className="w-full text-[13.5px]">
          <thead>
            <tr className="border-b border-rule">
              <th className="label py-1.5 text-left font-normal">{t("Account")}</th>
              <th className="label py-1.5 text-left font-normal">{t("Role")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {users.map((u) => (
              <tr key={u.id} className="border-b border-rule align-top">
                <td className="py-1.5">
                  <AccountName u={u} onSaved={(n) => (u.id === user.id ? setUser({ ...user, name: n }) : undefined, void load())} />
                  <div className="px-1.5 text-[12.5px] text-muted-foreground">{u.email}</div>
                  {resetFor?.id === u.id && (
                    <form onSubmit={reset} className="mt-2 flex gap-2">
                      <input id={`reset-${u.id}`} className="field !h-8" type="password" autoComplete="new-password" minLength={8} placeholder={t("New password")} autoFocus value={resetFor.pw} onChange={(e) => setResetFor({ id: u.id, pw: e.target.value })} />
                      <button type="submit" className="btn">{t("Set")}</button>
                      <button type="button" className="btn quiet" onClick={() => setResetFor(null)}>{t("Cancel")}</button>
                    </form>
                  )}
                </td>
                <td className="py-2 font-mono text-[12px] text-ink-2">{u.is_admin ? t("admin") : t("member")}</td>
                <td className="py-2 text-right whitespace-nowrap">
                  <button type="button" className="text-[13px] text-ink-2 hover:text-ink hover:underline" onClick={() => setResetFor({ id: u.id, pw: "" })}>
                    {t("Reset password")}
                  </button>
                  {u.id !== user.id && (
                    <button
                      type="button"
                      className="ml-4 text-[13px] font-medium text-red hover:underline"
                      onClick={() =>
                        ask({
                          title: t("Delete {name}?", { name: u.email }),
                          body: t("Their ledger, types, cards, conversations and keys are deleted for good."),
                          action: t("Delete account"),
                          run: async () => {
                            await api.deleteUser(u.id).catch((e) => toast.error((e as Error).message))
                            void load()
                          },
                        })
                      }
                    >
                      {t("Delete")}
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        <form onSubmit={add} className="grid gap-3 sm:grid-cols-2">
          <div className="label sm:col-span-2">{t("Add someone")}</div>
          <input id="member-email" className="field" type="email" placeholder={t("Email")} required value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} aria-label={t("Email")} />
          <input id="member-name" className="field" placeholder={t("Name (optional)")} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} aria-label={t("Name")} />
          <input id="member-password" className="field" type="password" placeholder={t("Password, 8 characters or more")} minLength={8} required value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} aria-label={t("Password")} autoComplete="new-password" />
          <label className="flex items-center gap-2 text-[13.5px]">
            <Checkbox id="member-admin" checked={form.is_admin} onCheckedChange={(c) => setForm({ ...form, is_admin: !!c })} /> {t("Can manage accounts (admin)")}
          </label>
          <div>
            <button type="submit" className="btn quiet">{t("Add member")}</button>
          </div>
        </form>
      </div>
      {confirmEl}
    </Section>
  )
}

// ---------------------------------------------------------------- admin: the server

/** Under a setting the server's environment sets: why it can't be changed here. */
function SetOnServer({ name }: { name: string }) {
  return <p className="text-[12.5px] text-muted-foreground">{tParts("Set on the server with {name}.", { name: <code className="font-mono">{name}</code> })}</p>
}

/**
 * The server's settings, for admins: its public URL, whether channels and AI
 * models may be on private addresses, and Cloudflare Turnstile on sign-in,
 * turned on (or its keys changed) only after passing its check with the new keys.
 */
function ServerSection() {
  const [s, setS] = useState<ServerSettings | null>(null)
  const [url, setUrl] = useState("")
  const [siteKey, setSiteKey] = useState("")
  const [secret, setSecret] = useState("")
  const [trial, setTrial] = useState("") // the site key the check is drawn with
  const [busy, setBusy] = useState(false)
  const human = useTurnstile(trial, useLang())
  const [ask, confirmEl] = useConfirm()

  const show = (next: ServerSettings) => {
    setS(next)
    setUrl(next.public_url.value)
    setSiteKey(next.turnstile.site_key)
  }
  useEffect(() => {
    api.serverSettings().then(show).catch((e) => toast.error((e as Error).message))
  }, [])
  if (!s) return null

  const save = async (body: Parameters<typeof api.saveServerSettings>[0], done: string) => {
    setBusy(true)
    try {
      show(await api.saveServerSettings(body))
      toast.success(done)
      return true
    } catch (e) {
      toast.error((e as Error).message)
      return false
    } finally {
      setBusy(false)
    }
  }
  const on = s.turnstile.site_key !== ""
  const keysChanged = siteKey.trim() !== s.turnstile.site_key || secret.trim() !== ""
  const saveKeys = async () => {
    const ok = await save({ turnstile: { site_key: siteKey.trim(), secret: secret.trim() || undefined, token: human.token } }, on ? t("Saved the new keys.") : t("Sign-in now asks to verify you are human."))
    if (ok) {
      setSecret("")
      setTrial("")
    } else human.reset()
  }

  return (
    <Section id="server" title={t("Server")}>
      <div className="grid gap-7">
        <form
          className="grid gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            void save({ public_url: url }, t("Saved the public URL."))
          }}
        >
          <Field label={t("Public URL")} htmlFor="server-url">
            <div className="flex gap-2">
              <input id="server-url" className="field" type="url" placeholder="https://pay.example.com" value={url} disabled={s.public_url.locked} onChange={(e) => setUrl(e.target.value)} />
              {!s.public_url.locked && (
                <button type="submit" className="btn quiet" disabled={busy || url.trim().replace(/\/+$/, "") === s.public_url.value}>
                  {t("Save")}
                </button>
              )}
            </div>
          </Field>
          {s.public_url.locked ? (
            <SetOnServer name="PAYLIST_PUBLIC_URL" />
          ) : (
            <p className="text-[12.5px] text-muted-foreground">{t("Where people open Paylist: the address in reports' links and for agents. Empty: the address it was last opened at.")}</p>
          )}
        </form>

        <div className="grid gap-2">
          <label className="flex items-center gap-2 text-[13.5px]">
            <Checkbox
              id="server-private"
              checked={s.allow_private_urls.value}
              disabled={s.allow_private_urls.locked || busy}
              onCheckedChange={(c) => void save({ allow_private_urls: !!c }, c ? t("Channels and AI models may now use private addresses.") : t("Channels and AI models now use public addresses only."))}
            />
            {t("Let channels and AI models use private addresses, such as a local ntfy or Ollama")}
          </label>
          {s.allow_private_urls.locked ? (
            <SetOnServer name="PAYLIST_ALLOW_PRIVATE_URLS" />
          ) : (
            <p className="text-[12.5px] text-muted-foreground">{t("Off, Paylist connects only to public internet addresses for them, so nobody can use it to reach the server's own network.")}</p>
          )}
        </div>

        <div className="grid gap-3">
          <div className="flex items-baseline justify-between gap-3">
            <span className="label">{t("Verify you are human (Cloudflare Turnstile)")}</span>
            <span className={cn("text-[12.5px]", on ? "font-medium text-good" : "text-muted-foreground")}>{on ? t("On") : t("Off")}</span>
          </div>
          {s.turnstile.locked ? (
            <SetOnServer name="PAYLIST_TURNSTILE_SITE_KEY" />
          ) : (
            <>
              <p className="text-[12.5px] text-muted-foreground">
                {t("Asked on sign-in. In Cloudflare, add a Turnstile widget with this site's hostname, and enter its keys. You pass the check with them before they're saved, so wrong keys can't lock anyone out.")}
              </p>
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t("Site key")} htmlFor="server-ts-key">
                  <input id="server-ts-key" className="field font-mono" autoComplete="off" spellCheck={false} value={siteKey} onChange={(e) => (setSiteKey(e.target.value), setTrial(""))} />
                </Field>
                <Field label={t("Secret key")} htmlFor="server-ts-secret">
                  <input
                    id="server-ts-secret"
                    className="field font-mono"
                    type="password"
                    autoComplete="off"
                    placeholder={s.turnstile.has_secret ? t("Kept; enter a new one to change it") : ""}
                    value={secret}
                    onChange={(e) => (setSecret(e.target.value), setTrial(""))}
                  />
                </Field>
              </div>
              {trial && <div ref={human.ref} className="min-h-[65px]" />}
              {human.failed && <p className="text-[13px] text-red">{t("Couldn't load the human check. Reload the page to try again.")}</p>}
              <div className="flex flex-wrap gap-2">
                {!trial ? (
                  <button type="button" className="btn quiet" disabled={busy || !siteKey.trim() || (!secret.trim() && !s.turnstile.has_secret) || (on && !keysChanged)} onClick={() => setTrial(siteKey.trim())}>
                    {t("Check the keys")}
                  </button>
                ) : (
                  <button type="button" className="btn" disabled={busy || !human.token} onClick={() => void saveKeys()}>
                    {busy && <Spinner className="size-3.5" />}
                    {on ? t("Save the keys") : t("Turn on")}
                  </button>
                )}
                {on && (
                  <button
                    type="button"
                    className="btn quiet"
                    disabled={busy}
                    onClick={() =>
                      ask({
                        title: t("Turn off the human check?"),
                        body: t("Sign-in stops asking to verify you are human. Its keys are forgotten."),
                        action: t("Turn off"),
                        run: async () => {
                          await save({ turnstile: { off: true } }, t("Sign-in no longer asks to verify you are human."))
                        },
                      })
                    }
                  >
                    {t("Turn off")}
                  </button>
                )}
              </div>
            </>
          )}
        </div>
      </div>
      {confirmEl}
    </Section>
  )
}

export function SettingsView() {
  const { user } = useApp()
  return (
    <div className="mx-auto w-full max-w-[1200px] px-4 pt-5 pb-16 sm:px-8">
      <PageHeader title={t("Settings")} />
      <div className="mx-auto mt-6 grid max-w-[700px] gap-8">
        <AccountSection />
        <ModelSection />
        <AgentAccessSection />
        <ChannelsSection />
        <PreferencesSection />
        <PasswordSection />
        {user.is_admin && <MembersSection />}
        {user.is_admin && <ServerSection />}
      </div>
    </div>
  )
}
