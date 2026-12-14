# Spending

The ledger's entries, one month as a table, edited in place like a spreadsheet.

## Adding

- **Press N** anywhere to add an entry. **Shift+Enter** adds it and keeps the form open for the next one, listing those added so far to change or delete.
- As you type a name, it offers the ones you've used before (by pinyin too: "kf" finds 咖啡), filling in the type, currency and last amount. The card stays as it is.
- **Sums in amounts.** Any amount field takes a sum, such as `36.8-0.31` or `(20+15)/2` (× and ÷ too, and full-width signs). It shows the result as you type, becomes it when you leave the field, and is saved to the cent (36.49).
- **Another currency.** Choose it at the bottom of the form and type the amount in it. Paylist converts it at that day's rate and saves it in the ledger's currency, with what you paid beside it (US$12.50) in the ledger; in Overview's lists of entries (of a day, a type, a card or a month), it shows when you hover the amount. Rates are the European Central Bank's, from [Frankfurter](https://frankfurter.dev), or for currencies it doesn't cover, today's from [ExchangeRate-API](https://www.exchangerate-api.com).

## Refunds

**Press R** for a refund, filled in like a new entry.

- A purchase from the last 120 days with the same name and amount is deleted (with Undo). With several, you pick one.
- With none, the refund is added as a negative amount.
- Picking a purchase and entering less than it cost takes that part off it.
- A subscription renewal's entry refunded in full takes the renewal with it; see [Subscriptions](subscriptions.md#refunds).

## Changing and deleting

- Click any cell to change it; Enter or Esc saves. Types and cards are colored options, found by name or pinyin; a new name is created once you confirm it.
- **Deleting** asks first, then offers Undo, which brings the entries back as they were: their id, their history, and the renewal that added one. Deleted entries can be brought back for 30 days.
- Each entry keeps a **history**: who created it, who changed what from what to what, and through what (the app, the agent, MCP).

## Finding

- **Filter** by name, type, amount, date or card, each a chip you can change.
- **Sort** by date, amount or name, and set the one you like as the default.
- Search, select rows to delete several at once, and export the month as CSV.
- The header keeps the month to date and the change from last month in view. The sidebar keeps this month's spending by type (the five largest, then Show all) and your recent months a click away.
