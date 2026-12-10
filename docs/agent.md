# Agent

Chat with an assistant that works on the open ledger:

> add lunch 35 and a metro ride 4.5 today, paid by card
>
> I got 299 back for the headphones
>
> compare this month with last month, type by type

- **Bring your own key**: Anthropic (Claude), OpenAI, DeepSeek, OpenRouter, Qwen, Moonshot, Ollama, or any other OpenAI-compatible API with tool calling. Keys are stored encrypted on your server and never sent back to the browser.
- It uses the same [MCP tools](mcp.md) as outside agents, and you see every call it makes, with what went in and what came back.
- It works in the background: leave the page, or close it, and the turn goes on. The sidebar shows the agent at work, and a note says when it has replied. A turn that makes no progress for five minutes is closed.
- Conversations are saved as they go, so you can pick one up later.

## How it runs

The model runs on the server, with the key stored there. Each turn opens an MCP client session to an in-memory MCP server for the signed-in user, lists its tools, and loops (model → tool calls → results) until the model answers, streaming text and tool activity to the browser as newline-delimited JSON. With Claude it runs at medium effort with prompt caching, and keeps earlier assistant turns as written.

The demo's offline **Demo model** (`PAYLIST_DEV_FAKE=1`) needs no key and understands `add <name> <amount> [type] [card]`.
