package server

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xavier-niu/paylist/internal/store"
)

// Subscriptions: what a ledger pays for again and again, and its renewals,
// which wait to be confirmed when they come (see store/subscriptions.go).
//
//   GET    /api/subscriptions?today=&month=          the list, and a month's renewals
//   POST   /api/subscriptions                        a new one
//   PUT    /api/subscriptions/{id}                   change, cancel (ended_on) or resume ("")
//   DELETE /api/subscriptions/{id}
//   GET    /api/subscriptions/{id}/renewals          its renewals, the latest first
//   POST   /api/subscriptions/{id}/renew             confirm (or skip) the next renewal ({extra}: with last cycle's extra cost)
//   POST   /api/subscriptions/{id}/undo              take back the latest ({renewal_id}: if it's that one; or remove that extra cost)
//   POST   /api/subscriptions/{id}/renewals/{renewal}/extra   an extra cost of it: onto it, or an entry of its own
//   POST   /api/subscriptions/{id}/renewals/{renewal}/refund  one paid from a balance refunded ({amount}: part)
//   POST   /api/subscriptions/{id}/renewals/{renewal}/restore that refund in full taken back

// subscriptionList is a ledger's subscriptions as the app and agents see
// them: each with what it comes to a month in the ledger's currency, and
// their totals; with a month, its renewals.
type subscriptionList struct {
	Currency      string            `json:"currency" jsonschema:"the ledger's currency, which monthly and yearly are in"`
	Subscriptions []subscriptionOut `json:"subscriptions" jsonschema:"due ones first (their next renewal has come and waits to be confirmed), then the others running by when they renew next, then those cancelled"`
	Running       int               `json:"running" jsonschema:"how many are running (not cancelled)"`
	Due           int               `json:"due" jsonschema:"how many wait to be confirmed"`
	Monthly       float64           `json:"monthly" jsonschema:"what the running ones come to a month, in the ledger's currency (another currency at today's rate)"`
	Yearly        float64           `json:"yearly"`
	// Unconverted are currencies no rate was found for: those subscriptions
	// are left out of the totals.
	Unconverted []string `json:"unconverted,omitempty"`
	// Ahead is what the running ones are expected to renew for in each of
	// the twelve months from this one.
	Ahead []store.AheadMonth `json:"ahead" jsonschema:"what the running subscriptions are expected to renew for in each of the twelve months from this one, at what they cost now (another currency at today's rate), with how many renewals and which subscriptions, the most first; one waiting to be confirmed from before counts in this month"`
	Month *monthRenewals     `json:"month,omitempty"`
}

type subscriptionOut struct {
	store.Subscription
	// Monthly is what it comes to a month in the ledger's currency; none when
	// no rate was found for its currency.
	Monthly *float64 `json:"monthly,omitempty"`
	// Cost is what it really came to over the last twelve months.
	Cost *store.SubscriptionCost `json:"cost,omitempty" jsonschema:"what it really came to over the twelve months up to today, in the ledger's currency: monthly is that a month (each renewal as paid, with its extra costs, spread over its cycle; refunds taken off), over months of them; extra and refunded are what its extra costs came to and what was paid back in them. None before a renewal of it is confirmed"`
}

// monthRenewals are a month's renewals: confirmed (paid, or skipped) and to
// come (due, or upcoming), with what was paid and what is to come; and how
// the subscriptions moved over the twelve months up to it.
type monthRenewals struct {
	Month string `json:"month"`
	// Months are what the renewals confirmed in each of the twelve months up
	// to this one came to.
	Months   []store.MonthTotal   `json:"months" jsonschema:"what the renewals confirmed in each of the twelve months up to this one came to, oldest first, in the ledger's currency, with how many"`
	Paid     float64              `json:"paid" jsonschema:"what the renewals confirmed in the month came to, in the ledger's currency"`
	ToCome   float64              `json:"to_come" jsonschema:"what those still to come in it come to (due: waiting to be confirmed, or upcoming), in the ledger's currency at today's rate"`
	Renewals []store.MonthRenewal `json:"renewals" jsonschema:"by date; amount is in the ledger's currency, with orig_amount and orig_currency when in another (for one to come, converted at today's rate)"`
	// Cost is what the subscriptions running in each of those months came to
	// a month: their trend, without a yearly renewal's spike.
	Cost []store.CostMonth `json:"cost" jsonschema:"what the subscriptions running in each of the twelve months up to this one came to a month, oldest first, in the ledger's currency (a yearly one counts a twelfth; at each one's price then, another currency at today's rate), with how many were running: the trend of what they cost, which a yearly renewal doesn't spike. This month's is monthly"`
	// Spending is what the ledger's entries in the month came to, as its
	// statistics count it; FromSubscriptions what of it its subscriptions'
	// renewals added.
	Spending          float64 `json:"spending" jsonschema:"what the ledger's entries in the month came to, as get_stats counts it"`
	FromSubscriptions float64 `json:"from_subscriptions" jsonschema:"what of spending the entries the subscriptions' renewals added came to, as they now are (a refund taken off one is off it here); renewals paid from a balance add no entry, so aren't in it"`
	// PriceChanges are the subscriptions' prices changing in those months.
	PriceChanges []store.PriceChange `json:"price_changes" jsonschema:"subscriptions whose price changed in those twelve months, the latest first: from and to in the subscription's currency, on the day of the renewal that changed it (paid at a new amount, or after the price was changed)"`
}

// rates converts amounts in other currencies to a ledger's, at today's rate,
// asking for each currency once.
type rates struct {
	s     *Server
	ctx   context.Context
	to    string
	day   time.Time
	known map[string]float64 // 0: none found
}

func (s *Server) newRates(ctx context.Context, l *store.Ledger, day time.Time) *rates {
	return &rates{s: s, ctx: ctx, to: l.Currency, day: day, known: map[string]float64{}}
}

// convert gives amount in cur as the ledger's, and whether a rate was found.
func (r *rates) convert(amount float64, cur string) (float64, bool) {
	if cur == "" || cur == r.to {
		return amount, true
	}
	rate, ok := r.known[cur]
	if !ok {
		// Briefly: the list waits on it, and without a rate it's only left out of the totals.
		ctx, cancel := context.WithTimeout(r.ctx, 3*time.Second)
		got, err := r.s.opts.FX.Get(ctx, cur, r.to, r.day)
		cancel()
		if err == nil {
			rate = got.Rate
		} else {
			r.s.opts.Logger.Warn("exchange rate", "from", cur, "to", r.to, "err", err)
		}
		r.known[cur] = rate
	}
	if rate == 0 {
		return 0, false
	}
	return math.Round(amount*rate*100) / 100, true
}

// subscriptionList is a ledger's subscriptions as they stand today; with a
// month (YYYY-MM), its renewals too.
func (s *Server) subscriptionList(ctx context.Context, l *store.Ledger, month string, today time.Time) (*subscriptionList, error) {
	st := s.opts.Store
	subs, err := st.ListSubscriptions(ctx, l.ID, today)
	if err != nil {
		return nil, err
	}
	fx := s.newRates(ctx, l, time.Now())
	out := &subscriptionList{Currency: l.Currency, Subscriptions: make([]subscriptionOut, 0, len(subs))}
	missing := func(cur string) {
		if !slices.Contains(out.Unconverted, cur) {
			out.Unconverted = append(out.Unconverted, cur)
		}
	}
	costs, err := st.SubscriptionCosts(ctx, l.ID, today)
	if err != nil {
		return nil, err
	}
	var monthly int64
	// Those due first, keeping the order they come in.
	slices.SortStableFunc(subs, func(a, b store.Subscription) int {
		if a.Due == b.Due {
			return 0
		}
		if a.Due {
			return -1
		}
		return 1
	})
	for _, sb := range subs {
		o := subscriptionOut{Subscription: sb}
		if c, ok := costs[sb.ID]; ok {
			o.Cost = &c
		}
		if v, ok := fx.convert(store.MonthlyShare(sb.Amount, sb.Every, sb.Unit), sb.Currency); ok {
			o.Monthly = &v
			if sb.EndedOn == "" {
				monthly += int64(math.Round(v * 100))
			}
		} else if sb.EndedOn == "" {
			missing(sb.Currency)
		}
		if sb.EndedOn == "" {
			out.Running++
		}
		if sb.Due {
			out.Due++
		}
		out.Subscriptions = append(out.Subscriptions, o)
	}
	out.Monthly = float64(monthly) / 100
	out.Yearly = math.Round(out.Monthly*12*100) / 100
	out.Ahead = store.RenewalsAhead(subs, today, 12, func(v float64, cur string) (float64, bool) {
		v, ok := fx.convert(v, cur)
		if !ok {
			missing(cur)
		}
		return v, ok
	})
	if month != "" {
		rs, err := st.MonthRenewals(ctx, l.ID, month, today)
		if err != nil {
			return nil, err
		}
		m := &monthRenewals{Month: month, Renewals: rs}
		if m.Months, err = st.RenewalMonths(ctx, l.ID, month, 12); err != nil {
			return nil, err
		}
		convert := func(v float64, cur string) (float64, bool) {
			v, ok := fx.convert(v, cur)
			if !ok {
				missing(cur)
			}
			return v, ok
		}
		if m.Cost, m.PriceChanges, err = st.SubscriptionTrends(ctx, l.ID, subs, month, 12, today, convert); err != nil {
			return nil, err
		}
		if m.Spending, m.FromSubscriptions, err = st.SpendingShare(ctx, l.ID, month); err != nil {
			return nil, err
		}
		var paid, toCome int64
		for i := range rs {
			r := &rs[i]
			switch r.Status {
			case "paid":
				paid += int64(math.Round(r.Amount * 100))
			case "due", "upcoming":
				// To come, in the subscription's currency: the ledger's at today's rate.
				if r.Currency != l.Currency {
					orig := r.Amount
					r.OrigAmount, r.OrigCurrency = &orig, r.Currency
					v, ok := fx.convert(orig, r.Currency)
					if !ok {
						missing(r.Currency)
					}
					r.Amount = v
				}
				toCome += int64(math.Round(r.Amount * 100))
			}
			r.Currency = ""
		}
		m.Paid, m.ToCome = float64(paid)/100, float64(toCome)/100
		out.Month = m
	}
	return out, nil
}

func (s *Server) handleListSubscriptions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	month := q.Get("month")
	if month != "" {
		if _, err := store.ParseMonth(month); err != nil {
			writeError(w, http.StatusBadRequest, sentence(err))
			return
		}
	}
	out, err := s.subscriptionList(r.Context(), currentLedger(r.Context()), month, requestToday(q.Get("today")))
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// subscriptionError writes a store error about a subscription.
func (s *Server) subscriptionError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No such subscription.")
		return
	}
	writeError(w, http.StatusBadRequest, sentence(err))
}

func (s *Server) handleCreateSubscription(w http.ResponseWriter, r *http.Request) {
	var req struct {
		store.SubscriptionInput
		Today string `json:"today"`
	}
	if !decode(w, r, &req) {
		return
	}
	l, today := currentLedger(r.Context()), requestToday(req.Today)
	sb, err := s.opts.Store.CreateSubscription(r.Context(), l.ID, req.SubscriptionInput, today)
	if err != nil {
		s.subscriptionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.payFirst(r.Context(), l, req.SubscriptionInput, sb, today))
}

// payFirst records a new subscription's first payment as paid. Added by the
// day it started and still in its first cycle, it renews on that day (as the
// store works it out): the payment that started it, made already. It's
// confirmed as a renewal is, at the subscription's amount, converted at that
// day's rate, adding its entry unless paid from a balance. Should that fail
// (no rate to be had), it's left waiting to be confirmed.
func (s *Server) payFirst(ctx context.Context, l *store.Ledger, in store.SubscriptionInput, sb *store.Subscription, today time.Time) *store.Subscription {
	if in.NextDate != nil || sb.StartedOn == "" || sb.NextDate != sb.StartedOn {
		return sb
	}
	date := sb.StartedOn
	amount, orig, origCur, err := s.inLedgerCurrency(ctx, l, sb.Currency, sb.Amount, date)
	if err == nil {
		var paid *store.Subscription
		if _, paid, err = s.opts.Store.Renew(ctx, l.ID, sb.ID, store.RenewInput{Date: &date, Amount: &amount, OrigAmount: orig, OrigCurrency: origCur}, today); err == nil {
			return paid
		}
	}
	s.opts.Logger.Warn("first payment left to confirm", "subscription", sb.ID, "err", err)
	return sb
}

func (s *Server) handleUpdateSubscription(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "subscription")
	if !ok {
		return
	}
	var req struct {
		store.SubscriptionInput
		Today string `json:"today"`
	}
	if !decode(w, r, &req) {
		return
	}
	sb, err := s.opts.Store.UpdateSubscription(r.Context(), currentLedger(r.Context()).ID, id, req.SubscriptionInput, requestToday(req.Today))
	if err != nil {
		s.subscriptionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sb)
}

func (s *Server) handleDeleteSubscription(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "subscription")
	if !ok {
		return
	}
	if err := s.opts.Store.DeleteSubscription(r.Context(), currentLedger(r.Context()).ID, id); err != nil {
		s.subscriptionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRenewals(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "subscription")
	if !ok {
		return
	}
	rs, err := s.opts.Store.Renewals(r.Context(), currentLedger(r.Context()).ID, id)
	if err != nil {
		s.subscriptionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rs)
}

// handleSubscriptionHistory is a subscription's history, oldest first.
func (s *Server) handleSubscriptionHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "subscription")
	if !ok {
		return
	}
	h, err := s.opts.Store.SubscriptionHistory(r.Context(), currentLedger(r.Context()).ID, id)
	if err != nil {
		s.subscriptionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

// renewed is what confirming, skipping, undoing or changing a renewal did.
type renewed struct {
	Renewal      *store.Renewal      `json:"renewal" jsonschema:"the renewal confirmed, skipped, taken back or changed"`
	Subscription *store.Subscription `json:"subscription" jsonschema:"the subscription as it now is: when it renews next, and at what amount"`
	// Extra is the last cycle's extra cost, confirmed with the renewal.
	Extra *store.LedgerRenewal `json:"extra,omitempty" jsonschema:"confirm with last_extra: that extra cost, of the renewal before (extra_of); that renewal itself when it went onto it"`
}

func (s *Server) handleRenew(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "subscription")
	if !ok {
		return
	}
	var req struct {
		store.RenewInput
		// Extra is an extra cost of the last cycle, billed with this renewal.
		Extra *store.ExtraInput `json:"extra"`
		Today string            `json:"today"`
	}
	if !decode(w, r, &req) {
		return
	}
	rn, sb, x, err := s.opts.Store.RenewWithExtra(r.Context(), currentLedger(r.Context()).ID, id, req.RenewInput, req.Extra, requestToday(req.Today))
	if err != nil {
		s.subscriptionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, renewed{rn, sb, x})
}

// renewalIDs reads a renewal's route: its subscription's id and its own.
func renewalIDs(w http.ResponseWriter, r *http.Request) (int64, int64, bool) {
	id, ok := pathID(w, r, "subscription")
	if !ok {
		return 0, 0, false
	}
	rid, err := strconv.ParseInt(r.PathValue("renewal"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "No such renewal.")
		return 0, 0, false
	}
	return id, rid, true
}

// handleRefundRenewal refunds a renewal paid from a balance, which has no
// entry to refund: part of it (amount, in its currency), or all of it.
func (s *Server) handleRefundRenewal(w http.ResponseWriter, r *http.Request) {
	id, rid, ok := renewalIDs(w, r)
	if !ok {
		return
	}
	var req struct {
		Amount *float64 `json:"amount"`
		Cancel *bool    `json:"cancel"`
		Today  string   `json:"today"`
	}
	if !decode(w, r, &req) {
		return
	}
	res, err := s.opts.Store.RefundRenewal(r.Context(), currentLedger(r.Context()).ID, id, rid, req.Amount, req.Cancel, requestToday(req.Today))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No such renewal.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleRestoreRenewal takes back a renewal's refund in full.
func (s *Server) handleRestoreRenewal(w http.ResponseWriter, r *http.Request) {
	id, rid, ok := renewalIDs(w, r)
	if !ok {
		return
	}
	var req struct {
		Today string `json:"today"`
	}
	if !decode(w, r, &req) {
		return
	}
	rn, err := s.opts.Store.RestoreRenewal(r.Context(), currentLedger(r.Context()).ID, id, rid, requestToday(req.Today))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No such renewal.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	writeJSON(w, http.StatusOK, rn)
}

// handleAddRenewalExtra adds an extra cost to a confirmed renewal: onto it
// when paid as it was, or as an entry of its own.
func (s *Server) handleAddRenewalExtra(w http.ResponseWriter, r *http.Request) {
	id, rid, ok := renewalIDs(w, r)
	if !ok {
		return
	}
	var req struct {
		store.ExtraInput
		Today string `json:"today"`
	}
	if !decode(w, r, &req) {
		return
	}
	rn, err := s.opts.Store.AddRenewalExtra(r.Context(), currentLedger(r.Context()).ID, id, rid, req.ExtraInput, requestToday(req.Today))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No such renewal.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	writeJSON(w, http.StatusOK, rn)
}

func (s *Server) handleUndoRenewal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "subscription")
	if !ok {
		return
	}
	var req struct {
		// RenewalID takes back that renewal, if it's still the latest.
		RenewalID int64  `json:"renewal_id"`
		Today     string `json:"today"`
	}
	if !decode(w, r, &req) {
		return
	}
	rn, sb, err := s.opts.Store.UndoRenewal(r.Context(), currentLedger(r.Context()).ID, id, req.RenewalID, requestToday(req.Today))
	if err != nil {
		s.subscriptionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, renewed{Renewal: rn, Subscription: sb})
}

// renewalTable is a ledger's renewals across its subscriptions, and the
// years it has any in.
type renewalTable struct {
	Renewals []store.LedgerRenewal `json:"renewals" jsonschema:"the renewals, the latest first: each subscription's name and id, when it was due and paid, what it came to in the ledger's currency (and in another), the entry it added (none when paid from a balance, or deleted since) with that entry's type and card, or skipped"`
	Years    []int                 `json:"years" jsonschema:"the years the ledger has renewals in, the latest first"`
}

// renewalFilter reads a year (YYYY) or a month (YYYY-MM), and a
// subscription's id, into a filter.
func renewalFilter(year, month string, subscription int64) (store.RenewalFilter, error) {
	f := store.RenewalFilter{SubscriptionID: subscription}
	year, month = strings.TrimSpace(year), strings.TrimSpace(month)
	switch {
	case year != "" && month != "":
		return f, errors.New("give a year or a month, not both")
	case month != "":
		m, err := time.Parse("2006-01", month)
		if err != nil || m.Year() < 1900 {
			return f, fmt.Errorf("the month is %q: write it as YYYY-MM, such as 2025-11", month)
		}
		f.From, f.To = m.Format(time.DateOnly), m.AddDate(0, 1, -1).Format(time.DateOnly)
	case year != "":
		y, err := strconv.Atoi(year)
		if err != nil || y < 1900 || y > 9999 {
			return f, fmt.Errorf("the year is %q: write it as YYYY, such as 2025", year)
		}
		f.From, f.To = fmt.Sprintf("%04d-01-01", y), fmt.Sprintf("%04d-12-31", y)
	}
	return f, nil
}

func (s *Server) ledgerRenewals(ctx context.Context, ledgerID int64, f store.RenewalFilter) (*renewalTable, error) {
	rs, err := s.opts.Store.LedgerRenewals(ctx, ledgerID, f)
	if err != nil {
		return nil, err
	}
	ys, err := s.opts.Store.RenewalYears(ctx, ledgerID)
	if err != nil {
		return nil, err
	}
	return &renewalTable{rs, ys}, nil
}

// handleLedgerRenewals: ?year= or ?month=, and ?subscription=, the ledger's renewals.
func (s *Server) handleLedgerRenewals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var sub int64
	if v := q.Get("subscription"); v != "" {
		var err error
		if sub, err = strconv.ParseInt(v, 10, 64); err != nil {
			writeError(w, http.StatusBadRequest, "No such subscription.")
			return
		}
	}
	f, err := renewalFilter(q.Get("year"), q.Get("month"), sub)
	if err != nil {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	out, err := s.ledgerRenewals(r.Context(), currentLedger(r.Context()).ID, f)
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleExportRenewals downloads the renewals ?month= (or ?year=, and
// ?subscription=) selects, as the Subscriptions page lists them.
func (s *Server) handleExportRenewals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var sub int64
	if v := q.Get("subscription"); v != "" {
		var err error
		if sub, err = strconv.ParseInt(v, 10, 64); err != nil {
			writeError(w, http.StatusBadRequest, "No such subscription.")
			return
		}
	}
	f, err := renewalFilter(q.Get("year"), q.Get("month"), sub)
	if err != nil {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	rs, err := s.opts.Store.LedgerRenewals(r.Context(), currentLedger(r.Context()).ID, f)
	if err != nil {
		s.internalError(w, err)
		return
	}
	name := "paylist-renewals"
	if p := strings.TrimSpace(q.Get("month") + q.Get("year")); p != "" {
		name += "-" + p
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, name))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Subscription", "Type", "Amount", "Paid on", "Due", "Paid with", "Status", "Original amount", "Original currency", "Note"})
	// The oldest first, as the page lists a month.
	for i := len(rs) - 1; i >= 0; i-- {
		rn := rs[i]
		amount, orig, status, card := "", "", "paid", csvSafe(rn.Card)
		if rn.Amount != nil {
			amount = strconv.FormatFloat(*rn.Amount, 'f', 2, 64)
		}
		if rn.OrigAmount != nil {
			orig = strconv.FormatFloat(*rn.OrigAmount, 'f', 2, 64)
		}
		switch {
		case rn.Skipped:
			status = "skipped"
		case rn.EntryID == nil:
			// Paid from a balance, which the ledger doesn't show.
			card = "Balance"
		}
		if rn.ExtraOf != nil {
			// An extra cost of a renewal, paid another way than it.
			status = "extra"
		}
		_ = cw.Write([]string{csvSafe(rn.Name), csvSafe(rn.Type), amount, rn.Date, rn.DueDate, card, status, orig, rn.OrigCurrency, csvSafe(rn.Note)})
	}
	cw.Flush()
}

// handleUpdateRenewal puts a confirmed renewal right, and its entry with it.
func (s *Server) handleUpdateRenewal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "subscription")
	if !ok {
		return
	}
	rid, err := strconv.ParseInt(r.PathValue("renewal"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "No such renewal.")
		return
	}
	var in store.RenewalInput
	if !decode(w, r, &in) {
		return
	}
	rn, err := s.opts.Store.UpdateRenewal(r.Context(), currentLedger(r.Context()).ID, id, rid, in)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No such renewal.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	writeJSON(w, http.StatusOK, rn)
}

// ---------------------------------------------------------------- reminders

// renewalLine is a subscription in a reminder.
type renewalLine struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Date     string  `json:"date"` // when it renews (or was due)
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	InLedger bool    `json:"in_ledger"` // false: paid from a balance
}

// renewalFigures are what a reminder is about: what renews in the next Days
// days (Soon, soonest first), today (Today), and what is still to confirm
// from before (Waiting).
type renewalFigures struct {
	Days    int           `json:"days"`
	Soon    []renewalLine `json:"soon"`
	Today   []renewalLine `json:"today"`
	Waiting []renewalLine `json:"waiting"`
}

// renewalReminder is a ledger's reminder of renewals on the day today is,
// of those within days ahead: it comes every day from days before a renewal
// to its day. Whether there's anything to remind of (something renews
// within days, or today) comes with it.
func (s *Server) renewalReminder(ctx context.Context, l *store.Ledger, lang string, days int, today time.Time) (*report, bool, error) {
	subs, err := s.opts.Store.ListSubscriptions(ctx, l.ID, today)
	if err != nil {
		return nil, false, err
	}
	todayS, soonS := day(today), day(today.AddDate(0, 0, days))
	f := &renewalFigures{Days: days, Soon: []renewalLine{}, Today: []renewalLine{}, Waiting: []renewalLine{}}
	for _, sb := range subs {
		if sb.EndedOn != "" {
			continue
		}
		line := renewalLine{ID: sb.ID, Name: sb.Name, Date: sb.NextDate, Amount: sb.Amount, Currency: sb.Currency, InLedger: sb.InLedger}
		switch {
		case sb.NextDate == todayS:
			f.Today = append(f.Today, line)
		case sb.NextDate > todayS && sb.NextDate <= soonS:
			f.Soon = append(f.Soon, line)
		case sb.NextDate < todayS:
			f.Waiting = append(f.Waiting, line)
		}
	}
	slices.SortStableFunc(f.Soon, func(a, b renewalLine) int { return strings.Compare(a.Date, b.Date) })
	rep := &report{Period: store.ReportRenewals, Ledger: l.Name, From: todayS, To: soonS, Renewals: f}
	rep.Title = "🔔 " + tr(lang, "Paylist Renewals", "Paylist 续订提醒") + " · " + l.Name
	rep.Text = writeRenewals(f, lang, today)
	if base := s.linkBase(ctx); base != "" && (len(f.Today) > 0 || len(f.Waiting) > 0) {
		rep.Text += "\n\n" + tr(lang, "Confirm them in Paylist: ", "在 Paylist 中确认：") + base + "/#/subscriptions"
	}
	return rep, len(f.Soon) > 0 || len(f.Today) > 0, nil
}

// writeRenewals is a reminder's text.
func writeRenewals(f *renewalFigures, lang string, today time.Time) string {
	line := func(r renewalLine, since bool) string {
		s := "  " + r.Name + " " + money(r.Amount, r.Currency)
		if !r.InLedger {
			s += tr(lang, " · from a balance", " · 余额支付")
		}
		if since {
			d, _ := store.ParseDate(r.Date)
			s += tr(lang, " · since "+d.Format("Jan 2"), fmt.Sprintf(" · %d月%d日起", d.Month(), d.Day()))
		}
		return s
	}
	section := func(name string, rs []renewalLine, since bool) string {
		lines := []string{name}
		for _, r := range rs {
			lines = append(lines, line(r, since))
		}
		return strings.Join(lines, "\n")
	}
	var parts []string
	if len(f.Today) > 0 {
		parts = append(parts, section(tr(lang, "Renewing today", "今天续订"), f.Today, false))
	}
	// Then what renews soon, a section for each day, soonest first.
	from, _ := store.ParseDate(day(today))
	for i := 0; i < len(f.Soon); {
		j := i + 1
		for j < len(f.Soon) && f.Soon[j].Date == f.Soon[i].Date {
			j++
		}
		d, _ := store.ParseDate(f.Soon[i].Date)
		n := int(math.Round(d.Sub(from).Hours() / 24))
		in := tr(lang, fmt.Sprintf("in %d days", n), fmt.Sprintf("%d 天后", n))
		if n == 1 {
			in = tr(lang, "tomorrow", "明天")
		}
		parts = append(parts, section(tr(lang, "Renewing "+in+" ("+d.Format("Mon, Jan 2")+")",
			fmt.Sprintf("%s续订（%d月%d日 %s）", in, d.Month(), d.Day(), zhWeekdays[d.Weekday()])), f.Soon[i:j], false))
		i = j
	}
	if len(f.Waiting) > 0 {
		parts = append(parts, section(tr(lang, "Still to confirm", "待确认"), f.Waiting, true))
	}
	if len(parts) == 0 {
		return tr(lang, "Nothing renews soon.", "近期没有要续订的。")
	}
	return strings.Join(parts, "\n\n")
}
