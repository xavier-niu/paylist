package server

import (
	"bytes"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/xavier-niu/paylist/internal/store"
)

func TestClientIP(t *testing.T) {
	def := New(Options{})
	proxies, err := ParseTrustedProxies("127.0.0.1, 10.9.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	only := New(Options{TrustedProxies: proxies})
	for _, c := range []struct {
		s                       *Server
		remote, xff, real, want string
	}{
		{def, "203.0.113.9:1234", "1.2.3.4", "", "203.0.113.9"},              // straight from the internet: headers ignored
		{def, "127.0.0.1:1234", "1.2.3.4, 198.51.100.7", "", "198.51.100.7"}, // the proxy's own entry, last
		{def, "10.0.0.2:1234", "", "198.51.100.8", "198.51.100.8"},
		{def, "[::1]:1234", "", "", "::1"},
		{only, "10.9.1.1:1234", "198.51.100.7", "", "198.51.100.7"},
		{only, "172.17.0.1:1234", "198.51.100.7", "", "172.17.0.1"}, // private, but not a proxy named
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if c.real != "" {
			r.Header.Set("X-Real-IP", c.real)
		}
		if got := c.s.clientIP(r); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
	if _, err := ParseTrustedProxies("nonsense"); err == nil {
		t.Error("nonsense accepted")
	}
}

// Signing in to one's own account doesn't wipe the failures from one's address.
func TestLimiterKeepsAddress(t *testing.T) {
	l := newLoginLimiter()
	for range loginMaxFailures - 1 {
		if !l.begin("ip:x", "email:victim") {
			t.Fatal("blocked early")
		}
		l.finish(true, "ip:x", "email:victim")
	}
	if !l.begin("ip:x", "email:me") {
		t.Fatal("blocked early")
	}
	l.finish(false, "ip:x", "email:me")
	if !l.begin("ip:x", "email:victim2") {
		t.Fatal("blocked early")
	}
	// An attempt underway counts: none more from this address now.
	if l.begin("ip:x", "email:victim3") {
		t.Fatal("not blocked while one is underway")
	}
	l.finish(true, "ip:x", "email:victim2")
	if l.begin("ip:x", "email:victim3") {
		t.Fatal("the address's failures were forgotten")
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	res := e.do(t, http.DefaultClient, "GET", "/api/health", nil)
	res.Body.Close()
	if res.Header.Get("X-Frame-Options") != "DENY" || res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("headers: %v", res.Header)
	}
}

// Webhooks and models aren't sent to the server's own network unless allowed.
func TestPrivateChannelRefused(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"), bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hit := false
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer hook.Close()
	srv := httptest.NewServer(New(Options{Store: st, AllowFake: true}).Handler())
	defer srv.Close()
	e := &env{srv, st}
	c := e.signIn(t, "a@example.com")
	ch := decodeJSON[store.Channel](t, e.do(t, c, "POST", "/api/channels", map[string]any{"kind": "webhook", "name": "Mine", "url": hook.URL}))
	res := decodeJSON[map[string]string](t, e.do(t, c, "POST", "/api/channels/"+itoa(ch.ID)+"/test", map[string]any{}))
	if hit || res["error"] != "Paylist doesn't connect to addresses on a private network." {
		t.Fatalf("hit %v, %v", hit, res)
	}
}

func TestTurnstile(t *testing.T) {
	var got string
	verify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		got = r.Form.Get("secret")
		if r.Form.Get("response") == "good" {
			w.Write([]byte(`{"success":true}`))
			return
		}
		w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
	}))
	defer verify.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"), bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateUser(t.Context(), "a@example.com", "", testPassword, false); err != nil {
		t.Fatal(err)
	}
	ts := NewTurnstile("site", "shh")
	ts.VerifyURL = verify.URL
	srv := httptest.NewServer(New(Options{Store: st, Turnstile: ts}).Handler())
	defer srv.Close()
	e := &env{srv, st}

	cfg := decodeJSON[map[string]any](t, e.do(t, http.DefaultClient, "GET", "/api/config", nil))
	if cfg["turnstile_site_key"] != "site" {
		t.Fatalf("config: %v", cfg)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	login := func(token string) int {
		return status(t, e.do(t, c, "POST", "/api/auth/login", map[string]string{"email": "a@example.com", "password": testPassword, "turnstile": token}))
	}
	if code := login(""); code != http.StatusForbidden {
		t.Fatalf("no token: %d", code)
	}
	if code := login("bad"); code != http.StatusForbidden {
		t.Fatalf("bad token: %d", code)
	}
	if code := login("good"); code != http.StatusOK || got != "shh" {
		t.Fatalf("good token: %d (secret %q)", code, got)
	}
}

// A report's suggestion looks into its own ledger only.
func TestReportSessionPinned(t *testing.T) {
	e := newEnv(t)
	e.signIn(t, "a@example.com")
	u, err := e.st.GetUserByEmail(t.Context(), "a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	ls, _ := e.st.ListLedgers(t.Context(), u.ID)
	other, err := e.st.CreateLedger(t.Context(), u.ID, "Secret", "USD")
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{Store: e.st})
	cs, done, err := s.mcpSession(t.Context(), u, &ls[0], true)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range tools.Tools {
		if tl.Name == "list_ledgers" {
			t.Error("list_ledgers offered")
		}
	}
	if _, failed := callTool[map[string]any](t, cs, "get_profile", map[string]any{"ledger": other.Name}); failed == "" {
		t.Error("another ledger reached")
	}
	if out, failed := callTool[map[string]any](t, cs, "get_profile", map[string]any{"ledger": ls[0].Name}); failed != "" || out["ledger"] != ls[0].Name {
		t.Errorf("its own ledger: %v %s", out, failed)
	}
}

// An admin's reset ends the account's agent tokens; a change of one's own
// password ends the other sessions and this one goes on under a new token.
func TestPasswordChanges(t *testing.T) {
	e := newEnv(t)
	c := e.signIn(t, "a@example.com")
	e.signIn(t, "b@example.com")
	tok := decodeJSON[struct {
		Token string `json:"token"`
	}](t, e.do(t, c, "POST", "/api/me/tokens", map[string]string{"name": "x"})).Token
	u, _ := e.st.GetUserByEmail(t.Context(), "a@example.com")

	before := c.Jar.Cookies(mustURL(t, e.srv.URL))
	if code := status(t, e.do(t, c, "PUT", "/api/me/password", map[string]string{"current": testPassword, "new": "another horse"})); code != 200 {
		t.Fatalf("change: %d", code)
	}
	after := c.Jar.Cookies(mustURL(t, e.srv.URL))
	if len(before) != 1 || len(after) != 1 || before[0].Value == after[0].Value {
		t.Fatalf("session not rotated: %v %v", before, after)
	}
	if code := status(t, e.do(t, c, "GET", "/api/me", nil)); code != 200 {
		t.Fatalf("signed out by the change: %d", code)
	}
	if _, err := e.st.UserByAgentToken(t.Context(), tok); err != nil {
		t.Fatalf("a change of one's own ended the token: %v", err)
	}

	if err := e.st.SetAdmin(t.Context(), u.ID, true); err != nil {
		t.Fatal(err)
	}
	b, _ := e.st.GetUserByEmail(t.Context(), "b@example.com")
	tokB, _, err := e.st.CreateAgentToken(t.Context(), b.ID, "y")
	if err != nil {
		t.Fatal(err)
	}
	if code := status(t, e.do(t, c, "PUT", "/api/admin/users/"+itoa(b.ID)+"/password", map[string]string{"password": "a reset horse"})); code != 200 {
		t.Fatalf("reset: %d", code)
	}
	if _, err := e.st.UserByAgentToken(t.Context(), tokB); err == nil {
		t.Fatal("a reset left the token")
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
