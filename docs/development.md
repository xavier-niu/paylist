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

## Rules

See [AGENTS.md](../AGENTS.md): MCP gets every ability the app has, every string shown is translated, the database changes only by a new migration, and the checks that must pass.

## More

- [Overview](overview.md), [Spending](spending.md), [Ledgers](ledgers.md), [Subscriptions](subscriptions.md), [Agent](agent.md), [Reports](reports.md), [MCP](mcp.md)
