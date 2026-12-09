package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"
)

// Stats summarise one month of spending, and the months before it.
type Stats struct {
	Month     string  `json:"month"` // YYYY-MM
	Total     float64 `json:"total"`
	Count     int     `json:"count"`
	PrevTotal float64 `json:"prev_total"` // the whole month before
	// Month over month, like for like: in the current month, this month up to
	// today against the month before up to the same day (or its last day, when
	// it is shorter); for any other month, the two whole months.
	ToDate     float64      `json:"to_date"`      // this month, up to CompareDay
	PrevToDate float64      `json:"prev_to_date"` // the month before, up to the same day
	CompareDay int          `json:"compare_day"`  // the day of the month compared up to; 0 for whole months
	DailyAvg   float64      `json:"daily_avg"`    // over the days so far in the current month, all days otherwise
	Days       []DayTotal   `json:"days"`         // every day of the month, in order
	ByType     []GroupTotal `json:"by_type"`      // largest first; "" is entries without a type
	ByCard     []GroupTotal `json:"by_card"`
	Monthly    []MonthTotal `json:"monthly"` // the last N months up to Month, oldest first
	// Each type over the same months as Monthly.
	TypeMonthly []TypeSeries `json:"type_monthly"`
	// What's usual: the median month of the AvgMonths months before Month
	// (up to UsualMonths, from the first with entries), each counted up to
	// CompareDay like ToDate (whole months for a past month), for all
	// spending and for each type (a month without it counting as 0). The
	// median, so that a month or two far off the others doesn't move it:
	// against it, ToDate and ByTypeToDate show what's running above or below
	// the usual. Beside it, the same months' average, which they do lift: far
	// above the usual, some months were far above the rest. In TypeUsual and
	// TypeAvg, Months is how many of the months a type was spent in: in fewer
	// than half (a bill paid every few months), its usual is 0, and its
	// spending comes and goes.
	AvgMonths   int          `json:"avg_months"`
	UsualToDate float64      `json:"usual_to_date"`
	TypeUsual   []GroupTotal `json:"type_usual"`
	AvgToDate   float64      `json:"avg_to_date"`
	TypeAvg     []GroupTotal `json:"type_avg"`
	// The usual month day by day: for each day of Month, the median of those
	// months' spending from their first day up to that day (a shorter month's
	// whole, past its last), so UsualDays[CompareDay-1] is UsualToDate. Empty
	// without such months.
	UsualDays []float64 `json:"usual_days"`
	// Each of those months' total, newest first: what the usual is the median of.
	UsualTotals []float64 `json:"-"`
	// ByType counted like ToDate: up to CompareDay, or the whole month.
	ByTypeToDate []GroupTotal `json:"by_type_to_date"`
	Year         YearStats    `json:"year"` // the year Month is in
}

// UsualMonths is how many months before a month make up its usual.
const UsualMonths = 6

// TypeSeries is one type's totals, month by month.
type TypeSeries struct {
	Name   string    `json:"name"`
	Color  string    `json:"color"`
	Totals []float64 `json:"totals"`
}

// YearStats summarise a year, and compare it with the year before: in the
// current year, up to today against the same day a year earlier; for any
// other year, the two whole years.
type YearStats struct {
	Year        int          `json:"year"`
	Total       float64      `json:"total"`
	Count       int          `json:"count"`
	ToDate      float64      `json:"to_date"`
	PrevToDate  float64      `json:"prev_to_date"`
	CompareDate string       `json:"compare_date"` // the day compared up to (YYYY-MM-DD in this year), "" for whole years
	Months      []MonthTotal `json:"months"`       // January to December
	PrevMonths  []MonthTotal `json:"prev_months"`  // of the year before
	ByType      []GroupTotal `json:"by_type"`
}

type DayTotal struct {
	Date  string  `json:"date"`
	Total float64 `json:"total"`
	Count int     `json:"count"`
}

type GroupTotal struct {
	Name  string  `json:"name"`
	Color string  `json:"color"`
	Total float64 `json:"total"`
	Count int     `json:"count"`
	// In Stats.TypeUsual and TypeAvg only: the months it was spent in.
	Months int `json:"months,omitempty"`
}

type MonthTotal struct {
	Month string  `json:"month"`
	Total float64 `json:"total"`
	Count int     `json:"count"`
}

// GetStats computes the statistics for month (YYYY-MM) with `months` months of
// history (1–36). today decides how many days of the current month have passed.
func (s *Store) GetStats(ctx context.Context, ledgerID int64, month string, months int, today time.Time) (*Stats, error) {
	start, err := ParseMonth(month)
	if err != nil {
		return nil, err
	}
	months = min(max(months, 1), 36)
	end := start.AddDate(0, 1, -1)
	from, to := start.Format(dateLayout), end.Format(dateLayout)
	st := &Stats{Month: start.Format(monthLayout), Days: []DayTotal{}, ByType: []GroupTotal{}, ByCard: []GroupTotal{}, Monthly: []MonthTotal{}}

	// Daily totals, zero-filled.
	byDay := map[string]DayTotal{}
	var totalCents int64
	rows, err := s.db.QueryContext(ctx, `SELECT date, SUM(amount), COUNT(*) FROM entries
		WHERE ledger_id = ? AND date BETWEEN ? AND ? GROUP BY date`, ledgerID, from, to)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d DayTotal
		var cents int64
		if err := rows.Scan(&d.Date, &cents, &d.Count); err != nil {
			rows.Close()
			return nil, err
		}
		d.Total = fromCents(cents)
		totalCents += cents
		byDay[d.Date] = d
	}
	rows.Close()
	for t := start; !t.After(end); t = t.AddDate(0, 0, 1) {
		key := t.Format(dateLayout)
		d, ok := byDay[key]
		if !ok {
			d = DayTotal{Date: key}
		}
		st.Days = append(st.Days, d)
		st.Count += d.Count
	}
	st.Total = fromCents(totalCents)

	days := end.Day()
	if y, m, _ := today.Date(); y == start.Year() && m == start.Month() {
		days = today.Day()
	} else if today.Before(start) {
		days = 0
	}
	if days > 0 {
		st.DailyAvg = math.Round(float64(totalCents)/float64(days)) / 100
	}

	group := func(col, kind, from, to string) ([]GroupTotal, error) {
		rows, err := s.db.QueryContext(ctx, `SELECT e.`+col+`, COALESCE(o.color, 'gray'), SUM(e.amount), COUNT(*)
			FROM entries e LEFT JOIN options o ON o.ledger_id = e.ledger_id AND o.kind = ? AND o.name = e.`+col+`
			WHERE e.ledger_id = ? AND e.date BETWEEN ? AND ?
			GROUP BY e.`+col+` ORDER BY SUM(e.amount) DESC, e.`+col, kind, ledgerID, from, to)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []GroupTotal{}
		for rows.Next() {
			var g GroupTotal
			var cents int64
			if err := rows.Scan(&g.Name, &g.Color, &cents, &g.Count); err != nil {
				return nil, err
			}
			g.Total = fromCents(cents)
			out = append(out, g)
		}
		return out, rows.Err()
	}
	if st.ByType, err = group("type", KindType, from, to); err != nil {
		return nil, err
	}
	if st.ByCard, err = group("card", KindCard, from, to); err != nil {
		return nil, err
	}

	// Monthly totals for the last `months` months, zero-filled.
	first := start.AddDate(0, -(months - 1), 0)
	byMonth := map[string]MonthTotal{}
	rows, err = s.db.QueryContext(ctx, `SELECT substr(date, 1, 7), SUM(amount), COUNT(*) FROM entries
		WHERE ledger_id = ? AND date BETWEEN ? AND ? GROUP BY substr(date, 1, 7)`,
		ledgerID, start.AddDate(0, -months, 0).Format(dateLayout), to)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m MonthTotal
		var cents int64
		if err := rows.Scan(&m.Month, &cents, &m.Count); err != nil {
			rows.Close()
			return nil, err
		}
		m.Total = fromCents(cents)
		byMonth[m.Month] = m
	}
	rows.Close()
	for t := first; !t.After(start); t = t.AddDate(0, 1, 0) {
		key := t.Format(monthLayout)
		m, ok := byMonth[key]
		if !ok {
			m = MonthTotal{Month: key}
		}
		st.Monthly = append(st.Monthly, m)
	}
	st.PrevTotal = byMonth[start.AddDate(0, -1, 0).Format(monthLayout)].Total

	st.ToDate, st.PrevToDate = st.Total, st.PrevTotal
	if y, m, d := today.Date(); y == start.Year() && m == start.Month() && d < end.Day() {
		prevStart := start.AddDate(0, -1, 0)
		prevDay := min(d, prevStart.AddDate(0, 1, -1).Day())
		sum := func(from, to time.Time) (float64, error) {
			var cents int64
			err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount), 0) FROM entries WHERE ledger_id = ? AND date BETWEEN ? AND ?`,
				ledgerID, from.Format(dateLayout), to.Format(dateLayout)).Scan(&cents)
			return fromCents(cents), err
		}
		if st.ToDate, err = sum(start, start.AddDate(0, 0, d-1)); err != nil {
			return nil, err
		}
		if st.PrevToDate, err = sum(prevStart, prevStart.AddDate(0, 0, prevDay-1)); err != nil {
			return nil, err
		}
		st.CompareDay = d
	}

	st.ByTypeToDate = st.ByType
	if st.CompareDay > 0 {
		if st.ByTypeToDate, err = group("type", KindType, from, start.AddDate(0, 0, st.CompareDay-1).Format(dateLayout)); err != nil {
			return nil, err
		}
	}
	if st.TypeMonthly, err = s.typeMonthly(ctx, ledgerID, first, start); err != nil {
		return nil, err
	}
	if err := s.usual(ctx, ledgerID, start, st, func(from, to string) ([]GroupTotal, error) { return group("type", KindType, from, to) }); err != nil {
		return nil, err
	}

	if st.Year, err = s.yearStats(ctx, ledgerID, start.Year(), today, func(from, to string) ([]GroupTotal, error) { return group("type", KindType, from, to) }); err != nil {
		return nil, err
	}
	return st, nil
}

// usual fills in the median and the average month before start, overall and
// by type: over the UsualMonths months before it, or those since the ledger's
// first entry, each up to st.CompareDay (or its last day, when shorter) when
// that's set.
func (s *Store) usual(ctx context.Context, ledgerID int64, start time.Time, st *Stats, byType func(from, to string) ([]GroupTotal, error)) (err error) {
	st.TypeUsual, st.TypeAvg, st.UsualDays = []GroupTotal{}, []GroupTotal{}, []float64{}
	var firstDate sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(date) FROM entries WHERE ledger_id = ?`, ledgerID).Scan(&firstDate); err != nil {
		return err
	}
	if !firstDate.Valid || len(firstDate.String) < 7 {
		return nil
	}
	firstMonth := firstDate.String[:7]
	var months [][]GroupTotal
	for i := 1; i <= UsualMonths; i++ {
		ms := start.AddDate(0, -i, 0)
		if ms.Format(monthLayout) < firstMonth {
			break
		}
		to := ms.AddDate(0, 1, -1)
		if st.CompareDay > 0 {
			to = ms.AddDate(0, 0, min(st.CompareDay, to.Day())-1)
		}
		groups, err := byType(ms.Format(dateLayout), to.Format(dateLayout))
		if err != nil {
			return err
		}
		months = append(months, groups)
	}
	n := len(months)
	if n == 0 {
		return nil
	}
	// Each type's total and count month by month, newest first; 0 in a month without it.
	type series struct {
		g              GroupTotal
		totals, counts []float64
	}
	types := map[string]*series{}
	var order []string
	st.UsualTotals = make([]float64, n)
	for i, groups := range months {
		for _, g := range groups {
			ts, ok := types[g.Name]
			if !ok {
				ts = &series{g: GroupTotal{Name: g.Name, Color: g.Color}, totals: make([]float64, n), counts: make([]float64, n)}
				types[g.Name] = ts
				order = append(order, g.Name)
			}
			ts.totals[i] += g.Total
			ts.counts[i] += float64(g.Count)
			st.UsualTotals[i] += g.Total
		}
	}
	for i, v := range st.UsualTotals {
		st.UsualTotals[i] = math.Round(v*100) / 100
	}
	st.AvgMonths = n
	st.UsualToDate = Median(st.UsualTotals)
	if st.UsualDays, err = s.usualDays(ctx, ledgerID, start, n); err != nil {
		return err
	}
	st.AvgToDate = mean(st.UsualTotals)
	for _, name := range order {
		ts := types[name]
		usual, avg := ts.g, ts.g
		for _, c := range ts.counts {
			if c > 0 {
				usual.Months++
			}
		}
		avg.Months = usual.Months
		usual.Total, usual.Count = Median(ts.totals), int(math.Round(Median(ts.counts)))
		avg.Total, avg.Count = mean(ts.totals), int(math.Round(mean(ts.counts)))
		st.TypeUsual = append(st.TypeUsual, usual)
		st.TypeAvg = append(st.TypeAvg, avg)
	}
	for _, gs := range [][]GroupTotal{st.TypeUsual, st.TypeAvg} {
		sort.SliceStable(gs, func(i, j int) bool { return gs[i].Total > gs[j].Total })
	}
	return nil
}

// mean is the values' average, to the cent.
func mean(values []float64) float64 {
	var sum float64
	for _, v := range values {
		sum += v
	}
	return math.Round(sum/float64(max(len(values), 1))*100) / 100
}

// DayTotals are the totals of the days from from to to, in order, 0 for a
// day without entries.
func (s *Store) DayTotals(ctx context.Context, ledgerID int64, from, to time.Time) ([]float64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT date, SUM(amount) FROM entries
		WHERE ledger_id = ? AND date BETWEEN ? AND ? GROUP BY date`, ledgerID, from.Format(dateLayout), to.Format(dateLayout))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byDay := map[string]float64{}
	for rows.Next() {
		var date string
		var cents int64
		if err := rows.Scan(&date, &cents); err != nil {
			return nil, err
		}
		byDay[date] = fromCents(cents)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []float64
	for t := from; !t.After(to); t = t.AddDate(0, 0, 1) {
		out = append(out, byDay[t.Format(dateLayout)])
	}
	return out, nil
}

// CappedMean is the values' average, each counting for at most times the
// median of those that aren't 0 (a refund, negative, as much the other way),
// to the cent: a few far above the rest, such as a big purchase on a day,
// count as somewhat above it, and the rest as they are, however few aren't 0.
func CappedMean(values []float64, times float64) float64 {
	var sizes []float64
	for _, v := range values {
		if v != 0 {
			sizes = append(sizes, math.Abs(v))
		}
	}
	limit := Median(sizes) * times
	capped := make([]float64, len(values))
	for i, v := range values {
		capped[i] = math.Max(-limit, math.Min(v, limit))
	}
	return mean(capped)
}

// usualDays is the usual month day by day: for each day of the month that
// starts at start, the median of the n months before's spending up to that
// day (each one's whole, past its last day).
func (s *Store) usualDays(ctx context.Context, ledgerID int64, start time.Time, n int) ([]float64, error) {
	first := start.AddDate(0, -n, 0)
	rows, err := s.db.QueryContext(ctx, `SELECT date, SUM(amount) FROM entries WHERE ledger_id = ? AND date BETWEEN ? AND ? GROUP BY date`,
		ledgerID, first.Format(dateLayout), start.AddDate(0, 0, -1).Format(dateLayout))
	if err != nil {
		return nil, err
	}
	byDay := map[string]int64{}
	for rows.Next() {
		var d string
		var cents int64
		if err := rows.Scan(&d, &cents); err != nil {
			rows.Close()
			return nil, err
		}
		byDay[d] = cents
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Each month's running total, day by day, carried on past its last day.
	days := start.AddDate(0, 1, -1).Day()
	running := make([][]float64, n)
	for i := range running {
		ms := start.AddDate(0, -(i + 1), 0)
		last := ms.AddDate(0, 1, -1).Day()
		var cents int64
		running[i] = make([]float64, days)
		for d := 1; d <= days; d++ {
			if d <= last {
				cents += byDay[ms.AddDate(0, 0, d-1).Format(dateLayout)]
			}
			running[i][d-1] = fromCents(cents)
		}
	}
	out := make([]float64, days)
	col := make([]float64, n)
	for d := range out {
		for i := range running {
			col[i] = running[i][d]
		}
		out[d] = Median(col)
	}
	return out, nil
}

// Median is the middle of the values (the mean of the two middle ones, for
// an even number of them), to the cent; 0 for none.
func Median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	v := slices.Clone(values)
	slices.Sort(v)
	m := v[len(v)/2]
	if len(v)%2 == 0 {
		m = (v[len(v)/2-1] + m) / 2
	}
	return math.Round(m*100) / 100
}

// typeMonthly gives each type's total in every month from first to last,
// the types that spent most over them first.
func (s *Store) typeMonthly(ctx context.Context, ledgerID int64, first, last time.Time) ([]TypeSeries, error) {
	var months []string
	for t := first; !t.After(last); t = t.AddDate(0, 1, 0) {
		months = append(months, t.Format(monthLayout))
	}
	idx := map[string]int{}
	for i, m := range months {
		idx[m] = i
	}
	rows, err := s.db.QueryContext(ctx, `SELECT e.type, COALESCE(o.color, 'gray'), substr(e.date, 1, 7), SUM(e.amount)
		FROM entries e LEFT JOIN options o ON o.ledger_id = e.ledger_id AND o.kind = ? AND o.name = e.type
		WHERE e.ledger_id = ? AND e.date BETWEEN ? AND ?
		GROUP BY e.type, substr(e.date, 1, 7)`,
		KindType, ledgerID, first.Format(dateLayout), last.AddDate(0, 1, -1).Format(dateLayout))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byName := map[string]*TypeSeries{}
	sums := map[string]int64{}
	var order []string
	for rows.Next() {
		var name, color, month string
		var cents int64
		if err := rows.Scan(&name, &color, &month, &cents); err != nil {
			return nil, err
		}
		ts, ok := byName[name]
		if !ok {
			ts = &TypeSeries{Name: name, Color: color, Totals: make([]float64, len(months))}
			byName[name] = ts
			order = append(order, name)
		}
		ts.Totals[idx[month]] = fromCents(cents)
		sums[name] += cents
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(order, func(i, j int) bool {
		if sums[order[i]] != sums[order[j]] {
			return sums[order[i]] > sums[order[j]]
		}
		return order[i] < order[j]
	})
	out := make([]TypeSeries, 0, len(order))
	for _, n := range order {
		out = append(out, *byName[n])
	}
	return out, nil
}

// yearStats summarises a year against the one before it.
func (s *Store) yearStats(ctx context.Context, ledgerID int64, year int, today time.Time, byType func(from, to string) ([]GroupTotal, error)) (YearStats, error) {
	ys := YearStats{Year: year}
	start := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	prevStart := start.AddDate(-1, 0, 0)
	months := func(from time.Time) ([]MonthTotal, int64, int, error) {
		rows, err := s.db.QueryContext(ctx, `SELECT substr(date, 1, 7), SUM(amount), COUNT(*) FROM entries
			WHERE ledger_id = ? AND date BETWEEN ? AND ? GROUP BY substr(date, 1, 7)`,
			ledgerID, from.Format(dateLayout), from.AddDate(1, 0, -1).Format(dateLayout))
		if err != nil {
			return nil, 0, 0, err
		}
		defer rows.Close()
		got := map[string]MonthTotal{}
		var total int64
		var count int
		for rows.Next() {
			var m MonthTotal
			var cents int64
			if err := rows.Scan(&m.Month, &cents, &m.Count); err != nil {
				return nil, 0, 0, err
			}
			m.Total = fromCents(cents)
			got[m.Month] = m
			total += cents
			count += m.Count
		}
		out := make([]MonthTotal, 0, 12)
		for t := from; t.Year() == from.Year(); t = t.AddDate(0, 1, 0) {
			k := t.Format(monthLayout)
			m, ok := got[k]
			if !ok {
				m = MonthTotal{Month: k}
			}
			out = append(out, m)
		}
		return out, total, count, rows.Err()
	}
	var cents, prevCents int64
	var err error
	if ys.Months, cents, ys.Count, err = months(start); err != nil {
		return ys, err
	}
	if ys.PrevMonths, prevCents, _, err = months(prevStart); err != nil {
		return ys, err
	}
	ys.Total = fromCents(cents)
	ys.ToDate, ys.PrevToDate = ys.Total, fromCents(prevCents)
	if today.Year() == year {
		// Up to today, against the same day a year before (Feb 28 for a Feb 29).
		day := time.Date(year, today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
		prevDay := day.AddDate(-1, 0, 0)
		if prevDay.Month() != day.Month() {
			prevDay = prevDay.AddDate(0, 0, -prevDay.Day())
		}
		sum := func(from, to time.Time) (float64, error) {
			var c int64
			err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount), 0) FROM entries WHERE ledger_id = ? AND date BETWEEN ? AND ?`,
				ledgerID, from.Format(dateLayout), to.Format(dateLayout)).Scan(&c)
			return fromCents(c), err
		}
		if ys.ToDate, err = sum(start, day); err != nil {
			return ys, err
		}
		if ys.PrevToDate, err = sum(prevStart, prevDay); err != nil {
			return ys, err
		}
		ys.CompareDate = day.Format(dateLayout)
	}
	if ys.ByType, err = byType(start.Format(dateLayout), start.AddDate(1, 0, -1).Format(dateLayout)); err != nil {
		return ys, err
	}
	return ys, nil
}

// AllMonths lists every month up to upTo (YYYY-MM) that has entries, newest first.
func (s *Store) AllMonths(ctx context.Context, ledgerID int64, upTo string) ([]MonthTotal, error) {
	end, err := time.Parse(monthLayout, upTo)
	if err != nil {
		return nil, fmt.Errorf("the month %q must be written YYYY-MM", upTo)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT substr(date, 1, 7) AS m, SUM(amount), COUNT(*) FROM entries
		WHERE ledger_id = ? AND date < ? GROUP BY m ORDER BY m DESC`,
		ledgerID, end.AddDate(0, 1, 0).Format(dateLayout))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MonthTotal{}
	for rows.Next() {
		var m MonthTotal
		var cents int64
		if err := rows.Scan(&m.Month, &cents, &m.Count); err != nil {
			return nil, err
		}
		m.Total = fromCents(cents)
		out = append(out, m)
	}
	return out, rows.Err()
}
