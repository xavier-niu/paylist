package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xavier-niu/paylist/internal/fx"
	"github.com/xavier-niu/paylist/internal/store"
)

// What the app does, MCP does too: amounts in another currency, history,
// the order of types, and ledgers made, changed and shared.
func TestMCPParity(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "parity@example.com")
	e.signIn(t, "friend@example.com")
	tok := decodeJSON[struct {
		Token string `json:"token"`
	}](t, e.do(t, c, "POST", "/api/me/tokens", map[string]string{"name": "test"}))
	s, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: e.srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(tok.Token)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Paid 12.50 USD on Nov 20 (1 USD = 6.6777 CNY there): 83.47, and the 12.50 USD kept.
	added, msg := callTool[mcpAddOut](t, s, "add_entries", map[string]any{"entries": []any{
		map[string]any{"name": "Hotel", "amount": 12.5, "currency": "USD", "date": "2026-11-20", "type": "Travel"},
	}})
	if msg != "" || len(added.Added) != 1 {
		t.Fatalf("add in USD: %s %+v", msg, added)
	}
	h := added.Added[0]
	if h.Amount != 83.47 || h.OrigAmount == nil || *h.OrigAmount != 12.5 || h.OrigCurrency != "USD" {
		t.Fatalf("converted: %+v", h)
	}
	// Changed to 10 USD, then to 50 in the ledger's own currency, which forgets the USD.
	if e2, msg := callTool[store.Entry](t, s, "update_entry", map[string]any{"id": h.ID, "amount": 10, "currency": "USD"}); msg != "" || e2.Amount != 66.78 || *e2.OrigAmount != 10 {
		t.Errorf("update in USD: %s %+v", msg, e2)
	}
	if e3, msg := callTool[store.Entry](t, s, "update_entry", map[string]any{"id": h.ID, "amount": 50, "currency": "CNY"}); msg != "" || e3.Amount != 50 || e3.OrigCurrency != "" {
		t.Errorf("update in CNY: %s %+v", msg, e3)
	}
	if _, msg := callTool[store.Entry](t, s, "update_entry", map[string]any{"id": h.ID, "currency": "USD"}); !strings.Contains(msg, "amount") {
		t.Errorf("a currency without an amount: %q", msg)
	}
	// A refund in USD, of part of a purchase in USD: both go down.
	added, _ = callTool[mcpAddOut](t, s, "add_entries", map[string]any{"entries": []any{
		map[string]any{"name": "Jacket", "amount": 100, "currency": "USD", "date": "2026-11-20"},
	}})
	j := added.Added[0]
	res, msg := callTool[store.RefundResult](t, s, "refund", map[string]any{"id": j.ID, "amount": 40, "currency": "USD", "date": "2026-11-20"})
	if msg != "" || res.Reduced == nil || res.Reduced.OrigAmount == nil || *res.Reduced.OrigAmount != 60 || res.Reduced.Amount != 400.66 {
		t.Fatalf("part refund in USD: %s %+v", msg, res.Reduced)
	}

	// The history, made through MCP.
	hist, msg := callTool[mcpHistoryOut](t, s, "get_history", map[string]any{"id": j.ID})
	if msg != "" || len(hist.Events) != 2 || hist.Events[0].Via != "mcp" || hist.Events[1].Action != store.EntryRefunded {
		t.Errorf("history: %s %+v", msg, hist)
	}
	if r, msg := callTool[fx.Rate](t, s, "get_exchange_rate", map[string]any{"from": "USD", "to": "CNY", "date": "2026-11-20"}); msg != "" || r.Rate != 6.6777 {
		t.Errorf("rate: %s %+v", msg, r)
	}

	// The order of the cards.
	opts, _ := callTool[store.Options](t, s, "list_options", map[string]any{})
	names := []string{}
	for i := len(opts.Cards) - 1; i >= 0; i-- {
		names = append(names, opts.Cards[i].Name)
	}
	if _, msg := callTool[mcpOptionOut](t, s, "manage_option", map[string]any{"kind": "card", "action": "reorder", "name": "", "order": names}); msg != "" {
		t.Fatalf("reorder: %s", msg)
	}
	if again, _ := callTool[store.Options](t, s, "list_options", map[string]any{}); again.Cards[0].Name != names[0] {
		t.Errorf("reordered: %+v", again.Cards)
	}

	// A ledger: made, renamed, re-currencied, shared, and deleted.
	made, msg := callTool[mcpManageLedgerOut](t, s, "manage_ledger", map[string]any{"action": "create", "name": "Trip", "currency": "JPY"})
	if msg != "" || made.Ledger == nil || made.Ledger.Currency != "JPY" {
		t.Fatalf("create: %s %+v", msg, made)
	}
	if r, msg := callTool[mcpManageLedgerOut](t, s, "manage_ledger", map[string]any{"action": "rename", "ledger": "Trip", "name": "Japan"}); msg != "" || r.Ledger.Name != "Japan" {
		t.Errorf("rename: %s %+v", msg, r)
	}
	if r, msg := callTool[mcpManageLedgerOut](t, s, "manage_ledger", map[string]any{"action": "currency", "ledger": "Japan", "currency": "USD"}); msg != "" || r.Ledger.Currency != "USD" {
		t.Errorf("currency: %s %+v", msg, r)
	}
	p, msg := callTool[mcpPeopleOut](t, s, "ledger_people", map[string]any{"ledger": "Japan", "action": "invite", "email": "friend@example.com", "role": "viewer"})
	if msg != "" || len(p.People) != 2 {
		t.Fatalf("invite: %s %+v", msg, p)
	}
	if p, msg = callTool[mcpPeopleOut](t, s, "ledger_people", map[string]any{"ledger": "Japan", "action": "set_role", "email": "friend@example.com", "role": "editor"}); msg != "" || p.People[1].Role != "editor" {
		t.Errorf("set role: %s %+v", msg, p)
	}
	if p, msg = callTool[mcpPeopleOut](t, s, "ledger_people", map[string]any{"ledger": "Japan", "action": "remove", "email": "friend@example.com"}); msg != "" || len(p.People) != 1 {
		t.Errorf("remove: %s %+v", msg, p)
	}
	if _, msg := callTool[mcpManageLedgerOut](t, s, "manage_ledger", map[string]any{"action": "leave", "ledger": "Japan"}); !strings.Contains(msg, "owner") {
		t.Errorf("the owner leaving: %q", msg)
	}
	if d, msg := callTool[mcpManageLedgerOut](t, s, "manage_ledger", map[string]any{"action": "delete", "ledger": "Japan"}); msg != "" || !d.Done {
		t.Errorf("delete: %s %+v", msg, d)
	}
	if _, msg := callTool[mcpManageLedgerOut](t, s, "manage_ledger", map[string]any{"action": "delete", "ledger": "Personal"}); msg == "" {
		t.Error("the last ledger was deleted")
	}
}

// Subscriptions over MCP: made, listed with their month, renewed (in
// another currency, and from a balance), undone, cancelled, resumed and
// deleted; and gone from the tools when the user turns them off.
func TestMCPSubscriptions(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "subs@example.com")
	tok := decodeJSON[struct {
		Token string `json:"token"`
	}](t, e.do(t, c, "POST", "/api/me/tokens", map[string]string{"name": "test"}))
	connect := func() *mcp.ClientSession {
		s, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{
			Endpoint: e.srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(tok.Token)},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := connect()

	made, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{
		"action": "create", "name": "Netflix", "amount": 68, "next_date": "2026-10-31", "type": "Entertainment", "card": "Visa",
	})
	if msg != "" || made.Subscription == nil || made.Subscription.Following != "2026-11-30" || !made.Subscription.Due {
		t.Fatalf("create: %s %+v", msg, made)
	}
	nf := made.Subscription.ID
	made, msg = callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{
		"action": "create", "name": "Spotify", "amount": 10, "currency": "USD", "next_date": "2026-11-20", "unit": "month", "in_ledger": false,
	})
	if msg != "" || made.Subscription.Currency != "USD" || made.Subscription.InLedger {
		t.Fatalf("create in USD: %s %+v", msg, made)
	}
	sp := made.Subscription.ID
	// By the day it started: it renews next on that day, the first from today.
	made, msg = callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "create", "name": "Domain", "amount": 80, "unit": "year", "started_on": "2020-03-15"})
	want := time.Date(time.Now().Year(), 3, 15, 0, 0, 0, 0, time.Local)
	if want.Format("2006-01-02") < time.Now().Format("2006-01-02") {
		want = want.AddDate(1, 0, 0)
	}
	if msg != "" || made.Subscription == nil || made.Subscription.NextDate != want.Format("2006-01-02") || made.Subscription.StartedOn != "2020-03-15" {
		t.Errorf("create by started_on: %s %+v", msg, made.Subscription)
	} else if _, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "delete", "id": made.Subscription.ID}); msg != "" {
		t.Errorf("delete: %s", msg)
	}
	// Started today: today's payment is recorded as paid, with its entry; undo takes it back.
	now := time.Now().Format("2006-01-02")
	made, msg = callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "create", "name": "Cloud", "amount": 3, "started_on": now})
	if sb := made.Subscription; msg != "" || sb == nil || sb.Renewals != 1 || sb.LastPaid != now || sb.Due || sb.NextDate <= now {
		t.Errorf("create started today: %s %+v", msg, sb)
	} else {
		undone, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sb.ID, "action": "undo"})
		if msg != "" || undone.Subscription == nil || undone.Subscription.Renewals != 0 || undone.Subscription.NextDate != now {
			t.Errorf("undo the first payment: %s %+v", msg, undone.Subscription)
		}
		if _, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "delete", "id": sb.ID}); msg != "" {
			t.Errorf("delete: %s", msg)
		}
	}

	list, msg := callTool[mcpSubsOut](t, s, "list_subscriptions", map[string]any{"month": "2026-11"})
	if msg != "" || len(list.Subscriptions) != 2 || list.Due != 2 || list.Running != 2 || list.Month == nil || list.Month.Month != "2026-11" {
		t.Fatalf("list: %s %+v", msg, list)
	}

	// Netflix, paid on Nov 2 at its amount: an entry.
	r, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "date": "2026-11-02"})
	if msg != "" || r.Renewal.EntryID == nil || r.Subscription.NextDate != "2026-11-30" {
		t.Fatalf("renew: %s %+v", msg, r)
	}
	entries, _ := callTool[mcpListOut](t, s, "list_entries", map[string]any{"month": "2026-11"})
	if entries.Count != 1 || entries.Entries[0].Name != "Netflix" || entries.Entries[0].Card != "Visa" || entries.Entries[0].Subscription == nil || entries.Entries[0].Subscription.ID != nf {
		t.Errorf("its entry: %+v", entries)
	}
	// Its history names the subscription that added it.
	if h, msg := callTool[mcpHistoryOut](t, s, "get_history", map[string]any{"id": *r.Renewal.EntryID}); msg != "" || h.Subscription == nil || h.Subscription.Name != "Netflix" {
		t.Errorf("its history: %s %+v", msg, h)
	}
	// And the subscription's own: added over MCP, then this renewal.
	if h, msg := callTool[mcpHistoryOut](t, s, "get_history", map[string]any{"subscription": nf}); msg != "" || len(h.Events) != 2 || h.Events[0].Action != "created" || h.Events[0].Via != "mcp" || h.Events[1].Action != "renewed" {
		t.Errorf("the subscription's history: %s %+v", msg, h)
	}
	if _, msg := callTool[mcpHistoryOut](t, s, "get_history", map[string]any{}); msg == "" {
		t.Error("history of nothing: no error")
	}
	// Spotify, from a balance, in USD on Nov 20 (1 USD = 6.6777 CNY): no entry, 66.78 kept.
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp})
	if msg != "" || r.Renewal.EntryID != nil || *r.Renewal.Amount != 66.78 || *r.Renewal.OrigAmount != 10 || r.Subscription.NextDate != "2026-12-20" {
		t.Fatalf("renew from a balance: %s %+v", msg, r.Renewal)
	}
	if entries, _ = callTool[mcpListOut](t, s, "list_entries", map[string]any{"month": "2026-11"}); entries.Count != 1 {
		t.Errorf("an entry for one paid from a balance: %+v", entries)
	}
	// Its renewals, by id; and the month's.
	list, _ = callTool[mcpSubsOut](t, s, "list_subscriptions", map[string]any{"id": sp, "month": "2026-11"})
	if len(list.Renewals) != 1 || list.Month.Paid != 134.78 {
		t.Errorf("renewals: %+v %+v", list.Renewals, list.Month)
	}
	// Of November's spending, all Netflix's entry: Spotify, from a balance, added none. And the year ahead.
	if list.Month.Spending != 68 || list.Month.FromSubscriptions != 68 || len(list.Ahead) != 12 {
		t.Errorf("spending %v, from subscriptions %v, %d months ahead", list.Month.Spending, list.Month.FromSubscriptions, len(list.Ahead))
	}
	// The ledger's renewals, across its subscriptions, the latest first: Spotify's (Nov 20), Netflix's (Nov 2).
	rt, msg := callTool[renewalTable](t, s, "list_renewals", map[string]any{"year": "2026"})
	if msg != "" || len(rt.Renewals) != 2 || rt.Renewals[0].Name != "Spotify" || rt.Renewals[1].Name != "Netflix" || rt.Renewals[1].Card != "Visa" || len(rt.Years) != 1 || rt.Years[0] != 2026 {
		t.Fatalf("list_renewals: %s %+v", msg, rt)
	}
	if rt, _ = callTool[renewalTable](t, s, "list_renewals", map[string]any{"year": "2025"}); len(rt.Renewals) != 0 {
		t.Errorf("2025's: %+v", rt.Renewals)
	}
	if rt, _ = callTool[renewalTable](t, s, "list_renewals", map[string]any{"subscription": nf}); len(rt.Renewals) != 1 {
		t.Errorf("Netflix's: %+v", rt.Renewals)
	}
	if _, msg := callTool[renewalTable](t, s, "list_renewals", map[string]any{"year": "last"}); msg == "" {
		t.Error("a year that isn't one: no error")
	}
	// A month's, as the Subscriptions page shows it: November's both; October's none.
	if nov, msg := callTool[renewalTable](t, s, "list_renewals", map[string]any{"month": "2026-11"}); msg != "" || len(nov.Renewals) != 2 {
		t.Errorf("November's: %s %+v", msg, nov.Renewals)
	}
	if oct, _ := callTool[renewalTable](t, s, "list_renewals", map[string]any{"month": "2026-10"}); len(oct.Renewals) != 0 {
		t.Errorf("October's: %+v", oct.Renewals)
	}
	for _, bad := range []map[string]any{{"month": "2026-13"}, {"month": "2026-11", "year": "2026"}} {
		if _, msg := callTool[renewalTable](t, s, "list_renewals", bad); msg == "" {
			t.Errorf("%v: no error", bad)
		}
	}
	// Netflix's was 66, really, paid on Nov 3: its entry follows; the subscription's amount stays.
	nfRenewal := rt.Renewals[0].ID
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "change", "renewal_id": nfRenewal, "amount": 66, "date": "2026-11-03"})
	if msg != "" || *r.Renewal.Amount != 66 || r.Renewal.Date != "2026-11-03" || r.Subscription.Amount != 68 {
		t.Fatalf("change: %s %+v", msg, r)
	}
	if entries, _ = callTool[mcpListOut](t, s, "list_entries", map[string]any{"month": "2026-11"}); entries.Entries[0].Amount != 66 || entries.Entries[0].Date != "2026-11-03" {
		t.Errorf("its entry after the change: %+v", entries.Entries[0])
	}
	if h, _ := callTool[mcpHistoryOut](t, s, "get_history", map[string]any{"subscription": nf}); h.Events[len(h.Events)-1].Action != "renewal_changed" {
		t.Errorf("history after the change: %+v", h.Events)
	}
	// Its entry put back to 68 in the ledger: the renewal follows.
	if _, msg := callTool[store.Entry](t, s, "update_entry", map[string]any{"id": *r.Renewal.EntryID, "amount": 68}); msg != "" {
		t.Fatalf("update_entry: %s", msg)
	}
	if rt, _ = callTool[renewalTable](t, s, "list_renewals", map[string]any{"subscription": nf}); *rt.Renewals[0].Amount != 68 {
		t.Errorf("the renewal after its entry changed: %+v", rt.Renewals[0])
	}
	// An extra cost of Netflix's renewal. Paid as it was, in its month: onto it and its entry, the subscription's amount as it is.
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "extra", "amount": 12, "note": "Extra screen", "date": "2026-11-25"})
	if msg != "" || r.Renewal.ID != nfRenewal || *r.Renewal.Amount != 80 || r.Renewal.Note != "Extra screen" || r.Subscription.Amount != 68 {
		t.Fatalf("extra, onto the renewal: %s %+v %+v", msg, r.Renewal, r.Subscription)
	}
	// Paid another way: an entry of its own, an extra of that renewal; then removed, by its id.
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "extra", "renewal_id": nfRenewal, "amount": 5, "card": "Other card", "date": "2026-11-21"})
	if msg != "" || r.Renewal.ID == nfRenewal || r.Renewal.ExtraOf == nil || *r.Renewal.ExtraOf != nfRenewal || *r.Renewal.Amount != 5 || r.Renewal.EntryID == nil || r.Renewal.Date != "2026-11-21" || r.Subscription.Renewals != 1 {
		t.Fatalf("extra, of its own: %s %+v %+v", msg, r.Renewal, r.Subscription)
	}
	if h, _ := callTool[mcpHistoryOut](t, s, "get_history", map[string]any{"subscription": nf}); h.Events[len(h.Events)-1].Action != "extra_added" {
		t.Errorf("history after an extra: %+v", h.Events[len(h.Events)-1])
	}
	if u, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "undo", "renewal_id": r.Renewal.ID}); msg != "" || u.Subscription.Renewals != 1 || u.Subscription.Paid != 80 || u.Subscription.NextDate != "2026-11-30" {
		t.Fatalf("an extra removed: %s %+v", msg, u.Subscription)
	}
	// Paid as it was, but in the month after it: an entry of its own; the renewal's stays in its month.
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "extra", "amount": 3, "date": "2026-12-05"})
	if msg != "" || r.Renewal.ExtraOf == nil || *r.Renewal.ExtraOf != nfRenewal || r.Renewal.EntryID == nil || r.Renewal.Date != "2026-12-05" || *r.Renewal.Amount != 3 {
		t.Fatalf("extra, a month on: %s %+v", msg, r.Renewal)
	}
	if u, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "undo", "renewal_id": r.Renewal.ID}); msg != "" || u.Subscription.Paid != 80 {
		t.Fatalf("that extra removed: %s %+v", msg, u.Subscription)
	}
	// Confirmed with last cycle's extra cost: of the renewal before, on this one's day.
	// (Tested on its own subscription, so Netflix's renewals above stay as they are.)
	phm, _ := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "create", "name": "Phone", "amount": 50, "next_date": "2026-10-05", "card": "Visa"})
	ph := phm.Subscription
	if _, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": ph.ID, "last_extra": map[string]any{"amount": 4}}); !strings.Contains(msg, "no last cycle") {
		t.Errorf("last_extra on the first: %q", msg)
	}
	first, _ := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": ph.ID})
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": ph.ID, "last_extra": map[string]any{"amount": 7, "note": "Calls"}})
	if msg != "" || r.Extra == nil || r.Extra.ExtraOf == nil || *r.Extra.ExtraOf != first.Renewal.ID || r.Extra.Date != "2026-11-05" || *r.Extra.Amount != 7 || r.Extra.EntryID == nil {
		t.Fatalf("last_extra: %s %+v", msg, r.Extra)
	}
	for range 2 {
		callTool[renewed](t, s, "renew_subscription", map[string]any{"id": ph.ID, "action": "undo"})
	}
	if d, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "delete", "id": ph.ID}); msg != "" || !d.Deleted {
		t.Fatalf("delete Phone: %s", msg)
	}
	// Its cycle started late: it renews next a cycle after that, on that day.
	csm, _ := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "create", "name": "Broadband", "amount": 99, "next_date": "2026-10-05"})
	if r, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": csm.Subscription.ID, "cycle_start": "2026-10-08"}); msg != "" || r.Subscription.NextDate != "2026-11-08" {
		t.Errorf("cycle_start: %s %+v", msg, r.Subscription)
	}
	callTool[renewed](t, s, "renew_subscription", map[string]any{"id": csm.Subscription.ID, "action": "undo"})
	if d, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "delete", "id": csm.Subscription.ID}); msg != "" || !d.Deleted {
		t.Fatalf("delete Broadband: %s", msg)
	}
	// Dated before anything of it was paid: no cycle to belong to.
	if _, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "extra", "amount": 3, "date": "2026-10-01"}); !strings.Contains(msg, "paid by then") {
		t.Errorf("extra before its first renewal: %q", msg)
	}
	if _, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "extra"}); !strings.Contains(msg, "amount") {
		t.Errorf("extra without an amount: %q", msg)
	}
	// Back as it was: 68, no note.
	callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "change", "renewal_id": nfRenewal, "amount": 68, "note": ""})
	// Spotify's was 9 USD: at Nov 20's rate, 60.10, the 9 USD kept.
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp, "action": "change", "renewal_id": list.Renewals[0].ID, "amount": 9})
	if msg != "" || *r.Renewal.Amount != 60.1 || *r.Renewal.OrigAmount != 9 || r.Renewal.OrigCurrency != "USD" {
		t.Fatalf("change in USD: %s %+v", msg, r.Renewal)
	}
	// An extra cost in its currency, USD, paid as it was: onto it, in both currencies (1 USD on Nov 20: 6.68).
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp, "action": "extra", "amount": 1, "date": "2026-11-20"})
	if msg != "" || r.Renewal.ExtraOf != nil || *r.Renewal.Amount != 66.78 || *r.Renewal.OrigAmount != 10 || r.Renewal.OrigCurrency != "USD" {
		t.Fatalf("extra in USD: %s %+v", msg, r.Renewal)
	}
	// In the ledger's currency instead: an extra of its own.
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp, "action": "extra", "amount": 5, "currency": "CNY", "date": "2026-11-20"})
	if msg != "" || r.Renewal.ExtraOf == nil || *r.Renewal.Amount != 5 || r.Renewal.OrigAmount != nil || r.Renewal.EntryID != nil {
		t.Fatalf("extra in CNY: %s %+v", msg, r.Renewal)
	}
	callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp, "action": "undo", "renewal_id": r.Renewal.ID})
	if _, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp, "action": "change", "amount": 9}); !strings.Contains(msg, "renewal_id") {
		t.Errorf("change without renewal_id: %q", msg)
	}
	if _, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp, "action": "change", "renewal_id": nfRenewal, "amount": 9}); !strings.Contains(msg, "list_renewals") {
		t.Errorf("another subscription's renewal: %q", msg)
	}
	callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp, "action": "change", "renewal_id": list.Renewals[0].ID, "amount": 10})
	// 9 USD from now on, with a note why: Spotify's price becomes 9 USD (and is put back after).
	was := r.Subscription.Amount
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp, "action": "change", "renewal_id": list.Renewals[0].ID, "amount": 9, "note": "Price went down", "from_now_on": true})
	if msg != "" || r.Renewal.Note != "Price went down" || r.Subscription.Amount != 9 {
		t.Fatalf("change from now on: %s %+v %+v", msg, r.Renewal, r.Subscription)
	}
	if rt, _ = callTool[renewalTable](t, s, "list_renewals", map[string]any{"subscription": sp}); rt.Renewals[0].Note != "Price went down" {
		t.Errorf("its note in list_renewals: %+v", rt.Renewals[0])
	}
	// Paid with a card after all: an entry for it, on the card given; then from its balance again, the entry gone.
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp, "action": "change", "renewal_id": list.Renewals[0].ID, "in_ledger": true, "card": "Amex"})
	if msg != "" || r.Renewal.EntryID == nil {
		t.Fatalf("change to a card: %s %+v", msg, r.Renewal)
	}
	if rt, _ = callTool[renewalTable](t, s, "list_renewals", map[string]any{"subscription": sp}); rt.Renewals[0].Card != "Amex" {
		t.Errorf("its card in list_renewals: %+v", rt.Renewals[0])
	}
	r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": sp, "action": "change", "renewal_id": list.Renewals[0].ID, "in_ledger": false})
	if msg != "" || r.Renewal.EntryID != nil {
		t.Fatalf("change to a balance: %s %+v", msg, r.Renewal)
	}
	if sb, _ := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "update", "id": sp, "amount": was}); sb.Subscription.Amount != was {
		t.Errorf("its price put back: %+v", sb.Subscription)
	}

	// Netflix again on Nov 30, up to 72: the month's trend (at the prices they have now, as monthly is) and the change.
	if r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "amount": 72}); msg != "" || r.Subscription.Amount != 72 {
		t.Fatalf("renew at a new price: %s %+v", msg, r)
	}
	list, _ = callTool[mcpSubsOut](t, s, "list_subscriptions", map[string]any{"month": "2026-11"})
	if c := list.Month.Cost; len(c) != 12 || c[11].Month != "2026-11" || c[11].Running != 2 || c[11].Monthly != list.Monthly || c[11].Monthly < 72 || c[9].Running != 0 {
		t.Errorf("cost: %+v", c)
	}
	if pc := list.Month.PriceChanges; len(pc) != 1 || pc[0].Name != "Netflix" || pc[0].Date != "2026-11-30" || pc[0].From != 68 || pc[0].To != 72 {
		t.Errorf("price changes: %+v", pc)
	}
	// What it really came to a month over the last twelve, as paid: between its two prices (while those are in them).
	if time.Now().Before(time.Date(2027, 10, 1, 0, 0, 0, 0, time.UTC)) {
		for _, sb := range list.Subscriptions {
			if sb.ID == nf && (sb.Cost == nil || sb.Cost.Monthly < 68 || sb.Cost.Monthly > 72 || sb.Cost.Months <= 0) {
				t.Errorf("Netflix's cost: %+v", sb.Cost)
			}
		}
	}
	if _, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "undo"}); msg != "" {
		t.Fatalf("undo the new price: %s", msg)
	}

	// Undone: the entry goes.
	if r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "undo"}); msg != "" || r.Subscription.NextDate != "2026-10-31" {
		t.Errorf("undo: %s %+v", msg, r)
	}
	if entries, _ = callTool[mcpListOut](t, s, "list_entries", map[string]any{"month": "2026-11"}); entries.Count != 0 {
		t.Errorf("the undone renewal's entry: %+v", entries)
	}
	// Skipped, then cancelled, resumed and deleted.
	if r, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf, "action": "skip"}); msg != "" || !r.Renewal.Skipped {
		t.Errorf("skip: %s %+v", msg, r)
	}
	if m, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "cancel", "id": nf, "date": "2026-11-15"}); msg != "" || m.Subscription.EndedOn != "2026-11-15" {
		t.Errorf("cancel: %s %+v", msg, m)
	}
	if _, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": nf}); !strings.Contains(msg, "cancelled") {
		t.Errorf("renewing one cancelled: %q", msg)
	}
	if m, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "resume", "id": nf, "next_date": "2027-01-31"}); msg != "" || m.Subscription.EndedOn != "" || m.Subscription.NextDate != "2027-01-31" {
		t.Errorf("resume: %s %+v", msg, m)
	}
	if m, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "update", "id": nf, "every": 3}); msg != "" || m.Subscription.Every != 3 || m.Subscription.Following != "2027-04-30" {
		t.Errorf("update: %s %+v", msg, m)
	}
	// Cancelled without a date. Waiting to be confirmed: not renewed, it ended the day it was due.
	callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "update", "id": nf, "next_date": "2026-11-30"})
	if m, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "cancel", "id": nf}); msg != "" || m.Subscription.EndedOn != "2026-11-30" || m.Subscription.Due {
		t.Errorf("cancel when due: %s %+v", msg, m)
	}
	// Not due yet: it ends now, not when it would have renewed.
	far := time.Now().AddDate(1, 0, 0).Format("2006-01-02")
	callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "resume", "id": nf, "next_date": far})
	if m, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "cancel", "id": nf}); msg != "" || m.Subscription.EndedOn == "" || m.Subscription.EndedOn >= far {
		t.Errorf("cancel before it's due: %s %+v", msg, m)
	}
	callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "resume", "id": nf, "next_date": far})
	if m, msg := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "delete", "id": nf}); msg != "" || !m.Deleted {
		t.Errorf("delete: %s %+v", msg, m)
	}

	// Reminders of renewals, set in the ledger's reports.
	rep, msg := callTool[mcpReportsOut](t, s, "ledger_reports", map[string]any{"action": "set", "renewals": true, "renewal_days": 3})
	if msg != "" || !rep.Reports.Renewals || rep.Reports.RenewalDays != 3 {
		t.Errorf("reminders: %s %+v", msg, rep.Reports)
	}
	if rep, msg = callTool[mcpReportsOut](t, s, "ledger_reports", map[string]any{"action": "preview", "period": "renewals", "language": "en"}); msg != "" || rep.Report == nil || !strings.Contains(rep.Report.Title, "Renewals") {
		t.Errorf("preview: %s %+v", msg, rep.Report)
	}

	// Turned off for the ledger, by its owner: the tools stay, but refuse it; its subscriptions are kept.
	if l, msg := callTool[mcpManageLedgerOut](t, s, "manage_ledger", map[string]any{"action": "subscriptions", "subscriptions": "off"}); msg != "" || l.Ledger == nil || !l.Ledger.SubscriptionsOff {
		t.Fatalf("turn off: %s %+v", msg, l.Ledger)
	}
	if tools, err := connect().ListTools(t.Context(), nil); err != nil || len(tools.Tools) != 22 {
		t.Errorf("tools with subscriptions off: %d %v", len(tools.Tools), err)
	}
	if _, msg := callTool[mcpSubsOut](t, s, "list_subscriptions", map[string]any{}); !strings.Contains(msg, "turned off") {
		t.Errorf("list with subscriptions off: %q", msg)
	}
	if code := status(t, e.do(t, c, "GET", "/api/subscriptions", nil)); code != http.StatusConflict {
		t.Errorf("the app's list with subscriptions off: %d", code)
	}
	if _, msg := callTool[mcpHistoryOut](t, s, "get_history", map[string]any{"subscription": nf}); !strings.Contains(msg, "turned off") {
		t.Errorf("a subscription's history with subscriptions off: %q", msg)
	}
	if _, msg := callTool[mcpManageLedgerOut](t, s, "manage_ledger", map[string]any{"action": "subscriptions", "subscriptions": "maybe"}); msg == "" {
		t.Error("subscriptions maybe: no error")
	}
	// And on again: what it had is still there.
	if _, msg := callTool[mcpManageLedgerOut](t, s, "manage_ledger", map[string]any{"action": "subscriptions", "subscriptions": "on"}); msg != "" {
		t.Fatalf("turn on: %s", msg)
	}
	if out, msg := callTool[mcpSubsOut](t, s, "list_subscriptions", map[string]any{}); msg != "" || len(out.Subscriptions) == 0 {
		t.Errorf("list after turning on: %s %d", msg, len(out.Subscriptions))
	}
	// One paid from a balance, refunded by itself: part, then all (cancelling it), then taken back.
	bal, _ := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "create", "name": "Game pass", "amount": 30, "next_date": "2026-11-01", "in_ledger": false})
	callTool[renewed](t, s, "renew_subscription", map[string]any{"id": bal.Subscription.ID})
	rf, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": bal.Subscription.ID, "action": "refund", "amount": 10})
	if msg != "" || *rf.Renewal.Amount != 20 || rf.Subscription.EndedOn != "" {
		t.Fatalf("part of a balance renewal: %s %+v", msg, rf.Renewal)
	}
	rf, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": bal.Subscription.ID, "action": "refund"})
	if msg != "" || rf.Subscription.EndedOn == "" || rf.Subscription.Renewals != 0 {
		t.Fatalf("all of a balance renewal: %s %+v", msg, rf.Subscription)
	}
	rf, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": bal.Subscription.ID, "action": "restore", "renewal_id": rf.Renewal.ID})
	if msg != "" || *rf.Renewal.Amount != 20 || rf.Subscription.EndedOn != "" || rf.Subscription.Renewals != 1 {
		t.Fatalf("restored: %s %+v %+v", msg, rf.Renewal, rf.Subscription)
	}
	withEntry, _ := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "create", "name": "Card thing", "amount": 3, "next_date": "2026-11-01", "card": "Visa"})
	callTool[renewed](t, s, "renew_subscription", map[string]any{"id": withEntry.Subscription.ID})
	if _, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": withEntry.Subscription.ID, "action": "refund"}); !strings.Contains(msg, "refund that entry") {
		t.Errorf("refund of one with an entry: %q", msg)
	}
	// All of a subscription's latest renewal refunded: it's cancelled with it; the entry restored, it runs again.
	pp, _ := callTool[mcpManageSubOut](t, s, "manage_subscription", map[string]any{"action": "create", "name": "Paper", "amount": 12, "next_date": "2026-11-01", "card": "Visa"})
	paid, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": pp.Subscription.ID})
	if msg != "" || paid.Renewal.EntryID == nil {
		t.Fatalf("Paper confirmed: %s %+v", msg, paid)
	}
	ref, msg := callTool[store.RefundResult](t, s, "refund", map[string]any{"id": *paid.Renewal.EntryID})
	if msg != "" || ref.Refunded == nil || ref.Cancelled == nil || ref.Cancelled.ID != pp.Subscription.ID || ref.Cancelled.EndedOn == "" {
		t.Fatalf("refunded in full: %s %+v", msg, ref)
	}
	if _, msg := callTool[mcpDeleteOut](t, s, "delete_entries", map[string]any{"ids": []int64{*paid.Renewal.EntryID}, "restore": true}); msg != "" {
		t.Fatalf("restore: %s", msg)
	}
	got, _ := callTool[subscriptionList](t, s, "list_subscriptions", map[string]any{})
	if i := slices.IndexFunc(got.Subscriptions, func(x subscriptionOut) bool { return x.ID == pp.Subscription.ID }); i < 0 || got.Subscriptions[i].EndedOn != "" || got.Subscriptions[i].Renewals != 1 {
		t.Errorf("after the refund was taken back: %+v", got.Subscriptions)
	}
	// Refund only, all of it back: it runs on. Refund and cancel, part of it back: it ends.
	ref, msg = callTool[store.RefundResult](t, s, "refund", map[string]any{"id": *paid.Renewal.EntryID, "cancel": false})
	if msg != "" || ref.Refunded == nil || ref.Cancelled != nil {
		t.Fatalf("refund only: %s %+v", msg, ref)
	}
	again, msg := callTool[renewed](t, s, "renew_subscription", map[string]any{"id": pp.Subscription.ID})
	if msg != "" || again.Renewal.EntryID == nil {
		t.Fatalf("Paper confirmed again: %s %+v", msg, again)
	}
	ref, msg = callTool[store.RefundResult](t, s, "refund", map[string]any{"id": *again.Renewal.EntryID, "amount": 2, "cancel": true})
	if msg != "" || ref.Reduced == nil || ref.Cancelled == nil || ref.Cancelled.EndedOn == "" {
		t.Errorf("part, and cancel: %s %+v", msg, ref)
	}
	// From a balance, all of it back, refund only.
	rf, msg = callTool[renewed](t, s, "renew_subscription", map[string]any{"id": bal.Subscription.ID, "action": "refund", "cancel": false})
	if msg != "" || rf.Subscription.EndedOn != "" || rf.Subscription.Renewals != 0 {
		t.Errorf("balance, refund only: %s %+v", msg, rf.Subscription)
	}
}
