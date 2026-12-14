package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xavier-niu/paylist/internal/agent"
	"github.com/xavier-niu/paylist/internal/provider"
	"github.com/xavier-niu/paylist/internal/store"
)

// Reports: a brief note on what a ledger spent over the day, week or month
// before, against what it usually does, and the types that stood out.
// Paylist writes the note; the user's AI model, when they have one and want
// it, adds a suggestion of what to do about it, after looking into the
// ledger with the MCP tools that read it.

const (
	usualDays  = 28              // a daily report's usual day is the capped average of the days before, up to this many
	usualWeeks = 8               // and a weekly report's usual week the median of the weeks before
	minDays    = 7               // fewer days than this before, and there's no usual day
	dayCap     = 3               // and each day counts for at most this many times the median day with spending
	maxMovers  = 3               // types named going each way
	reportTime = 3 * time.Minute // for the AI suggestion, tools and all
)

// retryWaits are the waits before each try again of a step of the AI
// suggestion that failed on the provider's side.
var retryWaits = []time.Duration{10 * time.Second, 30 * time.Second}

// report is one report on one ledger.
type report struct {
	Period string `json:"period"` // daily, weekly, monthly; renewals for a reminder; test for a test message
	Ledger string `json:"ledger,omitempty"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	Title  string `json:"title"`
	Text   string `json:"text"` // the note, and the suggestion after it (a webhook's JSON has the title first)
	// Suggestion is the user's AI model's suggestion ("" without one).
	Suggestion string `json:"suggestion,omitempty"`
	// SuggestionError says why there's no suggestion when the model failed
	// to write it (the text says so too).
	SuggestionError string        `json:"suggestion_error,omitempty"`
	Figures         *reportLedger `json:"figures,omitempty"`
	// Renewals: a reminder's subscriptions.
	Renewals *renewalFigures `json:"renewals,omitempty"`
}

type reportLedger struct {
	Currency string             `json:"currency"`
	Total    float64            `json:"total"`
	Count    int                `json:"count"`
	ByType   []store.GroupTotal `json:"by_type"`
	// What the period usually comes to: a day (the average of up to 28 days
	// before, each counting for at most 3 times the median day with
	// spending), a week (the median of the 8 before) or a month (the median
	// of the 6 before); none without the history. Average is the same ones'
	// plain average, which a day, week or month far above the rest lifts.
	Usual   *float64 `json:"usual,omitempty"`
	Average *float64 `json:"average,omitempty"`
	// Daily: the month up to the day, and what it usually is by then (and
	// on average).
	MonthToDate        *float64 `json:"month_to_date,omitempty"`
	UsualMonthToDate   *float64 `json:"usual_month_to_date,omitempty"`
	AverageMonthToDate *float64 `json:"average_month_to_date,omitempty"`
	// The types well above and below their usual (for a daily report, over
	// the month so far), furthest first.
	Higher []typeChange `json:"higher"`
	Lower  []typeChange `json:"lower"`
	// Daily and weekly: how the month the report is sent in is going.
	Month *monthPace `json:"month,omitempty"`
	// Monthly: the year up to the month, against last year's same months.
	Year *yearView `json:"year,omitempty"`
}

// yearView is a year from January up to a month, against the same months
// of the year before.
type yearView struct {
	Year     int     `json:"year"`
	Through  string  `json:"through"` // YYYY-MM, the month it runs to
	SoFar    float64 `json:"so_far"`
	LastYear float64 `json:"last_year"` // the same months of the year before
	// Average is a month's average, over the months from the first with
	// spending this year (Months of them).
	Average float64 `json:"average"`
	Months  int     `json:"months"`
	// Rank is where the month stands among them by spending, 1 the most.
	Rank int `json:"rank"`
	// The types well above and below last year's same months, furthest first.
	Higher []typeChange `json:"higher"`
	Lower  []typeChange `json:"lower"`
}

// yearView is the year month is in, up to it, against last year's same months.
func (s *Server) yearView(ctx context.Context, ledgerID int64, month time.Time) (*yearView, error) {
	st := s.opts.Store
	start, end := time.Date(month.Year(), 1, 1, 0, 0, 0, 0, time.UTC), month.AddDate(0, 1, -1)
	cur, err := st.Summarize(ctx, ledgerID, day(start), day(end), false)
	if err != nil {
		return nil, err
	}
	prev, err := st.Summarize(ctx, ledgerID, day(start.AddDate(-1, 0, 0)), day(end.AddDate(-1, 0, 0)), false)
	if err != nil {
		return nil, err
	}
	all, err := st.AllMonths(ctx, ledgerID, month.Format("2006-01"))
	if err != nil {
		return nil, err
	}
	v := &yearView{Year: month.Year(), Through: month.Format("2006-01"), SoFar: cur.Total, LastYear: prev.Total}
	// This year's months, from the first with spending, and where this one ranks.
	var totals []float64
	var this float64
	first := 0
	for _, m := range all {
		t, err := store.ParseMonth(m.Month)
		if err != nil || t.Year() != month.Year() {
			continue
		}
		if first == 0 || int(t.Month()) < first {
			first = int(t.Month())
		}
		totals = append(totals, m.Total)
		if m.Month == v.Through {
			this = m.Total
		}
	}
	if first == 0 {
		return v, nil
	}
	v.Months = int(month.Month()) - first + 1
	v.Average = math.Round(cur.Total/float64(v.Months)*100) / 100
	v.Rank = 1
	for _, t := range totals {
		if t > this {
			v.Rank++
		}
	}
	if prev.Total > 0 {
		v.Higher, v.Lower = movers(cur.ByType, prev.ByType, prev.Total, 0)
	}
	return v, nil
}

// monthPace is how a month is going, up to the day before today: what it has
// spent, what it usually has by then and in all, where it ends if the rest
// goes as usual, and what is left to end it at its usual.
type monthPace struct {
	Month       string  `json:"month"` // YYYY-MM
	SoFar       float64 `json:"so_far"`
	UsualByNow  float64 `json:"usual_by_now"`
	UsualMonth  float64 `json:"usual_month"`
	Estimate    float64 `json:"estimate"`      // so far, and the rest of the month as usual
	LeftAtUsual float64 `json:"left_at_usual"` // to spend in the rest of it to end at its usual; below 0, already over
	DaysLeft    int     `json:"days_left"`     // today included
}

// monthPace is how the month today is in is going, up to yesterday; nil on
// its 1st, or without months before to compare with.
func (s *Server) monthPace(ctx context.Context, ledgerID int64, today time.Time) (*monthPace, error) {
	d := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if d.Day() == 1 {
		return nil, nil
	}
	month, last := d.Format("2006-01"), d.AddDate(0, 1, -d.Day())
	byNow, err := s.opts.Store.GetStats(ctx, ledgerID, month, 1, d.AddDate(0, 0, -1))
	if err != nil || byNow.AvgMonths == 0 {
		return nil, err
	}
	whole, err := s.opts.Store.GetStats(ctx, ledgerID, month, 1, last)
	if err != nil {
		return nil, err
	}
	r := func(v float64) float64 { return math.Round(v*100) / 100 }
	// The rest of the month as usual: the median of what the months before
	// spent from this day on (the usuals are medians: one taken from the
	// other could even fall below 0).
	rest := make([]float64, min(len(whole.UsualTotals), len(byNow.UsualTotals)))
	for i := range rest {
		rest[i] = whole.UsualTotals[i] - byNow.UsualTotals[i]
	}
	return &monthPace{
		Month:       month,
		SoFar:       byNow.ToDate,
		UsualByNow:  byNow.UsualToDate,
		UsualMonth:  whole.UsualToDate,
		Estimate:    r(byNow.ToDate + store.Median(rest)),
		LeftAtUsual: r(whole.UsualToDate - byNow.ToDate),
		DaysLeft:    last.Day() - d.Day() + 1,
	}, nil
}

type typeChange struct {
	Name  string  `json:"name"` // "" for entries without a type
	Total float64 `json:"total"`
	Usual float64 `json:"usual"` // 0: new this time
}

// reportRange is the days a report sent on today covers.
func reportRange(period string, today time.Time) (from, to time.Time) {
	day := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	switch period {
	case store.ReportWeekly:
		monday := day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
		return monday.AddDate(0, 0, -7), monday.AddDate(0, 0, -1)
	case store.ReportMonthly:
		first := day.AddDate(0, 0, 1-day.Day())
		return first.AddDate(0, -1, 0), first.AddDate(0, 0, -1)
	default:
		to = day.AddDate(0, 0, -1)
		return to, to
	}
}

// reportLanguage is the language a user's reports are written in.
func reportLanguage(u *store.User, r store.Reports) string {
	if r.Language != "" {
		return r.Language
	}
	if u.Prefs.Language == "zh" {
		return "zh"
	}
	return "en"
}

func day(t time.Time) string { return t.Format("2006-01-02") }

// buildReport makes a ledger's report for period, as sent on the day today is.
// With ai, the user's AI model adds a suggestion, when they have one, and
// the report ends with a link to ask the agent more.
func (s *Server) buildReport(ctx context.Context, u *store.User, l *store.Ledger, period, lang string, ai bool, today time.Time) (*report, error) {
	if period != store.ReportDaily && period != store.ReportWeekly && period != store.ReportMonthly {
		return nil, fmt.Errorf("the report is daily, weekly, monthly or renewals, not %q", period)
	}
	from, to := reportRange(period, today)
	figures, err := s.reportLedger(ctx, l, period, from, to, today)
	if err != nil {
		return nil, err
	}
	if period != store.ReportMonthly {
		if figures.Month, err = s.monthPace(ctx, l.ID, today); err != nil {
			return nil, err
		}
	} else if figures.Year, err = s.yearView(ctx, l.ID, from); err != nil {
		return nil, err
	}
	rep := &report{Period: period, Ledger: l.Name, From: day(from), To: day(to), Figures: figures}
	rep.Title = reportTitle(l.Name, lang)
	rep.Text = writeReport(rep, lang)
	if ai && s.aiReady(ctx, u.ID) {
		suggestion, err := s.suggest(ctx, u, l, rep, lang)
		if err != nil {
			s.opts.Logger.Warn("report: the model failed; sending it without a suggestion", "user", u.ID, "err", err)
			rep.SuggestionError = suggestFailure(lang, err)
			rep.Text += "\n\n" + tr(lang, "✨ AI suggestion", "✨ AI 建议") + "\n" + rep.SuggestionError
		} else if rep.Suggestion = suggestion; suggestion != "" {
			rep.Text += "\n\n" + tr(lang, "✨ AI suggestion", "✨ AI 建议") + "\n" + suggestion
		}
		// Where to ask the agent about it.
		if base := s.linkBase(ctx); base != "" {
			rep.Text += "\n\n" + tr(lang, "Ask more: ", "继续提问：") + base + "/#/agent"
		}
	}
	return rep, nil
}

func (s *Server) reportLedger(ctx context.Context, l *store.Ledger, period string, from, to, today time.Time) (*reportLedger, error) {
	st := s.opts.Store
	sum, err := st.Summarize(ctx, l.ID, day(from), day(to), false)
	if err != nil {
		return nil, err
	}
	rl := &reportLedger{Currency: l.Currency, Total: sum.Total, Count: sum.Count, ByType: sum.ByType}
	first, err := st.FirstEntryDate(ctx, l.ID)
	if err != nil || first == "" {
		return rl, err
	}
	firstDay, _ := store.ParseDate(first)

	switch period {
	case store.ReportDaily:
		// A usual day: the days before it, since the first entry.
		start := to.AddDate(0, 0, -usualDays)
		if firstDay.After(start) {
			start = firstDay
		}
		// Their average, each counting for at most dayCap times the median
		// day with spending: a big purchase (or refund) counts as a busy day,
		// rent as a few days' groceries, and a ledger spent on every week or
		// two keeps its days as they are. (A median day would be next to
		// nothing, as most days spend little.)
		if n := int(to.Sub(start).Hours() / 24); n >= minDays {
			days, err := st.DayTotals(ctx, l.ID, start, to.AddDate(0, 0, -1))
			if err != nil {
				return nil, err
			}
			var all float64
			for _, v := range days {
				all += v
			}
			rl.Usual = ptr(store.CappedMean(days, dayCap))
			rl.Average = ptr(math.Round(all/float64(len(days))*100) / 100)
		}
		// The month so far, against the usual by then, overall and by type.
		stats, err := st.GetStats(ctx, l.ID, to.Format("2006-01"), 1, to)
		if err != nil {
			return nil, err
		}
		rl.MonthToDate = &stats.ToDate
		if stats.AvgMonths > 0 {
			rl.UsualMonthToDate, rl.AverageMonthToDate = &stats.UsualToDate, &stats.AvgToDate
			rl.Higher, rl.Lower = movers(stats.ByTypeToDate, stats.TypeUsual, stats.UsualToDate, stats.AvgMonths)
		}
	case store.ReportWeekly:
		// A usual week: the whole weeks before, since the first entry.
		n := 0
		for n < usualWeeks && !from.AddDate(0, 0, -7*(n+1)).Before(firstDay) {
			n++
		}
		if n > 0 {
			// The median week, overall and by type (a week without it
			// counting as 0), so that a week far off the others doesn't
			// move it; each type with the weeks it was spent in.
			totals := make([]float64, n)
			byType := map[string][]float64{}
			var types []store.GroupTotal
			for i := 1; i <= n; i++ {
				w := from.AddDate(0, 0, -7*i)
				ws, err := st.Summarize(ctx, l.ID, day(w), day(w.AddDate(0, 0, 6)), false)
				if err != nil {
					return nil, err
				}
				totals[i-1] = ws.Total
				for _, g := range ws.ByType {
					if byType[g.Name] == nil {
						byType[g.Name] = make([]float64, n)
						types = append(types, store.GroupTotal{Name: g.Name, Color: g.Color})
					}
					byType[g.Name][i-1] = g.Total
				}
			}
			var all float64
			for _, v := range totals {
				all += v
			}
			usual, average := store.Median(totals), math.Round(all/float64(n)*100)/100
			rl.Usual, rl.Average = &usual, &average
			for k := range types {
				types[k].Total = store.Median(byType[types[k].Name])
				for _, v := range byType[types[k].Name] {
					if v != 0 {
						types[k].Months++
					}
				}
			}
			rl.Higher, rl.Lower = movers(sum.ByType, types, usual, n)
		}
	case store.ReportMonthly:
		stats, err := st.GetStats(ctx, l.ID, from.Format("2006-01"), 1, today)
		if err != nil {
			return nil, err
		}
		if stats.AvgMonths > 0 {
			rl.Usual, rl.Average = &stats.UsualToDate, &stats.AvgToDate
			rl.Higher, rl.Lower = movers(sum.ByType, stats.TypeUsual, stats.UsualToDate, stats.AvgMonths)
		}
	}
	return rl, nil
}

func ptr[T any](v T) *T { return &v }

// movers are the types well above their usual (by a quarter, and by 5% of the
// usual total) and those well below, the furthest first. A type spent in
// fewer than half of the usual's periods (its Months, of periods: rent paid
// once a month, against weeks; insurance every few months) comes and goes,
// so isn't named for it.
func movers(now, usual []store.GroupTotal, usualTotal float64, periods int) (higher, lower []typeChange) {
	higher, lower = []typeChange{}, []typeChange{}
	least := math.Max(1, usualTotal*0.05)
	was := map[string]float64{}
	irregular := map[string]bool{}
	for _, g := range usual {
		if g.Months > 0 && g.Months*2 < periods {
			irregular[g.Name] = true
			continue
		}
		was[g.Name] = g.Total
	}
	seen := map[string]bool{}
	for _, g := range now {
		if irregular[g.Name] {
			continue
		}
		seen[g.Name] = true
		u := was[g.Name]
		switch {
		case g.Total-u >= least && (u <= 0 || g.Total >= u*1.25):
			higher = append(higher, typeChange{g.Name, g.Total, math.Max(u, 0)})
		case u-g.Total >= least && g.Total <= u*0.75:
			lower = append(lower, typeChange{g.Name, g.Total, u})
		}
	}
	for _, g := range usual {
		if !seen[g.Name] && g.Total >= least {
			lower = append(lower, typeChange{g.Name, 0, g.Total})
		}
	}
	sort.SliceStable(higher, func(i, j int) bool { return higher[i].Total-higher[i].Usual > higher[j].Total-higher[j].Usual })
	sort.SliceStable(lower, func(i, j int) bool { return lower[i].Usual-lower[i].Total > lower[j].Usual-lower[j].Total })
	return higher[:min(len(higher), maxMovers)], lower[:min(len(lower), maxMovers)]
}

// testReport is the message a test sends.
func testReport(lang string) *report {
	return &report{
		Period: "test",
		Title:  tr(lang, "Paylist test", "Paylist 测试"),
		Text:   tr(lang, "Notifications from Paylist will arrive here.", "Paylist 的通知会发到这里。"),
	}
}

func tr(lang, en, zh string) string {
	if lang == "zh" {
		return zh
	}
	return en
}

var zhWeekdays = []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// reportTitle is a report's title: "💰 Paylist Report · Personal".
func reportTitle(ledger, lang string) string {
	return "💰 " + tr(lang, "Paylist Report", "Paylist 报告") + " · " + ledger
}

// verdict says how v compares with usual, in words.
func verdict(lang string, v, usual float64) string {
	if usual <= 0 {
		return ""
	}
	r := v / usual
	switch {
	case r >= 1.5:
		return tr(lang, "much higher than usual", "远高于往常")
	case r >= 1.15:
		return tr(lang, "higher than usual", "高于往常")
	case r <= 0.5:
		return tr(lang, "much lower than usual", "远低于往常")
	case r <= 0.85:
		return tr(lang, "lower than usual", "低于往常")
	}
	return tr(lang, "about usual", "和往常差不多")
}

// arrow points the way v is from base: ↑, ↓, or ≈ when it's close.
func arrow(v, base float64) string {
	switch r := v / base; {
	case r >= 1.15:
		return "↑"
	case r <= 0.85:
		return "↓"
	}
	return "≈"
}

// writeReport is Paylist's own note, laid out for a chat app: sections
// apart, each its name and then its lines, indented:
//
//	Last week (Nov 16 – 22)
//	  Total ¥1,109.48
//	  ↓ lower than usual (¥2,034.89 a week)
//
//	By type
//	    ↓ Travel -100%
//
// A daily report has the month so far too, and its types go by that.
func writeReport(rep *report, lang string) string {
	from, _ := store.ParseDate(rep.From)
	to, _ := store.ParseDate(rep.To)
	l := rep.Figures
	m := func(v float64) string { return money(v, l.Currency) }

	var name, per string
	switch rep.Period {
	case store.ReportWeekly:
		span := from.Format("Jan 2") + " – " + to.Format("Jan 2")
		if from.Month() == to.Month() {
			span = from.Format("Jan 2") + " – " + strconv.Itoa(to.Day())
		}
		name = tr(lang, "Last week ("+span+")", fmt.Sprintf("上周（%d月%d日 – %d月%d日）", from.Month(), from.Day(), to.Month(), to.Day()))
		per = tr(lang, " a week", "每周 ")
	case store.ReportMonthly:
		name = tr(lang, from.Format("January 2006"), fmt.Sprintf("%d年%d月", from.Year(), from.Month()))
		per = tr(lang, " a month", "每月 ")
	default:
		name = tr(lang, "Yesterday ("+to.Format("Mon, Jan 2")+")", fmt.Sprintf("昨天（%d月%d日 %s）", to.Month(), to.Day(), zhWeekdays[to.Weekday()]))
		per = tr(lang, " a day", "每天 ")
	}
	// A section: its name, then its lines.
	section := func(name string, lines ...string) string {
		return name + "\n" + strings.Join(lines, "\n")
	}
	total := func(v float64) string { return "  " + tr(lang, "Total ", "合计 ") + m(v) }
	// against says how v compares with usual, as "↓ lower than usual (¥2,034.89 a week)".
	against := func(v, usual float64, per, by string) string {
		return "  " + arrow(v, usual) + " " + verdict(lang, v, usual) + tr(lang, " ("+m(usual)+per+by+")", "（"+by+per+m(usual)+"）")
	}

	period := []string{total(l.Total)}
	if l.Usual != nil && *l.Usual > 0 {
		period = append(period, against(l.Total, *l.Usual, per, ""))
	}
	sections := []string{section(name, period...)}

	byType := tr(lang, "By type", "按类型")
	if l.MonthToDate != nil {
		month := []string{total(*l.MonthToDate)}
		if u := l.UsualMonthToDate; u != nil && *u > 0 {
			month = append(month, against(*l.MonthToDate, *u, "", tr(lang, " by now", "往常此时 ")))
		}
		sections = append(sections, section(tr(lang, "Month so far", "本月至今"), month...))
		byType = tr(lang, "By type, month so far", "按类型（本月至今）")
	}

	var types []string
	for _, g := range []struct {
		arrow string
		cs    []typeChange
	}{{"↑", l.Higher}, {"↓", l.Lower}} {
		for _, c := range g.cs {
			n := c.Name
			if n == "" {
				n = tr(lang, "No type", "无类型")
			}
			if c.Usual <= 0 {
				types = append(types, "    "+g.arrow+" "+n+tr(lang, " (new)", "（新）"))
			} else {
				types = append(types, fmt.Sprintf("    %s %s %+.0f%%", g.arrow, n, math.Round((c.Total-c.Usual)/c.Usual*100)))
			}
		}
	}
	if len(types) > 0 {
		sections = append(sections, section(byType, types...))
	}

	return strings.Join(sections, "\n\n")
}

// The model's instructions for its paragraph, in the order it reads them:
// who it writes for, the report (suggestKinds), its figures, what to write
// and how to find out (suggestKinds), then how to write: the numbers, the
// voice and the output.
const (
	suggestIntro = `You write a short paragraph that goes under a spending report from Paylist, a personal spending tracker. The user reads the report in a chat app on their phone, and your paragraph comes right after it, under "✨ AI suggestion": what stood out and why, and what to do about it, in a few plain sentences.`

	suggestFigures = `# The figures

The user's message is the report's figures as JSON:

- "note" is the report as the user sees it; "from" and "to" are the period's dates, and "today" is today's.
- "spent" is the period's total, and "usual" a usual one, which leaves out what was far off the rest: for a day, the average of the days before, each counting for at most 3 times the median day with spending; for a week or a month, the median of those before. "average" is their plain average: well above the usual, one or more of them were far above the rest (a holiday, a big purchase, a bill every few months), which list_entries can show.
- "month_so_far", "month_so_far_usually" and "month_so_far_average", when there, are the same for the month so far.
- "spent_by_type" is the period's spending by type, and the types_higher_than_usual and types_lower_than_usual lists are the types well above or below their usual.
- Amounts are in the ledger's currency; a negative one is money back, such as a refund.`

	suggestTools = `The tools only read the ledger; without "ledger" they use the report's.`

	suggestStyle = `# Numbers

The report above already has the figures, and a paragraph full of amounts is hard to read on a phone.

- Keep the numbers the point needs, such as a purchase that stood out or what's left per day, and leave out the rest: as a guide, no more than one in a sentence, and three or four in the whole paragraph.
- Don't restate the report's totals or percentages, and give no dates when "yesterday" or "last week" will do. Where words say enough, use them instead of a figure: "most of it went on dinners out", "a little over".
- Round amounts to whole units ("about ¥300", "300 元左右"), never cents.
- Write every number in Arabic digits, never in words, in English and Chinese alike: "¥300", "3 times", "2 weeks", "300 元", "3 次", "2 倍", not "three times", "三百元", "三次" or "两倍".
- Use only what the figures and the tools show, and never make up a number.

# Voice

- Sound like a friend who is good with money texting the user, not like an assistant writing a summary: plain and kind, no judgment, no exclamation marks. Short sentences in everyday words.
- Start with the point, with no opening that restates the report, and stop when you've said it, with no closing summary, encouragement or reminder.
- Leave out what was ordinary, and give nothing generic, such as "make a budget" or "track your spending".
- Keep the user's names for types and entries exactly as they are, whatever language they're in.
- Avoid what makes writing sound machine-made. In English: "it's worth noting", "overall", "additionally", "moreover", "keep an eye on", "consider", "aim to", "great job", "this suggests", "helps you", "not just … but", three things in a row for rhythm, and dashes. In Chinese: 值得注意的是、总体来看、整体而言、综上、此外、同时、首先/其次/最后、建议您、可以考虑、不妨、适当、合理规划、理性消费、养成良好的消费习惯、继续保持、有助于、不仅……还……, strings of four-character phrases, and dashes; say 你, not 您, and write the way people talk.

# Output

Your last message is the paragraph and nothing else: plain text, no greeting, no heading, no list, no markdown, no emoji. Write in %s.`
)

// suggestKind is, for a kind of report, what it covers, what to write about
// it and how to find that out.
type suggestKind struct{ report, write, find string }

// thisMonth is what "this_month" is, in the reports sent while a month runs.
const thisMonth = `"this_month" is how the month is going, up to yesterday: what it has spent, what it usually has by now and in all, where it ends if the rest goes as usual, and what is left to end it at its usual, over the days left. When "left_to_end_at_usual" is below zero, the month is already past its usual.`

var suggestKinds = map[string]suggestKind{
	store.ReportDaily: {
		report: `A daily report: what was spent yesterday, against a usual day (from the 28 days before it); then the month so far, against what the months before had spent by the same day. Its types are the month so far's against their usual by then (types_higher_than_usual_this_month_so_far and types_lower_than_usual_this_month_so_far), as a single day is too little to judge a type by.

` + thisMonth,
		write: `One paragraph, about 40 to 80 words (a guide, not a limit). A day is noisy, as one dinner out can double it, so read yesterday together with the month so far:

1. What stands out: yesterday, if it was far from a usual day, and what it went on; and the type pulling the month furthest from its usual, in money, and what is behind it (one large purchase, a run of small ones, something new).
2. Where the month is heading, from "this_month": when it is running above its usual, say how far over in words ("a little over", "well over"), and about how much a day is left to end at its usual; when it is already past its usual, say so plainly and suggest keeping the rest of it light, rather than a sum to stay under. Then one concrete step for today and the rest of the month, tied to what you found, such as a type to go easy on or a purchase to put off. If the month is on track, say so in a few words.`,
		find: `list_entries with yesterday's date shows what was bought; with a type and the month's dates so far, what is driving the month. One or two calls are usually enough; then write.`,
	},
	store.ReportWeekly: {
		report: `A weekly report, sent on Monday: what was spent last week (Monday to Sunday), overall and by type, against a usual week (from up to 8 weeks before). Types that come and go, such as rent paid once a month, are left out of the types compared.

A week is also part of a month, and a few heavy weeks can push the month over its usual even when no single week looks alarming. ` + thisMonth,
		write: `One paragraph, about 60 to 120 words (a guide, not a limit):

1. What was unusual last week, and why: the one or two types that moved most in money, and what is behind each (one large purchase, a run of small ones, something new, or something that usually happens and didn't). Note a pattern within the week when there is one, such as most of it at the weekend or the same place again and again.
2. Where the month is heading: when it is running above its usual, as several heavy weeks can make it, say how far over in words ("a little over", "well over"), and about how much a week or a day is left to end at its usual; when it is already past its usual, say so plainly and suggest keeping the rest of it light, rather than a sum to stay under. When it is on track or below, say so in a few words.
3. One or two concrete steps for this week and the rest of the month that would keep spending at or below its usual: tied to what you found, such as holding a type to about its usual amount or putting off a purchase like the one that stood out. If last week was below usual, say what to keep doing.`,
		find: `list_entries with last week's dates, and a type, shows the entries behind a change; the same for the weeks before tells a one-off from a trend, and with the month's dates so far, which types are pushing the month up. Two or three calls are usually enough; then write.`,
	},
	store.ReportMonthly: {
		report: `A monthly report, sent on the 1st: what was spent last month, overall and by type, against a usual month (from up to 6 months before). Types spent in fewer than half of those months, such as a bill paid every few months, are left out of the types compared.

"this_year" sets the month in its year: what the year has spent from January up to last month, against last year's same months (last_year_same_months, when there were any); its average month, over the months since the first with spending (months_with_spending); where last month ranks among them by spending (last_month_rank, 1 the most); and the types well above or below last year's same months.`,
		write: `One paragraph, about 80 to 150 words (a guide, not a limit). A month is long enough to show habits:

1. What was unusual last month, and why: the types that moved most in money, and what is behind each (one large purchase, a run of small ones, something new, a regular cost that grew, or something that usually happens and didn't). Say whether each is a one-off or part of a trend over the months before.
2. Where the year stands, in a sentence or two: whether it is running above or below last year, and the types behind that; whether last month was one of its heaviest or lightest; and whether last month's change carries on a trend through the year. Leave it out when the year has only begun.
3. A short plan for this month, one to three concrete steps that would keep its spending at or below a usual month, and the year on course: tied to what you found, such as a type to hold to about its usual amount, a regular cost to look at again, or a purchase to put off. If last month was below usual, say what made it so and how to keep it.`,
		find: `get_stats for last month shows each type month by month (type_monthly), to tell a trend from a one-off, and the year month by month against the last (year); list_entries with a type and last month's dates shows the entries behind a change. Three or four calls are usually enough; then write.`,
	},
}

// suggestPrompt is the model's instructions for a kind of report, in lang.
func suggestPrompt(period, lang string) string {
	k := suggestKinds[period]
	return strings.Join([]string{
		suggestIntro,
		"# The report\n\n" + k.report,
		suggestFigures,
		"# What to write\n\n" + k.write,
		"# How to find out\n\n" + k.find + " " + suggestTools,
		fmt.Sprintf(suggestStyle, tr(lang, "English", "Simplified Chinese")),
	}, "\n\n")
}

// suggest has the user's AI model suggest what to do about a ledger's
// report, looking into the ledger with the MCP tools that read it; "" when
// they have no model (or only the demo one), and an error when it fails. A
// step that fails on the provider's side is tried again (retrying).
func (s *Server) suggest(ctx context.Context, u *store.User, l *store.Ledger, rep *report, lang string) (string, error) {
	client, cfg, err := s.providerClientFor(ctx, u.ID, "")
	if err != nil || cfg.Kind == "fake" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, reportTime)
	defer cancel()
	session, closeSession, err := s.mcpSession(ctx, u, l, true)
	if err != nil {
		return "", fmt.Errorf("no tools for the suggestion: %w", err)
	}
	defer closeSession()
	f := reportFacts(rep)
	f["note"] = rep.Text
	f["today"] = time.Now().Format("2006-01-02")
	facts, _ := json.Marshal(f)
	system := suggestPrompt(rep.Period, lang)
	client = retrying{client, s.opts.Logger.With("user", u.ID)}
	history, err := agent.Run(ctx, client, session, system, []provider.Message{{Role: "user", Text: string(facts)}}, func(agent.Event) error { return nil }, nil)
	if err != nil {
		return "", err
	}
	// The answer: the model's last message, when it ended with words.
	last := history[len(history)-1]
	text := strings.Join(strings.Fields(last.Text), " ")
	if last.Role != "assistant" || len(last.ToolCalls) > 0 || text == "" {
		return "", errNoSuggestion
	}
	// Its length is the model's to judge; this only stops a runaway.
	return cut(text, 4000), nil
}

var errNoSuggestion = errors.New("the model ended without writing the suggestion")

// retrying is a model client that tries a step again, after each of
// retryWaits, when the provider can't be reached, fails on its side or
// limits requests: a report goes out unattended, and a passing outage
// shouldn't cost it its suggestion.
type retrying struct {
	provider.Client
	log *slog.Logger
}

func (c retrying) Step(ctx context.Context, system string, history []provider.Message, tools []provider.Tool, onText func(string) error) (provider.Message, provider.Stop, error) {
	for i := 0; ; i++ {
		msg, stop, err := c.Client.Step(ctx, system, history, tools, onText)
		var pe *provider.Error
		if err == nil || i == len(retryWaits) || !errors.As(err, &pe) || (pe.Status != http.StatusBadGateway && pe.Status != http.StatusTooManyRequests) {
			return msg, stop, err
		}
		c.log.Info("report: the model failed; trying again", "in", retryWaits[i], "err", err)
		select {
		case <-ctx.Done():
			return msg, stop, err
		case <-time.After(retryWaits[i]):
		}
	}
}

// suggestFailure says in a report why it has no suggestion.
func suggestFailure(lang string, err error) string {
	var pe *provider.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return tr(lang, "No suggestion this time: your AI model took too long to answer.", "这次没有建议：AI 模型太久没有回应。")
	case errors.As(err, &pe) && pe.Status == http.StatusBadGateway:
		return tr(lang, "No suggestion this time: your AI provider couldn't be reached or is having trouble, and may be down.", "这次没有建议：连不上 AI 服务商，或它出了问题，可能暂时宕机了。")
	case errors.As(err, &pe) && pe.Status == http.StatusTooManyRequests:
		return tr(lang, "No suggestion this time: your AI provider is limiting requests.", "这次没有建议：AI 服务商限制了请求次数。")
	case errors.As(err, &pe) && pe.Status == http.StatusUnauthorized:
		return tr(lang, "No suggestion this time: your AI provider turned down the API key. Check it in Paylist's Settings.", "这次没有建议：AI 服务商拒绝了 API 密钥，请到 Paylist 的设置里检查。")
	case errors.As(err, &pe) && pe.Status == http.StatusBadRequest:
		return tr(lang, "No suggestion this time: your AI model's settings didn't work. Check them in Paylist's Settings.", "这次没有建议：AI 模型的设置有问题，请到 Paylist 的设置里检查。")
	}
	return tr(lang, "No suggestion this time: your AI model ran into an error.", "这次没有建议：AI 模型出错了。")
}

// reportFacts are the figures the model writes from, amounts written out.
func reportFacts(rep *report) map[string]any {
	l := rep.Figures
	m := func(v float64) string { return money(v, l.Currency) }
	f := map[string]any{"report": rep.Period, "ledger": rep.Ledger, "from": rep.From, "to": rep.To, "spent": m(l.Total), "entries": l.Count}
	if l.Usual != nil {
		f["usual"] = m(*l.Usual)
		f["against_usual"] = verdict("en", l.Total, *l.Usual)
	}
	if l.Average != nil {
		f["average"] = m(*l.Average)
	}
	if l.MonthToDate != nil {
		f["month_so_far"] = m(*l.MonthToDate)
		if l.UsualMonthToDate != nil {
			f["month_so_far_usually"] = m(*l.UsualMonthToDate)
		}
		if l.AverageMonthToDate != nil {
			f["month_so_far_average"] = m(*l.AverageMonthToDate)
		}
	}
	changes := func(cs []typeChange) []map[string]string {
		out := []map[string]string{}
		for _, c := range cs {
			ch := map[string]string{"type": c.Name, "spent": m(c.Total), "usually": m(c.Usual)}
			if c.Name == "" {
				ch["type"] = "(no type)"
			}
			if c.Usual <= 0 {
				ch["usually"] = "nothing (new)"
			}
			out = append(out, ch)
		}
		return out
	}
	key := ""
	if rep.Period == store.ReportDaily {
		key = "_this_month_so_far"
	}
	f["types_higher_than_usual"+key] = changes(l.Higher)
	f["types_lower_than_usual"+key] = changes(l.Lower)
	spent := []map[string]string{}
	for _, g := range l.ByType {
		n := g.Name
		if n == "" {
			n = "(no type)"
		}
		spent = append(spent, map[string]string{"type": n, "spent": m(g.Total)})
	}
	f["spent_by_type"] = spent
	if y := l.Year; y != nil && y.Months > 0 {
		through, _ := store.ParseMonth(y.Through)
		year := map[string]any{
			"year":                        y.Year,
			"months":                      "January to " + through.Format("January"),
			"spent_so_far":                m(y.SoFar),
			"average_month":               m(y.Average),
			"months_with_spending":        y.Months,
			"last_month_rank":             y.Rank,
			"types_higher_than_last_year": changes(y.Higher),
			"types_lower_than_last_year":  changes(y.Lower),
		}
		if y.LastYear > 0 {
			year["last_year_same_months"] = m(y.LastYear)
		}
		f["this_year"] = year
	}
	if p := l.Month; p != nil {
		f["this_month"] = map[string]any{
			"month":                     p.Month,
			"spent_so_far":              m(p.SoFar),
			"usual_by_now":              m(p.UsualByNow),
			"usual_whole_month":         m(p.UsualMonth),
			"if_the_rest_goes_as_usual": m(p.Estimate),
			"left_to_end_at_usual":      m(p.LeftAtUsual),
			"days_left_including_today": p.DaysLeft,
		}
	}
	return f
}

var currencySymbols = map[string]string{
	"CNY": "¥", "JPY": "¥", "USD": "$", "EUR": "€", "GBP": "£", "HKD": "HK$", "TWD": "NT$", "KRW": "₩",
	"INR": "₹", "AUD": "A$", "CAD": "CA$", "SGD": "S$", "NZD": "NZ$", "MOP": "MOP$", "THB": "฿", "VND": "₫",
}

// money writes an amount with its currency: ¥1,234.50, -$3.00, CHF 12.00.
func money(v float64, cur string) string {
	decimals := 2
	if cur == "JPY" || cur == "KRW" || cur == "VND" {
		decimals = 0
	}
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	s := strconv.FormatFloat(v, 'f', decimals, 64)
	whole, frac, _ := strings.Cut(s, ".")
	var g strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			g.WriteByte(',')
		}
		g.WriteRune(c)
	}
	n := g.String()
	if frac != "" {
		n += "." + frac
	}
	if sym, ok := currencySymbols[cur]; ok {
		return sign + sym + n
	}
	return sign + cur + " " + n
}
