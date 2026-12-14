# Development

You need [Go](https://go.dev/dl/) 1.27+ and [Node.js](https://nodejs.org/) 20+ (or Docker, which `make` uses to build the web app when Node is missing).

```sh
make build        # the web app (web/ui → web/dist), then ./paylist with it embedded
make test         # go vet and the Go tests
make demo         # the demo server on :8080
make demo-reset   # the demo, started over
make ui-dev       # the web app with hot reload on :5173, using the API on :8080
```

## Layout

```
cmd/paylist/        main: serve, the `user` subcommands, and the demo data
internal/store/     SQLite: users, sessions, tokens, entries, options, statistics,
                    subscriptions, agent chats; API-key encryption
internal/server/    HTTP API, sessions and CSRF guard, the MCP server (mcp.go),
                    the agent endpoint (agentchat.go), reports and channels
internal/agent/     the agent loop: the model, with the MCP server's tools
                    through an MCP client session
internal/provider/  model adapters: Anthropic (official Go SDK),
                    OpenAI-compatible (Chat Completions with tools), the demo model
web/ui/             the web app: React, TypeScript, Tailwind CSS and shadcn/ui,
                    built by Vite into web/dist
web/embed.go        embeds web/dist into the binary
```

### The link card

A link to Paylist shared in iMessage, Slack and the like shows a card: the
Open Graph tags in `web/ui/index.html`, the image `web/ui/public/og.png`
(1200×630) and the home-screen icon `web/ui/public/apple-touch-icon.png`
(180×180). Previews want the image at a full address, so the server serves
the page itself (`internal/server/page.go`) and swaps `./og.png` for one
under the public URL set (`PAYLIST_PUBLIC_URL`, or Settings → Server), or the address the request came to.

## Rules

See [AGENTS.md](../AGENTS.md): MCP gets every ability the app has, every string shown is translated, the database changes only by a new migration, and the checks that must pass.

## More

- [Overview](overview.md), [Spending](spending.md), [Ledgers](ledgers.md), [Subscriptions](subscriptions.md), [Agent](agent.md), [Reports](reports.md), [MCP](mcp.md)
