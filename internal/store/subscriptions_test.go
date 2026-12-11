package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func day(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := ParseDate(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A month's renewal falls on the anchor day, or a shorter month's last, and
// goes back to the anchor day after.
func TestNextRenewal(t *testing.T) {
	cases := []struct {
		from   string
		every  int
		unit   string
		anchor int
		want   string
	}{
		{"2026-01-31", 1, UnitMonth, 31, "2026-02-28"},
		{"2026-02-28", 1, UnitMonth, 31, "2026-03-31"},
		{"2026-03-31", 1, UnitMonth, 31, "2026-04-30"},
		{"2028-01-30", 1, UnitMonth, 30, "2028-02-29"},
		{"2026-11-15", 3, UnitMonth, 15, "2027-02-15"},
		{"2026-12-31", 2, UnitMonth, 31, "2027-02-28"},
		{"2028-02-29", 1, UnitYear, 29, "2029-02-28"},
		{"2031-02-28", 1, UnitYear, 29, "2032-02-29"},
		{"2026-12-30", 1, UnitWeek, 0, "2027-01-06"},
		{"2026-12-30", 2, UnitWeek, 0, "2027-01-13"},
		{"2026-02-27", 10, UnitDay, 0, "2026-03-09"},
		{"2026-05-10", 1, UnitMonth, 0, "2026-06-10"}, // no anchor: the date's day
	}
	for _, c := range cases {
		if got := NextRenewal(day(t, c.from), c.every, c.unit, c.anchor).Format(dateLayout); got != c.want {
			t.Errorf("%s every %d %s on %d: %s, want %s", c.from, c.every, c.unit, c.anchor, got, c.want)
		}
	}
	if m := MonthlyShare(120, 1, UnitYear); m != 10 {
		t.Errorf("yearly 120 a month: %v", m)
	}
	if m := MonthlyShare(30, 3, UnitMonth); m != 10 {
		t.Errorf("30 every 3 months, a month: %v", m)
	}
}

func TestSubscriptions(t *testing.T) {
	ctx := context.Background()
	st, u := newStore(t)
	L := personal(t, st, u)
	today := day(t, "2026-02-01")

	if _, err := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Netflix")}, today); err == nil {
		t.Error("made one without an amount or a date")
	}
	if _, err := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("x"), Amount: ptr(1.0), NextDate: ptr("2026-01-01"), Unit: ptr("fortnight")}, today); err == nil {
		t.Error("made one every fortnight")
	}
	nf, err := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Netflix"), Amount: ptr(68.0), NextDate: ptr("2026-01-31"), Type: ptr("Entertainment"), Card: ptr("Visa")}, today)
	if err != nil {
		t.Fatal(err)
	}
	if nf.Currency != "CNY" || nf.Unit != UnitMonth || nf.Every != 1 || nf.Anchor != 31 || !nf.InLedger || !nf.Due || nf.Following != "2026-02-28" {
		t.Fatalf("made: %+v", nf)
	}
	icloud, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("iCloud"), Amount: ptr(2.99), Currency: ptr("usd"), NextDate: ptr("2026-02-10"), InLedger: ptr(false)}, today)
	if icloud.Currency != "USD" || icloud.Due || icloud.InLedger {
		t.Fatalf("iCloud: %+v", icloud)
	}

	// Due ones first: Netflix, then iCloud.
	list, _ := st.ListSubscriptions(ctx, L, today)
	if len(list) != 2 || list[0].Name != "Netflix" {
		t.Fatalf("list: %+v", list)
	}

	// Confirmed as paid two days late, at a new price: an entry, the next on Feb 28 (from the day it was due), at the new price.
	rn, nf, err := st.Renew(ctx, L, nf.ID, RenewInput{Date: ptr("2026-02-02"), Amount: ptr(72.0)}, today)
	if err != nil {
		t.Fatal(err)
	}
	if rn.EntryID == nil || rn.DueDate != "2026-01-31" || rn.Date != "2026-02-02" || *rn.Amount != 72 {
		t.Fatalf("renewal: %+v", rn)
	}
	if nf.NextDate != "2026-02-28" || nf.Amount != 72 || nf.Due || nf.Renewals != 1 || nf.Paid != 72 || nf.LastPaid != "2026-02-02" {
		t.Fatalf("after: %+v", nf)
	}
	e, err := st.GetEntry(ctx, L, *rn.EntryID)
	if err != nil || e.Name != "Netflix" || e.Amount != 72 || e.Date != "2026-02-02" || e.Type != "Entertainment" || e.Card != "Visa" {
		t.Fatalf("its entry: %+v %v", e, err)
	}
	// The next, then: back to the 31st.
	rn2, nf, _ := st.Renew(ctx, L, nf.ID, RenewInput{}, today)
	if nf.NextDate != "2026-03-31" || *rn2.Amount != 72 || rn2.Date != "2026-02-28" {
		t.Errorf("the 28th: %+v %+v", rn2, nf)
	}
	// Only the latest can be taken back.
	if _, _, err := st.UndoRenewal(ctx, L, nf.ID, rn.ID, today); err != ErrNotLatest {
		t.Errorf("took back one before the latest: %v", err)
	}
	// Undone: its entry goes, and it's due on the 28th again.
	_, nf, err = st.UndoRenewal(ctx, L, nf.ID, 0, today)
	if err != nil || nf.NextDate != "2026-02-28" || nf.Renewals != 1 {
		t.Fatalf("undo: %+v %v", nf, err)
	}
	if _, err := st.GetEntry(ctx, L, *rn2.EntryID); err != ErrNotFound {
		t.Errorf("the undone renewal's entry stayed: %v", err)
	}
	// A next date of one's own moves the anchor.
	_, nf, _ = st.Renew(ctx, L, nf.ID, RenewInput{NextDate: ptr("2026-03-25")}, today)
	if nf.NextDate != "2026-03-25" || nf.Anchor != 25 || nf.Following != "2026-04-25" {
		t.Errorf("own date: %+v", nf)
	}
	if _, _, err := st.Renew(ctx, L, nf.ID, RenewInput{NextDate: ptr("2026-03-01")}, today); err == nil {
		t.Error("renews next before the one confirmed")
	}

	// Paid from a balance, in USD: no entry, but what it came to is kept.
	n, _ := st.CountEntries(ctx, L)
	rn, icloud, err = st.Renew(ctx, L, icloud.ID, RenewInput{Amount: ptr(21.5), OrigAmount: ptr(2.99), OrigCurrency: ptr("USD")}, today)
	if err != nil || rn.EntryID != nil || *rn.OrigAmount != 2.99 || icloud.Paid != 21.5 || icloud.NextDate != "2026-03-10" {
		t.Fatalf("from a balance: %+v %+v %v", rn, icloud, err)
	}
	if m, _ := st.CountEntries(ctx, L); m != n {
		t.Errorf("an entry was added for one paid from a balance: %d → %d", n, m)
	}
	// In another currency, it needs the ledger's amount.
	if _, _, err := st.Renew(ctx, L, icloud.ID, RenewInput{}, today); err == nil {
		t.Error("renewed one in USD without the amount in CNY")
	}
	// Skipped: nothing paid.
	rn, icloud, _ = st.Renew(ctx, L, icloud.ID, RenewInput{Skip: true}, today)
	if !rn.Skipped || rn.Amount != nil || icloud.NextDate != "2026-04-10" || icloud.Renewals != 1 {
		t.Errorf("skipped: %+v %+v", rn, icloud)
	}

	// February: Netflix paid on the 2nd and the 28th, iCloud on the 10th from a balance.
	ms, err := st.MonthRenewals(ctx, L, "2026-02", today)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 3 || ms[0].Name != "Netflix" || ms[0].Status != "paid" || ms[1].Name != "iCloud" || ms[1].InLedger || ms[2].Date != "2026-02-28" {
		t.Errorf("February: %+v", ms)
	}
	// March: Netflix to come on the 25th, iCloud skipped on the 10th.
	ms, _ = st.MonthRenewals(ctx, L, "2026-03", day(t, "2026-03-20"))
	if len(ms) != 2 || ms[0].Status != "skipped" || ms[1].Status != "upcoming" || ms[1].Date != "2026-03-25" || ms[1].Amount != 72 {
		t.Errorf("March: %+v", ms)
	}
	// A weekly one comes four or five times in a month.
	st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Paper"), Amount: ptr(5.0), NextDate: ptr("2026-04-01"), Unit: ptr("weekly")}, today)
	ms, _ = st.MonthRenewals(ctx, L, "2026-04", today)
	weekly := 0
	for _, m := range ms {
		if m.Name == "Paper" {
			weekly++
		}
	}
	if weekly != 5 {
		t.Errorf("weekly in April: %d", weekly)
	}

	// Renaming a card renames it on the subscriptions too.
	o, _ := st.FindOption(ctx, L, KindCard, "Visa")
	st.UpdateOption(ctx, L, o.ID, ptr("Visa Gold"), nil)
	if got, _ := st.GetSubscription(ctx, L, nf.ID, today); got.Card != "Visa Gold" {
		t.Errorf("renamed card: %q", got.Card)
	}

	// Cancelled: no longer due, no renewals; resumed, it is.
	ended, _ := st.UpdateSubscription(ctx, L, nf.ID, SubscriptionInput{EndedOn: ptr("2026-03-01")}, day(t, "2026-04-01"))
	if ended.Due || ended.EndedOn != "2026-03-01" {
		t.Errorf("cancelled: %+v", ended)
	}
	if _, _, err := st.Renew(ctx, L, nf.ID, RenewInput{}, today); err != ErrEnded {
		t.Errorf("renewed one cancelled: %v", err)
	}
	if again, _ := st.UpdateSubscription(ctx, L, nf.ID, SubscriptionInput{EndedOn: ptr("")}, day(t, "2026-04-01")); !again.Due {
		t.Errorf("resumed: %+v", again)
	}

	// Deleted: the entries its renewals added stay.
	n, _ = st.CountEntries(ctx, L)
	if err := st.DeleteSubscription(ctx, L, nf.ID); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.CountEntries(ctx, L); m != n {
		t.Errorf("deleting it deleted entries: %d → %d", n, m)
	}
	if _, _, err := st.UndoRenewal(ctx, L, nf.ID, 0, today); err != ErrNotFound {
		t.Errorf("undo on a deleted one: %v", err)
	}
}

// What the running ones came to a month, month by month, at the price each
// had then; and when their prices changed.
func TestSubscriptionTrends(t *testing.T) {
	ctx := context.Background()
	st, u := newStore(t)
	L := personal(t, st, u)
	today := day(t, "2026-12-10")
	same := func(v float64, _ string) (float64, bool) { return v, true }

	// Netflix from September, up from 68 to 72 in October.
	nf, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Netflix"), Amount: ptr(68.0), NextDate: ptr("2026-09-05")}, today)
	st.Renew(ctx, L, nf.ID, RenewInput{}, today)
	st.Renew(ctx, L, nf.ID, RenewInput{Amount: ptr(72.0)}, today)
	st.Renew(ctx, L, nf.ID, RenewInput{}, today)
	// A domain, yearly from October: a twelfth of it a month.
	dm, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Domain"), Amount: ptr(120.0), Unit: ptr(UnitYear), NextDate: ptr("2026-10-01")}, today)
	st.Renew(ctx, L, dm.ID, RenewInput{}, today)
	// A gym from August, cancelled in October.
	gym, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Gym"), Amount: ptr(200.0), NextDate: ptr("2026-08-01")}, today)
	st.Renew(ctx, L, gym.ID, RenewInput{}, today)
	st.Renew(ctx, L, gym.ID, RenewInput{}, today)
	if _, err := st.UpdateSubscription(ctx, L, gym.ID, SubscriptionInput{EndedOn: ptr("2026-10-15")}, today); err != nil {
		t.Fatal(err)
	}

	subs, err := st.ListSubscriptions(ctx, L, today)
	if err != nil {
		t.Fatal(err)
	}
	months, changes, err := st.SubscriptionTrends(ctx, L, subs, "2026-12", 12, today, same)
	if err != nil || len(months) != 12 || months[0].Month != "2026-01" || months[11].Month != "2026-12" {
		t.Fatalf("months: %+v %v", months, err)
	}
	want := map[string][2]float64{"2026-07": {0, 0}, "2026-08": {200, 1}, "2026-09": {268, 2}, "2026-10": {82, 2}, "2026-11": {82, 2}, "2026-12": {82, 2}}
	for _, m := range months {
		if w, ok := want[m.Month]; ok && (m.Monthly != w[0] || m.Running != int(w[1])) {
			t.Errorf("%s: %v a month, %d running; want %v, %v", m.Month, m.Monthly, m.Running, w[0], w[1])
		}
	}
	if len(changes) != 1 || changes[0].Name != "Netflix" || changes[0].Date != "2026-10-05" || changes[0].From != 68 || changes[0].To != 72 || changes[0].Currency != "CNY" {
		t.Errorf("changes: %+v", changes)
	}

	// Only the months asked for, and the changes in them.
	months, changes, _ = st.SubscriptionTrends(ctx, L, subs, "2026-12", 2, today, same)
	if len(months) != 2 || months[0].Month != "2026-11" || len(changes) != 0 {
		t.Errorf("two months: %+v %+v", months, changes)
	}
	// A currency without a rate is left out of the total, still running.
	none := func(v float64, _ string) (float64, bool) { return 0, false }
	if months, _, _ = st.SubscriptionTrends(ctx, L, subs, "2026-12", 1, today, none); months[0].Monthly != 0 || months[0].Running != 2 {
		t.Errorf("no rate: %+v", months)
	}

	// November's spending: Netflix's renewal, and groceries. Part of
	// Netflix paid back comes off what the subscriptions came to.
	if _, err := st.CreateEntries(ctx, L, []EntryInput{{Name: ptr("Groceries"), Amount: ptr(128.0), Date: ptr("2026-11-10"), Type: ptr("Food"), Card: ptr("Visa")}}); err != nil {
		t.Fatal(err)
	}
	if all, of, err := st.SpendingShare(ctx, L, "2026-11"); err != nil || all != 200 || of != 72 {
		t.Errorf("November: %v of %v, %v", of, all, err)
	}
	rs, _ := st.Renewals(ctx, L, nf.ID)
	if _, err := st.Refund(ctx, L, RefundInput{ID: *rs[0].EntryID, Amount: ptr(20.0)}, today); err != nil {
		t.Fatal(err)
	}
	if all, of, _ := st.SpendingShare(ctx, L, "2026-11"); all != 180 || of != 52 {
		t.Errorf("November, 20 paid back: %v of %v", of, all)
	}
}

// What the running ones are expected to renew for in the months ahead, from
// each one's next renewal on.
func TestRenewalsAhead(t *testing.T) {
	today := day(t, "2026-12-10")
	subs := []Subscription{
		{Name: "Netflix", Amount: 72, Currency: "CNY", Every: 1, Unit: UnitMonth, Anchor: 5, NextDate: "2026-12-05"},
		{Name: "Domain", Amount: 120, Currency: "CNY", Every: 1, Unit: UnitYear, Anchor: 1, NextDate: "2027-03-01"},
		// Waiting since November: that one and December's are both to pay.
		{Name: "Gym", Amount: 200, Currency: "CNY", Every: 1, Unit: UnitMonth, Anchor: 1, NextDate: "2026-11-01"},
		{Name: "Paper", Amount: 12, Currency: "CNY", Every: 1, Unit: UnitWeek, NextDate: "2026-12-12"},
		{Name: "Tool", Amount: 10, Currency: "USD", Every: 1, Unit: UnitMonth, Anchor: 20, NextDate: "2026-12-20"},
		{Name: "News", Amount: 30, Currency: "CNY", Every: 1, Unit: UnitMonth, Anchor: 1, NextDate: "2026-12-01", EndedOn: "2026-10-25"},
	}
	cny := func(v float64, cur string) (float64, bool) { return v, cur == "CNY" }
	ahead := RenewalsAhead(subs, today, 12, cny)
	if len(ahead) != 12 || ahead[0].Month != "2026-12" || ahead[11].Month != "2027-11" {
		t.Fatalf("months: %+v", ahead)
	}
	// December: Netflix, Gym twice, the paper on the 12th, 19th and 26th, and Tool (no rate: counted, not added).
	if d := ahead[0]; d.Total != 508 || d.Count != 7 || len(d.Names) != 4 || d.Names[0] != "Gym" || d.Names[1] != "Netflix" || d.Names[2] != "Paper" {
		t.Errorf("December: %+v", d)
	}
	if !slices.Contains(ahead[3].Names, "Domain") || slices.Contains(ahead[2].Names, "Domain") || slices.Contains(ahead[1].Names, "News") {
		t.Errorf("the domain in March, the cancelled one never: %+v %+v", ahead[2], ahead[3])
	}
}

// Paid a couple of days before it's due: the next renewal still counts from
// the day it was due, not the day it was paid.
func TestRenewEarly(t *testing.T) {
	ctx := context.Background()
	st, u := newStore(t)
	L := personal(t, st, u)
	today := day(t, "2026-11-18")
	sb, err := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Gym"), Amount: ptr(199.0), NextDate: ptr("2026-11-20")}, today)
	if err != nil {
		t.Fatal(err)
	}
	if sb.Due {
		t.Error("due two days before its day")
	}
	rn, sb, err := st.Renew(ctx, L, sb.ID, RenewInput{Date: ptr("2026-11-18")}, today)
	if err != nil {
		t.Fatal(err)
	}
	if rn.Date != "2026-11-18" || rn.DueDate != "2026-11-20" || sb.NextDate != "2026-12-20" || sb.Due {
		t.Errorf("paid early: renewal %s (due %s), next %s, due %v", rn.Date, rn.DueDate, sb.NextDate, sb.Due)
	}
	// Its entry says which subscription added it; an entry added by hand, none.
	if rn.EntryID == nil {
		t.Fatal("no entry")
	}
	if e, err := st.GetEntry(ctx, L, *rn.EntryID); err != nil || e.Subscription == nil || e.Subscription.ID != sb.ID || e.Subscription.Name != "Gym" || e.Subscription.RenewalID != rn.ID || !e.Subscription.Latest {
		t.Errorf("renewal's entry: %v %+v", err, e)
	}
	first := *rn.EntryID
	if es, _ := st.ListEntries(ctx, L, EntryFilter{From: "2026-11-01", To: "2026-11-30"}); len(es) != 1 || es[0].Subscription == nil {
		t.Errorf("listed: %+v", es)
	}
	// And the one after that, paid on its day, a month on again.
	if _, sb, _ = st.Renew(ctx, L, sb.ID, RenewInput{}, day(t, "2026-12-20")); sb.NextDate != "2027-01-20" {
		t.Errorf("after: next %s", sb.NextDate)
	}
	// The first renewal is no longer the latest: it can't be taken back.
	if e, _ := st.GetEntry(ctx, L, first); e == nil || e.Subscription == nil || e.Subscription.Latest {
		t.Errorf("first renewal's entry after another: %+v", e)
	}
}

// Added by the day it started: still in its first cycle, that day is its
// first payment, due to be confirmed; else the first renewal from today.
// Either way on that day of the month.
func TestStartedOn(t *testing.T) {
	ctx := context.Background()
	st, u := newStore(t)
	L := personal(t, st, u)
	today := day(t, "2026-02-10")
	sb, err := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Gym"), Amount: ptr(199.0), StartedOn: ptr("2026-01-31")}, today)
	if err != nil {
		t.Fatal(err)
	}
	if sb.NextDate != "2026-01-31" || !sb.Due || sb.Anchor != 31 || sb.Following != "2026-02-28" || sb.StartedOn != "2026-01-31" {
		t.Errorf("started Jan 31: next %s (due %v), on the %d, then %s, started %q", sb.NextDate, sb.Due, sb.Anchor, sb.Following, sb.StartedOn)
	}
	// Its first payment confirmed: a cycle on, on its day (or the month's last).
	if _, sb, err = st.Renew(ctx, L, sb.ID, RenewInput{}, today); err != nil || sb.NextDate != "2026-02-28" || sb.Renewals != 1 || sb.Due {
		t.Errorf("first payment confirmed: %v %+v", err, sb)
	}
	// Changing when it started keeps when it renews next; it can't be after today; "" forgets it.
	if sb, err = st.UpdateSubscription(ctx, L, sb.ID, SubscriptionInput{StartedOn: ptr("2025-01-15")}, today); err != nil || sb.StartedOn != "2025-01-15" || sb.NextDate != "2026-02-28" {
		t.Errorf("update started: %v %+v", err, sb)
	}
	if _, err := st.UpdateSubscription(ctx, L, sb.ID, SubscriptionInput{StartedOn: ptr("2026-02-11")}, today); err == nil {
		t.Error("started tomorrow: no error")
	}
	if sb, _ = st.UpdateSubscription(ctx, L, sb.ID, SubscriptionInput{StartedOn: ptr("")}, today); sb.StartedOn != "" {
		t.Errorf("cleared: started %q", sb.StartedOn)
	}
	// Given both, it renews next on the date given, and keeps when it started.
	both, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Both"), Amount: ptr(5.0), StartedOn: ptr("2024-06-02"), NextDate: ptr("2026-03-09")}, today)
	if both.NextDate != "2026-03-09" || both.StartedOn != "2024-06-02" {
		t.Errorf("both: next %s, started %s", both.NextDate, both.StartedOn)
	}
	// Started today: today's payment waits to be confirmed.
	sb, _ = st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("News"), Amount: ptr(9.0), StartedOn: ptr("2026-02-10"), Unit: ptr("year")}, today)
	if sb.NextDate != "2026-02-10" || !sb.Due || sb.Following != "2027-02-10" {
		t.Errorf("started today: next %s, due %v, then %s", sb.NextDate, sb.Due, sb.Following)
	}
	// Started long ago, weekly: the first renewal from today, today included.
	sb, _ = st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Paper"), Amount: ptr(3.0), StartedOn: ptr("2026-01-13"), Unit: ptr("week")}, today)
	if sb.NextDate != "2026-02-10" || !sb.Due {
		t.Errorf("weekly from Jan 13: next %s, due %v", sb.NextDate, sb.Due)
	}
	// Neither when it started nor when it renews: refused.
	if _, err := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("x"), Amount: ptr(1.0)}, today); err == nil {
		t.Error("no date: no error")
	}
}

// Every step kept, in order, by whom and through what.
func TestSubscriptionHistory(t *testing.T) {
	st, u := newStore(t)
	L := personal(t, st, u)
	ctx := WithActor(context.Background(), u.ID, "mcp")
	today := day(t, "2026-03-01")
	sb, err := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Gym"), Amount: ptr(199.0), NextDate: ptr("2026-03-01"), Card: ptr("Visa")}, today)
	if err != nil {
		t.Fatal(err)
	}
	st.UpdateSubscription(ctx, L, sb.ID, SubscriptionInput{Amount: ptr(209.0), Note: ptr("price up")}, today)
	rn, _, _ := st.Renew(ctx, L, sb.ID, RenewInput{Date: ptr("2026-03-02")}, today)
	st.Renew(ctx, L, sb.ID, RenewInput{Skip: true}, today)
	st.UndoRenewal(ctx, L, sb.ID, 0, today)
	st.DeleteEntries(ctx, L, []int64{*rn.EntryID})
	st.UpdateSubscription(ctx, L, sb.ID, SubscriptionInput{EndedOn: ptr("2026-03-05")}, today)
	st.UpdateSubscription(ctx, L, sb.ID, SubscriptionInput{EndedOn: ptr(""), NextDate: ptr("2026-05-01")}, today)

	h, err := st.SubscriptionHistory(ctx, L, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range h {
		got = append(got, ev.Action)
	}
	want := "created changed renewed skipped undone entry_deleted cancelled resumed"
	if strings.Join(got, " ") != want {
		t.Fatalf("actions: %v, want %s", got, want)
	}
	if h[0].Via != "mcp" || h[0].UserID != u.ID || h[0].Changes["amount"][1] != 199.0 {
		t.Errorf("created: %+v", h[0])
	}
	if a := h[1].Changes["amount"]; len(a) != 2 || a[0] != 199.0 || a[1] != 209.0 || h[1].Changes["note"] == nil {
		t.Errorf("changed: %+v", h[1].Changes)
	}
	if c := h[2].Changes; c["date"][1] != "2026-03-02" || c["paid"][1] != 209.0 || c["next_date"][0] != "2026-03-01" || c["next_date"][1] != "2026-04-01" {
		t.Errorf("renewed: %+v", c)
	}
	if c := h[4].Changes; c["next_date"][1] != "2026-04-01" || c["skipped"] == nil {
		t.Errorf("undone (the skip): %+v", c)
	}
	if c := h[5].Changes; c["date"][0] != "2026-03-02" || c["due_date"][1] != "2026-03-01" {
		t.Errorf("entry deleted: %+v", c)
	}
	if c := h[7].Changes; c["ended_on"][0] != "2026-03-05" || c["next_date"][1] != "2026-05-01" {
		t.Errorf("resumed: %+v", c)
	}
	// Its history goes with it.
	if err := st.DeleteSubscription(ctx, L, sb.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SubscriptionHistory(ctx, L, sb.ID); err == nil {
		t.Error("history of one deleted: no error")
	}
}

// A renewal's entry refunded in full, then brought back: the same entry,
// its history going on, linked to the renewal again.
func TestRestoreRenewalEntry(t *testing.T) {
	st, u := newStore(t)
	L := personal(t, st, u)
	ctx := WithActor(context.Background(), u.ID, "")
	today := day(t, "2026-03-01")
	sb, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Gym"), Amount: ptr(199.0), NextDate: ptr("2026-03-01")}, today)
	rn, _, err := st.Renew(ctx, L, sb.ID, RenewInput{}, today)
	if err != nil || rn.EntryID == nil {
		t.Fatal(err, rn)
	}
	id := *rn.EntryID
	if _, err := st.UpdateEntry(ctx, L, id, EntryInput{Card: ptr("Visa")}); err != nil {
		t.Fatal(err)
	}
	// Part paid back: the renewal comes down with its entry, to 149, noting the 50 refunded.
	if res, err := st.Refund(ctx, L, RefundInput{ID: id, Amount: ptr(50.0)}, today); err != nil || res.Reduced == nil {
		t.Fatal(err, res)
	}
	if lr, _ := st.LedgerRenewals(ctx, L, RenewalFilter{SubscriptionID: sb.ID}); len(lr) != 1 || *lr[0].Amount != 149 || lr[0].Refunded == nil || *lr[0].Refunded != 50 {
		t.Errorf("refunded in part: %+v", lr)
	}
	// Changed since (its note, its date): the refund stays as it is.
	if lr, err := st.UpdateRenewal(ctx, L, sb.ID, rn.ID, RenewalInput{Amount: ptr(149.0), Date: ptr("2026-03-02"), Note: ptr("Part back")}); err != nil || *lr.Amount != 149 || lr.Refunded == nil || *lr.Refunded != 50 {
		t.Errorf("a refunded renewal, changed: %v %+v", err, lr)
	}
	if e, _ := st.GetEntry(ctx, L, id); e.Amount != 149 || e.Date != "2026-03-02" {
		t.Errorf("its entry: %+v", e)
	}
	// The refund taken back (its amount put back): nothing refunded any more.
	if _, err := st.UpdateEntry(ctx, L, id, EntryInput{Amount: ptr(199.0), Date: ptr("2026-03-01")}); err != nil {
		t.Fatal(err)
	}
	if lr, _ := st.LedgerRenewals(ctx, L, RenewalFilter{SubscriptionID: sb.ID}); *lr[0].Amount != 199 || lr[0].Refunded != nil {
		t.Errorf("the refund taken back: %+v", lr[0])
	}
	// All of its latest renewal back: the subscription is cancelled with it, today.
	res, err := st.Refund(ctx, L, RefundInput{ID: id}, today)
	if err != nil || res.Refunded == nil || res.Cancelled == nil || res.Cancelled.ID != sb.ID || res.Cancelled.EndedOn != today.Format(dateLayout) {
		t.Fatal(err, res, res.Cancelled)
	}
	if _, err := st.GetEntry(ctx, L, id); err == nil {
		t.Fatal("refunded in full, still there")
	}
	// Not charged after all: its renewal gone with it, the subscription not due again.
	if rs, _ := st.Renewals(ctx, L, sb.ID); len(rs) != 0 {
		t.Errorf("its renewal, refunded: %+v", rs)
	}
	if got, _ := st.GetSubscription(ctx, L, sb.ID, today); got.Due || got.NextDate != "2026-04-01" {
		t.Errorf("the subscription, refunded: %+v", got)
	}
	back, err := st.RestoreEntries(ctx, L, []int64{id})
	if err != nil || len(back) != 1 {
		t.Fatal(err, back)
	}
	// Back, and its renewal with it, paid; the subscription running again.
	if got, _ := st.GetSubscription(ctx, L, sb.ID, today); got.EndedOn != "" || got.NextDate != "2026-04-01" {
		t.Errorf("the subscription, its refund taken back: %+v", got)
	}
	if rs, _ := st.Renewals(ctx, L, sb.ID); len(rs) != 1 || rs[0].ID != rn.ID || rs[0].Skipped || rs[0].Amount == nil || *rs[0].Amount != 199 || rs[0].Date != "2026-03-01" {
		t.Errorf("its renewal, brought back: %+v", rs)
	}
	e := back[0]
	if e.ID != id || e.Card != "Visa" || e.Amount != 199 || e.Subscription == nil || e.Subscription.RenewalID != rn.ID || !e.Subscription.Latest {
		t.Errorf("brought back: %+v %+v", e, e.Subscription)
	}
	h, _ := st.EntryHistory(ctx, L, id)
	var acts []string
	for _, ev := range h {
		acts = append(acts, ev.Action)
	}
	if strings.Join(acts, " ") != "created changed refunded changed changed refunded_in_full restored" {
		t.Errorf("its history: %v", acts)
	}
	sh, _ := st.SubscriptionHistory(ctx, L, sb.ID)
	if n := len(sh); n < 4 || sh[n-4].Action != "entry_deleted" || sh[n-4].Changes["refunded"] == nil || sh[n-3].Action != "cancelled" || sh[n-2].Action != "entry_restored" || sh[n-1].Action != "resumed" {
		t.Errorf("the subscription's history: %+v", sh)
	}
	// Once only.
	if _, err := st.RestoreEntries(ctx, L, []int64{id}); err == nil {
		t.Error("brought back twice")
	}
	// Its id taken meanwhile: back under another.
	st.DeleteEntries(ctx, L, []int64{id})
	taken, _ := st.CreateEntries(ctx, L, []EntryInput{{Name: ptr("Lunch"), Amount: ptr(30.0), Date: ptr("2026-03-02")}})
	back, err = st.RestoreEntries(ctx, L, []int64{id})
	if err != nil || len(back) != 1 || back[0].ID == taken[0].ID || back[0].Subscription == nil {
		t.Errorf("id taken: %v %+v (taken %d)", err, back, taken[0].ID)
	}
}

// A renewal confirmed wrongly can be put right, its entry with it; an entry
// changed in the ledger takes its renewal along; and a ledger's renewals
// read as one table, by year and by subscription.
func TestUpdateRenewal(t *testing.T) {
	ctx := context.Background()
	st, u := newStore(t)
	L := personal(t, st, u)
	today := day(t, "2026-03-01")

	nf, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Netflix"), Amount: ptr(68.0), NextDate: ptr("2025-12-15"), Type: ptr("Fun"), Card: ptr("Visa")}, today)
	icloud, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("iCloud"), Amount: ptr(6.0), NextDate: ptr("2026-01-10"), InLedger: ptr(false)}, today)
	over, _, err := st.Renew(ctx, L, nf.ID, RenewInput{Amount: ptr(70.0)}, today) // Dec 15, overcharged
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Renew(ctx, L, nf.ID, RenewInput{Skip: true}, today); err != nil { // Jan 15
		t.Fatal(err)
	}
	if _, _, err := st.Renew(ctx, L, nf.ID, RenewInput{}, today); err != nil { // Feb 15
		t.Fatal(err)
	}
	ic, _, _ := st.Renew(ctx, L, icloud.ID, RenewInput{}, today) // Jan 10, no entry

	all, err := st.LedgerRenewals(ctx, L, RenewalFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range all {
		got = append(got, r.Name+" "+r.DueDate+" "+r.Type+" "+r.Card)
	}
	if want := []string{"Netflix 2026-02-15 Fun Visa", "Netflix 2026-01-15 Fun ", "iCloud 2026-01-10  ", "Netflix 2025-12-15 Fun Visa"}; !slices.Equal(got, want) {
		t.Fatalf("renewals: %q", got)
	}
	last, _ := st.LedgerRenewals(ctx, L, RenewalFilter{From: "2025-01-01", To: "2025-12-31"})
	if len(last) != 1 || last[0].ID != over.ID {
		t.Fatalf("2025: %+v", last)
	}
	if only, _ := st.LedgerRenewals(ctx, L, RenewalFilter{SubscriptionID: icloud.ID}); len(only) != 1 || only[0].ID != ic.ID {
		t.Fatalf("iCloud's: %+v", only)
	}
	if ys, _ := st.RenewalYears(ctx, L); !slices.Equal(ys, []int{2026, 2025}) {
		t.Fatalf("years: %v", ys)
	}

	// Put right: 68, and paid a day later. The entry follows, and both histories say so.
	fixed, err := st.UpdateRenewal(ctx, L, nf.ID, over.ID, RenewalInput{Amount: ptr(68.0), Date: ptr("2025-12-16")})
	if err != nil {
		t.Fatal(err)
	}
	if *fixed.Amount != 68 || fixed.Date != "2025-12-16" {
		t.Fatalf("fixed: %+v", fixed)
	}
	e, _ := st.GetEntry(ctx, L, *over.EntryID)
	if e.Amount != 68 || e.Date != "2025-12-16" {
		t.Fatalf("its entry: %+v", e)
	}
	if h, _ := st.EntryHistory(ctx, L, e.ID); h[len(h)-1].Action != EntryChanged {
		t.Errorf("entry history: %+v", h)
	}
	h, _ := st.SubscriptionHistory(ctx, L, nf.ID)
	ev := h[len(h)-1]
	if ev.Action != SubscriptionRenewalChanged || ev.Changes["due_date"][1] != "2025-12-15" || ev.Changes["paid"][0] != 70.0 || ev.Changes["paid"][1] != 68.0 {
		t.Errorf("subscription history: %+v", ev)
	}
	// Feb's was at 70, what Dec's made its price; that price stays as it is.
	if sb, _ := st.GetSubscription(ctx, L, nf.ID, today); sb.Paid != 68+70 || sb.Amount != 70 {
		t.Errorf("what it came to: %+v", sb)
	}

	// Changed in the ledger: the renewal follows.
	if _, err := st.UpdateEntry(ctx, L, e.ID, EntryInput{Amount: ptr(69.0)}); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.LedgerRenewals(ctx, L, RenewalFilter{From: "2025-01-01", To: "2025-12-31"}); *r[0].Amount != 69 {
		t.Errorf("after the entry changed: %+v", r[0])
	}
	// A name alone changes nothing of the renewal, nor its history.
	n := len(h)
	if _, err := st.UpdateEntry(ctx, L, e.ID, EntryInput{Name: ptr("Netflix (Dec)")}); err != nil {
		t.Fatal(err)
	}
	if h, _ := st.SubscriptionHistory(ctx, L, nf.ID); len(h) != n+1 {
		t.Errorf("history after a rename: %d steps, want %d", len(h), n+1)
	}

	// Back to 68, with a note why, from now on: one step for the renewal (with its note), one for the price.
	fixed, err = st.UpdateRenewal(ctx, L, nf.ID, over.ID, RenewalInput{Amount: ptr(68.0), Note: ptr("  Overcharged; refunded by mail "), FromNowOn: true})
	if err != nil {
		t.Fatal(err)
	}
	if fixed.Note != "Overcharged; refunded by mail" || *fixed.Amount != 68 {
		t.Fatalf("with a note: %+v", fixed)
	}
	if sb, _ := st.GetSubscription(ctx, L, nf.ID, today); sb.Amount != 68 {
		t.Errorf("from now on: %+v", sb)
	}
	h, _ = st.SubscriptionHistory(ctx, L, nf.ID)
	if len(h) != n+3 {
		t.Fatalf("history: %d steps, want %d", len(h), n+3)
	}
	if ev := h[len(h)-2]; ev.Action != SubscriptionRenewalChanged || ev.Changes["note"][1] != "Overcharged; refunded by mail" || ev.Changes["paid"][1] != 68.0 {
		t.Errorf("the renewal's step: %+v", ev)
	}
	if ev := h[len(h)-1]; ev.Action != SubscriptionChanged || ev.Changes["amount"][0] != 70.0 || ev.Changes["amount"][1] != 68.0 {
		t.Errorf("the price's step: %+v", ev)
	}
	// The note alone: a step of its own; the same again, none.
	if r, _ := st.UpdateRenewal(ctx, L, nf.ID, over.ID, RenewalInput{Note: ptr("")}); r.Note != "" {
		t.Errorf("note cleared: %+v", r)
	}
	if _, err := st.UpdateRenewal(ctx, L, nf.ID, over.ID, RenewalInput{Note: ptr(""), FromNowOn: true}); err != nil {
		t.Fatal(err)
	}
	if h, _ := st.SubscriptionHistory(ctx, L, nf.ID); len(h) != n+4 || h[len(h)-1].Changes["note"][0] != "Overcharged; refunded by mail" {
		t.Errorf("after the note alone: %d steps, want %d; %+v", len(h), n+4, h[len(h)-1])
	}
	if _, err := st.UpdateRenewal(ctx, L, nf.ID, over.ID, RenewalInput{Note: ptr(strings.Repeat("x", 501))}); err == nil {
		t.Error("a note too long")
	}

	// From a balance: the renewal by itself; in another currency, kept beside it.
	r, err := st.UpdateRenewal(ctx, L, icloud.ID, ic.ID, RenewalInput{Amount: ptr(43.5), OrigAmount: ptr(6.0), OrigCurrency: ptr("USD")})
	if err != nil {
		t.Fatal(err)
	}
	if *r.Amount != 43.5 || r.OrigCurrency != "USD" || *r.OrigAmount != 6 || r.EntryID != nil {
		t.Fatalf("iCloud's: %+v", r)
	}
	// Paid in USD, its subscription in CNY: no amount of its own to take from now on.
	if _, err := st.UpdateRenewal(ctx, L, icloud.ID, ic.ID, RenewalInput{FromNowOn: true}); err != ErrNotInItsCurrency {
		t.Errorf("from now on, in another currency: %v", err)
	}
	// Its amount alone clears what it was elsewhere.
	if r, _ = st.UpdateRenewal(ctx, L, icloud.ID, ic.ID, RenewalInput{Amount: ptr(44.0)}); r.OrigCurrency != "" || r.OrigAmount != nil {
		t.Fatalf("amount alone: %+v", r)
	}

	// Paid with a card after all: an entry for it, the card given; and back to the balance: the entry deleted.
	r, err = st.UpdateRenewal(ctx, L, icloud.ID, ic.ID, RenewalInput{InLedger: ptr(true), Card: ptr("Visa")})
	if err != nil {
		t.Fatal(err)
	}
	if r.EntryID == nil || r.Card != "Visa" {
		t.Fatalf("with a card: %+v", r)
	}
	if e, _ := st.GetEntry(ctx, L, *r.EntryID); e.Name != "iCloud" || e.Amount != 44 || e.Date != r.Date || e.Card != "Visa" {
		t.Errorf("its new entry: %+v", e)
	}
	if h, _ := st.SubscriptionHistory(ctx, L, icloud.ID); h[len(h)-1].Changes["paid_with"][1] != "card" {
		t.Errorf("history, with a card: %+v", h[len(h)-1])
	}
	added := *r.EntryID
	if r, _ = st.UpdateRenewal(ctx, L, icloud.ID, ic.ID, RenewalInput{Card: ptr("Amex")}); r.Card != "Amex" {
		t.Errorf("another card: %+v", r)
	}
	if r, err = st.UpdateRenewal(ctx, L, icloud.ID, ic.ID, RenewalInput{InLedger: ptr(false)}); err != nil || r.EntryID != nil || *r.Amount != 44 {
		t.Fatalf("from a balance: %v %+v", err, r)
	}
	if _, err := st.GetEntry(ctx, L, added); err != ErrNotFound {
		t.Errorf("its entry after: %v", err)
	}

	// Refused: a skipped one, below zero, another subscription's, another ledger's.
	if _, err := st.UpdateRenewal(ctx, L, nf.ID, all[1].ID, RenewalInput{Amount: ptr(1.0)}); err != ErrRenewalSkipped {
		t.Errorf("skipped: %v", err)
	}
	if _, err := st.UpdateRenewal(ctx, L, nf.ID, over.ID, RenewalInput{Amount: ptr(-1.0)}); err == nil {
		t.Error("changed to below zero")
	}
	if _, err := st.UpdateRenewal(ctx, L, icloud.ID, over.ID, RenewalInput{Amount: ptr(1.0)}); err != ErrNotFound {
		t.Errorf("another subscription's: %v", err)
	}
	other, _ := st.CreateLedger(ctx, u.ID, "Other", "CNY")
	if _, err := st.UpdateRenewal(ctx, other.ID, nf.ID, over.ID, RenewalInput{Amount: ptr(1.0)}); err != ErrNotFound {
		t.Errorf("another ledger's: %v", err)
	}
	if rs, _ := st.LedgerRenewals(ctx, other.ID, RenewalFilter{}); len(rs) != 0 {
		t.Errorf("another ledger's list: %+v", rs)
	}
}

func TestRenewalExtra(t *testing.T) {
	st, u := newStore(t)
	L := personal(t, st, u)
	ctx := WithActor(context.Background(), u.ID, "")
	today := day(t, "2026-12-20")
	sb, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Phone plan"), Amount: ptr(58.0), NextDate: ptr("2026-12-01"), Card: ptr("Visa"), Type: ptr("Utilities")}, today)
	rn, _, err := st.Renew(ctx, L, sb.ID, RenewInput{}, today)
	if err != nil || rn.EntryID == nil {
		t.Fatal(err, rn)
	}
	// Paid as the renewal was: onto it, and its entry; the plan's own amount stays.
	got, err := st.AddRenewalExtra(ctx, L, sb.ID, rn.ID, ExtraInput{Amount: 12, Note: ptr("Extra calls")}, today)
	if err != nil || got.ID != rn.ID || *got.Amount != 70 || got.Note != "Extra calls" || got.ExtraOf != nil {
		t.Fatalf("onto the renewal: %v %+v", err, got)
	}
	if e, _ := st.GetEntry(ctx, L, *rn.EntryID); e.Amount != 70 || e.Date != "2026-12-01" {
		t.Errorf("its entry: %+v", e)
	}
	if s2, _ := st.GetSubscription(ctx, L, sb.ID, today); s2.Amount != 58 || s2.NextDate != "2027-01-01" || s2.Renewals != 1 || s2.Paid != 70 {
		t.Errorf("the subscription: %+v", s2)
	}
	// Paid another way: an extra of its own, with its entry, on its day; no renewal.
	own, err := st.AddRenewalExtra(ctx, L, sb.ID, rn.ID, ExtraInput{Amount: 5, Card: ptr("Amex"), Note: ptr("Roaming")}, today)
	if err != nil || own.ID == rn.ID || own.ExtraOf == nil || *own.ExtraOf != rn.ID || *own.Amount != 5 || own.EntryID == nil || own.Date != "2026-12-20" || own.Card != "Amex" || own.Type != "Utilities" || own.DueDate != "2026-12-01" {
		t.Fatalf("of its own: %v %+v", err, own)
	}
	if e, _ := st.GetEntry(ctx, L, *own.EntryID); e.Name != "Phone plan" || e.Amount != 5 || e.Card != "Amex" || e.Subscription == nil || e.Subscription.Latest || !e.Subscription.Extra {
		t.Errorf("its entry: %+v %+v", e, e.Subscription)
	}
	s2, _ := st.GetSubscription(ctx, L, sb.ID, today)
	if s2.Amount != 58 || s2.NextDate != "2027-01-01" || s2.Renewals != 1 || s2.Paid != 75 || s2.LastPaid != "2026-12-01" {
		t.Errorf("the subscription, with an extra of its own: %+v", s2)
	}
	if ms, _ := st.RenewalMonths(ctx, L, "2026-12", 1); len(ms) != 1 || ms[0].Total != 75 || ms[0].Count != 1 {
		t.Errorf("the month: %+v", ms)
	}
	// From a balance, when the renewal went on a card: an extra with no entry.
	bal, err := st.AddRenewalExtra(ctx, L, sb.ID, rn.ID, ExtraInput{Amount: 3, InLedger: ptr(false)}, today)
	if err != nil || bal.ExtraOf == nil || bal.EntryID != nil {
		t.Fatalf("from a balance: %v %+v", err, bal)
	}
	// Not of an extra, nor of nothing.
	if _, err := st.AddRenewalExtra(ctx, L, sb.ID, own.ID, ExtraInput{Amount: 1}, today); !errors.Is(err, ErrExtraOfExtra) {
		t.Errorf("an extra of an extra: %v", err)
	}
	if _, err := st.AddRenewalExtra(ctx, L, sb.ID, rn.ID, ExtraInput{Amount: 0}, today); err == nil {
		t.Error("an extra of nothing")
	}
	// Removed by itself, its entry with it; the renewal as it was.
	if _, _, err := st.UndoRenewal(ctx, L, sb.ID, bal.ID, today); err != nil {
		t.Fatal(err)
	}
	if rs, _ := st.Renewals(ctx, L, sb.ID); len(rs) != 2 {
		t.Errorf("after removing one: %+v", rs)
	}
	// Its entry refunded in full: the extra goes with it, the renewal stays.
	if _, err := st.Refund(ctx, L, RefundInput{ID: *own.EntryID}, today); err != nil {
		t.Fatal(err)
	}
	if rs, _ := st.Renewals(ctx, L, sb.ID); len(rs) != 1 || rs[0].ID != rn.ID {
		t.Errorf("after refunding the extra: %+v", rs)
	}
	if _, err := st.RestoreEntries(ctx, L, []int64{*own.EntryID}); err != nil {
		t.Fatal(err)
	}
	if rs, _ := st.Renewals(ctx, L, sb.ID); len(rs) != 2 || rs[0].ExtraOf == nil {
		t.Errorf("brought back: %+v", rs)
	}
	evs, _ := st.SubscriptionHistory(ctx, L, sb.ID)
	var acts []string
	for _, ev := range evs {
		acts = append(acts, ev.Action)
	}
	if got := strings.Join(acts, " "); got != "created renewed renewal_changed extra_added extra_added extra_removed extra_removed extra_added" {
		t.Errorf("history: %s", got)
	}
	// Paid the same way, but in the month after the renewal: an entry of its own, this month; the renewal's stays.
	later := day(t, "2027-01-05")
	next, err := st.AddRenewalExtra(ctx, L, sb.ID, rn.ID, ExtraInput{Amount: 4}, later)
	if err != nil || next.ExtraOf == nil || *next.ExtraOf != rn.ID || next.EntryID == nil || next.Date != "2027-01-05" || next.Card != "Visa" {
		t.Fatalf("a month on: %v %+v", err, next)
	}
	if e, _ := st.GetEntry(ctx, L, *rn.EntryID); e.Amount != 70 {
		t.Errorf("the renewal's entry, a month on: %+v", e)
	}
	// Dated back into the renewal's month: onto it.
	back, err := st.AddRenewalExtra(ctx, L, sb.ID, rn.ID, ExtraInput{Amount: 1, Date: ptr("2026-12-28")}, later)
	if err != nil || back.ID != rn.ID || *back.Amount != 71 {
		t.Errorf("dated in its month: %v %+v", err, back)
	}
	// The cycle a day falls in: the renewal paid latest on or before it; none before the first.
	if c, err := st.RenewalOn(ctx, L, sb.ID, "2027-01-05"); err != nil || c.ID != rn.ID {
		t.Errorf("a month on: %v %+v", err, c)
	}
	if c, err := st.RenewalOn(ctx, L, sb.ID, "2026-12-01"); err != nil || c.ID != rn.ID {
		t.Errorf("its own day: %v %+v", err, c)
	}
	if _, err := st.RenewalOn(ctx, L, sb.ID, "2026-11-30"); !errors.Is(err, ErrNoCycle) {
		t.Errorf("the day before: %v", err)
	}
	// The renewal taken back: its extras go with it, and their entries.
	if _, s3, err := st.UndoRenewal(ctx, L, sb.ID, 0, today); err != nil || s3.NextDate != "2026-12-01" || s3.Renewals != 0 {
		t.Fatalf("taken back: %v %+v", err, s3)
	}
	if rs, _ := st.Renewals(ctx, L, sb.ID); len(rs) != 0 {
		t.Errorf("extras left behind: %+v", rs)
	}
	if n, _ := st.CountEntries(ctx, L); n != 0 {
		t.Errorf("entries left behind: %d", n)
	}
}

// A renewal paid from a balance has no entry: refunded by itself.
func TestRefundBalanceRenewal(t *testing.T) {
	st, u := newStore(t)
	L := personal(t, st, u)
	ctx := WithActor(context.Background(), u.ID, "")
	today := day(t, "2026-12-09")
	sb, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("App"), Amount: ptr(30.0), NextDate: ptr("2026-12-01"), InLedger: ptr(false)}, today)
	rn, _, err := st.Renew(ctx, L, sb.ID, RenewInput{}, today)
	if err != nil || rn.EntryID != nil {
		t.Fatal(err, rn)
	}
	// Part of it: it comes down by it.
	res, err := st.RefundRenewal(ctx, L, sb.ID, rn.ID, ptr(10.0), nil, today)
	if err != nil || res.Reduced == nil || *res.Reduced.Amount != 20 || res.Reduced.Refunded == nil || *res.Reduced.Refunded != 10 || res.Cancelled != nil {
		t.Fatalf("part: %v %+v", err, res)
	}
	if _, err := st.RefundRenewal(ctx, L, sb.ID, rn.ID, ptr(21.0), nil, today); err == nil {
		t.Error("more than it came to")
	}
	// All of what's left: gone, and the subscription cancelled with it, today.
	res, err = st.RefundRenewal(ctx, L, sb.ID, rn.ID, nil, nil, today)
	if err != nil || res.Removed == nil || res.Cancelled == nil || res.Cancelled.EndedOn != "2026-12-09" {
		t.Fatalf("all: %v %+v", err, res)
	}
	if rs, _ := st.Renewals(ctx, L, sb.ID); len(rs) != 0 {
		t.Errorf("still there: %+v", rs)
	}
	// Taken back: the renewal as it was, the subscription running.
	back, err := st.RestoreRenewal(ctx, L, sb.ID, rn.ID, today)
	if err != nil || back.ID != rn.ID || *back.Amount != 20 || *back.Refunded != 10 {
		t.Fatalf("restore: %v %+v", err, back)
	}
	if got, _ := st.GetSubscription(ctx, L, sb.ID, today); got.EndedOn != "" || got.Renewals != 1 || got.NextDate != "2027-01-01" {
		t.Errorf("after the restore: %+v", got)
	}
	if _, err := st.RestoreRenewal(ctx, L, sb.ID, rn.ID, today); !errors.Is(err, ErrNotFound) {
		t.Errorf("restored twice: %v", err)
	}
	evs, _ := st.SubscriptionHistory(ctx, L, sb.ID)
	var acts []string
	for _, ev := range evs {
		acts = append(acts, ev.Action)
	}
	if got := strings.Join(acts, " "); got != "created renewed renewal_changed refunded cancelled restored resumed" {
		t.Errorf("history: %s", got)
	}
	// One with an entry is refunded through it.
	sb2, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Card one"), Amount: ptr(5.0), NextDate: ptr("2026-12-01")}, today)
	rn2, _, _ := st.Renew(ctx, L, sb2.ID, RenewInput{}, today)
	if _, err := st.RefundRenewal(ctx, L, sb2.ID, rn2.ID, nil, nil, today); !errors.Is(err, ErrRefundEntry) {
		t.Errorf("with an entry: %v", err)
	}
}

// A refund says whether its subscription ends with it: refund and cancel
// ends it even for part of a renewal; refund only keeps it running even
// refunded in full. Through its entry, or paid from a balance.
func TestRefundCancel(t *testing.T) {
	st, u := newStore(t)
	L := personal(t, st, u)
	ctx := WithActor(context.Background(), u.ID, "")
	today := day(t, "2026-12-09")
	yes, no := true, false
	paid := func(name string, inLedger bool) (*Subscription, *Renewal) {
		sb, err := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr(name), Amount: ptr(30.0), NextDate: ptr("2026-12-01"), InLedger: ptr(inLedger)}, today)
		if err != nil {
			t.Fatal(err)
		}
		rn, _, err := st.Renew(ctx, L, sb.ID, RenewInput{}, today)
		if err != nil {
			t.Fatal(err)
		}
		return sb, rn
	}

	// Its entry, part of it back, and cancelled: it ends today, and the entry comes down.
	sb, rn := paid("Part and cancel", true)
	res, err := st.Refund(ctx, L, RefundInput{ID: *rn.EntryID, Amount: ptr(10.0), Cancel: &yes}, today)
	if err != nil || res.Reduced == nil || res.Reduced.Amount != 20 || res.Cancelled == nil || res.Cancelled.EndedOn != "2026-12-09" {
		t.Fatalf("part and cancel: %v %+v", err, res)
	}
	// Its entry, all of it back, refund only: the renewal goes, the subscription runs on.
	sb, rn = paid("All, refund only", true)
	if e, _ := st.GetEntry(ctx, L, *rn.EntryID); e.Subscription == nil || e.Subscription.EndedOn != "" {
		t.Fatalf("its entry: %+v", e)
	}
	res, err = st.Refund(ctx, L, RefundInput{ID: *rn.EntryID, Cancel: &no}, today)
	if err != nil || res.Refunded == nil || res.Cancelled != nil {
		t.Fatalf("all, refund only: %v %+v", err, res)
	}
	if got, _ := st.GetSubscription(ctx, L, sb.ID, today); got.EndedOn != "" || got.Renewals != 0 || got.NextDate != "2027-01-01" {
		t.Errorf("after refund only: %+v", got)
	}

	// From a balance, part of it back, and cancelled.
	sb, rn = paid("Balance part and cancel", false)
	rr, err := st.RefundRenewal(ctx, L, sb.ID, rn.ID, ptr(10.0), &yes, today)
	if err != nil || rr.Reduced == nil || rr.Cancelled == nil || rr.Cancelled.EndedOn != "2026-12-09" {
		t.Fatalf("balance, part and cancel: %v %+v", err, rr)
	}
	// From a balance, all of it back, refund only.
	sb, rn = paid("Balance all, refund only", false)
	rr, err = st.RefundRenewal(ctx, L, sb.ID, rn.ID, nil, &no, today)
	if err != nil || rr.Removed == nil || rr.Cancelled != nil {
		t.Fatalf("balance, all, refund only: %v %+v", err, rr)
	}
	if got, _ := st.GetSubscription(ctx, L, sb.ID, today); got.EndedOn != "" {
		t.Errorf("balance, after refund only: %+v", got)
	}
	// Cancelled already: it stays as it was.
	sb, rn = paid("Ended already", true)
	if _, err := st.UpdateSubscription(ctx, L, sb.ID, SubscriptionInput{EndedOn: ptr("2026-12-05")}, today); err != nil {
		t.Fatal(err)
	}
	if res, err = st.Refund(ctx, L, RefundInput{ID: *rn.EntryID, Amount: ptr(5.0), Cancel: &yes}, today); err != nil || res.Cancelled != nil {
		t.Errorf("ended already: %v %+v", err, res)
	}
	if got, _ := st.GetSubscription(ctx, L, sb.ID, today); got.EndedOn != "2026-12-05" {
		t.Errorf("ended already, now: %s", got.EndedOn)
	}
}

// Confirming a renewal with an extra cost of the cycle before it, billed with it.
func TestRenewWithExtra(t *testing.T) {
	st, u := newStore(t)
	L := personal(t, st, u)
	ctx := WithActor(context.Background(), u.ID, "")
	sb, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Phone"), Amount: ptr(58.0), NextDate: ptr("2026-11-01"), Card: ptr("Visa"), Type: ptr("Utilities")}, day(t, "2026-11-01"))
	// Nothing paid before it: no last cycle, and nothing recorded.
	if _, _, _, err := st.RenewWithExtra(ctx, L, sb.ID, RenewInput{}, &ExtraInput{Amount: 5}, day(t, "2026-11-01")); !errors.Is(err, ErrNoLastCycle) {
		t.Fatalf("the first: %v", err)
	}
	nov, _, err := st.Renew(ctx, L, sb.ID, RenewInput{}, day(t, "2026-11-01"))
	if err != nil {
		t.Fatal(err)
	}
	// December's, with November's extra calls: on a card, a month on, an entry of its own on December's day.
	dec, s2, x, err := st.RenewWithExtra(ctx, L, sb.ID, RenewInput{}, &ExtraInput{Amount: 12, Note: ptr("Calls")}, day(t, "2026-12-01"))
	if err != nil || dec.Date != "2026-12-01" || x == nil || x.ExtraOf == nil || *x.ExtraOf != nov.ID || x.Date != "2026-12-01" || x.EntryID == nil || *x.Amount != 12 {
		t.Fatalf("with an extra: %v %+v %+v", err, dec, x)
	}
	if s2.Renewals != 2 || s2.Paid != 58*2+12 || s2.NextDate != "2027-01-01" {
		t.Errorf("the subscription: %+v", s2)
	}
	if e, _ := st.GetEntry(ctx, L, *nov.EntryID); e.Amount != 58 {
		t.Errorf("November's entry: %+v", e)
	}
	// From a balance, as the renewal before was not: an extra with no entry.
	jan, _, x, err := st.RenewWithExtra(ctx, L, sb.ID, RenewInput{}, &ExtraInput{Amount: 3, InLedger: ptr(false)}, day(t, "2027-01-01"))
	if err != nil || x.ExtraOf == nil || *x.ExtraOf != dec.ID || x.EntryID != nil {
		t.Fatalf("from a balance: %v %+v", err, x)
	}
	// Refused, the renewal isn't kept either.
	if _, _, _, err := st.RenewWithExtra(ctx, L, sb.ID, RenewInput{}, &ExtraInput{Amount: 1, Note: ptr(strings.Repeat("x", 501))}, day(t, "2027-02-01")); err == nil {
		t.Fatal("a note too long")
	}
	if s3, _ := st.GetSubscription(ctx, L, sb.ID, day(t, "2027-02-01")); s3.Renewals != 3 || s3.LastPaid != jan.Date {
		t.Errorf("after a refused one: %+v", s3)
	}
}

// A renewal's cycle starting another day than it was due: it renews next a
// cycle after that, on its day from then on.
func TestRenewCycleStart(t *testing.T) {
	st, u := newStore(t)
	L := personal(t, st, u)
	ctx := WithActor(context.Background(), u.ID, "")
	today := day(t, "2026-12-11")
	sb, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Phone"), Amount: ptr(50.0), NextDate: ptr("2026-12-06")}, today)
	// Started on its due day: as Paylist works it out.
	_, s2, err := st.Renew(ctx, L, sb.ID, RenewInput{CycleStart: ptr("2026-12-06")}, today)
	if err != nil || s2.NextDate != "2027-01-06" || s2.Anchor != 6 {
		t.Fatalf("on its day: %v %+v", err, s2)
	}
	// Started three days late: a month on from then, on the 9th after.
	_, s3, err := st.Renew(ctx, L, sb.ID, RenewInput{CycleStart: ptr("2027-01-09")}, today)
	if err != nil || s3.NextDate != "2027-02-09" || s3.Anchor != 9 || s3.Following != "2027-03-09" {
		t.Fatalf("late: %v %+v", err, s3)
	}
	// Not with next_date; and not so early it renews before it was due.
	if _, _, err := st.Renew(ctx, L, sb.ID, RenewInput{CycleStart: ptr("2027-02-09"), NextDate: ptr("2027-03-09")}, today); err == nil {
		t.Error("both")
	}
	if _, _, err := st.Renew(ctx, L, sb.ID, RenewInput{CycleStart: ptr("2026-12-01")}, today); err == nil {
		t.Error("a cycle before it was due")
	}
}

// What a subscription really came to over the last twelve months: as paid,
// its extra costs counted, refunds (in part or in full) taken off.
func TestSubscriptionCosts(t *testing.T) {
	st, u := newStore(t)
	L := personal(t, st, u)
	ctx := WithActor(context.Background(), u.ID, "")
	today := day(t, "2026-12-11")
	sb, err := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("Cloud"), Amount: ptr(50.0), NextDate: ptr("2026-09-01"), InLedger: ptr(false)}, today)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for range 4 { // Sep, Oct, Nov, Dec 1
		rn, _, err := st.Renew(ctx, L, sb.ID, RenewInput{}, today)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, rn.ID)
	}
	costs, err := st.SubscriptionCosts(ctx, L, today)
	if err != nil {
		t.Fatal(err)
	}
	if c := costs[sb.ID]; c.Monthly != 50 || c.Months != 3.35 || c.Extra != 0 || c.Refunded != 0 {
		t.Fatalf("as paid: %+v", c)
	}
	// 20 more for November's cycle, on a card; 10 of September's back; October's back in full.
	if _, err := st.AddRenewalExtra(ctx, L, sb.ID, ids[2], ExtraInput{Amount: 20, InLedger: ptr(true), Card: ptr("Visa"), Date: ptr("2026-11-05")}, today); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RefundRenewal(ctx, L, sb.ID, ids[0], ptr(10.0), nil, today); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RefundRenewal(ctx, L, sb.ID, ids[1], nil, ptr(false), today); err != nil {
		t.Fatal(err)
	}
	costs, _ = st.SubscriptionCosts(ctx, L, today)
	// September's cycle runs to November (October's gone): 40 over two months; then 70, and December 1 through 11 of its cycle.
	want := roundCents((40 + 70 + 50*11.0/31) / (3 + 11.0/31))
	if c := costs[sb.ID]; c.Monthly != want || c.Extra != 20 || c.Refunded != 60 {
		t.Fatalf("with extra and refunds: %+v, want monthly %v", c, want)
	}
	// October's refund taken back: only the 10 is refunded.
	if _, err := st.RestoreRenewal(ctx, L, sb.ID, ids[1], today); err != nil {
		t.Fatal(err)
	}
	costs, _ = st.SubscriptionCosts(ctx, L, today)
	if c := costs[sb.ID]; c.Refunded != 10 {
		t.Fatalf("restored: %+v", c)
	}
	// Nothing confirmed yet: none.
	other, _ := st.CreateSubscription(ctx, L, SubscriptionInput{Name: ptr("New"), Amount: ptr(5.0), NextDate: ptr("2026-12-20")}, today)
	if _, ok := costs[other.ID]; ok {
		t.Error("none confirmed")
	}
}
