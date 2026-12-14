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

Paylist is a spending tracker you run yourself, for you or your household. Write down what you spend, see where it went each month, and let an AI agent, on your own key, keep the books. Agents you already use, such as Claude Code, can do the same over MCP.

## What it does

- **[Overview](docs/overview.md)**: the month at a glance, against last month and your usual: day by day, by type, by card, and the year.
- **[Spending](docs/spending.md)**: a month of entries, edited like a spreadsheet. Press N to add one and R for a refund. Amounts take sums (`36.8-0.31`) and other currencies.
- **[Subscriptions](docs/subscriptions.md)**: what renews, when, and what it costs you a month. Confirm each renewal when it comes; refund, cancel or add an extra cost to any of them.
- **[Agent](docs/agent.md)**: chat with an assistant that adds, fixes and answers questions about your spending, and share a conversation with the people in a ledger. Bring your own key: Anthropic, OpenAI, DeepSeek, OpenRouter, Qwen, Moonshot, Ollama or any OpenAI-compatible API.
- **[Reports](docs/reports.md)**: a short note on how your day, week or month compares with the usual, and reminders before subscriptions renew, sent to Slack, Discord, Feishu, DingTalk, WeCom, Bark, ntfy or a webhook.
- **[Ledgers](docs/ledgers.md)**: keep more than one, for the household or a trip, and share them by email with editors and viewers.
- **[MCP](docs/mcp.md)**: create a token in **Settings → Agent access** and connect Claude Code, Codex, Cursor or any MCP client. It can do whatever you can with your ledgers.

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

Behind an HTTPS proxy (Caddy, nginx), also set `-e PAYLIST_SECURE_COOKIES=1 -e PAYLIST_PUBLIC_URL=https://pay.example.com`. On the internet, see [Running on a public server](docs/security.md).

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
| `PAYLIST_PUBLIC_URL` | Settings → Server, else from the requests | How people reach the server: the MCP address, the link at the end of a report, and the image of a shared link's card. Without it, the address the app was last opened at |
| `PAYLIST_TURNSTILE_SITE_KEY`, `PAYLIST_TURNSTILE_SECRET` | Settings → Server, else off | Ask Cloudflare Turnstile's "Verify you are human" on sign-in |
| `PAYLIST_TRUSTED_PROXIES` | loopback and private addresses | The reverse proxies whose `X-Forwarded-For` and `X-Forwarded-Proto` are believed, as addresses or CIDR ranges |
| `PAYLIST_ALLOW_PRIVATE_URLS=1` or `0` | Settings → Server, else off | Let channels and AI models be on private addresses, such as a local ntfy or Ollama |
| `-static` / `PAYLIST_STATIC_DIR` | embedded | Serve the web app from a directory instead, such as `web/dist` |
| `PAYLIST_DEV_FAKE=1` | off | Offer the offline demo model. For demos and tests only |
| `PAYLIST_DEMO_SEED=1` | off | Fill the `PAYLIST_ADMIN_EMAIL` account's empty ledger with demo data |

Accounts can also be managed from the command line:

```sh
paylist user add -email you@example.com [-name "You"] [-admin]
paylist user list
paylist user passwd -email you@example.com
paylist user delete -email you@example.com
paylist settings turnstile off   # if sign-in gets stuck on "Verify you are human"
```

## Development

```sh
make build   # build ./paylist with the web app embedded
make test    # go vet and the Go tests
```

See [docs/development.md](docs/development.md).
