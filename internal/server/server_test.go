package server

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xavier-niu/paylist/internal/fx"
	"github.com/xavier-niu/paylist/internal/store"
)

const testPassword = "correct horse"

func init() { store.FastHashesForTests() }

type env struct {
	srv *httptest.Server
	st  *store.Store
}

func newEnv(t *testing.T) *env { return newEnvWith(t, nil) }

// newEnvWith is newEnv with its options changed first.
func newEnvWith(t *testing.T, change func(*Options)) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"), bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	static := fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><title>Paylist</title><meta property="og:image" content="./og.png">`)}}
	// A stand-in for the exchange rate services, so tests stay off the network.
	rates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/f/2026-11-20" && r.URL.Query().Get("base") == "USD" {
			w.Write([]byte(`{"date":"2026-11-20","rates":{"CNY":6.6777}}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(rates.Close)
	fxr := fx.New()
	fxr.FrankfurterURL, fxr.OpenURL = rates.URL+"/f", rates.URL+"/o"
	opts := Options{Store: st, Static: static, AllowFake: true, FX: fxr, AllowPrivateURLs: allowPrivate}
	if change != nil {
		change(&opts)
	}
	srv := httptest.NewServer(New(opts).Handler())
	t.Cleanup(srv.Close)
	return &env{srv, st}
}

// signIn creates an account, signs in with its own cookie jar, and selects the demo model.
func (e *env) signIn(t *testing.T, email string) *http.Client {
	t.Helper()
	if _, err := e.st.CreateUser(t.Context(), email, "", testPassword, false); err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	if code := status(t, e.do(t, c, "POST", "/api/auth/login", map[string]string{"email": email, "password": testPassword})); code != 200 {
		t.Fatalf("login: %d", code)
	}
	if code := status(t, e.do(t, c, "PUT", "/api/me/model", map[string]string{"preset": "fake", "kind": "fake"})); code != 200 {
		t.Fatalf("model: %d", code)
	}
	return c
}

func (e *env) do(t *testing.T, c *http.Client, method, path string, body any) *http.Response {
	t.Helper()
	var r io.Reader
	if body != nil {
		buf, _ := json.Marshal(body)
		r = bytes.NewReader(buf)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// doIn is do on a ledger (the X-Paylist-Ledger header).
func (e *env) doIn(t *testing.T, c *http.Client, ledger int64, method, path string, body any) *http.Response {
	t.Helper()
	var r io.Reader
	if body != nil {
		buf, _ := json.Marshal(body)
		r = bytes.NewReader(buf)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Paylist-Ledger", itoa(ledger))
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func status(t *testing.T, resp *http.Response) int {
	t.Helper()
	resp.Body.Close()
	return resp.StatusCode
}

func decodeJSON[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	defer resp.Body.Close()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return v
}

func readEvents(t *testing.T, resp *http.Response) []map[string]any {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	var out []map[string]any
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		var ev map[string]any
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("bad ndjson line %q: %v", sc.Text(), err)
		}
		out = append(out, ev)
	}
	return out
}

type entriesPage struct {
	Month   string        `json:"month"`
	Entries []store.Entry `json:"entries"`
}

func TestTableAPI(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "a@example.com")

	if code := status(t, e.do(t, &http.Client{}, "GET", "/api/entries", nil)); code != 401 {
		t.Errorf("signed out: %d", code)
	}
	created := decodeJSON[store.Entry](t, e.do(t, c, "POST", "/api/entries",
		map[string]any{"name": "Lunch", "type": "Food", "amount": 23.5, "date": "2026-11-03", "card": "Visa"}))
	if created.ID == 0 || created.Card != "Visa" {
		t.Fatalf("created: %+v", created)
	}
	if code := status(t, e.do(t, c, "POST", "/api/entries", map[string]any{"name": "", "amount": 1, "date": "2026-11-03"})); code != 400 {
		t.Errorf("nameless entry: %d", code)
	}
	upd := decodeJSON[store.Entry](t, e.do(t, c, "PUT", "/api/entries/"+itoa(created.ID), map[string]any{"amount": 30}))
	if upd.Amount != 30 || upd.Name != "Lunch" {
		t.Errorf("updated: %+v", upd)
	}
	page := decodeJSON[entriesPage](t, e.do(t, c, "GET", "/api/entries?month=2026-11", nil))
	if len(page.Entries) != 1 || page.Month != "2026-11" {
		t.Errorf("November: %+v", page)
	}
	if got := decodeJSON[entriesPage](t, e.do(t, c, "GET", "/api/entries?month=2026-10", nil)); len(got.Entries) != 0 {
		t.Errorf("October: %+v", got)
	}
	opts := decodeJSON[store.Options](t, e.do(t, c, "GET", "/api/options", nil))
	if len(opts.Cards) != 2 {
		t.Errorf("cards: %+v", opts.Cards)
	}
	stats := decodeJSON[store.Stats](t, e.do(t, c, "GET", "/api/stats?month=2026-11&months=6", nil))
	if stats.Total != 30 || len(stats.Monthly) != 6 || len(stats.ByType) != 1 {
		t.Errorf("stats: %+v", stats)
	}
	resp := e.do(t, c, "GET", "/api/export.csv?month=2026-11", nil)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "Lunch,Food,30.00,2026-11-03,Visa") {
		t.Errorf("csv: %s", body)
	}

	// The Refund dialog: matches, then a refund by the picked id.
	if m := decodeJSON[[]store.Entry](t, e.do(t, c, "GET", "/api/refund/matches?name=LUNCH&amount=30&today=2026-11-20", nil)); len(m) != 1 || m[0].ID != created.ID {
		t.Errorf("refund matches: %+v", m)
	}
	if m := decodeJSON[[]store.Entry](t, e.do(t, c, "GET", "/api/refund/matches?name=lun&amount=30&today=2026-11-20", nil)); len(m) != 0 {
		t.Errorf("refund matches, part of the name: %+v", m)
	}
	if code := status(t, e.do(t, c, "GET", "/api/refund/matches?amount=lots", nil)); code != 400 {
		t.Errorf("refund matches, bad amount: %d", code)
	}
	gift := decodeJSON[store.RefundResult](t, e.do(t, c, "POST", "/api/refund", map[string]any{"name": "Gift card", "amount": 50, "type": "Shopping", "card": "Visa", "date": "2026-11-19", "today": "2026-11-20"}))
	if gift.Added == nil || gift.Added.Amount != -50 || gift.Added.Date != "2026-11-19" || gift.Added.Type != "Shopping" || gift.Added.Card != "Visa" {
		t.Errorf("refund, added: %+v", gift)
	}
	if code := status(t, e.do(t, c, "POST", "/api/refund", map[string]any{"id": gift.Added.ID})); code != 400 {
		t.Errorf("refunding a refund: %d", code)
	}
	if got := decodeJSON[store.RefundResult](t, e.do(t, c, "POST", "/api/refund", map[string]any{"name": "Gift card", "amount": -50, "today": "2026-11-20"})); got.Added == nil {
		t.Errorf("a refund never matches a refund: %+v", got)
	}
	// The Refund form's suggestions take in refunds added on their own; the New entry form's don't.
	if sg := decodeJSON[[]store.Suggestion](t, e.do(t, c, "GET", "/api/entries/suggest?q=gift", nil)); len(sg) != 0 {
		t.Errorf("suggest, a refund: %+v", sg)
	}
	if sg := decodeJSON[[]store.Suggestion](t, e.do(t, c, "GET", "/api/entries/suggest?q=gift&refunds=1", nil)); len(sg) != 1 || sg[0].Amount != -50 || sg[0].Uses != 2 {
		t.Errorf("suggest, refunds: %+v", sg)
	}
	e.do(t, c, "POST", "/api/entries/delete", map[string]any{"ids": []int64{gift.Added.ID}}).Body.Close()

	// The New entry form's suggestions: this account's names only.
	if sg := decodeJSON[[]store.Suggestion](t, e.do(t, c, "GET", "/api/entries/suggest?q=lun", nil)); len(sg) != 1 || sg[0].Name != "Lunch" || sg[0].Amount != 30 || sg[0].Card != "Visa" {
		t.Errorf("suggest: %+v", sg)
	}

	// Another account can't see or change it.
	other := e.signIn(t, "b@example.com")
	if sg := decodeJSON[[]store.Suggestion](t, e.do(t, other, "GET", "/api/entries/suggest?q=lun", nil)); len(sg) != 0 {
		t.Errorf("other's suggestions: %+v", sg)
	}
	if code := status(t, e.do(t, other, "PUT", "/api/entries/"+itoa(created.ID), map[string]any{"amount": 1})); code != 404 {
		t.Errorf("other's update: %d", code)
	}
	if got := decodeJSON[map[string]int](t, e.do(t, c, "POST", "/api/entries/delete", map[string]any{"ids": []int64{created.ID}})); got["deleted"] != 1 {
		t.Errorf("delete: %v", got)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// bearer adds an agent token to every request, as an MCP client configured
// with an Authorization header does.
type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func callTool[T any](t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (out T, failed string) {
	t.Helper()
	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		var msg []string
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				msg = append(msg, tc.Text)
			}
		}
		return out, strings.Join(msg, " ")
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v in %s", name, err, raw)
	}
	return out, ""
}

func TestMCP(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "mcp@example.com")
	created := decodeJSON[struct {
		Token    string `json:"token"`
		Endpoint string `json:"endpoint"`
	}](t, e.do(t, c, "POST", "/api/me/tokens", map[string]string{"name": "Claude Code"}))
	if !strings.HasPrefix(created.Token, "plt_") || created.Endpoint != e.srv.URL+"/mcp" {
		t.Fatalf("token: %+v", created)
	}

	// No token, or a wrong one: 401.
	for _, tok := range []string{"", "plt_nope"} {
		req, _ := http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, _ := http.DefaultClient.Do(req)
		if resp.StatusCode != 401 {
			t.Errorf("token %q: %d", tok, resp.StatusCode)
		}
		resp.Body.Close()
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil)
	s, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: e.srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(created.Token)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tools, err := s.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 22 {
		t.Fatalf("tools: %v %v", tools, err)
	}

	month := time.Now().Format("2006-01")
	added, msg := callTool[mcpAddOut](t, s, "add_entries", map[string]any{"entries": []any{
		map[string]any{"name": "Coffee", "amount": 4.5, "type": "food", "card": "Amex"},
		map[string]any{"name": "Book", "amount": 30, "date": month + "-01", "type": "Shopping"},
	}})
	if msg != "" || len(added.Added) != 2 || added.Added[0].Type != "Food" || added.Added[0].Date != time.Now().Format("2006-01-02") {
		t.Fatalf("add: %+v %s", added, msg)
	}
	if _, msg := callTool[mcpAddOut](t, s, "add_entries", map[string]any{"entries": []any{map[string]any{"name": "x", "amount": 1, "date": "soon"}}}); msg == "" {
		t.Error("a bad date was accepted")
	}
	list, _ := callTool[mcpListOut](t, s, "list_entries", map[string]any{})
	if list.Count != 2 || list.Total != 34.5 {
		t.Errorf("list: %+v", list)
	}
	upd, msg := callTool[store.Entry](t, s, "update_entry", map[string]any{"id": added.Added[1].ID, "card": "Amex"})
	if msg != "" || upd.Card != "Amex" || upd.Amount != 30 {
		t.Errorf("update: %+v %s", upd, msg)
	}
	if _, msg := callTool[mcpOptionOut](t, s, "manage_option", map[string]any{"kind": "card", "action": "rename", "name": "amex", "new_name": "Amex Gold"}); msg != "" {
		t.Errorf("rename: %s", msg)
	}
	stats, _ := callTool[store.Stats](t, s, "get_stats", map[string]any{"months": 3})
	// Nothing before this month: no usual, and empty lists for it, not null.
	if stats.Total != 34.5 || len(stats.ByCard) != 1 || stats.ByCard[0].Name != "Amex Gold" || len(stats.Monthly) != 3 ||
		stats.AvgMonths != 0 || stats.TypeUsual == nil || stats.TypeAvg == nil || stats.UsualDays == nil {
		t.Errorf("stats: %+v", stats)
	}
	if months, _ := callTool[mcpMonthsOut](t, s, "list_months", map[string]any{}); len(months.Months) != 1 || months.Months[0].Month != month || months.Months[0].Total != 34.5 {
		t.Errorf("months: %+v", months)
	}
	if sg, _ := callTool[mcpSuggestOut](t, s, "suggest_entries", map[string]any{"query": "cof"}); len(sg.Suggestions) != 1 || sg.Suggestions[0].Type != "Food" || sg.Suggestions[0].Amount != 4.5 {
		t.Errorf("suggest: %+v", sg)
	}
	if p, _ := callTool[mcpProfileOut](t, s, "get_profile", map[string]any{}); p.Currency != "CNY" || p.Today != time.Now().Format("2006-01-02") {
		t.Errorf("profile: %+v", p)
	}

	// A refund that matches a purchase deletes it; one that doesn't is added as a negative amount.
	ref, msg := callTool[store.RefundResult](t, s, "refund", map[string]any{"name": "coffee", "amount": 4.5})
	if msg != "" || ref.Refunded == nil || ref.Refunded.ID != added.Added[0].ID {
		t.Fatalf("refund: %+v %s", ref, msg)
	}
	ref, msg = callTool[store.RefundResult](t, s, "refund", map[string]any{"name": "Concert ticket", "amount": 80})
	if msg != "" || ref.Added == nil || ref.Added.Amount != -80 {
		t.Fatalf("refund, no match: %+v %s", ref, msg)
	}
	// The refund added on its own is suggested only when refunds are asked for, as the Refund form does.
	if sg, _ := callTool[mcpSuggestOut](t, s, "suggest_entries", map[string]any{"query": "concert"}); len(sg.Suggestions) != 0 {
		t.Errorf("suggest, a refund without refunds: %+v", sg)
	}
	if sg, _ := callTool[mcpSuggestOut](t, s, "suggest_entries", map[string]any{"query": "concert", "refunds": true}); len(sg.Suggestions) != 1 || sg.Suggestions[0].Amount != -80 {
		t.Errorf("suggest, refunds: %+v", sg)
	}
	if _, msg := callTool[store.RefundResult](t, s, "refund", map[string]any{"name": "nothing like it"}); msg == "" {
		t.Error("a refund with no match and no amount was accepted")
	}

	del, _ := callTool[mcpDeleteOut](t, s, "delete_entries", map[string]any{"ids": []int64{ref.Added.ID, added.Added[1].ID}})
	if del.Deleted != 2 {
		t.Errorf("deleted %d", del.Deleted)
	}
	// Brought back as it was, then deleted again.
	if back, msg := callTool[mcpDeleteOut](t, s, "delete_entries", map[string]any{"ids": []int64{added.Added[1].ID}, "restore": true}); msg != "" || len(back.Restored) != 1 || back.Restored[0].ID != added.Added[1].ID {
		t.Errorf("restore: %s %+v", msg, back)
	}
	if h, _ := callTool[mcpHistoryOut](t, s, "get_history", map[string]any{"id": added.Added[1].ID}); len(h.Events) < 2 || h.Events[len(h.Events)-2].Action != "deleted" || h.Events[len(h.Events)-1].Action != "restored" {
		t.Errorf("history of one brought back: %+v", h.Events)
	}
	if _, msg := callTool[mcpDeleteOut](t, s, "delete_entries", map[string]any{"ids": []int64{added.Added[1].ID}, "restore": true}); msg == "" {
		t.Error("brought back one not deleted")
	}
	callTool[mcpDeleteOut](t, s, "delete_entries", map[string]any{"ids": []int64{added.Added[1].ID}})
	// Ledgers: by name, and a viewer can't change one.
	u, _ := e.st.GetUserByEmail(t.Context(), "mcp@example.com")
	if _, err := e.st.CreateLedger(t.Context(), u.ID, "Trip", "JPY"); err != nil {
		t.Fatal(err)
	}
	other, _ := e.st.CreateUser(t.Context(), "owner@example.com", "", "password1", false)
	shared, _ := e.st.CreateLedger(t.Context(), other.ID, "Family", "CNY")
	if _, err := e.st.AddLedgerMember(t.Context(), shared.ID, "mcp@example.com", "viewer"); err != nil {
		t.Fatal(err)
	}
	ls, _ := callTool[mcpLedgersOut](t, s, "list_ledgers", map[string]any{})
	if len(ls.Ledgers) != 3 {
		t.Errorf("ledgers: %+v", ls)
	}
	if out, msg := callTool[mcpAddOut](t, s, "add_entries", map[string]any{"ledger": "trip", "entries": []any{map[string]any{"name": "Ramen", "amount": 1200}}}); msg != "" || len(out.Added) != 1 {
		t.Errorf("adding to Trip: %+v %s", out, msg)
	}
	if p, _ := callTool[mcpProfileOut](t, s, "get_profile", map[string]any{"ledger": "Trip"}); p.Currency != "JPY" || p.Role != "owner" {
		t.Errorf("Trip's profile: %+v", p)
	}
	if _, msg := callTool[mcpAddOut](t, s, "add_entries", map[string]any{"ledger": "Family", "entries": []any{map[string]any{"name": "x", "amount": 1}}}); !strings.Contains(msg, "only view") {
		t.Errorf("a viewer adding: %q", msg)
	}
	if list, msg := callTool[mcpListOut](t, s, "list_entries", map[string]any{"ledger": "Family"}); msg != "" || list.Count != 0 {
		t.Errorf("a viewer reading: %+v %s", list, msg)
	}
	if _, msg := callTool[mcpListOut](t, s, "list_entries", map[string]any{"ledger": "Nope"}); !strings.Contains(msg, "no ledger") {
		t.Errorf("a ledger they don't have: %q", msg)
	}
}

func TestAgentChat(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "agent@example.com")

	events := readEvents(t, e.do(t, c, "POST", "/api/agent/chat", map[string]any{"message": "add Coffee 12.5 Food Cash"}))
	var types []string
	for _, ev := range events {
		types = append(types, ev["type"].(string))
	}
	got := strings.Join(types, " ")
	if !strings.HasPrefix(got, "chat text tool_call tool_result text") || !strings.HasSuffix(got, "done") || strings.Contains(got, "error") {
		t.Fatalf("events: %s\n%v", got, events)
	}
	chatID := events[0]["id"].(string)

	page := decodeJSON[entriesPage](t, e.do(t, c, "GET", "/api/entries", nil))
	if len(page.Entries) != 1 || page.Entries[0].Name != "Coffee" || page.Entries[0].Amount != 12.5 || page.Entries[0].Card != "Cash" {
		t.Fatalf("the agent's entry: %+v", page.Entries)
	}

	// Continue the conversation; it is saved with every step.
	events = readEvents(t, e.do(t, c, "POST", "/api/agent/chat", map[string]any{"chat_id": chatID, "message": "how much this month?"}))
	if events[0]["id"] != chatID {
		t.Errorf("continued chat: %v", events[0])
	}
	chat := decodeJSON[struct {
		Chat     store.ChatSummary `json:"chat"`
		Messages []map[string]any  `json:"messages"`
	}](t, e.do(t, c, "GET", "/api/chats/"+chatID, nil))
	if chat.Chat.Title != "add Coffee 12.5 Food Cash" || len(chat.Messages) != 8 {
		t.Errorf("saved chat: %+v", chat)
	}
	list := decodeJSON[[]store.ChatSummary](t, e.do(t, c, "GET", "/api/chats", nil))
	if len(list) != 1 {
		t.Errorf("chats: %+v", list)
	}

	// Files: the demo model says it can't read them; the turn and its files are saved, titled by the first file.
	png := base64.StdEncoding.EncodeToString([]byte("not really a png"))
	events = readEvents(t, e.do(t, c, "POST", "/api/agent/chat", map[string]any{"attachments": []any{map[string]any{"name": "receipt.png", "type": "image/png", "data": png}}}))
	var reply strings.Builder
	for _, ev := range events {
		if ev["type"] == "text" {
			reply.WriteString(ev["text"].(string))
		}
	}
	if events[0]["title"] != "receipt.png" || !strings.Contains(reply.String(), "got 1 file") {
		t.Errorf("a file: %v", events)
	}
	withFile := decodeJSON[struct {
		Messages []map[string]any `json:"messages"`
	}](t, e.do(t, c, "GET", "/api/chats/"+events[0]["id"].(string), nil))
	if att, _ := withFile.Messages[0]["attachments"].([]any); len(att) != 1 {
		t.Errorf("the saved file: %v", withFile.Messages[0])
	}
	for name, body := range map[string]map[string]any{
		"an exe":    {"message": "x", "attachments": []any{map[string]any{"name": "a.exe", "type": "application/x-msdownload", "data": png}}},
		"bad data":  {"message": "x", "attachments": []any{map[string]any{"name": "a.png", "type": "image/png", "data": "!!"}}},
		"not text":  {"message": "x", "attachments": []any{map[string]any{"name": "a.csv", "type": "text/csv", "data": base64.StdEncoding.EncodeToString([]byte{0xff, 0xfe, 0x00})}}},
		"six files": {"message": "x", "attachments": []any{map[string]any{"name": "1.png", "type": "image/png", "data": png}, map[string]any{"name": "2.png", "type": "image/png", "data": png}, map[string]any{"name": "3.png", "type": "image/png", "data": png}, map[string]any{"name": "4.png", "type": "image/png", "data": png}, map[string]any{"name": "5.png", "type": "image/png", "data": png}, map[string]any{"name": "6.png", "type": "image/png", "data": png}}},
		"nothing":   {"message": " "},
	} {
		if code := status(t, e.do(t, c, "POST", "/api/agent/chat", body)); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}

	// Without a model: a plain error, before streaming.
	other := e.signIn(t, "nomodel@example.com")
	if code := status(t, e.do(t, other, "PUT", "/api/me/model", map[string]string{"preset": "anthropic", "kind": "anthropic"})); code != 200 {
		t.Fatal(code)
	}
	if code := status(t, e.do(t, other, "POST", "/api/agent/chat", map[string]any{"message": "hi"})); code != 401 {
		t.Errorf("no key: %d", code)
	}
	if code := status(t, e.do(t, c, "DELETE", "/api/chats/"+chatID, nil)); code != 200 {
		t.Errorf("delete chat: %d", code)
	}
}

func TestPrefs(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "prefs@example.com")
	p := decodeJSON[store.Prefs](t, e.do(t, c, "PUT", "/api/me/prefs", map[string]any{}))
	if p.Currency != "CNY" || p.Theme != "system" || p.Language != "system" || p.LedgerOrder != "date-asc" || p.RenewalOrder != "date-asc" || p.PaceAgainst != "last" {
		t.Errorf("defaults: %+v", p)
	}
	// Only what's sent changes, and only to something allowed.
	p = decodeJSON[store.Prefs](t, e.do(t, c, "PUT", "/api/me/prefs", map[string]any{"ledger_order": "amount-desc", "language": "zh"}))
	if p.LedgerOrder != "amount-desc" || p.Language != "zh" || p.Currency != "CNY" {
		t.Errorf("saved: %+v", p)
	}
	p = decodeJSON[store.Prefs](t, e.do(t, c, "PUT", "/api/me/prefs", map[string]any{"ledger_order": "sideways", "currency": "usd"}))
	if p.LedgerOrder != "amount-desc" || p.Currency != "USD" {
		t.Errorf("a bad order: %+v", p)
	}
	// What Overview's chart is drawn against: the month before, or the usual.
	if p = decodeJSON[store.Prefs](t, e.do(t, c, "PUT", "/api/me/prefs", map[string]any{"pace_against": "usual"})); p.PaceAgainst != "usual" || p.LedgerOrder != "amount-desc" {
		t.Errorf("against the usual: %+v", p)
	}
	if p = decodeJSON[store.Prefs](t, e.do(t, c, "PUT", "/api/me/prefs", map[string]any{"pace_against": "next year"})); p.PaceAgainst != "usual" {
		t.Errorf("against nothing known: %+v", p)
	}
	// The Subscriptions page's sort, apart from the ledger's.
	if p = decodeJSON[store.Prefs](t, e.do(t, c, "PUT", "/api/me/prefs", map[string]any{"renewal_order": "amount-desc"})); p.RenewalOrder != "amount-desc" || p.LedgerOrder != "amount-desc" {
		t.Errorf("renewal order: %+v", p)
	}
	// The Subscriptions page's column widths: the columns known, within reason; kept as other prefs change; {} for their own again.
	if p = decodeJSON[store.Prefs](t, e.do(t, c, "PUT", "/api/me/prefs", map[string]any{"renewal_columns": map[string]int{"type": 180, "amount": 5, "card": 9000, "name": 300, "status": 100}})); len(p.RenewalColumns) != 4 || p.RenewalColumns["type"] != 180 || p.RenewalColumns["amount"] != 20 || p.RenewalColumns["card"] != 800 || p.RenewalColumns["name"] != 300 {
		t.Errorf("column widths: %+v", p.RenewalColumns)
	}
	if p = decodeJSON[store.Prefs](t, e.do(t, c, "PUT", "/api/me/prefs", map[string]any{"pace_against": "last"})); p.RenewalColumns["type"] != 180 {
		t.Errorf("widths kept: %+v", p.RenewalColumns)
	}
	if p = decodeJSON[store.Prefs](t, e.do(t, c, "PUT", "/api/me/prefs", map[string]any{"renewal_columns": map[string]int{}})); p.RenewalColumns != nil {
		t.Errorf("widths cleared: %+v", p.RenewalColumns)
	}
	if p = decodeJSON[store.Prefs](t, e.do(t, c, "PUT", "/api/me/prefs", map[string]any{"renewal_order": "sideways"})); p.RenewalOrder != "amount-desc" {
		t.Errorf("a bad renewal order: %+v", p)
	}
	// It comes back with the account.
	me := decodeJSON[struct {
		User store.User `json:"user"`
	}](t, e.do(t, c, "GET", "/api/me", nil))
	if me.User.Prefs.LedgerOrder != "amount-desc" {
		t.Errorf("me: %+v", me.User.Prefs)
	}
}

func TestLedgersAPI(t *testing.T) {
	e := newEnv(t)
	a := e.signIn(t, "ann@example.com")
	b := e.signIn(t, "ben@example.com")
	type ledgers struct {
		Ledgers []store.Ledger `json:"ledgers"`
		Current int64          `json:"current"`
	}
	mine := decodeJSON[ledgers](t, e.do(t, a, "GET", "/api/ledgers", nil))
	if len(mine.Ledgers) != 1 || mine.Current != mine.Ledgers[0].ID || mine.Ledgers[0].Role != "owner" {
		t.Fatalf("ann's ledgers: %+v", mine)
	}
	personal := mine.Current

	// A second ledger, used through the header; the first is still the default.
	home := decodeJSON[store.Ledger](t, e.do(t, a, "POST", "/api/ledgers", map[string]any{"name": "Home", "currency": "USD"}))
	if home.ID == 0 || home.Currency != "USD" {
		t.Fatalf("new ledger: %+v", home)
	}
	e.doIn(t, a, home.ID, "POST", "/api/entries", map[string]any{"name": "Sofa", "amount": 900, "date": "2026-11-02"}).Body.Close()
	if got := decodeJSON[entriesPage](t, e.doIn(t, a, home.ID, "GET", "/api/entries?month=2026-11", nil)); len(got.Entries) != 1 {
		t.Errorf("home's entries: %+v", got)
	}
	if got := decodeJSON[entriesPage](t, e.do(t, a, "GET", "/api/entries?month=2026-11", nil)); len(got.Entries) != 0 {
		t.Errorf("the default ledger's entries: %+v", got)
	}
	// Switching makes it the default.
	e.do(t, a, "PUT", "/api/me/prefs", map[string]any{"ledger_id": home.ID}).Body.Close()
	if got := decodeJSON[ledgers](t, e.do(t, a, "GET", "/api/ledgers", nil)); got.Current != home.ID {
		t.Errorf("current after switching: %+v", got)
	}

	// Ben can't see it until it's shared with him; as a viewer he can read, not write.
	if code := status(t, e.doIn(t, b, home.ID, "GET", "/api/entries", nil)); code != 404 {
		t.Errorf("an outsider: %d", code)
	}
	if code := status(t, e.do(t, b, "POST", "/api/ledgers/"+itoa(home.ID)+"/members", map[string]any{"email": "ben@example.com", "role": "editor"})); code != 404 {
		t.Errorf("an outsider sharing: %d", code)
	}
	if code := status(t, e.do(t, a, "POST", "/api/ledgers/"+itoa(home.ID)+"/members", map[string]any{"email": "nobody@example.com", "role": "viewer"})); code != 400 {
		t.Errorf("sharing with nobody: %d", code)
	}
	ben := decodeJSON[store.LedgerMember](t, e.do(t, a, "POST", "/api/ledgers/"+itoa(home.ID)+"/members", map[string]any{"email": "ben@example.com", "role": "viewer"}))
	if got := decodeJSON[entriesPage](t, e.doIn(t, b, home.ID, "GET", "/api/entries?month=2026-11", nil)); len(got.Entries) != 1 {
		t.Errorf("the viewer reads: %+v", got)
	}
	if code := status(t, e.doIn(t, b, home.ID, "POST", "/api/entries", map[string]any{"name": "x", "amount": 1, "date": "2026-11-03"})); code != 403 {
		t.Errorf("the viewer writes: %d", code)
	}
	if code := status(t, e.do(t, b, "PUT", "/api/ledgers/"+itoa(home.ID), map[string]any{"name": "Mine now"})); code != 403 {
		t.Errorf("the viewer renames: %d", code)
	}
	// Made an editor, he can write; the agent's tools follow the same rule.
	e.do(t, a, "PUT", "/api/ledgers/"+itoa(home.ID)+"/members/"+itoa(ben.UserID), map[string]any{"role": "editor"}).Body.Close()
	if code := status(t, e.doIn(t, b, home.ID, "POST", "/api/entries", map[string]any{"name": "Lamp", "amount": 40, "date": "2026-11-03"})); code != 201 {
		t.Errorf("the editor writes: %d", code)
	}
	if ms := decodeJSON[[]store.LedgerMember](t, e.do(t, b, "GET", "/api/ledgers/"+itoa(home.ID)+"/members", nil)); len(ms) != 2 || ms[0].Email != "ann@example.com" || ms[1].Role != "editor" {
		t.Errorf("members: %+v", ms)
	}
	// He leaves; she can't delete her only other ledger... but can delete this one.
	if code := status(t, e.do(t, b, "DELETE", "/api/ledgers/"+itoa(home.ID)+"/members/"+itoa(ben.UserID), nil)); code != 200 {
		t.Errorf("leaving: %d", code)
	}
	if code := status(t, e.doIn(t, b, home.ID, "GET", "/api/entries", nil)); code != 404 {
		t.Errorf("after leaving: %d", code)
	}
	if code := status(t, e.do(t, a, "DELETE", "/api/ledgers/"+itoa(home.ID), nil)); code != 200 {
		t.Errorf("deleting: %d", code)
	}
	if code := status(t, e.do(t, a, "DELETE", "/api/ledgers/"+itoa(personal), nil)); code != 400 {
		t.Errorf("deleting the last ledger: %d", code)
	}
	// The default falls back to the ledger that's left.
	if got := decodeJSON[ledgers](t, e.do(t, a, "GET", "/api/ledgers", nil)); got.Current != personal {
		t.Errorf("current after deleting: %+v", got)
	}
}

func TestFX(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "fx@example.com")
	r := decodeJSON[fx.Rate](t, e.do(t, c, "GET", "/api/fx?from=USD&to=CNY&date=2026-11-20", nil))
	if r.Rate != 6.6777 || r.Date != "2026-11-20" || r.From != "USD" || r.To != "CNY" {
		t.Fatalf("rate: %+v", r)
	}
	if same := decodeJSON[fx.Rate](t, e.do(t, c, "GET", "/api/fx?from=CNY&to=CNY", nil)); same.Rate != 1 {
		t.Fatalf("same currency: %+v", same)
	}
	for path, want := range map[string]int{
		"/api/fx?from=XYZ&to=CNY&date=2026-11-20": 404, // no source has it
		"/api/fx?from=dollar&to=CNY":              400,
		"/api/fx?from=USD&to=CNY&date=yesterday":  400,
	} {
		if code := status(t, e.do(t, c, "GET", path, nil)); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
	if code := status(t, e.do(t, &http.Client{}, "GET", "/api/fx?from=USD&to=CNY", nil)); code != 401 {
		t.Errorf("signed out: %d", code)
	}
}

func TestEntryHistoryAPI(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "hist@example.com")
	ent := decodeJSON[store.Entry](t, e.do(t, c, "POST", "/api/entries", map[string]any{"name": "Tea", "amount": 8, "date": "2026-11-24"}))
	decodeJSON[store.Entry](t, e.do(t, c, "PUT", fmt.Sprintf("/api/entries/%d", ent.ID), map[string]any{"amount": 9}))
	h := decodeJSON[[]store.EntryEvent](t, e.do(t, c, "GET", fmt.Sprintf("/api/entries/%d/history", ent.ID), nil))
	if len(h) != 2 || h[0].Action != "created" || h[0].By != "hist@example.com" || h[0].Via != "" || h[1].Action != "changed" || fmt.Sprint(h[1].Changes["amount"]) != "[8 9]" {
		t.Fatalf("history: %+v", h)
	}
	// What the agent adds says so.
	readEvents(t, e.do(t, c, "POST", "/api/agent/chat", map[string]any{"message": "add Coffee 12.5 Food Cash"}))
	page := decodeJSON[entriesPage](t, e.do(t, c, "GET", "/api/entries", nil))
	var coffee int64
	for _, x := range page.Entries {
		if x.Name == "Coffee" {
			coffee = x.ID
		}
	}
	if h := decodeJSON[[]store.EntryEvent](t, e.do(t, c, "GET", fmt.Sprintf("/api/entries/%d/history", coffee), nil)); len(h) != 1 || h[0].Via != "agent" {
		t.Errorf("agent's entry: %+v", h)
	}
	// Another ledger's entry, or none: not found.
	if code := status(t, e.do(t, c, "GET", "/api/entries/999999/history", nil)); code != 404 {
		t.Errorf("missing: %d", code)
	}
	// A refund marked new is added even though Tea matches by name and amount.
	res := decodeJSON[store.RefundResult](t, e.do(t, c, "POST", "/api/refund", map[string]any{"name": "Tea", "amount": 9, "type": "Food", "card": "Cash", "new": true, "today": "2026-11-25"}))
	if res.Added == nil || res.Added.Amount != -9 || res.Refunded != nil {
		t.Errorf("new refund: %+v", res)
	}
}

func TestNames(t *testing.T) {
	e := newEnv(t)
	if _, err := e.st.CreateUser(t.Context(), "boss@example.com", "", testPassword, true); err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	if code := status(t, e.do(t, admin, "POST", "/api/auth/login", map[string]string{"email": "boss@example.com", "password": testPassword})); code != 200 {
		t.Fatalf("login: %d", code)
	}
	e.st.CreateUser(t.Context(), "boss2@example.com", "", testPassword, false)
	// Your own name.
	if u := decodeJSON[store.User](t, e.do(t, admin, "PUT", "/api/me/name", map[string]string{"name": "Boss"})); u.Name != "Boss" {
		t.Errorf("own name: %+v", u)
	}
	other, _ := e.st.GetUserByEmail(t.Context(), "boss2@example.com")
	// Only an admin names others; a taken name is a conflict.
	if code := status(t, e.do(t, admin, "PUT", fmt.Sprintf("/api/admin/users/%d/name", other.ID), map[string]string{"name": "boss"})); code != 409 {
		t.Errorf("taken name: %d", code)
	}
	if u := decodeJSON[store.User](t, e.do(t, admin, "PUT", fmt.Sprintf("/api/admin/users/%d/name", other.ID), map[string]string{"name": "Deputy"})); u.Name != "Deputy" {
		t.Errorf("named by an admin: %+v", u)
	}
	member := e.signIn(t, "member@example.com")
	if code := status(t, e.do(t, member, "PUT", fmt.Sprintf("/api/admin/users/%d/name", other.ID), map[string]string{"name": "Nope"})); code != 403 {
		t.Errorf("a member naming others: %d", code)
	}
}

// The app's subscriptions: made, listed with a month's renewals, renewed,
// undone and deleted; and a viewer only sees them.
func TestSubscriptionsAPI(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "subsapi@example.com")
	sb := decodeJSON[store.Subscription](t, e.do(t, c, "POST", "/api/subscriptions", map[string]any{
		"name": "Gym", "amount": 200, "next_date": "2026-11-30", "today": "2026-11-24",
	}))
	if sb.ID == 0 || sb.Due || sb.Following != "2026-12-30" {
		t.Fatalf("made: %+v", sb)
	}
	if code := status(t, e.do(t, c, "POST", "/api/subscriptions", map[string]any{"name": "x"})); code != 400 {
		t.Errorf("one without an amount: %d", code)
	}
	list := decodeJSON[subscriptionList](t, e.do(t, c, "GET", "/api/subscriptions?today=2026-11-30&month=2026-11", nil))
	if list.Due != 1 || list.Monthly != 200 || list.Yearly != 2400 || list.Month == nil || len(list.Month.Renewals) != 1 || list.Month.ToCome != 200 || list.Month.Renewals[0].Status != "due" {
		t.Fatalf("list: %+v %+v", list, list.Month)
	}
	r := decodeJSON[renewed](t, e.do(t, c, "POST", fmt.Sprintf("/api/subscriptions/%d/renew", sb.ID), map[string]any{"amount": 180, "today": "2026-11-30"}))
	if r.Renewal.EntryID == nil || r.Subscription.Amount != 180 || r.Subscription.NextDate != "2026-12-30" {
		t.Fatalf("renew: %+v %+v", r.Renewal, r.Subscription)
	}
	// The twelve months up to December: November's 180 among them.
	list = decodeJSON[subscriptionList](t, e.do(t, c, "GET", "/api/subscriptions?today=2026-11-30&month=2026-12", nil))
	if ms := list.Month.Months; len(ms) != 12 || ms[0].Month != "2026-01" || ms[10].Total != 180 || ms[10].Count != 1 || ms[11].Total != 0 {
		t.Errorf("months: %+v", list.Month.Months)
	}
	rs := decodeJSON[[]store.Renewal](t, e.do(t, c, "GET", fmt.Sprintf("/api/subscriptions/%d/renewals", sb.ID), nil))
	if len(rs) != 1 || *rs[0].Amount != 180 {
		t.Errorf("renewals: %+v", rs)
	}
	// The Subscriptions page's month, and its download.
	if tb := decodeJSON[renewalTable](t, e.do(t, c, "GET", "/api/renewals?month=2026-11", nil)); len(tb.Renewals) != 1 || tb.Renewals[0].Name != "Gym" {
		t.Errorf("November's renewals: %+v", tb.Renewals)
	}
	// Put right: 170, with a note why, and from now on.
	fixed := decodeJSON[store.LedgerRenewal](t, e.do(t, c, "PUT", fmt.Sprintf("/api/subscriptions/%d/renewals/%d", sb.ID, rs[0].ID), map[string]any{"amount": 170, "note": "Promo", "from_now_on": true}))
	if *fixed.Amount != 170 || fixed.Note != "Promo" {
		t.Errorf("put right: %+v", fixed)
	}
	if got := decodeJSON[subscriptionList](t, e.do(t, c, "GET", "/api/subscriptions?today=2026-11-30", nil)); got.Subscriptions[0].Amount != 170 {
		t.Errorf("its price from now on: %+v", got.Subscriptions[0])
	}
	resp := e.do(t, c, "GET", "/api/renewals.csv?month=2026-11", nil)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "Subscription,Type,Amount,Paid on,Due,Paid with,Status") || !strings.Contains(string(body), "Gym,,170.00,2026-11-30,2026-11-30,,paid,,,Promo") {
		t.Errorf("renewals csv: %s", body)
	}
	if code := status(t, e.do(t, c, "GET", "/api/renewals.csv?month=November", nil)); code != 400 {
		t.Errorf("a month that isn't one: %d", code)
	}
	r = decodeJSON[renewed](t, e.do(t, c, "POST", fmt.Sprintf("/api/subscriptions/%d/undo", sb.ID), map[string]any{}))
	if r.Subscription.Amount != 200 || r.Subscription.NextDate != "2026-11-30" {
		t.Errorf("undo: %+v", r.Subscription)
	}
	if code := status(t, e.do(t, c, "POST", fmt.Sprintf("/api/subscriptions/%d/undo", sb.ID), map[string]any{})); code != 400 {
		t.Errorf("undo with nothing to undo: %d", code)
	}

	// A viewer sees them, and can't change them.
	v := e.signIn(t, "subsviewer@example.com")
	ls := decodeJSON[struct {
		Ledgers []store.Ledger `json:"ledgers"`
	}](t, e.do(t, c, "GET", "/api/ledgers", nil))
	lid := ls.Ledgers[0].ID
	e.do(t, c, "POST", fmt.Sprintf("/api/ledgers/%d/members", lid), map[string]string{"email": "subsviewer@example.com", "role": "viewer"})
	if code := status(t, e.do(t, v, "GET", fmt.Sprintf("/api/subscriptions?ledger=%d", lid), nil)); code != 200 {
		t.Errorf("a viewer listing: %d", code)
	}
	if code := status(t, e.do(t, v, "DELETE", fmt.Sprintf("/api/subscriptions/%d?ledger=%d", sb.ID, lid), nil)); code != 403 {
		t.Errorf("a viewer deleting: %d", code)
	}
	if code := status(t, e.do(t, c, "DELETE", fmt.Sprintf("/api/subscriptions/%d", sb.ID), nil)); code != 200 {
		t.Errorf("delete: %d", code)
	}
}

// Added by the day it started, still in its first cycle: that payment is
// recorded as paid as it's added, and its month's table lists it.
func TestSubscriptionFirstPaymentAPI(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "firstpay@example.com")
	sb := decodeJSON[store.Subscription](t, e.do(t, c, "POST", "/api/subscriptions", map[string]any{
		"name": "Cloud", "amount": 30, "started_on": "2026-11-20", "today": "2026-11-24",
	}))
	if sb.Renewals != 1 || sb.LastPaid != "2026-11-20" || sb.Paid != 30 || sb.Due || sb.NextDate != "2026-12-20" {
		t.Fatalf("made: %+v", sb)
	}
	tb := decodeJSON[renewalTable](t, e.do(t, c, "GET", "/api/renewals?month=2026-11", nil))
	if len(tb.Renewals) != 1 || tb.Renewals[0].Date != "2026-11-20" || tb.Renewals[0].EntryID == nil || tb.Renewals[0].Skipped {
		t.Errorf("November's renewals: %+v", tb.Renewals)
	}
	// Given when it renews next, nothing is recorded.
	other := decodeJSON[store.Subscription](t, e.do(t, c, "POST", "/api/subscriptions", map[string]any{
		"name": "Gym", "amount": 200, "started_on": "2026-11-20", "next_date": "2026-12-20", "today": "2026-11-24",
	}))
	if other.Renewals != 0 || other.NextDate != "2026-12-20" {
		t.Errorf("with next_date: %+v", other)
	}
}

// OpenRouter's routing is kept with the model: a sort it knows, providers
// by slug (each once); routing that says nothing, none.
func TestModelRouting(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "route@example.com")
	put := func(routing any) *http.Response {
		return e.do(t, c, "PUT", "/api/me/model", map[string]any{"preset": "openrouter", "kind": "openai", "base_url": "https://openrouter.ai/api/v1", "model": "deepseek/deepseek-chat", "routing": routing})
	}
	ms := decodeJSON[store.ModelSettings](t, put(map[string]any{"sort": "Price", "order": []string{" DeepInfra ", "deepinfra", "novita"}, "ignore": []string{""}}))
	if r := defaultOf(ms).Routing; r == nil || r.Sort != "price" || len(r.Order) != 2 || r.Order[0] != "deepinfra" || len(r.Ignore) != 0 {
		t.Fatalf("routing: %+v", r)
	}
	if code := status(t, put(map[string]any{"sort": "cheapest"})); code != 400 {
		t.Errorf("an unknown sort: %d", code)
	}
	if code := status(t, put(map[string]any{"order": []string{"deep infra"}})); code != 400 {
		t.Errorf("not a slug: %d", code)
	}
	ms = decodeJSON[store.ModelSettings](t, put(map[string]any{"sort": ""}))
	if r := defaultOf(ms).Routing; r != nil {
		t.Errorf("routing that says nothing: %+v", r)
	}
}

// A conversation shared with a ledger: its members read it through the link,
// others get 403, and once it stops being shared, the link opens nothing.
func TestSharedChat(t *testing.T) {
	e := newEnv(t)
	owner := e.signIn(t, "owner@example.com")
	member := e.signIn(t, "member@example.com")
	stranger := e.signIn(t, "stranger@example.com")

	home := decodeJSON[struct {
		Current int64 `json:"current"`
	}](t, e.do(t, owner, "GET", "/api/ledgers", nil)).Current
	if _, err := e.st.AddLedgerMember(t.Context(), home, "member@example.com", "viewer"); err != nil {
		t.Fatal(err)
	}
	events := readEvents(t, e.doIn(t, owner, home, "POST", "/api/agent/chat", map[string]any{"message": "add Coffee 12.5 Food Cash"}))
	chatID := events[0]["id"].(string)

	// Only its own conversations can be shared.
	if code := status(t, e.doIn(t, member, home, "POST", "/api/chats/"+chatID+"/share", map[string]any{})); code != 404 {
		t.Errorf("sharing someone else's: %d", code)
	}
	shared := decodeJSON[struct {
		ShareID string `json:"share_id"`
	}](t, e.doIn(t, owner, home, "POST", "/api/chats/"+chatID+"/share", map[string]any{}))
	if shared.ShareID == "" {
		t.Fatal("no link")
	}
	again := decodeJSON[struct {
		ShareID string `json:"share_id"`
	}](t, e.doIn(t, owner, home, "POST", "/api/chats/"+chatID+"/share", map[string]any{}))
	if again.ShareID != shared.ShareID {
		t.Errorf("sharing again changed the link: %s, %s", shared.ShareID, again.ShareID)
	}
	list := decodeJSON[[]store.ChatSummary](t, e.do(t, owner, "GET", "/api/chats", nil))
	if len(list) != 1 || list[0].ShareID != shared.ShareID || list[0].ShareLedger != home {
		t.Errorf("listed share: %+v", list)
	}

	type sharedChat struct {
		Chat     store.ChatSummary `json:"chat"`
		Messages []map[string]any  `json:"messages"`
		Owner    string            `json:"owner"`
		Mine     bool              `json:"mine"`
	}
	got := decodeJSON[sharedChat](t, e.do(t, member, "GET", "/api/shared-chats/"+shared.ShareID, nil))
	if got.Chat.Title != "add Coffee 12.5 Food Cash" || len(got.Messages) == 0 || got.Owner != "owner@example.com" || got.Mine || got.Chat.ID != "" {
		t.Errorf("as a member: %+v", got)
	}
	if mine := decodeJSON[sharedChat](t, e.do(t, owner, "GET", "/api/shared-chats/"+shared.ShareID, nil)); !mine.Mine || mine.Chat.ID != chatID {
		t.Errorf("as its owner: %+v", mine)
	}
	if code := status(t, e.do(t, stranger, "GET", "/api/shared-chats/"+shared.ShareID, nil)); code != 403 {
		t.Errorf("not in the ledger: %d", code)
	}
	// A member doesn't continue it.
	if code := status(t, e.do(t, member, "POST", "/api/agent/chat", map[string]any{"chat_id": chatID, "message": "hi"})); code != 404 {
		t.Errorf("continuing someone else's: %d", code)
	}
	if code := status(t, e.do(t, member, "GET", "/api/shared-chats/nothing", nil)); code != 404 {
		t.Errorf("a made-up link: %d", code)
	}

	// Left the ledger: no longer.
	if err := e.st.RemoveLedgerMember(t.Context(), home, decodeJSON[struct {
		User store.User `json:"user"`
	}](t, e.do(t, member, "GET", "/api/me", nil)).User.ID); err != nil {
		t.Fatal(err)
	}
	if code := status(t, e.do(t, member, "GET", "/api/shared-chats/"+shared.ShareID, nil)); code != 403 {
		t.Errorf("after leaving: %d", code)
	}

	if code := status(t, e.do(t, owner, "DELETE", "/api/chats/"+chatID+"/share", map[string]any{})); code != 200 {
		t.Fatalf("stop sharing: %d", code)
	}
	if code := status(t, e.do(t, owner, "GET", "/api/shared-chats/"+shared.ShareID, nil)); code != 404 {
		t.Errorf("after it stopped being shared: %d", code)
	}
	// Shared again, it has a new link.
	third := decodeJSON[struct {
		ShareID string `json:"share_id"`
	}](t, e.doIn(t, owner, home, "POST", "/api/chats/"+chatID+"/share", map[string]any{}))
	if third.ShareID == "" || third.ShareID == shared.ShareID {
		t.Errorf("shared again: %q", third.ShareID)
	}
}

// allowPrivate lets the server reach the tests' own local servers.
var allowPrivate = func() *bool { b := true; return &b }()

// defaultOf is the default saved model.
func defaultOf(ms store.ModelSettings) store.SavedModel {
	for _, m := range ms.Models {
		if m.ID == ms.Default {
			return m
		}
	}
	return store.SavedModel{}
}

// Saved models over HTTP: add, edit, make default, delete; keys never sent
// back; another user's model is not found.
func TestSavedModelsHTTP(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "models@example.com") // with the demo model, the default
	other := e.signIn(t, "other@example.com")
	body := func(resp *http.Response) (store.ModelSettings, string) {
		t.Helper()
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("%d %s", resp.StatusCode, raw)
		}
		var ms store.ModelSettings
		if err := json.Unmarshal(raw, &ms); err != nil {
			t.Fatal(err)
		}
		return ms, string(raw)
	}
	or := map[string]any{"preset": "openrouter", "kind": "openai", "base_url": "https://openrouter.ai/api/v1", "model": "x/a", "api_key": "sk-hidden-1"}
	ms, raw := body(e.do(t, c, "POST", "/api/me/models", or))
	id := ms.Models[len(ms.Models)-1].ID
	if m := ms.Models[len(ms.Models)-1]; ms.Default == id || m.Preset != "openrouter" || !m.HasKey || m.Name != "" || strings.Contains(raw, "sk-hidden") {
		t.Fatalf("added: %s", raw)
	}
	or["name"], or["model"] = "Cheap", "x/b"
	delete(or, "api_key")
	ms, _ = body(e.do(t, c, "PUT", "/api/me/models/"+id, or))
	if m := ms.Models[len(ms.Models)-1]; m.Name != "Cheap" || m.Model != "x/b" || !m.HasKey {
		t.Errorf("edited: %+v", ms)
	}
	if ms, _ = body(e.do(t, c, "POST", "/api/me/models/"+id+"/default", map[string]any{})); ms.Default != id {
		t.Errorf("make default: %+v", ms)
	}
	// The older call saves the default, of that service, not a new one.
	n := len(ms.Models)
	if ms, _ = body(e.do(t, c, "PUT", "/api/me/model", map[string]any{"preset": "openrouter", "kind": "openai", "base_url": "https://openrouter.ai/api/v1", "model": "x/c"})); len(ms.Models) != n || defaultOf(ms).Model != "x/c" || defaultOf(ms).Name != "Cheap" {
		t.Errorf("the older call: %+v", ms)
	}
	if _, raw = body(e.do(t, c, "GET", "/api/me", nil)); strings.Contains(raw, "sk-hidden") {
		t.Errorf("a key sent back: %s", raw)
	}
	for _, req := range [][2]string{{"PUT", "/api/me/models/" + id}, {"POST", "/api/me/models/" + id + "/default"}, {"DELETE", "/api/me/models/" + id}} {
		if code := status(t, e.do(t, other, req[0], req[1], or)); code != 404 {
			t.Errorf("another's model, %s %s: %d", req[0], req[1], code)
		}
	}
	if ms, _ = body(e.do(t, c, "DELETE", "/api/me/models/"+id, nil)); ms.Default == "" || ms.Default == id || len(ms.Models) != n-1 {
		t.Errorf("deleted the default: %+v", ms)
	}
	for range store.MaxModels - len(ms.Models) {
		body(e.do(t, c, "POST", "/api/me/models", or))
	}
	if code := status(t, e.do(t, c, "POST", "/api/me/models", or)); code != 400 {
		t.Errorf("past the limit: %d", code)
	}
}

// The agent page picks a model for a turn; the conversation keeps it, and
// goes back to the default once it is deleted.
func TestAgentTurnModel(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "no", http.StatusServiceUnavailable)
	}))
	defer other.Close()
	e := newEnv(t)
	c := e.signIn(t, "pick@example.com") // the demo model, the default
	ms := decodeJSON[store.ModelSettings](t, e.do(t, c, "POST", "/api/me/models", map[string]any{"preset": "custom", "kind": "openai", "base_url": other.URL, "model": "m"}))
	fake, id := ms.Default, ms.Models[len(ms.Models)-1].ID
	chatModel := func(chat string) string {
		t.Helper()
		got := decodeJSON[struct {
			Chat store.ChatSummary `json:"chat"`
		}](t, e.do(t, c, "GET", "/api/chats/"+chat, nil))
		return got.Chat.Model
	}

	evs := readEvents(t, e.do(t, c, "POST", "/api/agent/chat", map[string]any{"model": id, "message": "hello"}))
	chat := evs[0]["id"].(string)
	if hits.Load() == 0 || chatModel(chat) != id {
		t.Fatalf("the model picked: %d calls, chat on %q", hits.Load(), chatModel(chat))
	}
	before := hits.Load()
	readEvents(t, e.do(t, c, "POST", "/api/agent/chat", map[string]any{"message": "hello"}))
	if hits.Load() != before {
		t.Errorf("a new conversation, without one picked, didn't use the default")
	}
	readEvents(t, e.do(t, c, "POST", "/api/agent/chat", map[string]any{"chat_id": chat, "message": "again"}))
	if hits.Load() == before {
		t.Errorf("continued, the conversation left its model")
	}
	if code := status(t, e.do(t, c, "POST", "/api/agent/chat", map[string]any{"chat_id": chat, "model": "nope", "message": "x"})); code != 404 {
		t.Errorf("a model not saved: %d", code)
	}
	stranger := e.signIn(t, "stranger@example.com")
	if code := status(t, e.do(t, stranger, "POST", "/api/agent/chat", map[string]any{"model": id, "message": "x"})); code != 404 {
		t.Errorf("another user's model: %d", code)
	}
	status(t, e.do(t, c, "DELETE", "/api/me/models/"+id, nil))
	before = hits.Load()
	readEvents(t, e.do(t, c, "POST", "/api/agent/chat", map[string]any{"chat_id": chat, "message": "and now"}))
	if hits.Load() != before || chatModel(chat) != fake {
		t.Errorf("its model deleted: %d calls, chat on %q", hits.Load()-before, chatModel(chat))
	}
}
