package server

import (
	"bytes"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xavier-niu/paylist/internal/store"
)

// fakeVerify stands in for Cloudflare's siteverify: "good" passes, with the secret "shh".
func fakeVerify(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("response") == "good" && r.Form.Get("secret") == "shh" {
			w.Write([]byte(`{"success":true}`))
			return
		}
		w.Write([]byte(`{"success":false}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func settingsEnv(t *testing.T, opts Options) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"), bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	opts.Store, opts.AllowFake = st, true
	srv := httptest.NewServer(New(opts).Handler())
	t.Cleanup(srv.Close)
	return &env{srv, st}
}

func admin(t *testing.T, e *env, email string) *http.Client {
	t.Helper()
	c := e.signIn(t, email)
	u, _ := e.st.GetUserByEmail(t.Context(), email)
	if err := e.st.SetAdmin(t.Context(), u.ID, true); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestServerSettings(t *testing.T) {
	e := settingsEnv(t, Options{TurnstileVerifyURL: fakeVerify(t)})
	a := admin(t, e, "admin@example.com")
	member := e.signIn(t, "member@example.com")

	if code := status(t, e.do(t, member, "GET", "/api/admin/settings", nil)); code != 403 {
		t.Errorf("a member read them: %d", code)
	}
	if code := status(t, e.do(t, member, "PUT", "/api/admin/settings", map[string]any{"public_url": "https://x.example"})); code != 403 {
		t.Errorf("a member changed them: %d", code)
	}

	// The public URL: checked, and used for the MCP address.
	if code := status(t, e.do(t, a, "PUT", "/api/admin/settings", map[string]any{"public_url": "javascript:alert(1)"})); code != 400 {
		t.Errorf("a bad URL: %d", code)
	}
	got := decodeJSON[serverSettingsOut](t, e.do(t, a, "PUT", "/api/admin/settings", map[string]any{"public_url": "https://pay.example.com/"}))
	if got.PublicURL.Value != "https://pay.example.com" || got.PublicURL.Locked {
		t.Errorf("public URL: %+v", got.PublicURL)
	}
	tok := decodeJSON[map[string]any](t, e.do(t, a, "POST", "/api/me/tokens", map[string]string{"name": "x"}))
	if tok["endpoint"] != "https://pay.example.com/mcp" {
		t.Errorf("MCP address: %v", tok["endpoint"])
	}

	// Turnstile: saved only with a token its keys pass.
	set := func(ts map[string]any) *http.Response {
		return e.do(t, a, "PUT", "/api/admin/settings", map[string]any{"turnstile": ts})
	}
	if code := status(t, set(map[string]any{"site_key": "site", "secret": "shh"})); code != 400 {
		t.Errorf("no token: %d", code)
	}
	if code := status(t, set(map[string]any{"site_key": "site", "secret": "wrong", "token": "good"})); code != 400 {
		t.Errorf("wrong secret: %d", code)
	}
	res := set(map[string]any{"site_key": "site", "secret": "shh", "token": "good"})
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || strings.Contains(string(body), "shh") || !strings.Contains(string(body), `"has_secret":true`) {
		t.Fatalf("turn on: %d %s", res.StatusCode, body)
	}
	cfg := decodeJSON[map[string]any](t, e.do(t, http.DefaultClient, "GET", "/api/config", nil))
	if cfg["turnstile_site_key"] != "site" {
		t.Fatalf("config: %v", cfg)
	}
	login := func(token string) int {
		return status(t, e.do(t, &http.Client{}, "POST", "/api/auth/login", map[string]string{"email": "member@example.com", "password": testPassword, "turnstile": token}))
	}
	if code := login(""); code != 403 {
		t.Errorf("sign-in without the check: %d", code)
	}
	if code := login("good"); code != 200 {
		t.Errorf("sign-in with it: %d", code)
	}
	// The site key changed, the secret kept: checked again.
	if code := status(t, set(map[string]any{"site_key": "site2", "token": "good"})); code != 200 {
		t.Errorf("new site key, secret kept: %d", code)
	}
	if code := status(t, set(map[string]any{"off": true})); code != 200 {
		t.Errorf("off: %d", code)
	}
	if code := login(""); code != 200 {
		t.Errorf("sign-in after turning it off: %d", code)
	}

	// Private addresses: refused, then allowed without a restart.
	hook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer hook.Close()
	ch := decodeJSON[store.Channel](t, e.do(t, a, "POST", "/api/channels", map[string]any{"kind": "webhook", "url": hook.URL}))
	if code := status(t, e.do(t, a, "POST", "/api/channels/"+itoa(ch.ID)+"/test", map[string]any{})); code == 200 {
		t.Error("a private address reached")
	}
	if code := status(t, e.do(t, a, "PUT", "/api/admin/settings", map[string]any{"allow_private_urls": true})); code != 200 {
		t.Fatalf("allow: %d", code)
	}
	if code := status(t, e.do(t, a, "POST", "/api/channels/"+itoa(ch.ID)+"/test", map[string]any{})); code != 200 {
		t.Error("allowed, still refused")
	}
}

// What the environment sets wins, and can't be changed in the app.
func TestServerSettingsLocked(t *testing.T) {
	no := false
	ts := NewTurnstile("envsite", "envsecret")
	e := settingsEnv(t, Options{PublicURL: "https://env.example.com", AllowPrivateURLs: &no, Turnstile: ts})
	// Signed in without the form, which asks for the check now.
	u, err := e.st.CreateUser(t.Context(), "admin@example.com", "", testPassword, true)
	if err != nil {
		t.Fatal(err)
	}
	token, err := e.st.CreateSession(t.Context(), u.ID, sessionTTL)
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(mustURL(t, e.srv.URL), []*http.Cookie{{Name: sessionCookie, Value: token, Path: "/"}})
	a := &http.Client{Jar: jar}
	got := decodeJSON[serverSettingsOut](t, e.do(t, a, "GET", "/api/admin/settings", nil))
	if !got.PublicURL.Locked || got.PublicURL.Value != "https://env.example.com" || !got.AllowPrivateURLs.Locked || !got.Turnstile.Locked || got.Turnstile.SiteKey != "envsite" {
		t.Fatalf("locked: %+v", got)
	}
	for _, body := range []map[string]any{{"public_url": "https://x.example"}, {"allow_private_urls": true}, {"turnstile": map[string]any{"off": true}}} {
		if code := status(t, e.do(t, a, "PUT", "/api/admin/settings", body)); code != 409 {
			t.Errorf("%v: %d", body, code)
		}
	}
}
