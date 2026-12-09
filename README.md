<p align="center">
  <img src="docs/icon.svg" width="96" height="96" alt="">
</p>

<h1 align="center">Paylist</h1>

<p align="center">
  <strong>Your spending, month by month: a ledger you write in, an overview that shows where it went,<br>and an agent that keeps the books for you, with your own AI key.</strong>
</p>

<p align="center">
  Self-hosted · one Go binary · SQLite · English and 中文 · light and dark
</p>

<p align="center">
  <img src="docs/screenshot.jpg" alt="The overview of a month: what was spent against last month and the usual, the spending day by day, and by type and by card">
</p>

---

Paylist is a personal and household spending tracker you run yourself. Every expense is one line, with a name, a type, an amount, a date and the card it was paid with, kept month by month. You write them down in a few keystrokes; Paylist shows you the month at a glance; and an AI agent (yours, on your own key) can add, fix and answer questions about them. Agents you already use, such as Claude Code, can do the same over MCP.

## Overview

Paylist opens on the month at a glance.

- **This month's spending** against the same days of last month, and against the usual: the median of the six months before, up to the same day, so one big month doesn't lift it; its chart draws this month's running total against last month's or the usual month's, whichever you pick (Paylist remembers it).
- **Cumulative spending** through the month, drawn over last month's, so you see whether you're ahead or behind.
- **Day by day**: a calendar shaded green by how much went out each day, and red where more came back.
- **By type** and **by card**: two donuts, with the share of each; past the four largest, the rest as one, *Others*, until *Show all*.
- **Against the usual**: each type this month against its usual month, the furthest above first, with its last twelve months as a sparkline: where the spending grew, so where to look to spend less next month.
- **Monthly spending** for the last twelve months, with the average, highest and lowest month, and each month's change on the one before.
- **The year** against the same days of last year, its months beside last year's, and by type.

Click a day, a type or a card to open its entries in a window, and click an entry to change it.

## Ledger

One month as a table, edited in place, like a spreadsheet.

- **Press N** anywhere to add an entry. **Shift+Enter** adds it, and the form stays open for the next one, listing those added so far to change or delete, and as you type a name it offers the ones you've used before (by pinyin too: "kf" finds 咖啡), filling in the type, currency and last amount (the card stays as it is).
- **Do the sum in the amount.** Any amount field takes a sum, such as `36.8-0.31` or `(20+15)/2` (× and ÷ too, and full-width signs): it shows what that comes to as you type, becomes that when you leave the field, and is saved to the cent (36.49).
- **Press R** for a refund, filled in like a new entry. If a purchase from the last 120 days has the same name and amount, it is deleted (with Undo); if not, the refund is added as a negative amount.
- **Paid in another currency?** Choose it at the bottom of the form and type the amount in it: Paylist shows what it comes to at that day's exchange rate, and saves that, in the ledger's currency, with what you paid beside it (US$12.50). Rates are the European Central Bank's, from [Frankfurter](https://frankfurter.dev), or for currencies it doesn't cover, today's from [ExchangeRate-API](https://www.exchangerate-api.com).
- **Deleting** asks first, then offers Undo, which brings the entries back as they were: their history, and the renewal that added one.
- Click any cell to change it; Enter or Esc saves. Types and cards are colored options, found by name or pinyin; a new name is created once you confirm it.
- **Filter** by name, type, amount, date or card, each a chip you can change, and **Sort** by date, amount or name, setting the one you like as the default. Search, select rows to delete several at once, and export the month as CSV.
- The header keeps the month to date and the change from last month in view; the sidebar keeps this month's spending by type (the five largest, then Show all) and your recent months a click away.

## Subscriptions

What you pay for again and again: streaming, cloud storage, the gym, a domain.

- Each renews every so many days, weeks, months or years. A monthly one renews on the same day each month, and in a shorter month on its last day: one on the 31st renews on Feb 28, then Mar 31.
- Add one by the day it started, and Paylist estimates when it renews next from it and how often it renews; or give that date exactly. The day it started is kept, shown as *Since Mar 2021*.
- **Nothing is recorded by itself.** When a renewal's day comes, it waits to be confirmed, filled in with the day it was due and its amount: change them to what was actually charged (a day late, a new price), cancel the subscription there if you've stopped it, or undo the renewal after. The amount paid becomes what it costs from then on, and the next renewal date can be changed too.
- A click on a subscription, in the list, the timeline or the calendar, opens it with *Renew* and *Edit* side by side: to confirm its renewal when it's due or renews within two weeks, to edit it otherwise, and either way the other a click away.
- **Paid early?** Confirm it on *Renew*: the next one still counts from the day it was due (due Nov 20, paid Nov 18: next Dec 20).
- **Paid from a balance?** Pick *Balance* at the end of *Paid with*'s cards for a subscription paid from an app store's or a wallet's balance (or for one renewal, when confirming or changing it): its top-up is in the ledger already, so a renewal adds no entry, but is still counted on the subscription.
- **Cancelling** is the same from everywhere: *Cancel subscription* in its forms, or on its row on the Subscriptions page (the one due or planned next). One already paid for is cancelled by its refund: *Refund* on its latest paid renewal, all of it back. Nothing is cancelled ahead: one you won't renew is cancelled when its renewal comes to be confirmed, instead of confirming it. Cancelled before then, it ends today, and the refund form opens on its last renewal's entry. Undo resumes it as it was. Once cancelled, the Subscriptions page shows it on the day it ended, as *Cancelled*, with *Resume* there (and on its latest paid renewal, and in its forms).
- In another currency, a renewal is converted at its day's rate, as an entry is.
- **History**: each subscription keeps one, as an entry does: who added it, who changed what, each renewal confirmed, skipped or taken back, and its cancelling and resuming. Deleting a renewal's entry, or refunding it in full, takes the renewal away with it, without asking: it wasn't charged after all, so it leaves the list, and the subscription isn't due again. Undo brings back both, as they were.
- **Part of it paid back?** A renewal's entry is an ordinary entry named after the subscription (marked ↻ in the ledger, its history linking to the subscription): when an employer (say) pays some of it back, press R, type the subscription's name and what came back, and pick that entry: the refund comes off it, and off its renewal, whose row shows what's left beside what it was, struck through. Refunded in full, the renewal leaves the list with its entry. One paid from a balance has no entry: *Refund* on it goes back to the balance, the ledger left alone, the same way (part comes off it; all of it removes it). When that was its latest renewal, the subscription is cancelled with it (*Refund* in *Change renewal* is how one paid for is cancelled); Undo, or *Resume*, if it still runs.
- **Cost more this month?** A phone plan's calls past its allowance, say: press **+** (*Extra cost*) on the paid renewal's row, or in *Change renewal*. It's in the renewal's currency unless you pick another. Paid the same way and in the same currency, it's added onto the renewal, and onto its entry; otherwise it's an entry of its own on its day, listed with the renewals as *Extra*. Either way the next renewal isn't affected: the subscription's amount, and when it renews next, stay as they are (a price that changed is set when that renewal is confirmed).
- **Each renewal's own history** is in *Change renewal*: when it was confirmed, each change, what was refunded of it, and its extra costs.
- **Overview → Subscriptions** lists those waiting to be confirmed first; then the others by when they renew next, or their renewals, those paid and those to come, along a timeline of days around today, or as a calendar of each month up to a year ahead; then, in one card, what each one comes to a month and its share, and what the renewals cost in each of the last 12 months against their average, with what they come to a month and a year, and this month's beside what it's expected to come to once the rest renew. New ones are added on the Subscriptions page. A card floating over the top of the Ledger, Agent and Settings pages shows those waiting to be confirmed (fold it to see under it; on the Ledger it starts folded, as their count); the Subscriptions tab and the sidebar count them.
- **The Subscriptions page** lists a month's renewals, as the ledger lists a month's entries (‹ › or the month's name for another): which subscription, its type, what it came to (and in another currency), when it was paid, what it was paid with (a card, or a balance, which the ledger doesn't show), and whether it was paid or skipped, with the month's total; and the month's renewals still to come, marked *Planned* (with Renew on each subscription's next one, to pay it early) or *To confirm* (with Confirm, once their day has come), and what they'll come to; and the ledger's toolbar: filter, sort (with its own default), search, export the month as CSV, refund, and add a new subscription. Charged wrongly, even a year ago? Go to that month and change its amount or date right in the row, or open it (✎) to change what it was in another currency too, what it was paid with (a card, which adds its entry, or the balance, at the end of the list, which deletes it), note why, and choose whether its next renewals cost the same (only this one, or this and the next): its entry in the ledger changes with it, and the subscription's history records it; a note shows beside its name. Changing a renewal's entry in the ledger changes the renewal too.
- **Reminders**: in **Ledger settings → Subscriptions**, turn on *Send a notification for subscriptions renewing* to be sent, through your channels, what renews in 3 days (or on the day, or 1, 2 or 7 days ahead), and what's still to confirm.
- Don't need it? A ledger's owner turns subscriptions off in **Ledger settings → Subscriptions**, for everyone who has that ledger: its page and reminders go away and the agent tools refuse it, and what it had is kept for when they're turned on again.

## Agent

Chat with an assistant that works on your ledger:

> add lunch 35 and a metro ride 4.5 today, paid by card
>
> add a coffee
>
> I got 299 back for the headphones
>
> compare this month with last month, type by type

- **Bring your own key**: Anthropic (Claude), OpenAI, DeepSeek, OpenRouter, Qwen, Moonshot, Ollama, or any other OpenAI-compatible API with tool calling. Keys are stored encrypted on your server and never sent back to the browser.
- The agent uses the same MCP tools as outside agents, and you see every call it makes, with what went in and what came back.
- It works in the background: leave the page, or close it, and the turn goes on; the sidebar shows the agent at work, and a note says when it has replied. A turn that makes no progress for five minutes is closed.
- Conversations are saved as they go, so you can pick one up later.

## MCP

Paylist is an MCP server. Create a token in **Settings → Agent access** and connect Claude Code, Codex, Cursor or any MCP client:

```sh
claude mcp add --transport http paylist https://pay.example.com/mcp \
  --header "Authorization: Bearer plt_…"
```

| Tool | Does |
|---|---|
| `list_ledgers` | The user's ledgers, their own and those shared with them, with their role in each. Every other tool takes an optional `ledger` (a name or an id); without it, the ledger last open in Paylist |
| `manage_ledger` | Make a ledger; as its owner, rename it, change its currency, turn its subscriptions on or off, or delete it; or leave one shared with you |
| `ledger_people` | Who has a ledger, and their roles; its owner invites people by their account's email, changes roles and removes them |
| `get_profile` | A ledger's name and currency, the user's name, role and language, and today's date |
| `list_entries` | Entries of a month or a date range, optionally of one type or card, or with names containing some text; with their count and total, what was paid in another currency, and which subscription's renewal added each that one did |
| `add_entries` | Add entries, all or none. The date defaults to today; a new type or card becomes an option; with a `currency`, the amount is converted at that day's rate and what was paid kept |
| `update_entry` | Change the fields given, the amount in a `currency` too |
| `delete_entries` | Delete entries by id; or, with `restore`, bring back ones deleted (or refunded in full) in the last 30 days, as they were: same id, history, renewal link |
| `refund` | Record a refund the way the ledger's Refund form does: a purchase from the last 120 days with the same name and amount is deleted; with several, they come back to pick from; with none, the refund is added as a negative amount under the type, card and date given. Given a purchase's id and less than it cost, takes that part off it; all of a subscription's latest renewal refunded cancels the subscription; `new` adds it as its own; a `currency` converts it |
| `get_history` | An entry's history: who created and changed it, through what, and every change from what to what; and the subscription whose renewal added it. Or a subscription's: each change, renewal confirmed, skipped or taken back, renewal's entry deleted, cancelling and resuming |
| `suggest_entries` | Names used before that contain some text, with how each was last entered (type, card, amount, currency), to fill in what the user leaves out; with `refunds`, the names of refunds recorded as their own entries too |
| `list_options` | The types and cards, in their order, with their colors, how many entries use each and when one last did |
| `manage_option` | Create, rename, recolor, delete or reorder the types or cards; renaming carries through to every entry |
| `get_stats` | A month's total, change from the same days of the month before and from the usual, daily totals, the usual month day by day, totals by type and by card, each type month by month, and the year against the last |
| `list_months` | Every month with entries, with its total and count |
| `get_exchange_rate` | What one currency is worth in another on a day |
| `channels` | Where the user is sent messages: list, add, change, remove or test a webhook (with headers of their own), Slack, Discord, Feishu, DingTalk, WeCom, Bark or ntfy channel |
| `ledger_reports` | The reports the user gets of a ledger, brief notes on how a day, week or month compares with the usual, and reminders of renewals: turn them on or off, set their time, time zone, language, channels, whether AI adds a suggestion and how many days before a renewal its reminder comes, or preview or send one now |
| `list_subscriptions` | The ledger's subscriptions, those due to be confirmed first, with when each renews next and what it comes to a month; their totals a month and a year, and what they're to renew for in each of the twelve months ahead; with a month, its renewals, paid and to come, what of its spending they were, and the year up to it: what the renewals came to and what the running ones came to a month in each month, and the prices that changed; with an id, that subscription's renewals |
| `manage_subscription` | Add, change, cancel, resume or delete a subscription: its name, amount and currency, how often it renews, when it started or when it renews next, its type and card, and whether its renewals go into the ledger |
| `list_renewals` | The ledger's renewals across its subscriptions, as the Subscriptions page shows them: when each was due and paid, what it came to, the entry it added, or skipped, and its note; by month, by year or by subscription |
| `renew_subscription` | Confirm a subscription's renewal as paid (when and how much, in any currency; an entry unless paid from a balance), skip it, undo the latest, or put right one confirmed before (when it was paid, what it came to, how, a note; its entry changes with it; optionally its price from now on), or add an extra cost to one (onto it when paid the same way, else an entry of its own; the next renewal isn't affected); refund one paid from a balance, back to that balance (part, or all, cancelling it when it was the latest), or take that refund back |

Everything you can do with your ledgers in Paylist, an agent can do through these tools; the subscription tools refuse a ledger whose owner has turned subscriptions off. Account settings, passwords, model keys, tokens and the server's accounts stay in the app.

A token reaches only its owner's ledgers, those shared with them included, with the same role they have in the app, and can be revoked at any time.

## Reports

Paylist can send you a brief note on a ledger's spending: how the day, week or month compares with the usual, and the types that rose or fell most.

```
💰 Paylist Report · Personal

Yesterday (Tue, Nov 24)
  Total ¥245.50
  ↑ much higher than usual (¥105.20 a day)

Month so far
  Total ¥3,210.00
  ↑ higher than usual (¥2,720.00 by now)

By type, month so far
    ↑ Shopping +133%
    ↓ Transport -76%
```

- **Channels**, in **Settings → Channels**, are where it goes: a webhook (sent Paylist's JSON, with headers of your own such as `Authorization`, kept encrypted and never shown again), Slack, Discord, Feishu, DingTalk, WeCom, Bark or ntfy. **Test** sends one a short message; one that fails says why.
- **Reports**, in each ledger's **Ledger settings**, are yours to choose, on a shared ledger too: **daily** (yesterday against a usual day, and the month so far), **weekly** on Mondays (last week against the eight before) and **monthly** on the 1st (last month against the usual month), at the time and in the language you pick, to the channels you pick. **Send now** sends one at once.
- **Renewals** reminds you of subscriptions renewing in 3 days (or on the day, or 1, 2 or 7 days ahead), with those still waiting to be confirmed; it's set in Ledger settings → Subscriptions.
- **AI suggestion**: with an AI model chosen in Settings and the switch on, it ends the note with a short paragraph on what was unusual, such as what is behind the types that rose or fell (one large purchase, many small ones, something new), and a suggestion or two for the next day, week or month to keep spending below its usual, or at least at it. A daily or weekly one also looks at where the month is heading: when a few heavy days or weeks are pushing it over its usual, it says how to pace the rest of it. A monthly one also sets the month in its year, against last year's same months. Before writing, it can look into the ledger (its entries and months before) through the MCP tools that only read it. When the provider can't be reached, fails on its side or limits requests, Paylist tries again twice, 10 and 30 seconds later; if the suggestion still can't be written, the report goes out with a line saying why in its place (the provider down, the API key turned down, …). The report then ends with a link to the agent page, to ask more: the address set by `PAYLIST_PUBLIC_URL`, or else the one Paylist was last opened at.

## Ledgers, shared

Everyone starts with a personal ledger and can make more, such as one for the household or a trip, each with its own entries, types, cards and currency.

- **Switch** from the ledger's name at the top of the sidebar; the same menu makes a new ledger and opens the open one's **Ledger settings**.
- **Ledger settings** hold its name and currency, the people who have it, and its types and cards, and end with deleting it (or leaving one shared with you).
- **Share** a ledger by the email of someone's Paylist account on the same server, as an **editor**, who changes it as the owner does, or a **viewer**, who only reads it. Only the owner renames it, changes its currency, shares it or deletes it.

The agent works on the ledger that's open; over MCP, on the ledger last open in Paylist, or one named by its name.

One server holds everyone, each with their own ledgers, model and key. The first person to open a new server becomes its admin and adds the others in **Settings → Accounts**.

## Get started

### Try the demo

You need [Go](https://go.dev/dl/) 1.27+ and [Node.js](https://nodejs.org/) 20+ (or Docker, which `make` uses to build the web app when Node is missing).

```sh
make demo
```

Open <http://localhost:8080> and sign in as `demo@admin.com` / `admin`. The demo account comes with six months of made-up spending, and an offline **Demo model** for the agent that needs no key (it understands `add <name> <amount> [type] [card]`). `make demo-reset` starts it over. The demo password is short, so keep it on your own machine.

### Run it with Docker

```sh
docker run -d --name paylist --restart unless-stopped \
  -p 8080:8080 -v paylist-data:/data xavierniu/paylist
```

Open <http://localhost:8080> and create the admin account; whoever opens a new server first becomes its admin, so do it right away, or create it up front with `-e PAYLIST_ADMIN_EMAIL=you@example.com -e PAYLIST_ADMIN_PASSWORD='a long password'`.

Behind an HTTPS proxy (Caddy, nginx), also set `-e PAYLIST_SECURE_COOKIES=1 -e PAYLIST_PUBLIC_URL=https://pay.example.com`.

Images are built for amd64 and arm64 from every push to `main` (`latest`) and every `v*` tag. To build your own: `docker build -t paylist .`

### Back up

Everything lives in the data directory: `paylist.db`, and `secret.key`, which encrypts the stored API keys. Back them up together; without `secret.key`, everyone has to enter their API key again.

## Configuration

| Flag / env | Default | Meaning |
|---|---|---|
| `-addr` / `PAYLIST_ADDR` | `127.0.0.1:8080` (`0.0.0.0:8080` in Docker) | Listen address |
| `-data` / `PAYLIST_DATA` | `./data` (`/data` in Docker) | Holds `paylist.db` and `secret.key` |
| `PAYLIST_SECRET` | generated into `secret.key` | 32-byte key (hex or base64) that encrypts stored API keys |
| `PAYLIST_ADMIN_EMAIL`, `PAYLIST_ADMIN_PASSWORD` | unset | Create this admin on first start (only while there are no accounts) |
| `PAYLIST_SECURE_COOKIES=1` | off | Mark the session cookie `Secure`; set it when serving over HTTPS |
| `PAYLIST_PUBLIC_URL` | from the requests | How people reach the server: the MCP address, and the link at the end of a report. Without it, the address the app was last opened at |
| `-static` / `PAYLIST_STATIC_DIR` | embedded | Serve the web app from a directory instead, such as `web/dist` |
| `PAYLIST_DEV_FAKE=1` | off | Offer the offline demo model. For demos and tests only |
| `PAYLIST_DEMO_SEED=1` | off | Fill the `PAYLIST_ADMIN_EMAIL` account's empty ledger with demo data |

Accounts can also be managed from the command line:

```sh
paylist user add -email you@example.com [-name "You"] [-admin]
paylist user list
paylist user passwd -email you@example.com
paylist user delete -email you@example.com
```

## Development

```sh
make build        # the web app (web/ui → web/dist), then ./paylist with it embedded
make test         # go vet and the Go tests
make demo         # the demo server on :8080
make ui-dev       # the web app with hot reload on :5173, using the API on :8080
```

```
cmd/paylist/        main: serve, the `user` subcommands, and the demo data
internal/store/     SQLite: users, sessions, tokens, entries, options, statistics, agent chats; API-key encryption
internal/server/    HTTP API, sessions and CSRF guard, the MCP server (mcp.go), the agent endpoint (agentchat.go)
internal/agent/     the agent loop: the model, with the MCP server's tools through an MCP client session
internal/provider/  model adapters: Anthropic (official Go SDK), OpenAI-compatible (Chat Completions with tools), the demo model
web/ui/             the web app: React, TypeScript, Tailwind CSS and shadcn/ui, built by Vite into web/dist
web/embed.go        embeds web/dist into the binary
```

The agent's model runs on the server, with the key stored there: each turn opens an MCP client session to an in-memory MCP server for the signed-in user, lists its tools, and loops (model → tool calls → results) until the model answers, streaming text and tool activity to the browser as newline-delimited JSON. With Claude it runs at medium effort with prompt caching, and preserves earlier assistant turns as written.
