package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xavier-niu/paylist/internal/fx"
	"github.com/xavier-niu/paylist/internal/store"
)

// MCP: the spending ledger as a Model Context Protocol server. External agents
// (Claude Code, Codex, Cursor, …) reach it at /mcp with an agent token; the
// agent page's assistant reaches the same tools through an in-memory session
// (agentchat.go).
//
//   POST /mcp    Authorization: Bearer plt_…   (Settings → Agent access)
//
// Streamable HTTP, without sessions: each request is a whole exchange,
// answered with JSON.

const mcpInstructions = `Paylist is the user's personal spending ledger. Each entry has a name, a type, an amount, a date (YYYY-MM-DD) and the card it was paid with; type and card are choices from lists of options. The ledger is kept month by month. The user may have several ledgers, their own and others shared with them (list_ledgers); every tool takes one by name or id, and without one uses the ledger last open in Paylist. A viewer can only read a ledger. get_profile gives a ledger's currency and today's date.

Read it with list_entries (one month, a date range, a type, a card or a name), get_stats (a month's totals by day, by type and by card, against the usual and the year before, and the months before), list_months (every month with entries) and get_history (who created or changed an entry, and what; or a subscription's history). Change it with add_entries (several at once), update_entry and delete_entries (whose restore brings back entries deleted, or refunded in full, in the last 30 days). list_options shows the types and cards, with when each was last used; manage_option creates, renames, recolors, deletes or reorders them. manage_ledger makes a ledger, or renames, re-currencies, deletes or leaves one, or turns its subscriptions on or off; ledger_people shows who has one, and its owner shares it. channels sets up where the user is sent messages (webhooks, Slack, …); ledger_reports sets which of a ledger's reports (daily, weekly, monthly: a brief note on spending against the usual; and reminders of subscriptions renewing) they get on them, and when, and previews or sends one.

A ledger also keeps subscriptions: what is paid for every so many days, weeks, months or years, with when each renews next. list_subscriptions shows them, what they come to a month (at their price; and what each really came to over the last twelve months, extra costs and refunds counted), what they're expected to renew for in the months ahead, and with a month, how much of its spending they were, its renewals and how they moved over the year up to it (what they came to a month in each month, and the prices that changed); manage_subscription adds, changes, cancels (one not renewed, when its renewal comes due; before then only one refunded, ended now), resumes or deletes one. A renewal is never recorded by itself: when one comes (due), confirm it with renew_subscription once the user says it was paid (with the date and amount it actually was, and last_extra when the bill had an extra cost of the last cycle, such as calls past a phone plan's allowance), skip it, or undo the last. list_renewals lists the renewals confirmed so far across the ledger's subscriptions, by month, by year or by subscription; one charged wrongly, however long ago, is put right with renew_subscription's change, which changes its entry too, can note why, and, when the user says so (from_now_on), makes it the subscription's amount for the renewals after. Confirming adds an entry to the ledger, unless it was paid from a balance (an app store's, a wallet's) whose top-up is in the ledger already: then only the renewal is recorded. A monthly one renews on the same day each month, or a shorter month's last day. A renewal's entry is an ordinary entry named after its subscription: when part of it is paid back (by an employer, say), take that off it with refund. Refunding a renewal, ask the user whether to refund and cancel the subscription, or refund only, and say so with cancel (left out, it ends only when all of its latest renewal comes back). One paid from a balance has no entry: refund it with renew_subscription's refund, which goes back to the balance and leaves the ledger alone. What a renewal came to beyond itself in its cycle (a phone plan's calls past its allowance) is an extra cost, added with renew_subscription's extra, on the day it was paid, which decides its cycle (the renewal paid latest on or before it): onto the renewal when paid the same way (on a card, in the month the renewal was paid), or an entry of its own; the subscription's amount stays. (A ledger's owner can turn its subscriptions off, in Paylist or with manage_ledger: then these tools refuse that ledger, and its reminders stop; what it kept stays.)

Amounts are in the ledger's currency. For one paid in another, give add_entries, update_entry or refund its currency: it's converted at that day's rate (get_exchange_rate shows rates) and what was paid is kept beside it. When adding entries, reuse an existing type and card whose name fits before making new ones; when the user names something without its amount, type or card, suggest_entries shows how it was entered before. For a refund, use refund: it deletes the purchase it undoes, takes part off one picked by id, or records the refund as a negative amount when none matches (suggest_entries with refunds finds the names of refunds recorded so before). Delete only what the user asked to delete.`

// The user a tool works for, and the ledger to use when a call names none
// (empty: the one they had open last).
type mcpCallerFunc func(req *mcp.CallToolRequest) (*store.User, string, error)

type mcpListIn struct {
	Ledger string `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	Month  string `json:"month,omitempty" jsonschema:"the month to list, YYYY-MM; the current month when neither month nor from/to is given"`
	From   string `json:"from,omitempty" jsonschema:"first date to include, YYYY-MM-DD (instead of month)"`
	To     string `json:"to,omitempty" jsonschema:"last date to include, YYYY-MM-DD (instead of month)"`
	Type   string `json:"type,omitempty" jsonschema:"only entries of this type"`
	Card   string `json:"card,omitempty" jsonschema:"only entries paid with this card"`
	Query  string `json:"query,omitempty" jsonschema:"only entries whose name contains this"`
	Limit  int    `json:"limit,omitempty" jsonschema:"at most this many entries (default 500)"`
}

type mcpListOut struct {
	Entries []store.Entry `json:"entries" jsonschema:"the entries, oldest first"`
	Count   int           `json:"count"`
	Total   float64       `json:"total" jsonschema:"the sum of their amounts"`
	From    string        `json:"from,omitempty"`
	To      string        `json:"to,omitempty"`
}

type mcpNewEntry struct {
	Name     string  `json:"name" jsonschema:"what was paid for"`
	Amount   float64 `json:"amount" jsonschema:"how much, in the ledger's currency (or currency's); negative for a refund"`
	Currency string  `json:"currency,omitempty" jsonschema:"the currency the amount is in, when not the ledger's (an ISO code such as USD): it is converted at the entry's date and what was paid is kept beside it"`
	Date     string  `json:"date,omitempty" jsonschema:"YYYY-MM-DD; today when left out"`
	Type     string  `json:"type,omitempty" jsonschema:"a type option, such as Food; a new name creates the option"`
	Card     string  `json:"card,omitempty" jsonschema:"a card option, such as Cash; a new name creates the option"`
}

type mcpAddIn struct {
	Ledger  string        `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	Entries []mcpNewEntry `json:"entries" jsonschema:"the entries to add (1 to 500)"`
}

type mcpAddOut struct {
	Added []store.Entry `json:"added"`
}

type mcpUpdateIn struct {
	Ledger   string   `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	ID       int64    `json:"id" jsonschema:"the entry's id, from list_entries"`
	Name     *string  `json:"name,omitempty" jsonschema:"a new name"`
	Amount   *float64 `json:"amount,omitempty" jsonschema:"a new amount, in the ledger's currency (or currency's)"`
	Currency string   `json:"currency,omitempty" jsonschema:"the currency the new amount is in, when not the ledger's (an ISO code such as USD): it is converted at the entry's date and what was paid kept beside it; the ledger's own code forgets what was paid elsewhere"`
	Date     *string  `json:"date,omitempty" jsonschema:"a new date, YYYY-MM-DD"`
	Type     *string  `json:"type,omitempty" jsonschema:"a new type; empty for none"`
	Card     *string  `json:"card,omitempty" jsonschema:"a new card; empty for none"`
}

type mcpDeleteIn struct {
	Ledger string  `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	IDs    []int64 `json:"ids" jsonschema:"the ids of the entries to delete (or, with restore, to bring back)"`
	// Bringing back instead.
	Restore bool `json:"restore,omitempty" jsonschema:"bring back these entries, deleted or refunded in full in the last 30 days, instead of deleting them"`
}

type mcpDeleteOut struct {
	Deleted  int64         `json:"deleted" jsonschema:"how many entries were deleted"`
	Restored []store.Entry `json:"restored,omitempty" jsonschema:"with restore: the entries brought back"`
}

type mcpOptionIn struct {
	Ledger  string   `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	Kind    string   `json:"kind" jsonschema:"type or card"`
	Action  string   `json:"action" jsonschema:"create, rename, recolor, delete or reorder"`
	Name    string   `json:"name" jsonschema:"the option's name (for create, the new option's)"`
	NewName string   `json:"new_name,omitempty" jsonschema:"rename: its new name, which every entry with it gets too"`
	Color   string   `json:"color,omitempty" jsonschema:"create or recolor: gray, brown, orange, yellow, green, blue, purple, pink or red"`
	Order   []string `json:"order,omitempty" jsonschema:"reorder: every type (or card) of the ledger, by name, in the order to offer them in; name is ignored"`
}

type mcpOptionOut struct {
	Option  *store.Option `json:"option,omitempty"`
	Cleared int64         `json:"cleared,omitempty" jsonschema:"delete: how many entries lost this option"`
}

type mcpSuggestIn struct {
	Ledger string `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	Query  string `json:"query" jsonschema:"part of a name, such as coffee"`
	Limit  int    `json:"limit,omitempty" jsonschema:"at most this many names (default 6, up to 20)"`
	// The Refund form offers both.
	Refunds bool `json:"refunds,omitempty" jsonschema:"also names of refunds recorded as their own entries (negative amounts), to reuse one when recording a refund; purchases only when left out"`
}

type mcpSuggestOut struct {
	Suggestions []store.Suggestion `json:"suggestions" jsonschema:"names used before, each with its latest type, card, amount and date, and how many entries have it; names starting with the query first, then the most used"`
}

type mcpMonthsOut struct {
	Months []store.MonthTotal `json:"months" jsonschema:"every month with entries up to this one, newest first, with its total and count"`
}

type mcpRefundIn struct {
	Ledger   string   `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	ID       int64    `json:"id,omitempty" jsonschema:"a purchase's id (from list_entries, or from the matches of an earlier call), to refund that one; with an amount below its own, only that part"`
	Name     string   `json:"name,omitempty" jsonschema:"the purchase's name, as entered (case doesn't matter)"`
	Amount   *float64 `json:"amount,omitempty" jsonschema:"how much came back, in the ledger's currency (or currency's)"`
	Currency string   `json:"currency,omitempty" jsonschema:"the currency the amount came back in, when not the ledger's (an ISO code such as USD): it is converted at the refund's date for matching and recording, and what came back is kept"`
	Type     string   `json:"type,omitempty" jsonschema:"the type to record the refund under if no purchase matches"`
	Card     string   `json:"card,omitempty" jsonschema:"the card the money came back to, if no purchase matches"`
	Date     string   `json:"date,omitempty" jsonschema:"YYYY-MM-DD, the refund's date if no purchase matches; today when left out"`
	New      bool     `json:"new,omitempty" jsonschema:"add it as a refund of its own (a negative amount) even if a purchase matches"`
	Cancel   *bool    `json:"cancel,omitempty" jsonschema:"for a purchase a subscription's renewal added, a subscription renewal's refund: true ends the subscription with it (today, or the day it was due if that has come), whatever came back; false keeps it running, even refunded in full. Left out, it ends only when all of its latest renewal comes back. Ask the user: refund and cancel, or refund only"`
}

type mcpHistoryIn struct {
	Ledger string `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	ID     int64  `json:"id,omitempty" jsonschema:"the entry's id, from list_entries"`
	// Instead of id: a subscription's history.
	Subscription int64 `json:"subscription,omitempty" jsonschema:"instead of id: a subscription's id (from list_subscriptions), for its history"`
}
type mcpHistoryOut struct {
	Events []store.EntryEvent `json:"events"`
	// Added by confirming a subscription's renewal: which one.
	Subscription *store.EntrySubscription `json:"subscription,omitempty" jsonschema:"the subscription whose renewal added the entry, when one did"`
}
type mcpRateIn struct {
	From string `json:"from" jsonschema:"the currency to convert from, an ISO code such as USD"`
	To   string `json:"to" jsonschema:"the currency to convert to, such as the ledger's (get_profile)"`
	Date string `json:"date,omitempty" jsonschema:"YYYY-MM-DD; today when left out"`
}
type mcpManageLedgerIn struct {
	Action   string `json:"action" jsonschema:"create, rename, currency, subscriptions, delete or leave"`
	Ledger   string `json:"ledger,omitempty" jsonschema:"the ledger to rename, change, delete or leave, by name or id; the one last open in Paylist when left out"`
	Name     string `json:"name,omitempty" jsonschema:"create: the new ledger's name; rename: its new name"`
	Currency string `json:"currency,omitempty" jsonschema:"create or currency: an ISO code such as CNY or USD (create: the user's usual one when left out)"`
	// Subscriptions turns them on or off for the ledger.
	Subscriptions string `json:"subscriptions,omitempty" jsonschema:"subscriptions: on or off, for everyone who has the ledger (off: its subscriptions are kept, but the subscription tools refuse it)"`
}
type mcpManageLedgerOut struct {
	Ledger *store.Ledger `json:"ledger,omitempty"`
	Done   bool          `json:"done,omitempty"` // deleted, or left
}
type mcpPeopleIn struct {
	Ledger string `json:"ledger,omitempty" jsonschema:"the ledger, by name or id; the one last open in Paylist when left out"`
	Action string `json:"action,omitempty" jsonschema:"list (the default), invite, set_role or remove"`
	Email  string `json:"email,omitempty" jsonschema:"invite, set_role or remove: the person's Paylist account email"`
	Role   string `json:"role,omitempty" jsonschema:"invite or set_role: editor (changes it like the owner) or viewer (only reads it)"`
}
type mcpPeopleOut struct {
	Ledger string               `json:"ledger"`
	People []store.LedgerMember `json:"people"`
}

type mcpProfileOut struct {
	Name     string `json:"name,omitempty"`
	Ledger   string `json:"ledger" jsonschema:"the ledger this answer is about"`
	Role     string `json:"role" jsonschema:"the user's role in it: owner, editor or viewer (a viewer can only read)"`
	Currency string `json:"currency" jsonschema:"the ISO 4217 code the ledger's amounts are in, such as CNY or USD"`
	Language string `json:"language" jsonschema:"en, zh, or system (the browser's)"`
	Today    string `json:"today" jsonschema:"today's date, YYYY-MM-DD"`
	Weekday  string `json:"weekday"`
}

type mcpSubsIn struct {
	Ledger string `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	Month  string `json:"month,omitempty" jsonschema:"a month, YYYY-MM: its renewals come too, those confirmed (paid or skipped) and those to come (due or upcoming), with their totals, what the renewals came to in each of the twelve months up to it, what the running subscriptions came to a month in each of those months (cost: the trend), the prices that changed in them, and what of the ledger's spending in the month the subscriptions' entries came to"`
	ID     int64  `json:"id,omitempty" jsonschema:"a subscription's id: its renewals come too, the latest first"`
}

type mcpSubsOut struct {
	subscriptionList
	Renewals []store.Renewal `json:"renewals,omitempty" jsonschema:"with id: the subscription's renewals, the latest first: when each was due and paid, what it was in the ledger's currency (and in another), the entry it added (none when paid from a balance), or skipped"`
}

type mcpManageSubIn struct {
	Ledger    string   `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	Action    string   `json:"action" jsonschema:"create, update, cancel, resume or delete"`
	ID        int64    `json:"id,omitempty" jsonschema:"update, cancel, resume or delete: the subscription's id, from list_subscriptions"`
	Name      *string  `json:"name,omitempty" jsonschema:"create or update: what it is, such as Netflix; its renewals' entries get this name"`
	Amount    *float64 `json:"amount,omitempty" jsonschema:"create or update: what each renewal costs, in its currency"`
	Currency  *string  `json:"currency,omitempty" jsonschema:"create or update: the currency it's charged in, an ISO code such as USD; the ledger's when left out"`
	Type      *string  `json:"type,omitempty" jsonschema:"create or update: the type its renewals' entries get; a new name creates the option"`
	Card      *string  `json:"card,omitempty" jsonschema:"create or update: the card it's paid with, which its renewals' entries get (none for one paid from a balance, in_ledger false); a new name creates the option"`
	Every     *int     `json:"every,omitempty" jsonschema:"create or update: it renews every this many units (1 by default)"`
	Unit      *string  `json:"unit,omitempty" jsonschema:"create or update: day, week, month (the default) or year"`
	NextDate  *string  `json:"next_date,omitempty" jsonschema:"create, update or resume: when it renews next, YYYY-MM-DD; for months and years, its day becomes the day of the month it renews on"`
	StartedOn *string  `json:"started_on,omitempty" jsonschema:"create or update: the day it started (was first paid), YYYY-MM-DD, not after today; kept and shown with it, empty to forget it. Creating without next_date, it renews on this day of the month: still in its first cycle (a cycle on from this day hasn't come), this day is its first payment, recorded as paid at once (a renewal at its amount, with its entry unless in_ledger is false); else it renews next on the first such day from today"`
	InLedger  *bool    `json:"in_ledger,omitempty" jsonschema:"create or update: whether confirming a renewal adds an entry (true by default); false for one paid from a balance, such as an app store's or a wallet's, whose top-up is in the ledger already"`
	Note      *string  `json:"note,omitempty" jsonschema:"create or update: a note, such as the account it's on"`
	Date      string   `json:"date,omitempty" jsonschema:"cancel: the day it ended. Left out: the day it was due, for one waiting to be confirmed; today otherwise"`
}

type mcpManageSubOut struct {
	Subscription *store.Subscription `json:"subscription,omitempty"`
	Deleted      bool                `json:"deleted,omitempty"`
}

type mcpRenewIn struct {
	Ledger     string        `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	ID         int64         `json:"id" jsonschema:"the subscription's id, from list_subscriptions"`
	Action     string        `json:"action,omitempty" jsonschema:"confirm (the default): its next renewal was paid; skip: it wasn't charged this time; undo: take back its latest renewal, confirmed or skipped (deleting the entry it added), or, with an extra's renewal_id, remove that extra cost; extra: an extra cost of a renewal, beyond what it came to (amount; date; renewal_id, left out: the one whose cycle date falls in); refund: what came back of a renewal paid from a balance, back to that balance (amount, in its currency: part; left out: all; renewal_id, the latest paid when left out); restore: take back a refund in full (renewal_id); change: put right a renewal confirmed before (renewal_id), any one, however old: when it was paid, what it came to"`
	RenewalID  int64         `json:"renewal_id,omitempty" jsonschema:"change: the renewal's id, from list_renewals (or list_subscriptions with id). extra: the renewal it's an extra cost of; left out, the one whose cycle date falls in (paid latest on or before it: a cost from the day before a renewal is the cycle before's). undo: an extra cost's id, to remove it alone; left out, the latest renewal is taken back"`
	Date       string        `json:"date,omitempty" jsonschema:"confirm: when it was paid, YYYY-MM-DD; the day it was due when left out. change: when it was paid, unchanged when left out. extra: when it was paid; today when left out. Paid the same way, on a card, in the month the renewal was paid it goes onto it; in another, it's an entry of its own on that day"`
	Amount     *float64      `json:"amount,omitempty" jsonschema:"confirm: what was paid, in currency; the subscription's amount when left out. It becomes the subscription's amount, for the renewals after. change: what it really came to, in currency; unchanged when left out (the subscription's amount stays as it is, unless from_now_on). extra: what it came to. refund: what came back, in the renewal's currency; all of it when left out"`
	Currency   string        `json:"currency,omitempty" jsonschema:"confirm, change or extra: the currency amount is in; the subscription's when left out (extra: the renewal's). Another than the ledger's is converted at the date's rate, and what was paid kept beside it; if no rate can be found, give the amount in the ledger's currency"`
	InLedger   *bool         `json:"in_ledger,omitempty" jsonschema:"confirm: whether it adds an entry to the ledger; the subscription's setting when left out (false: paid from a balance). change: how it was paid: true, with a card, adds its entry when it had none; false, from a balance, deletes its entry (it can be brought back); unchanged when left out"`
	Type       *string       `json:"type,omitempty" jsonschema:"confirm or change: the entry's type; the subscription's when left out (change: unchanged)"`
	Card       *string       `json:"card,omitempty" jsonschema:"confirm or change: the entry's card; the subscription's when left out (change: unchanged)"`
	NextDate   string        `json:"next_date,omitempty" jsonschema:"confirm or skip: when it renews after, YYYY-MM-DD; the subscription's following date when left out (the same day of the month, or a shorter month's last)"`
	CycleStart string        `json:"cycle_start,omitempty" jsonschema:"confirm: when the cycle this renewal pays for really started, YYYY-MM-DD, when not the day it was due (the provider billed a few days late, say): it renews next a cycle after it, on its day of the month from then on. Instead of next_date"`
	Note       *string       `json:"note,omitempty" jsonschema:"change: the renewal's note, such as why it was put right (up to 500 characters); unchanged when left out, empty to clear it. extra: what the extra cost was for"`
	FromNowOn  bool          `json:"from_now_on,omitempty" jsonschema:"change: true makes what this renewal came to (in the subscription's currency) the subscription's amount, for the renewals after; false or left out: only this renewal changes. Ask the user which they mean"`
	LastExtra  *mcpLastExtra `json:"last_extra,omitempty" jsonschema:"confirm: an extra cost of the last cycle billed with this renewal (a phone plan's calls past last cycle's allowance), recorded with it: of the renewal paid before this one, on this one's day. Paid as that renewal was it goes onto it (on a card, only in the month it was paid), else it's an entry of its own; out.extra shows it"`
	Cancel     *bool         `json:"cancel,omitempty" jsonschema:"refund: a subscription renewal's refund: true ends the subscription with it (today, or the day it was due if that has come), whatever came back; false keeps it running, even refunded in full. Left out, it ends only when all of its latest renewal comes back. Ask the user: refund and cancel, or refund only"`
}

// mcpLastExtra is an extra cost of the last cycle, confirmed with a renewal.
type mcpLastExtra struct {
	Amount   float64 `json:"amount" jsonschema:"what it came to, in currency: more than zero"`
	Currency string  `json:"currency,omitempty" jsonschema:"the currency amount is in; the last renewal's when left out. Another than the ledger's is converted at the renewal day's rate"`
	InLedger *bool   `json:"in_ledger,omitempty" jsonschema:"how it was paid: true, with a card (an entry), false from a balance (none); as the last renewal was when left out"`
	Card     *string `json:"card,omitempty" jsonschema:"the card it was paid with; the last renewal's when left out"`
	Note     *string `json:"note,omitempty" jsonschema:"what it was for"`
}

type mcpRenewalsIn struct {
	Ledger       string `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	Year         string `json:"year,omitempty" jsonschema:"only those of a year, YYYY, by when each was paid (or due, for one skipped); every year when neither year nor month is given"`
	Month        string `json:"month,omitempty" jsonschema:"only those of a month, YYYY-MM, by when each was paid (or due, for one skipped), as Paylist's Subscriptions page shows a month; instead of year"`
	Subscription int64  `json:"subscription,omitempty" jsonschema:"only one subscription's, by its id from list_subscriptions"`
}

// errNoRenewal is a change asked of a renewal the subscription doesn't have.
var errNoRenewal = errors.New("no such renewal")

// mcpChangeRenewal puts right a confirmed renewal: its date, and its amount
// in the currency given (converted at the date's rate).
// mcpRefundRenewal refunds a renewal paid from a balance (the latest paid,
// unless renewal_id says which): part of it (amount, in its currency), or
// all. One with an entry is refunded through it, with refund.
func (s *Server) mcpRefundRenewal(ctx context.Context, l *store.Ledger, in mcpRenewIn, today time.Time) (*store.Renewal, *store.Subscription, error) {
	st := s.opts.Store
	rs, err := st.Renewals(ctx, l.ID, in.ID)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(rs, func(r store.Renewal) bool {
		if in.RenewalID != 0 {
			return r.ID == in.RenewalID
		}
		return !r.Skipped && r.ExtraOf == nil
	})
	if i < 0 {
		return nil, nil, errNoRenewal
	}
	if rs[i].EntryID != nil {
		return nil, nil, fmt.Errorf("renewal %d added entry %d to the ledger: refund that entry with refund (id %d)", rs[i].ID, *rs[i].EntryID, *rs[i].EntryID)
	}
	res, err := st.RefundRenewal(ctx, l.ID, in.ID, rs[i].ID, in.Amount, in.Cancel, today)
	if err != nil {
		return nil, nil, err
	}
	rn := res.Removed
	if res.Reduced != nil {
		rn = &res.Reduced.Renewal
	}
	sb, err := st.GetSubscription(ctx, l.ID, in.ID, today)
	return rn, sb, err
}

// mcpLastExtraIn is last_extra as the store takes it: in the last renewal's
// currency unless said otherwise, converted at the rate of the day the
// renewal being confirmed was paid.
func (s *Server) mcpLastExtraIn(ctx context.Context, l *store.Ledger, in mcpRenewIn, ri store.RenewInput) (*store.ExtraInput, error) {
	x := in.LastExtra
	if x.Amount <= 0 {
		return nil, errors.New("say what last cycle's extra cost came to: last_extra.amount, more than zero")
	}
	if ri.Skip {
		return nil, errors.New("an extra cost of the last cycle comes with a renewal paid, not one skipped")
	}
	cur := l.Currency
	if rs, err := s.opts.Store.Renewals(ctx, l.ID, in.ID); err == nil {
		if i := slices.IndexFunc(rs, func(r store.Renewal) bool { return !r.Skipped && r.ExtraOf == nil }); i >= 0 && rs[i].OrigCurrency != "" {
			cur = rs[i].OrigCurrency
		}
	}
	if c := strings.TrimSpace(x.Currency); c != "" {
		cur = strings.ToUpper(c)
	}
	v, orig, origCur, err := s.inLedgerCurrency(ctx, l, cur, x.Amount, *ri.Date)
	if err != nil {
		return nil, err
	}
	return &store.ExtraInput{Amount: v, OrigAmount: orig, OrigCurrency: origCur, InLedger: x.InLedger, Card: x.Card, Note: x.Note}, nil
}

// mcpRenewalExtra adds an extra cost to a renewal (the one whose cycle its
// date falls in, unless renewal_id says which): onto it when paid as it was,
// or an entry of its own.
func (s *Server) mcpRenewalExtra(ctx context.Context, l *store.Ledger, in mcpRenewIn, today time.Time) (*store.Renewal, *store.Subscription, error) {
	sb, err := s.opts.Store.GetSubscription(ctx, l.ID, in.ID, today)
	if err != nil {
		return nil, nil, err
	}
	if in.Amount == nil || *in.Amount <= 0 {
		return nil, nil, errors.New("say what the extra cost came to: amount, more than zero")
	}
	date := strings.TrimSpace(in.Date)
	if date == "" {
		date = today.Format("2006-01-02")
	}
	rs, err := s.opts.Store.Renewals(ctx, l.ID, sb.ID)
	if err != nil {
		return nil, nil, err
	}
	// The one named; else the one whose cycle its date falls in: paid latest on or before it.
	of := in.RenewalID
	if of == 0 {
		on, err := s.opts.Store.RenewalOn(ctx, l.ID, sb.ID, date)
		if err != nil {
			return nil, nil, err
		}
		of = on.ID
	}
	i := slices.IndexFunc(rs, func(r store.Renewal) bool { return r.ID == of })
	if i < 0 {
		return nil, nil, errNoRenewal
	}
	// In the renewal's currency, unless said otherwise.
	cur := l.Currency
	if rs[i].OrigCurrency != "" {
		cur = rs[i].OrigCurrency
	}
	if c := strings.TrimSpace(in.Currency); c != "" {
		cur = strings.ToUpper(c)
	}
	v, orig, origCur, err := s.inLedgerCurrency(ctx, l, cur, *in.Amount, date)
	if err != nil {
		return nil, nil, err
	}
	rn, err := s.opts.Store.AddRenewalExtra(ctx, l.ID, sb.ID, rs[i].ID, store.ExtraInput{Amount: v, OrigAmount: orig, OrigCurrency: origCur, InLedger: in.InLedger, Card: in.Card, Date: &date, Note: in.Note}, today)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, errNoRenewal
	}
	if err != nil {
		return nil, nil, err
	}
	sb, err = s.opts.Store.GetSubscription(ctx, l.ID, sb.ID, today)
	return &rn.Renewal, sb, err
}

func (s *Server) mcpChangeRenewal(ctx context.Context, l *store.Ledger, in mcpRenewIn, today time.Time) (*store.Renewal, *store.Subscription, error) {
	sb, err := s.opts.Store.GetSubscription(ctx, l.ID, in.ID, today)
	if err != nil {
		return nil, nil, err
	}
	if in.RenewalID == 0 {
		return nil, nil, errors.New("say which renewal to change: renewal_id, from list_renewals")
	}
	rs, err := s.opts.Store.LedgerRenewals(ctx, l.ID, store.RenewalFilter{SubscriptionID: sb.ID})
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(rs, func(r store.LedgerRenewal) bool { return r.ID == in.RenewalID })
	if i < 0 {
		return nil, nil, errNoRenewal
	}
	ri := store.RenewalInput{Note: in.Note, FromNowOn: in.FromNowOn, InLedger: in.InLedger, Type: in.Type, Card: in.Card}
	date := strings.TrimSpace(in.Date)
	if date != "" {
		ri.Date = &date
	}
	if in.Amount != nil {
		cur := sb.Currency
		if c := strings.TrimSpace(in.Currency); c != "" {
			cur = strings.ToUpper(c)
		}
		// At the rate of the day it was paid: the one given, else the renewal's own.
		if date == "" {
			date = rs[i].Date
		}
		v, orig, origCur, err := s.inLedgerCurrency(ctx, l, cur, *in.Amount, date)
		if err != nil {
			return nil, nil, err
		}
		none := ""
		if origCur == nil {
			origCur = &none
		}
		ri.Amount, ri.OrigAmount, ri.OrigCurrency = &v, orig, origCur
	}
	rn, err := s.opts.Store.UpdateRenewal(ctx, l.ID, sb.ID, in.RenewalID, ri)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, errNoRenewal
	}
	if err != nil {
		return nil, nil, err
	}
	sb, err = s.opts.Store.GetSubscription(ctx, l.ID, sb.ID, today)
	return &rn.Renewal, sb, err
}

// mcpLedgerIn is a tool's input that is only which ledger.
type mcpLedgerIn struct {
	Ledger string `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
}

type mcpLedgersOut struct {
	Ledgers []store.Ledger `json:"ledgers" jsonschema:"the user's ledgers: their own and those shared with them, with the user's role in each (owner, editor or viewer; a viewer can only read)"`
}

type mcpStatsIn struct {
	Ledger string `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	Month  string `json:"month,omitempty" jsonschema:"the month, YYYY-MM; the current month when left out"`
	Months int    `json:"months,omitempty" jsonschema:"how many months of monthly totals to include, up to this one (1 to 36, default 12)"`
}

type mcpChannelsIn struct {
	Action   string          `json:"action,omitempty" jsonschema:"list (the default), add, update, remove or test"`
	ID       int64           `json:"id,omitempty" jsonschema:"update, remove or test: the channel's id, from list"`
	Kind     string          `json:"kind,omitempty" jsonschema:"add: webhook (sent Paylist's JSON), slack, discord, feishu, dingtalk, wecom, bark or ntfy"`
	Name     string          `json:"name,omitempty" jsonschema:"add or update: what to call it; its address's host when left out"`
	URL      string          `json:"url,omitempty" jsonschema:"add or update: the address messages are POSTed to (the service's incoming webhook, a Bark key's address, an ntfy topic's)"`
	Headers  *[]store.Header `json:"headers,omitempty" jsonschema:"add or update, webhook and ntfy only: headers to send, such as Authorization; on update, the whole list, where a header without a value keeps the one it had; with a new url, every header's value is given again (the ones kept go only to the address they were given for)"`
	Language string          `json:"language,omitempty" jsonschema:"test: en or zh"`
}

type mcpChannelsOut struct {
	Channels []store.Channel `json:"channels" jsonschema:"the user's channels, with the names of the headers each sends (never their values), when it was last sent on and why that failed, if it did"`
}

type mcpReportsIn struct {
	Ledger      string   `json:"ledger,omitempty" jsonschema:"the ledger, by name or id (list_ledgers shows them); the one last open in Paylist when left out"`
	Action      string   `json:"action,omitempty" jsonschema:"get (the default), set, preview or send"`
	Daily       *bool    `json:"daily,omitempty" jsonschema:"set: send the daily report (the day before), or stop it; unchanged when left out"`
	Weekly      *bool    `json:"weekly,omitempty" jsonschema:"set: send the weekly report (the week before, Monday to Sunday) on Mondays, or stop it"`
	Monthly     *bool    `json:"monthly,omitempty" jsonschema:"set: send the monthly report (the month before) on the 1st, or stop it"`
	Time        string   `json:"time,omitempty" jsonschema:"set: the time of day to send them, HH:MM"`
	Timezone    string   `json:"timezone,omitempty" jsonschema:"set: the time zone time is in, an IANA name such as Asia/Shanghai; unchanged when left out"`
	Language    string   `json:"language,omitempty" jsonschema:"set: the language they're written in, en or zh; preview or send: this time only"`
	AI          *bool    `json:"ai,omitempty" jsonschema:"set: whether the user's AI model adds a suggestion to each report; turning it on needs a model chosen in Paylist's Settings (ai_ready)"`
	Channels    *[]int64 `json:"channels,omitempty" jsonschema:"set: the ids of the user's channels to send them to (the channels tool lists them); unchanged when left out"`
	Renewals    *bool    `json:"renewals,omitempty" jsonschema:"set: send a reminder of the subscriptions renewing soon (and those still to confirm) every day from renewal_days before a renewal to its day, or stop it; one renewed early or cancelled drops out"`
	RenewalDays *int     `json:"renewal_days,omitempty" jsonschema:"set: how many days before a renewal the reminders start, coming every day until it, 0 (on the day only) to 30; renewals due that day come in them too"`
	Period      string   `json:"period,omitempty" jsonschema:"preview or send: daily (the default), weekly, monthly or renewals"`
}

type mcpReportsOut struct {
	Ledger  string          `json:"ledger"`
	Reports store.Reports   `json:"reports" jsonschema:"which reports the user gets of the ledger, at what time (HH:MM) in which time zone (empty: the server's), in which language (empty: the account's), with a suggestion by their AI model or not (only when ai_ready: they have one), on which channels; and whether reminders of renewals come, every day from renewal_days before"`
	Report  *report         `json:"report,omitempty" jsonschema:"preview or send: the report: its title, its text (the note, and the AI suggestion when there is one) and its figures; suggestion_error, when the AI model failed to write the suggestion (the provider down after a few tries, the key turned down…), says why, as the text does"`
	Sent    []store.Channel `json:"sent_to,omitempty" jsonschema:"send: the channels it went to, each saying why if it failed"`
}

// newMCPServer builds the MCP server whose tools work on the ledger of the user
// caller returns.
// newMCPServer serves the tools to one caller; via says through what ("agent"
// for the agent page, "mcp" for outside agents), for entries' history.
// With pinned, every call works on the caller's default ledger: a tool asked
// for another is refused.
func (s *Server) newMCPServer(caller mcpCallerFunc, via string, pinned bool) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "paylist", Title: "Paylist", Version: "1.0.0"},
		&mcp.ServerOptions{Instructions: mcpInstructions})
	yes, no := true, false
	st := s.opts.Store
	// ledger is the ledger a call works on, if the user has it and, to change
	// it, may; and the call's context, its changes recorded as the user's.
	ledger := func(ctx context.Context, req *mcp.CallToolRequest, want string, write bool) (context.Context, *store.Ledger, error) {
		u, def, err := caller(req)
		if err != nil {
			return ctx, nil, err
		}
		ctx = store.WithActor(ctx, u.ID, via)
		if pinned && strings.TrimSpace(want) != "" && strings.TrimSpace(want) != def {
			if l, err := s.pickLedger(ctx, u, want); err != nil || strconv.FormatInt(l.ID, 10) != def {
				return ctx, nil, errors.New("this works on one ledger only: leave ledger out")
			}
		}
		if pinned || strings.TrimSpace(want) == "" {
			want = def
		}
		l, err := s.pickLedger(ctx, u, want)
		if errors.Is(err, store.ErrNotMember) {
			return ctx, nil, fmt.Errorf("you have no ledger %q; list_ledgers shows yours", want)
		}
		if err != nil {
			return ctx, nil, err
		}
		if write && !l.CanWrite() {
			return ctx, nil, fmt.Errorf("you can only view the ledger %q", l.Name)
		}
		return ctx, l, nil
	}

	mcp.AddTool(srv, &mcp.Tool{
		Name: "list_entries",
		Description: "List entries of the spending ledger, oldest first, with their count and total: one month (the current one by default) " +
			"or a date range, optionally only one type, one card or names containing a query. An entry added by confirming a subscription's renewal has that subscription (id and name).",
		Annotations: &mcp.ToolAnnotations{Title: "List entries", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpListIn) (*mcp.CallToolResult, mcpListOut, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, mcpListOut{}, err
		}
		f := store.EntryFilter{From: in.From, To: in.To, Type: in.Type, Card: in.Card, Query: in.Query, Limit: in.Limit}
		if in.Month == "" && f.From == "" && f.To == "" {
			in.Month = time.Now().Format("2006-01")
		}
		if in.Month != "" {
			if f.From, f.To, err = store.MonthRange(in.Month); err != nil {
				return nil, mcpListOut{}, errors.New(sentence(err))
			}
		}
		if f.Limit <= 0 || f.Limit > 500 {
			f.Limit = 500
		}
		entries, err := st.ListEntries(ctx, l.ID, f)
		if err != nil {
			return nil, mcpListOut{}, err
		}
		out := mcpListOut{Entries: entries, Count: len(entries), From: f.From, To: f.To}
		var cents int64
		for _, e := range entries {
			cents += int64(math.Round(e.Amount * 100))
		}
		out.Total = float64(cents) / 100
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "add_entries",
		Description: "Add entries to the spending ledger, all in one go (if one is invalid, none is added). " +
			"A type or card that isn't an option yet becomes one, so reuse existing names (list_options) where they fit.",
		Annotations: &mcp.ToolAnnotations{Title: "Add entries", DestructiveHint: &no, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpAddIn) (*mcp.CallToolResult, mcpAddOut, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, true)
		if err != nil {
			return nil, mcpAddOut{}, err
		}
		today := time.Now().Format("2006-01-02")
		ins := make([]store.EntryInput, 0, len(in.Entries))
		for _, e := range in.Entries {
			e := e
			if strings.TrimSpace(e.Date) == "" {
				e.Date = today
			}
			amount, orig, cur, err := s.inLedgerCurrency(ctx, l, e.Currency, e.Amount, e.Date)
			if err != nil {
				return nil, mcpAddOut{}, err
			}
			ins = append(ins, store.EntryInput{Name: &e.Name, Amount: &amount, Date: &e.Date, Type: &e.Type, Card: &e.Card, OrigAmount: orig, OrigCurrency: cur})
		}
		added, err := st.CreateEntries(ctx, l.ID, ins)
		if err != nil {
			return nil, mcpAddOut{}, errors.New(sentence(err))
		}
		return nil, mcpAddOut{Added: added}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "update_entry",
		Description: "Change an entry of the spending ledger: only the fields given change. An empty type or card clears it. " +
			"One a subscription's renewal added (its subscription set) takes that renewal along: a new amount or date is the renewal's too.",
		Annotations: &mcp.ToolAnnotations{Title: "Update an entry", DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpUpdateIn) (*mcp.CallToolResult, store.Entry, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, true)
		if err != nil {
			return nil, store.Entry{}, err
		}
		change := store.EntryInput{Name: in.Name, Amount: in.Amount, Date: in.Date, Type: in.Type, Card: in.Card}
		if cur := strings.TrimSpace(in.Currency); cur != "" {
			// An amount in a currency, converted at the entry's (new) date.
			if in.Amount == nil {
				return nil, store.Entry{}, fmt.Errorf("give the amount in %s too", cur)
			}
			old, err := st.GetEntry(ctx, l.ID, in.ID)
			if err != nil {
				return nil, store.Entry{}, fmt.Errorf("there is no entry %d", in.ID)
			}
			date := old.Date
			if in.Date != nil {
				date = *in.Date
			}
			amount, orig, origCur, err := s.inLedgerCurrency(ctx, l, cur, *in.Amount, date)
			if err != nil {
				return nil, store.Entry{}, err
			}
			none := ""
			if origCur == nil {
				origCur = &none // the ledger's own: nothing paid elsewhere
			}
			change.Amount, change.OrigAmount, change.OrigCurrency = &amount, orig, origCur
		}
		e, err := st.UpdateEntry(ctx, l.ID, in.ID, change)
		if errors.Is(err, store.ErrNotFound) {
			return nil, store.Entry{}, fmt.Errorf("there is no entry %d", in.ID)
		}
		if err != nil {
			return nil, store.Entry{}, errors.New(sentence(err))
		}
		return nil, *e, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "delete_entries",
		Description: "Delete entries from the spending ledger by id. " +
			"With restore, bring back entries deleted (here, in the app, or by a refund in full) in the last 30 days instead, as they were: the same id, their history (with who deleted them and who brought them back), " +
			"and the subscription's renewal that added one linked again. " +
			"Deleting an entry a subscription's renewal added (its subscription is set, as list_entries shows) removes that renewal too, not charged after all; the subscription isn't due again (its next_date stays). Restoring the entry brings the renewal back with it.",
		Annotations: &mcp.ToolAnnotations{Title: "Delete entries", DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpDeleteIn) (*mcp.CallToolResult, mcpDeleteOut, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, true)
		if err != nil {
			return nil, mcpDeleteOut{}, err
		}
		if in.Restore {
			back, err := st.RestoreEntries(ctx, l.ID, in.IDs)
			if err != nil {
				return nil, mcpDeleteOut{}, errors.New(sentence(err))
			}
			return nil, mcpDeleteOut{Restored: back}, nil
		}
		n, err := st.DeleteEntries(ctx, l.ID, in.IDs)
		if err != nil {
			return nil, mcpDeleteOut{}, errors.New(sentence(err))
		}
		return nil, mcpDeleteOut{Deleted: n}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_options",
		Description: "List the options for an entry's type and card, in the order they're offered in, with their colors, how many entries use each and when one last did (last_used). One unused for twelve months is inactive: the app offers it only when searched for.",
		Annotations: &mcp.ToolAnnotations{Title: "List options", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpLedgerIn) (*mcp.CallToolResult, store.Options, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, store.Options{}, err
		}
		opts, err := st.ListOptions(ctx, l.ID)
		return nil, opts, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "manage_option",
		Description: "Create, rename, recolor, delete or reorder the type or card options. Renaming renames it on every entry; " +
			"deleting clears it from the entries that had it; reorder sets the order they're offered in, given every one of the kind by name.",
		Annotations: &mcp.ToolAnnotations{Title: "Manage an option", DestructiveHint: &yes, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpOptionIn) (*mcp.CallToolResult, mcpOptionOut, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, true)
		if err != nil {
			return nil, mcpOptionOut{}, err
		}
		if in.Action == "reorder" {
			opts, err := st.ListOptions(ctx, l.ID)
			if err != nil {
				return nil, mcpOptionOut{}, err
			}
			list := opts.Types
			if in.Kind == store.KindCard {
				list = opts.Cards
			}
			byName := map[string]int64{}
			for _, o := range list {
				byName[strings.ToLower(o.Name)] = o.ID
			}
			ids := make([]int64, 0, len(in.Order))
			for _, n := range in.Order {
				id, ok := byName[strings.ToLower(strings.TrimSpace(n))]
				if !ok {
					return nil, mcpOptionOut{}, fmt.Errorf("there is no %s option called %q", in.Kind, n)
				}
				ids = append(ids, id)
			}
			if err := st.ReorderOptions(ctx, l.ID, in.Kind, ids); err != nil {
				return nil, mcpOptionOut{}, errors.New(sentence(err))
			}
			return nil, mcpOptionOut{}, nil
		}
		if in.Action == "create" {
			o, err := st.CreateOption(ctx, l.ID, in.Kind, in.Name, in.Color)
			if err != nil {
				return nil, mcpOptionOut{}, errors.New(sentence(err))
			}
			return nil, mcpOptionOut{Option: o}, nil
		}
		o, err := st.FindOption(ctx, l.ID, in.Kind, in.Name)
		if errors.Is(err, store.ErrNotFound) {
			return nil, mcpOptionOut{}, fmt.Errorf("there is no %s option called %q", in.Kind, in.Name)
		}
		if err != nil {
			return nil, mcpOptionOut{}, err
		}
		switch in.Action {
		case "rename":
			o, err = st.UpdateOption(ctx, l.ID, o.ID, &in.NewName, nil)
		case "recolor":
			o, err = st.UpdateOption(ctx, l.ID, o.ID, nil, &in.Color)
		case "delete":
			var cleared int64
			if _, cleared, err = st.DeleteOption(ctx, l.ID, o.ID); err == nil {
				return nil, mcpOptionOut{Cleared: cleared}, nil
			}
		default:
			return nil, mcpOptionOut{}, fmt.Errorf("action is %q: use create, rename, recolor, delete or reorder", in.Action)
		}
		if err != nil {
			return nil, mcpOptionOut{}, errors.New(sentence(err))
		}
		return nil, mcpOptionOut{Option: o}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "get_stats",
		Description: "Spending statistics for a month (the current one by default): its total, count, daily average, " +
			"every day's total, totals by type and by card, the totals of the months before it, and each type's total in each of those months (type_monthly). " +
			"For month over month, compare to_date with prev_to_date: in the current month they cover day 1 to compare_day of each month; otherwise the whole months. " +
			"For what's unusual, compare to_date with usual_to_date, and by_type_to_date with type_usual: the usual month, the median of the avg_months months before, counted the same way, which a month far off the others doesn't move; usual_days is that usual month day by day (each day's running total, as Paylist draws it beside this month's). " +
			"avg_to_date and type_avg are the same months' average, which such a month lifts: well above the usual, some months were far above the rest. " +
			"In type_usual and type_avg, months is how many of them a type was spent in; one in fewer than half of them (a bill paid every few months) has a usual of 0, and comes and goes. " +
			"year has the month's year: its total and count, to_date against prev_to_date (up to compare_date, against the same day a year earlier, in the current year), every month of it and of the year before, and its totals by type.",
		Annotations: &mcp.ToolAnnotations{Title: "Get statistics", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpStatsIn) (*mcp.CallToolResult, store.Stats, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, store.Stats{}, err
		}
		if in.Month == "" {
			in.Month = time.Now().Format("2006-01")
		}
		if in.Months == 0 {
			in.Months = 12
		}
		stats, err := st.GetStats(ctx, l.ID, in.Month, in.Months, time.Now())
		if err != nil {
			return nil, store.Stats{}, errors.New(sentence(err))
		}
		return nil, *stats, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_months",
		Description: "Every month that has entries, up to the current one, newest first, with its total and count.",
		Annotations: &mcp.ToolAnnotations{Title: "List months", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpLedgerIn) (*mcp.CallToolResult, mcpMonthsOut, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, mcpMonthsOut{}, err
		}
		months, err := st.AllMonths(ctx, l.ID, time.Now().Format("2006-01"))
		return nil, mcpMonthsOut{Months: months}, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "suggest_entries",
		Description: "Names used before that contain the query, one per name with how it was last entered (type, card, amount, date, " +
			"and orig_amount and orig_currency if it was paid in another currency) " +
			"and how often. Use it to fill in what the user leaves out when adding something they've bought before. " +
			"Purchases only, unless refunds is set: then refunds recorded as their own entries (negative amounts) come too, for a refund like one recorded before.",
		Annotations: &mcp.ToolAnnotations{Title: "Suggest entries", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpSuggestIn) (*mcp.CallToolResult, mcpSuggestOut, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, mcpSuggestOut{}, err
		}
		if in.Limit <= 0 {
			in.Limit = 6
		}
		out, err := st.SuggestEntries(ctx, l.ID, in.Query, in.Limit, in.Refunds)
		return nil, mcpSuggestOut{Suggestions: out}, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "refund",
		Description: "Record a refund the way the ledger's Refund form does. Give the purchase's id, or its name and amount " +
			"(with the type, card and date, in case nothing matches): a purchase from the last 120 days with the same name and amount " +
			"is deleted and returned as refunded; if several match, nothing changes and they come back as matches, so call again with " +
			"the right id (ask the user if unsure); if none match, the refund is added as a negative amount and returned as added. " +
			"For part of a purchase (50 back on 100), give its id and the amount that came back: the purchase goes down by it and is returned as reduced. " +
			"With new, the refund is added as its own negative amount whatever matches. " +
			"A purchase refunded in full can be brought back with delete_entries' restore. " +
			"One a subscription's renewal added (its subscription set), refunded in full, removes that renewal too, not charged after all. " +
			"Whether its subscription ends with the refund is cancel's to say: ask the user whether to refund and cancel, or refund only (an employer paid it back, say, and it runs on). True ends it, part or all refunded; false keeps it running; left out, it ends only when all of its latest renewal comes back. One ended so is returned as cancelled. " +
			"Restoring the entry brings the renewal back, and resumes the subscription.",
		Annotations: &mcp.ToolAnnotations{Title: "Refund", DestructiveHint: &yes, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpRefundIn) (*mcp.CallToolResult, store.RefundResult, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, true)
		if err != nil {
			return nil, store.RefundResult{}, err
		}
		refund := store.RefundInput{ID: in.ID, Name: in.Name, Amount: in.Amount, Type: in.Type, Card: in.Card, Date: in.Date, New: in.New, Cancel: in.Cancel}
		if in.Amount != nil && strings.TrimSpace(in.Currency) != "" {
			amount, orig, cur, err := s.inLedgerCurrency(ctx, l, in.Currency, *in.Amount, in.Date)
			if err != nil {
				return nil, store.RefundResult{}, err
			}
			refund.Amount = &amount
			if cur != nil {
				refund.OrigAmount, refund.OrigCurrency = orig, *cur
			}
		}
		res, err := st.Refund(ctx, l.ID, refund, time.Now())
		if errors.Is(err, store.ErrNotFound) {
			return nil, store.RefundResult{}, fmt.Errorf("there is no entry %d", in.ID)
		}
		if err != nil {
			return nil, store.RefundResult{}, errors.New(sentence(err))
		}
		return nil, *res, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "list_subscriptions",
		Description: "The ledger's subscriptions: what each costs, in which currency, how often it renews (every so many days, weeks, months or years, on anchor_day of the month), " +
			"when next (next_date, and following, the one after), whether its renewals add an entry (in_ledger; false: paid from a balance), how many were confirmed and what they came to, " +
			"and whether it's due: its next renewal has come and waits to be confirmed (renew_subscription). Due ones come first; cancelled ones (ended_on) last. " +
			"Each one's monthly is its price spread over a month; its cost is what it really came to over the last twelve months, as paid, with its extra costs and less its refunds (cost.monthly, a month). " +
			"With what the running ones come to a month and a year in the ledger's currency, and what they're expected to renew for in each of the twelve months ahead (ahead). With month, that month's renewals too, what of the ledger's spending in it the subscriptions' entries came to (spending, from_subscriptions), and the trend over the twelve months up to it: what the renewals came to in each, what the running ones came to a month in each (cost), and the prices that changed; with id, that subscription's renewals.",
		Annotations: &mcp.ToolAnnotations{Title: "List subscriptions", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpSubsIn) (*mcp.CallToolResult, mcpSubsOut, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, mcpSubsOut{}, err
		}
		if l.SubscriptionsOff {
			return nil, mcpSubsOut{}, errSubscriptionsOff(l)
		}
		if in.Month != "" {
			if _, err := store.ParseMonth(in.Month); err != nil {
				return nil, mcpSubsOut{}, errors.New(sentence(err))
			}
		}
		list, err := s.subscriptionList(ctx, l, in.Month, time.Now())
		if err != nil {
			return nil, mcpSubsOut{}, err
		}
		out := mcpSubsOut{subscriptionList: *list}
		if in.ID != 0 {
			if out.Renewals, err = st.Renewals(ctx, l.ID, in.ID); errors.Is(err, store.ErrNotFound) {
				return nil, mcpSubsOut{}, fmt.Errorf("there is no subscription %d", in.ID)
			} else if err != nil {
				return nil, mcpSubsOut{}, err
			}
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "list_renewals",
		Description: "The ledger's renewals across its subscriptions, as Paylist's Subscriptions page shows them, the latest first: each one's subscription (name and subscription_id), when it was due and when paid, " +
			"what it came to in the ledger's currency (and in another, when it was), the entry it added (none when paid from a balance, or deleted since) with that entry's type and card, what was refunded of it in part (refunded: its amount, and its entry's, is what's left; refunded in full, it's gone with its entry), whether it's an extra cost of a renewal paid another way (extra_of: that renewal's id; no renewal itself), or skipped. " +
			"Optionally only a month's or a year's (by when each was paid), or one subscription's. With the years the ledger has renewals in. To find one charged wrongly and put it right with renew_subscription's change. Only those confirmed (or skipped): a month's still to come, waiting to be confirmed or not due yet, are list_subscriptions' with that month, as the Subscriptions page shows them beside these.",
		Annotations: &mcp.ToolAnnotations{Title: "List renewals", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpRenewalsIn) (*mcp.CallToolResult, renewalTable, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, renewalTable{}, err
		}
		if l.SubscriptionsOff {
			return nil, renewalTable{}, errSubscriptionsOff(l)
		}
		f, err := renewalFilter(in.Year, in.Month, in.Subscription)
		if err != nil {
			return nil, renewalTable{}, errors.New(sentence(err))
		}
		out, err := s.ledgerRenewals(ctx, l.ID, f)
		if err != nil {
			return nil, renewalTable{}, err
		}
		return nil, *out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "manage_subscription",
		Description: "Add a subscription to the ledger (create: its name, amount, and either the day it started, started_on, from which Paylist works out when it renews next, or that date exactly, next_date (give both when both are known); it repeats monthly unless every and unit say otherwise; added by started_on still in its first cycle, as a new one usually is, that day's payment is recorded as paid at once, with its entry; if the user had recorded it already, take it back with renew_subscription undo), " +
			"change one (update: only the fields given), cancel one (it stops renewing; its renewals stay). Nothing is cancelled ahead: one the user won't renew is cancelled when its renewal comes due, instead of confirming it; cancelled before then it ends now, in the middle of what was paid for, so ask what was refunded and record it with refund. Resume one cancelled (with next_date, when it renews next), " +
			"or delete one and the record of its renewals (the entries they added stay). Confirm with the user before deleting.",
		Annotations: &mcp.ToolAnnotations{Title: "Manage a subscription", DestructiveHint: &yes, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpManageSubIn) (*mcp.CallToolResult, mcpManageSubOut, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, true)
		if err != nil {
			return nil, mcpManageSubOut{}, err
		}
		if l.SubscriptionsOff {
			return nil, mcpManageSubOut{}, errSubscriptionsOff(l)
		}
		today := time.Now()
		change := store.SubscriptionInput{Name: in.Name, Amount: in.Amount, Currency: in.Currency, Type: in.Type, Card: in.Card,
			Every: in.Every, Unit: in.Unit, NextDate: in.NextDate, StartedOn: in.StartedOn, InLedger: in.InLedger, Note: in.Note}
		var sb *store.Subscription
		switch in.Action {
		case "create":
			if sb, err = st.CreateSubscription(ctx, l.ID, change, today); err == nil {
				sb = s.payFirst(ctx, l, change, sb, today)
			}
		case "update":
			sb, err = st.UpdateSubscription(ctx, l.ID, in.ID, change, today)
		case "cancel":
			on := strings.TrimSpace(in.Date)
			if on == "" {
				// As the app: not renewed, it ended the day it was due; cancelled before then, today.
				was, err := st.GetSubscription(ctx, l.ID, in.ID, today)
				if err != nil {
					return nil, mcpManageSubOut{}, err
				}
				if on = today.Format("2006-01-02"); was.Due {
					on = was.NextDate
				}
			}
			sb, err = st.UpdateSubscription(ctx, l.ID, in.ID, store.SubscriptionInput{EndedOn: &on}, today)
		case "resume":
			none := ""
			sb, err = st.UpdateSubscription(ctx, l.ID, in.ID, store.SubscriptionInput{EndedOn: &none, NextDate: in.NextDate}, today)
		case "delete":
			if err = st.DeleteSubscription(ctx, l.ID, in.ID); err == nil {
				return nil, mcpManageSubOut{Deleted: true}, nil
			}
		default:
			err = fmt.Errorf("action is %q: use create, update, cancel, resume or delete", in.Action)
		}
		if errors.Is(err, store.ErrNotFound) {
			err = fmt.Errorf("there is no subscription %d; list_subscriptions shows them", in.ID)
		}
		if err != nil {
			return nil, mcpManageSubOut{}, errors.New(sentence(err))
		}
		return nil, mcpManageSubOut{Subscription: sb}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "renew_subscription",
		Description: "Confirm a subscription's next renewal as paid, skip it, or undo the latest. Confirm only what the user says was paid: " +
			"by default it was paid on the day it was due, at the subscription's amount; give the date and amount it actually was. " +
			"Confirming adds an entry with the subscription's name, type and card, unless it was paid from a balance (in_ledger false, the subscription's setting by default), " +
			"and the amount paid becomes the subscription's. Either way it then renews next on next_date, or its following date. " +
			"A bill that also charged for the last cycle (a phone plan's calls past its allowance) is confirmed with last_extra: that extra cost is recorded with the renewal, as the last cycle's, on its day (onto the renewal before when paid as it was, on a card only in the month it was paid; else an entry of its own). " +
			"When the cycle it pays for really started another day than it was due, say so with cycle_start: it renews next a cycle after that. " +
			"A renewal can be confirmed before it's due, paid early: it still renews next a cycle after the day it was due, not the day it was paid (due Nov 20, paid Nov 18: next Dec 20). Undo deletes the entry the latest renewal added and puts the subscription back as it was. " +
			"Change puts right a renewal confirmed before (renewal_id, from list_renewals): when it was paid (date), what it came to (amount), how it was paid (in_ledger, card, type) and its note (note, such as why); the entry it added changes with it. " +
			"Ask the user whether the renewals after should cost the same: from_now_on true makes what it came to the subscription's amount too; else only this renewal changes and the subscription's amount stays. " +
			"Extra records what a renewal came to beyond itself, in the cycle it paid for (a phone plan's calls past its allowance): amount, on date (today when left out), for the renewal whose cycle date falls in, the one paid latest on or before it (or renewal_id). " +
			"Paid as the renewal was (the same card, or a balance as it was: in_ledger and card left out) and in its currency (currency left out: the renewal's), it's added onto the renewal and its entry, if on a card in the month the renewal was paid; paid another way (card, or in_ledger), in another currency, or on a card in another month (the renewal's entry stays in its month), it's an entry of its own on its date, listed with the renewals as an extra (extra_of). " +
			"Either way the subscription's amount and when it renews next stay as they are. Undo with an extra's renewal_id removes that extra and its entry. " +
			"Refund is for a renewal paid from a balance, which has no entry (one with an entry is refunded through it, with the refund tool): what came back goes back to the balance, nothing in the ledger. Part of it (amount, in the renewal's currency) comes off it; all of it (amount left out) removes it. Whether the subscription ends with it is cancel's to say (ask the user: refund and cancel, or refund only); left out, it ends only when all of the latest comes back. Restore (renewal_id) takes a refund in full back, resuming the subscription if that cancelled it. " +
			"(An entry a renewal added, changed with update_entry, takes its renewal along too.)",
		Annotations: &mcp.ToolAnnotations{Title: "Renew a subscription", DestructiveHint: &yes, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpRenewIn) (*mcp.CallToolResult, renewed, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, true)
		if err != nil {
			return nil, renewed{}, err
		}
		if l.SubscriptionsOff {
			return nil, renewed{}, errSubscriptionsOff(l)
		}
		today := time.Now()
		var out renewed
		switch in.Action {
		case "", "confirm", "skip":
			sb, gerr := st.GetSubscription(ctx, l.ID, in.ID, today)
			if gerr != nil {
				err = gerr
				break
			}
			ri := store.RenewInput{Skip: in.Action == "skip", InLedger: in.InLedger, Type: in.Type, Card: in.Card}
			if in.NextDate != "" {
				ri.NextDate = &in.NextDate
			}
			if in.CycleStart != "" {
				ri.CycleStart = &in.CycleStart
			}
			if !ri.Skip {
				date := strings.TrimSpace(in.Date)
				if date == "" {
					date = sb.NextDate
				}
				ri.Date = &date
				amount, cur := sb.Amount, sb.Currency
				if in.Amount != nil {
					amount = *in.Amount
				}
				if c := strings.TrimSpace(in.Currency); c != "" {
					cur = strings.ToUpper(c)
				}
				v, orig, origCur, cerr := s.inLedgerCurrency(ctx, l, cur, amount, date)
				if cerr != nil {
					err = cerr
					break
				}
				ri.Amount, ri.OrigAmount, ri.OrigCurrency = &v, orig, origCur
			}
			var extra *store.ExtraInput
			if in.LastExtra != nil {
				if extra, err = s.mcpLastExtraIn(ctx, l, in, ri); err != nil {
					break
				}
			}
			out.Renewal, out.Subscription, out.Extra, err = st.RenewWithExtra(ctx, l.ID, in.ID, ri, extra, today)
		case "undo":
			// The latest renewal; or, by its id, an extra cost alone.
			var only int64
			if in.RenewalID != 0 {
				rs, rerr := st.Renewals(ctx, l.ID, in.ID)
				if rerr != nil {
					err = rerr
					break
				}
				if i := slices.IndexFunc(rs, func(r store.Renewal) bool { return r.ID == in.RenewalID }); i < 0 {
					err = errNoRenewal
					break
				}
				only = in.RenewalID
			}
			out.Renewal, out.Subscription, err = st.UndoRenewal(ctx, l.ID, in.ID, only, today)
		case "extra":
			out.Renewal, out.Subscription, err = s.mcpRenewalExtra(ctx, l, in, today)
		case "refund":
			out.Renewal, out.Subscription, err = s.mcpRefundRenewal(ctx, l, in, today)
		case "restore":
			if in.RenewalID == 0 {
				err = errors.New("say which renewal's refund to take back: renewal_id")
				break
			}
			var rn *store.LedgerRenewal
			if rn, err = st.RestoreRenewal(ctx, l.ID, in.ID, in.RenewalID, today); err == nil {
				out.Renewal = &rn.Renewal
				out.Subscription, err = st.GetSubscription(ctx, l.ID, in.ID, today)
			} else if errors.Is(err, store.ErrNotFound) {
				err = fmt.Errorf("subscription %d has no renewal %d refunded in full to bring back", in.ID, in.RenewalID)
			}
		case "change":
			out.Renewal, out.Subscription, err = s.mcpChangeRenewal(ctx, l, in, today)
		default:
			err = fmt.Errorf("action is %q: use confirm, skip, undo, change, extra, refund or restore", in.Action)
		}
		if errors.Is(err, errNoRenewal) {
			err = fmt.Errorf("subscription %d has no renewal %d; list_renewals shows them", in.ID, in.RenewalID)
		} else if errors.Is(err, store.ErrNotFound) {
			err = fmt.Errorf("there is no subscription %d; list_subscriptions shows them", in.ID)
		}
		if err != nil {
			return nil, renewed{}, errors.New(sentence(err))
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_ledgers",
		Description: "The user's ledgers: their own and those shared with them, with their role in each. Other tools take a ledger by name or id; without one they use the ledger last open in Paylist.",
		Annotations: &mcp.ToolAnnotations{Title: "List ledgers", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, mcpLedgersOut, error) {
		u, _, err := caller(req)
		if err != nil {
			return nil, mcpLedgersOut{}, err
		}
		ls, err := st.ListLedgers(ctx, u.ID)
		return nil, mcpLedgersOut{Ledgers: ls}, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_profile",
		Description: "The ledger's name, currency and the user's role in it, the user's language, and today's date: what amounts are in and what \"today\" means.",
		Annotations: &mcp.ToolAnnotations{Title: "Get the profile", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpLedgerIn) (*mcp.CallToolResult, mcpProfileOut, error) {
		u, _, err := caller(req)
		if err != nil {
			return nil, mcpProfileOut{}, err
		}
		ctx, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, mcpProfileOut{}, err
		}
		now := time.Now()
		return nil, mcpProfileOut{Name: u.Name, Ledger: l.Name, Role: l.Role, Currency: l.Currency, Language: u.Prefs.Language, Today: now.Format("2006-01-02"), Weekday: now.Weekday().String()}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "get_history",
		Description: "An entry's history, oldest first: who created it and with what, then each change (every field's before and after, amounts in the ledger's currency) and each part refunded, with who did it, through what (\"\" for the app, \"agent\", \"mcp\") and when; " +
			"and, for one added by confirming a subscription's renewal, that subscription (its id for manage_subscription). " +
			"Or, with subscription instead of id, a subscription's history: who added it and with what, each change, each renewal confirmed (renewed: due_date, date and paid, in the ledger's currency), " +
			"skipped or taken back (undone), each renewal put right (renewal_changed: due_date, and paid, date and orig from what to what), each renewal's entry deleted or refunded in full (entry_deleted, the renewal gone with it, unless it was put on a balance), each extra cost added as an entry of its own or removed (extra_added, extra_removed; one added onto its renewal is a renewal_changed with extra), each part refunded (a renewal_changed with refunded), cancelled and resumed; amounts of the subscription itself in its own currency.",
		Annotations: &mcp.ToolAnnotations{Title: "Get an entry's history", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpHistoryIn) (*mcp.CallToolResult, mcpHistoryOut, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, mcpHistoryOut{}, err
		}
		if in.Subscription != 0 {
			if l.SubscriptionsOff {
				return nil, mcpHistoryOut{}, errSubscriptionsOff(l)
			}
			h, err := st.SubscriptionHistory(ctx, l.ID, in.Subscription)
			if errors.Is(err, store.ErrNotFound) {
				return nil, mcpHistoryOut{}, fmt.Errorf("there is no subscription %d", in.Subscription)
			}
			return nil, mcpHistoryOut{Events: h}, err
		}
		if in.ID == 0 {
			return nil, mcpHistoryOut{}, errors.New("give an entry's id, or a subscription's")
		}
		h, err := st.EntryHistory(ctx, l.ID, in.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, mcpHistoryOut{}, fmt.Errorf("there is no entry %d", in.ID)
		}
		if err != nil {
			return nil, mcpHistoryOut{}, err
		}
		out := mcpHistoryOut{Events: h}
		if e, err := st.GetEntry(ctx, l.ID, in.ID); err == nil {
			out.Subscription = e.Subscription
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_exchange_rate",
		Description: "How much one unit of a currency is worth in another on a day (today's by default): the European Central Bank's reference rate, or for currencies it doesn't publish, today's from ExchangeRate-API. Amounts paid in another currency needn't be converted by hand: add_entries, update_entry and refund take a currency.",
		Annotations: &mcp.ToolAnnotations{Title: "Get an exchange rate", ReadOnlyHint: true, OpenWorldHint: &yes},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpRateIn) (*mcp.CallToolResult, fx.Rate, error) {
		if _, _, err := caller(req); err != nil {
			return nil, fx.Rate{}, err
		}
		day := time.Now()
		if in.Date != "" {
			t, err := store.ParseDate(in.Date)
			if err != nil {
				return nil, fx.Rate{}, err
			}
			day = t
		}
		r, err := s.opts.FX.Get(ctx, in.From, in.To, day)
		return nil, r, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "manage_ledger",
		Description: "Make a ledger of the user's own (create, with a name and a currency), or, as its owner, rename one, change its currency (amounts aren't converted), " +
			"turn its subscriptions on or off (subscriptions_off in a ledger says which), or delete it with all its entries (never the user's last); or leave one shared with them. Confirm with the user before deleting.",
		Annotations: &mcp.ToolAnnotations{Title: "Manage a ledger", DestructiveHint: &yes, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpManageLedgerIn) (*mcp.CallToolResult, mcpManageLedgerOut, error) {
		u, _, err := caller(req)
		if err != nil {
			return nil, mcpManageLedgerOut{}, err
		}
		if in.Action == "create" {
			cur := strings.TrimSpace(in.Currency)
			if cur == "" {
				cur = u.Prefs.Currency
			}
			l, err := st.CreateLedger(ctx, u.ID, in.Name, cur)
			if err != nil {
				return nil, mcpManageLedgerOut{}, errors.New(sentence(err))
			}
			return nil, mcpManageLedgerOut{Ledger: l}, nil
		}
		_, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, mcpManageLedgerOut{}, err
		}
		owner := l.Role == store.RoleOwner
		if !owner && in.Action != "leave" {
			return nil, mcpManageLedgerOut{}, fmt.Errorf("only the owner of %q can %s it", l.Name, in.Action)
		}
		switch in.Action {
		case "rename":
			err = st.UpdateLedger(ctx, l.ID, &in.Name, nil)
		case "currency":
			err = st.UpdateLedger(ctx, l.ID, nil, &in.Currency)
		case "subscriptions":
			switch in.Subscriptions {
			case "on", "off":
				err = st.SetLedgerSubscriptions(ctx, l.ID, in.Subscriptions == "off")
			default:
				return nil, mcpManageLedgerOut{}, fmt.Errorf("subscriptions is %q: use on or off", in.Subscriptions)
			}
		case "delete":
			err = st.DeleteLedger(ctx, u.ID, l.ID)
		case "leave":
			if owner {
				return nil, mcpManageLedgerOut{}, fmt.Errorf("the owner can't leave %q; delete it instead", l.Name)
			}
			err = st.RemoveLedgerMember(ctx, l.ID, u.ID)
		default:
			return nil, mcpManageLedgerOut{}, fmt.Errorf("action is %q: use create, rename, currency, subscriptions, delete or leave", in.Action)
		}
		if err != nil {
			return nil, mcpManageLedgerOut{}, errors.New(sentence(err))
		}
		if in.Action == "delete" || in.Action == "leave" {
			return nil, mcpManageLedgerOut{Done: true}, nil
		}
		l, err = st.GetLedger(ctx, u.ID, l.ID)
		return nil, mcpManageLedgerOut{Ledger: l}, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "ledger_people",
		Description: "The people who have a ledger and their roles (owner, editor, viewer). Its owner can also share it with someone by the email of their Paylist account " +
			"on this server (invite, as editor or viewer), change their role, or remove them.",
		Annotations: &mcp.ToolAnnotations{Title: "A ledger's people", DestructiveHint: &yes, OpenWorldHint: &no},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpPeopleIn) (*mcp.CallToolResult, mcpPeopleOut, error) {
		_, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, mcpPeopleOut{}, err
		}
		action := in.Action
		if action == "" {
			action = "list"
		}
		if action != "list" {
			if l.Role != store.RoleOwner {
				return nil, mcpPeopleOut{}, fmt.Errorf("only the owner of %q can share it", l.Name)
			}
			switch action {
			case "invite":
				_, err = st.AddLedgerMember(ctx, l.ID, in.Email, in.Role)
			case "set_role", "remove":
				var who *store.LedgerMember
				ms, lerr := st.ListLedgerMembers(ctx, l.ID)
				if lerr != nil {
					return nil, mcpPeopleOut{}, lerr
				}
				for i := range ms {
					if strings.EqualFold(ms[i].Email, strings.TrimSpace(in.Email)) {
						who = &ms[i]
					}
				}
				if who == nil {
					return nil, mcpPeopleOut{}, fmt.Errorf("%s doesn't have %q", in.Email, l.Name)
				}
				if action == "set_role" {
					err = st.SetLedgerMemberRole(ctx, l.ID, who.UserID, in.Role)
				} else {
					err = st.RemoveLedgerMember(ctx, l.ID, who.UserID)
				}
			default:
				return nil, mcpPeopleOut{}, fmt.Errorf("action is %q: use list, invite, set_role or remove", action)
			}
			if err != nil {
				return nil, mcpPeopleOut{}, errors.New(sentence(err))
			}
		}
		ms, err := st.ListLedgerMembers(ctx, l.ID)
		return nil, mcpPeopleOut{Ledger: l.Name, People: ms}, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "channels",
		Description: "The user's channels: where Paylist sends them messages, such as their ledgers' reports. A channel is a webhook (sent Paylist's JSON, " +
			"with headers of the user's own, such as Authorization) or a service's incoming webhook: Slack, Discord, Feishu, DingTalk, WeCom, Bark or ntfy. " +
			"list shows them; add, update and remove change them; test sends one a short message.",
		Annotations: &mcp.ToolAnnotations{Title: "Channels", DestructiveHint: &yes, OpenWorldHint: &yes},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpChannelsIn) (*mcp.CallToolResult, mcpChannelsOut, error) {
		u, _, err := caller(req)
		if err != nil {
			return nil, mcpChannelsOut{}, err
		}
		opt := func(v string) *string {
			if v == "" {
				return nil
			}
			return &v
		}
		switch in.Action {
		case "", "list":
		case "add":
			_, err = st.AddChannel(ctx, u.ID, store.ChannelInput{Kind: &in.Kind, Name: &in.Name, URL: &in.URL, Headers: in.Headers})
		case "update":
			_, err = st.UpdateChannel(ctx, u.ID, in.ID, store.ChannelInput{Kind: opt(in.Kind), Name: opt(in.Name), URL: opt(in.URL), Headers: in.Headers})
		case "remove":
			err = st.DeleteChannel(ctx, u.ID, in.ID)
		case "test":
			_, err = s.testChannel(ctx, u, in.ID, in.Language)
		default:
			err = fmt.Errorf("action is %q: use list, add, update, remove or test", in.Action)
		}
		if errors.Is(err, store.ErrNotFound) {
			err = fmt.Errorf("there is no channel %d; list shows them", in.ID)
		}
		if err != nil {
			return nil, mcpChannelsOut{}, errors.New(sentence(err))
		}
		chs, err := st.ListChannels(ctx, u.ID)
		return nil, mcpChannelsOut{Channels: chs}, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "ledger_reports",
		Description: "The reports the user gets of a ledger, on channels of theirs (the channels tool): daily (the day before), weekly (the week before, " +
			"sent on Mondays) and monthly (the month before, sent on the 1st), at the time of day set; and renewals, a reminder of the subscriptions renewing within renewal_days, sent every day from renewal_days before a renewal to its day (not for one renewed early or cancelled), with those renewing that day and those still to confirm. A report is a brief note on how the period compares " +
			"with the usual and which types rose or fell most; with ai on, the user's AI model, after looking into the ledger with the tools that read it, adds a short paragraph on what was unusual and what is behind it, with a suggestion or two to keep the next period at or below its usual, and a link to ask the agent more. " +
			"get shows the settings; set changes them; preview shows a report as it would be sent today; send sends it now.",
		Annotations: &mcp.ToolAnnotations{Title: "A ledger's reports", DestructiveHint: &no, OpenWorldHint: &yes},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in mcpReportsIn) (*mcp.CallToolResult, mcpReportsOut, error) {
		ctx, l, err := ledger(ctx, req, in.Ledger, false)
		if err != nil {
			return nil, mcpReportsOut{}, err
		}
		u, _, _ := caller(req)
		out := mcpReportsOut{Ledger: l.Name}
		switch in.Action {
		case "", "get":
		case "set":
			var r store.Reports
			if r, err = st.GetReports(ctx, l.ID, u.ID); err != nil {
				return nil, out, err
			}
			for _, set := range []struct{ to, val *bool }{{&r.Daily, in.Daily}, {&r.Weekly, in.Weekly}, {&r.Monthly, in.Monthly}} {
				if set.val != nil {
					*set.to = *set.val
				}
			}
			if in.Time != "" {
				r.Time = in.Time
			}
			if in.Timezone != "" {
				r.TZ = in.Timezone
			}
			if in.Language != "" {
				r.Language = in.Language
			}
			if in.Channels != nil {
				r.Channels = *in.Channels
			}
			if in.AI != nil {
				r.AI = *in.AI
			}
			if in.Renewals != nil {
				r.Renewals = *in.Renewals
			}
			if in.RenewalDays != nil {
				r.RenewalDays = *in.RenewalDays
			}
			_, err = s.saveReports(ctx, l.ID, u.ID, r, time.Now())
		case "preview":
			out.Report, _, err = s.ledgerReport(ctx, u, l, in.Period, "", in.Language, time.Now())
		case "send":
			var sent *reportSent
			if sent, err = s.sendReportNow(ctx, u, l, in.Period, "", in.Language); err == nil {
				out.Report, out.Sent = sent.Report, sent.Channels
			}
		default:
			err = fmt.Errorf("action is %q: use get, set, preview or send", in.Action)
		}
		if err != nil {
			return nil, out, errors.New(sentence(err))
		}
		out.Reports, err = s.getReports(ctx, l.ID, u.ID)
		return nil, out, err
	})
	return srv
}

// errSubscriptionsOff refuses a subscription tool a ledger whose owner has
// turned them off.
func errSubscriptionsOff(l *store.Ledger) error {
	return fmt.Errorf("subscriptions are turned off for %q; its owner can turn them on with manage_ledger (action subscriptions, subscriptions on)", l.Name)
}

// tokenUser is the user an agent token is for, from a request's token info.
func tokenUser(info *auth.TokenInfo) *store.User {
	if info != nil {
		if u, ok := info.Extra["user"].(*store.User); ok {
			return u
		}
	}
	return nil
}

// mcpHandler serves /mcp. Requests without a valid agent token get 401.
func (s *Server) mcpHandler() http.Handler {
	caller := func(req *mcp.CallToolRequest) (*store.User, string, error) {
		if u := tokenUser(req.Extra.TokenInfo); u != nil {
			return u, "", nil
		}
		return nil, "", errors.New("send an agent token: Authorization: Bearer plt_…")
	}
	srv := s.newMCPServer(caller, "mcp", false)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// Its DNS-rebinding guard turns away requests that reach a local address
		// under another name, which is every request behind a reverse proxy on
		// the same machine. This server wants a token on every request, which a
		// page in someone's browser doesn't have.
		DisableLocalhostProtection: true,
		MaxRequestBodyBytes:        maxBodyBytes,
	})
	return auth.RequireBearerToken(s.verifyAgentToken, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(h)
}

// verifyAgentToken accepts the user's agent tokens; the user goes along with
// the request to the tools.
func (s *Server) verifyAgentToken(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	u, err := s.opts.Store.UserByAgentToken(ctx, strings.TrimSpace(token))
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: this agent token is invalid or has been revoked; create one in Settings → Agent access", auth.ErrInvalidToken)
	}
	if err != nil {
		return nil, err
	}
	return &auth.TokenInfo{UserID: strconv.FormatInt(u.ID, 10), Extra: map[string]any{"user": u}}, nil
}
