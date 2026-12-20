# Reports

A brief note on a ledger's spending: how the day, week or month compares with the usual, and the types that rose or fell most.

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

## Channels

In **Settings → Channels**: a webhook (sent Paylist's JSON, with headers of your own such as `Authorization`, kept encrypted and never shown again), Slack, Discord, Feishu, DingTalk, WeCom, Bark or ntfy. **Test** sends one a short message; one that fails says why. Headers kept go only to the address they were given for: changing a webhook's address, give their values again. Only public internet addresses are reached, unless the server allows private ones ([Running on a public server](security.md#what-the-server-connects-to)).

## Reports

In each ledger's **Ledger settings**, yours to choose, on a shared ledger too:

- **Daily**: yesterday against a usual day, and the month so far.
- **Weekly**, on Mondays: last week against the eight before.
- **Monthly**, on the 1st: last month against the usual month.

Each at the time and in the language you pick, to the channels you pick. **Send now** sends one at once. With a slow AI model, writing the suggestion can take minutes: the page waits, the answer kept alive meanwhile so a proxy doesn't close it, and the report goes out even if the page is closed.

**Renewals** reminds you every day of subscriptions renewing within 3 days (or 1, 2 or 7 days, or only on the day), with those still waiting to be confirmed; one renewed early or cancelled drops out. It's set in Ledger settings → Subscriptions.

## AI suggestion

With a default AI model in Settings and the switch on, the note ends with a short paragraph on what was unusual, such as what is behind the types that rose or fell (one large purchase, many small ones, something new), and a suggestion or two for keeping the next day, week or month at or below its usual.

- A daily or weekly one also looks at where the month is heading: when a few heavy days or weeks are pushing it over its usual, it says how to pace the rest of it.
- A monthly one also sets the month in its year, against last year's same months.
- Before writing, it can look into the ledger (its entries and months before) through the MCP tools that only read it, and only into this ledger, not your others.
- When the provider can't be reached, fails on its side or limits requests, Paylist tries again twice, 10 and 30 seconds later. If the suggestion still can't be written, the report goes out with a line saying why in its place (the provider down, the API key turned down, …).
- The report ends with a link to the agent page, to ask more: the public URL set (in **Settings → Server**, or `PAYLIST_PUBLIC_URL`), or else the address Paylist was last opened at.
