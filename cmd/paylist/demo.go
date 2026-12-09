package main

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"github.com/xavier-niu/paylist/internal/store"
)

// seedDemo fills the first ledger of the account with this email with six
// months of made-up spending, and subscriptions with their renewals so far,
// so a demo has something to show. Each part is left as it is when the ledger
// has some already. It says how many entries and subscriptions it added.
func seedDemo(ctx context.Context, st *store.Store, email string) (int, int, error) {
	u, err := st.GetUserByEmail(ctx, email)
	if err != nil {
		return 0, 0, fmt.Errorf("no account for %s to fill with demo data", email)
	}
	// Made by the account, as its histories say.
	ctx = store.WithActor(ctx, u.ID, "")
	// The demo data goes into the account's own first ledger.
	ls, err := st.ListLedgers(ctx, u.ID)
	if err != nil || len(ls) == 0 {
		return 0, 0, err
	}
	ledger := ls[0].ID
	today := time.Now()
	entries := 0
	n, err := st.CountEntries(ctx, ledger)
	if err != nil {
		return 0, 0, err
	}
	if n == 0 {
		type item struct {
			name, typ string
			lo, hi    float64
			perMonth  int
		}
		items := []item{
			{"Lunch", "Food", 18, 45, 14},
			{"Coffee", "Food", 12, 32, 10},
			{"Dinner with friends", "Food", 80, 260, 3},
			{"Supermarket", "Groceries", 60, 320, 5},
			{"Fruit and vegetables", "Groceries", 20, 70, 4},
			{"Metro", "Transport", 3, 9, 12},
			{"Taxi", "Transport", 18, 75, 3},
			{"Clothes", "Shopping", 120, 600, 1},
			{"Online order", "Shopping", 30, 260, 3},
			{"Electricity", "Utilities", 90, 220, 1},
			{"Movie tickets", "Entertainment", 45, 120, 1},
			{"Pharmacy", "Health", 25, 140, 1},
		}
		cards := []string{"Credit card", "Credit card", "Debit card", "Alipay", "Alipay", "Cash"}
		r := rand.New(rand.NewPCG(7, 42))
		start := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.Local).AddDate(0, -5, 0)
		var ins []store.EntryInput
		add := func(name, typ, card string, amount float64, d time.Time) {
			if d.After(today) {
				return
			}
			amount = math.Round(amount*100) / 100
			date := d.Format("2006-01-02")
			ins = append(ins, store.EntryInput{Name: &name, Type: &typ, Card: &card, Amount: &amount, Date: &date})
		}
		for m := start; !m.After(today); m = m.AddDate(0, 1, 0) {
			days := m.AddDate(0, 1, -1).Day()
			add("Rent", "Housing", "Debit card", 4500, m)
			if m.Month()%3 == 0 {
				add("Weekend trip", "Travel", "Credit card", 900+r.Float64()*1400, m.AddDate(0, 0, 9+r.IntN(10)))
			}
			for _, it := range items {
				for range it.perMonth {
					add(it.name, it.typ, cards[r.IntN(len(cards))], it.lo+r.Float64()*(it.hi-it.lo), m.AddDate(0, 0, r.IntN(days)))
				}
			}
		}
		out, err := st.CreateEntries(ctx, ledger, ins)
		if err != nil {
			return 0, 0, err
		}
		entries = len(out)
	}
	subs, err := seedSubscriptions(ctx, st, ledger, today)
	return entries, subs, err
}

// seedSubscriptions adds subscriptions to a ledger that has none, each with
// its renewals up to today confirmed (adding their entries), but for a few
// left waiting: one due a few days ago, one due today. Among them: some in
// US dollars, some paid from a balance, one with a price rise, one renewing
// on the 31st, one skipped once, one every three months, one weekly, one
// yearly and one cancelled.
func seedSubscriptions(ctx context.Context, st *store.Store, ledger int64, now time.Time) (int, error) {
	if have, err := st.ListSubscriptions(ctx, ledger, now); err != nil || len(have) > 0 {
		return 0, err
	}
	const usd = 7.1 // CNY to the dollar, near enough for a demo
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	// The last day of the latest month with a 31st, three months back or more.
	on31 := time.Date(today.Year(), today.Month()-3, 1, 0, 0, 0, 0, time.UTC)
	for on31.AddDate(0, 1, -1).Day() != 31 {
		on31 = on31.AddDate(0, -1, 0)
	}
	on31 = on31.AddDate(0, 1, -1)
	type demoSub struct {
		name, typ, card, unit string
		every                 int
		amount                float64 // in cur
		cur                   string  // "" for the ledger's
		first                 time.Time
		until                 time.Time // renewals due before it are confirmed; the rest wait
		inLedger              bool
		late                  int     // paid this many days after it was due
		skip                  int     // the renewal (1st, 2nd…) that wasn't charged
		raiseAt               int     // from this renewal on, it costs raised
		raised                float64 // what it costs then
		overAt                int     // the renewal (1st, 2nd…) charged wrongly
		over                  float64 // what was charged then, to put right on the Subscriptions page
		endedDaysAgo          int     // cancelled this many days ago
	}
	list := []demoSub{
		// Since over a year ago, its third renewal overcharged by 2.
		{name: "Netflix", typ: "Entertainment", card: "Credit card", unit: store.UnitMonth, amount: 68, first: today.AddDate(-1, -4, -3), until: today.AddDate(0, 0, -3), inLedger: true, raiseAt: 15, raised: 72, overAt: 3, over: 70},
		{name: "iCloud+", typ: "Utilities", unit: store.UnitMonth, amount: 21, first: today.AddDate(0, -5, 0), until: today},
		{name: "Spotify", typ: "Entertainment", card: "Credit card", unit: store.UnitMonth, amount: 10.99, cur: "USD", first: today.AddDate(0, -6, 11), until: today, inLedger: true, raiseAt: 5, raised: 11.99},
		{name: "ChatGPT Plus", typ: "Other", card: "Credit card", unit: store.UnitMonth, amount: 20, cur: "USD", first: today.AddDate(0, -3, 6), until: today, inLedger: true, late: 1},
		{name: "Gym", typ: "Health", card: "Debit card", unit: store.UnitMonth, amount: 199, first: on31, until: today, inLedger: true, skip: 2},
		{name: "Phone plan", typ: "Utilities", card: "Debit card", unit: store.UnitMonth, amount: 58, first: time.Date(today.Year(), today.Month()-5, 1, 0, 0, 0, 0, time.UTC), until: today.AddDate(0, 0, 1), inLedger: true},
		{name: "Cloud server", typ: "Utilities", card: "Alipay", unit: store.UnitMonth, every: 3, amount: 99, first: today.AddDate(0, -9, 20), until: today, inLedger: true},
		{name: "Weekend paper", typ: "Entertainment", card: "Alipay", unit: store.UnitWeek, amount: 12, first: today.AddDate(0, 0, -26), until: today, inLedger: true},
		{name: "Domain name", typ: "Utilities", card: "Credit card", unit: store.UnitYear, amount: 69, first: today.AddDate(-1, 3, 0), until: today, inLedger: true},
		{name: "Music app", typ: "Entertainment", unit: store.UnitMonth, amount: 15, first: today.AddDate(0, -2, 9), until: today},
		{name: "News app", typ: "Entertainment", card: "Alipay", unit: store.UnitMonth, amount: 30, first: today.AddDate(0, -6, -10), until: today.AddDate(0, -1, -10), inLedger: true, endedDaysAgo: 40},
	}
	for _, d := range list {
		every := max(d.every, 1)
		first := d.first.Format("2006-01-02")
		in := store.SubscriptionInput{Name: &d.name, Type: &d.typ, Unit: &d.unit, Every: &every, Amount: &d.amount, NextDate: &first, InLedger: &d.inLedger}
		// It started with its first renewal, when that's come.
		if !d.first.After(today) {
			in.StartedOn = &first
		}
		if d.card != "" {
			in.Card = &d.card
		}
		if d.cur != "" {
			in.Currency = &d.cur
		}
		sb, err := st.CreateSubscription(ctx, ledger, in, now)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", d.name, err)
		}
		for i := 1; i <= 60; i++ {
			due, err := store.ParseDate(sb.NextDate)
			if err != nil || !due.Before(d.until) {
				break
			}
			var rn store.RenewInput
			if i == d.skip {
				rn.Skip = true
			} else {
				price := d.amount
				if d.raiseAt > 0 && i >= d.raiseAt {
					price = d.raised
				}
				if i == d.overAt {
					price = d.over
				}
				paid := due.AddDate(0, 0, d.late)
				if paid.After(today) {
					paid = today
				}
				date := paid.Format("2006-01-02")
				amount := price
				rn.Date, rn.Amount = &date, &amount
				if d.cur != "" {
					amount = math.Round(price*usd*100) / 100
					orig, cur := price, d.cur
					rn.Amount, rn.OrigAmount, rn.OrigCurrency = &amount, &orig, &cur
				}
			}
			if _, sb, err = st.Renew(ctx, ledger, sb.ID, rn, now); err != nil {
				return 0, fmt.Errorf("%s: %w", d.name, err)
			}
		}
		if d.endedDaysAgo > 0 {
			ended := today.AddDate(0, 0, -d.endedDaysAgo).Format("2006-01-02")
			if _, err := st.UpdateSubscription(ctx, ledger, sb.ID, store.SubscriptionInput{EndedOn: &ended}, now); err != nil {
				return 0, err
			}
		}
	}
	return len(list), nil
}
