# MCP

Paylist is an MCP server. Create a token in **Settings → Agent access** and connect Claude Code, Codex, Cursor or any MCP client:

```sh
claude mcp add --transport http paylist https://pay.example.com/mcp \
  --header "Authorization: Bearer plt_…"
```

A token reaches only its owner's ledgers, those shared with them included, with the same role they have in the app, and can be revoked at any time.

## Tools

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
| `refund` | Record a refund the way the ledger's Refund form does: a purchase from the last 120 days with the same name and amount is deleted; with several, they come back to pick from; with none, the refund is added as a negative amount under the type, card and date given. Given a purchase's id and less than it cost, takes that part off it; for a subscription's renewal, `cancel` says whether the subscription ends with it (refund and cancel) or runs on (refund only), left out ending it only when all of its latest renewal comes back; `new` adds it as its own; a `currency` converts it |
| `get_history` | An entry's history: who created and changed it, through what, and every change from what to what; and the subscription whose renewal added it. Or a subscription's: each change, renewal confirmed, skipped or taken back, renewal's entry deleted, cancelling and resuming |
| `suggest_entries` | Names used before that contain some text, with how each was last entered (type, card, amount, currency), to fill in what the user leaves out; with `refunds`, the names of refunds recorded as their own entries too |
| `list_options` | The types and cards, in their order, with their colors, how many entries use each and when one last did |
| `manage_option` | Create, rename, recolor, delete or reorder the types or cards; renaming carries through to every entry |
| `get_stats` | A month's total, change from the same days of the month before and from the usual, daily totals, the usual month day by day, totals by type and by card, each type month by month, and the year against the last |
| `list_months` | Every month with entries, with its total and count |
| `get_exchange_rate` | What one currency is worth in another on a day |
| `channels` | Where the user is sent messages: list, add, change, remove or test a webhook (with headers of their own, given again with a new address), Slack, Discord, Feishu, DingTalk, WeCom, Bark or ntfy channel |
| `ledger_reports` | The reports the user gets of a ledger, brief notes on how a day, week or month compares with the usual, and reminders of renewals: turn them on or off, set their time, time zone, language, channels, whether AI adds a suggestion and how many days before a renewal its daily reminders start, or preview or send one now |
| `list_subscriptions` | The ledger's subscriptions, those due to be confirmed first, with when each renews next and what it comes to a month (at its price, and what it really came to over the last 12 months, extra costs and refunds counted); their totals a month and a year, and what they're to renew for in each of the twelve months ahead; with a month, its renewals, paid and to come, what of its spending they were, and the year up to it: what the renewals came to and what the running ones came to a month in each month, and the prices that changed; with an id, that subscription's renewals |
| `manage_subscription` | Add, change, cancel, resume or delete a subscription: its name, amount and currency, how often it renews, when it started or when it renews next, its type and card, and whether its renewals go into the ledger |
| `list_renewals` | The ledger's renewals across its subscriptions, as the Subscriptions page shows them: when each was due and paid, what it came to, the entry it added, or skipped, and its note; by month, by year or by subscription |
| `renew_subscription` | Confirm a subscription's renewal as paid (when and how much, in any currency; an entry unless paid from a balance; with `last_extra`, an extra cost of the last cycle billed with it; with `cycle_start`, when its cycle really started, the next renewal a cycle on), skip it, undo the latest, or put right one confirmed before (when it was paid, what it came to, how, a note; its entry changes with it; optionally its price from now on), or add an extra cost, on its day, to the renewal whose cycle that falls in, or one named (onto it when paid the same way, on a card only in the month it was paid, else an entry of its own; the next renewal isn't affected); refund one paid from a balance, back to that balance (part, or all; `cancel` as `refund`'s), or take that refund back |

Everything you can do with your ledgers in Paylist, an agent can do through these tools. The subscription tools refuse a ledger whose owner has turned subscriptions off. Account settings, passwords, model keys, tokens and the server's accounts stay in the app.

The agent page uses the same tools, through an in-memory MCP server; see [agent.md](agent.md#how-it-runs).
