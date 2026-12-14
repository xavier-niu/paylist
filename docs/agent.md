# Agent

Chat with an assistant that works on the open ledger:

> add lunch 35 and a metro ride 4.5 today, paid by card
>
> I got 299 back for the headphones
>
> compare this month with last month, type by type
>
> at this rate, what will I spend this month?

- **Bring your own key**: Anthropic (Claude), OpenAI, DeepSeek, OpenRouter, Qwen, Moonshot, Ollama, or any other OpenAI-compatible API with tool calling. Keys are stored encrypted on your server and never sent back to the browser. A model on a private address (a local Ollama) needs an admin to allow private addresses ([Running on a public server](security.md#what-the-server-connects-to)).
- **Several models**: save up to 20, each with its own name, service, model and key, mark one the default, and pick another for a conversation ([Saved models](#saved-models)).
- It uses the same [MCP tools](mcp.md) as outside agents, and you see every call it makes, with what went in and what came back.
- It works in the background: leave the page, or close it, and the turn goes on. The sidebar shows the agent at work, and a note says when it has replied. A turn that makes no progress for five minutes is closed.
- Conversations are saved as they go, so you can pick one up later.
- **Share** a conversation with the people in a ledger: they read it through a link, but can't continue it.

## Sharing a conversation

**Share**, above a conversation, shares it with the people in the ledger open, and copies its link (`#/agent/shared/…`). Whoever opens the link signs in, and reads the conversation as it is then, later turns included, with the tool calls. Only its owner continues it.

- Only the people in that ledger, whatever their role, can open it, and only while they're in it. Anyone else is told it's shared with a ledger they haven't joined (403 Forbidden).
- **Stop sharing** turns the link off. Shared again later, the conversation gets a new link, so the old one stays dead.
- With another ledger open, **Share with … instead** moves the share to that ledger, keeping the link.
- What the agent read from your other ledgers in the conversation is in it too: share with that in mind.
- Deleting the conversation, or the ledger, ends the share, and so does leaving the ledger (or being removed from it): share it again after coming back.

## Saved models

Settings → AI model lists the models you've saved: each one's name, service and model, with **Default** on the one used unless you pick another. Reports' suggestions use the default too.

- **Add model** sets up a new one: a service (Anthropic, OpenRouter, …), a model, its key, and for OpenRouter its routing. The same service can be saved more than once, with other models, keys or routing.
- **Name** is optional. Left empty, the model is called *service:model*, such as `OpenRouter:deepseek/deepseek-chat`, and the name follows the model when it changes.
- **Make default** makes another one the default. The first model you save is the default.
- **Delete** takes the model's key with it. Deleting the default makes the first one left the default.
- Each key belongs to its model, and to its address: changing a model's base URL (or its kind of API) needs its key again.

On the agent page, the model's name under the message box opens the list of your saved models. A new conversation starts with the default; pick another, and the conversation goes on with it from the next message. A conversation keeps the model it was last continued with, so opening it again picks that one, unless it has since been deleted, when the default takes over.

Setups saved before models had names are your first saved models, keys and all, with the one in use the default.

## Through OpenRouter

A model on OpenRouter is often served by several providers. Settings → AI model shows, for OpenRouter:

- **Provider routing**: *Balanced* leaves the choice to OpenRouter, which weighs price against reliability; or prefer the *lowest price*, the *fastest output*, or the one *quickest to start*.
- **Try first**: providers to use before any other, by their OpenRouter slug (`deepinfra`, `novita`), in order.
- **Never use**: providers to leave out.

Should the provider chosen fail, OpenRouter uses the next one, so a turn doesn't fail with it.

Each conversation stays with one provider: its requests carry the conversation as their session, so the turns after the first go where the earlier ones are cached, and cost less. (A provider order, given in *Try first*, keeps them on its first provider anyway.) Claude models are told to cache, which they don't do on their own; most others cache by themselves.

## How it runs

The model runs on the server, with the key stored there. Each turn opens an MCP client session to an in-memory MCP server for the signed-in user, lists its tools, and loops (model → tool calls → results) until the model answers, streaming text and tool activity to the browser as newline-delimited JSON. With Claude it runs at medium effort with prompt caching, and keeps earlier assistant turns as written.

A slow model can think for a minute or two before it sends a word, and a proxy in front of the server closes a connection that says nothing for long (Cloudflare after 100 seconds, nginx after 60 by default). So while the turn is silent, the stream sends an empty line every 15 seconds, which the page skips. Should the stream break anyway, the turn goes on on the server: the page reloads the conversation and follows the turn again, and the server's log says when it happened:

```
WARN agent stream abandoned: the browser hung up; the turn goes on user=3 chat=… model=deepseek/deepseek-chat after=1m40s
```

An `after` near 60s or 100s points at the proxy's timeout; any other is the network, or the page closing.

The demo's offline **Demo model** (`PAYLIST_DEV_FAKE=1`) needs no key and understands `add <name> <amount> [type] [card]`.
