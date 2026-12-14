package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Turnstile is Cloudflare Turnstile, the "Verify you are human" check asked
// for on sign-in and first-run setup when the server has its keys
// (PAYLIST_TURNSTILE_SITE_KEY and PAYLIST_TURNSTILE_SECRET).
type Turnstile struct {
	SiteKey string // shown to the page, which draws the widget with it
	Secret  string // the server's, to check the widget's tokens

	// VerifyURL is Cloudflare's siteverify; tests point it elsewhere.
	VerifyURL string
	Client    *http.Client
}

const turnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// NewTurnstile is the check with these keys, or nil (none) without both.
func NewTurnstile(siteKey, secret string) *Turnstile {
	siteKey, secret = strings.TrimSpace(siteKey), strings.TrimSpace(secret)
	if siteKey == "" || secret == "" {
		return nil
	}
	return &Turnstile{SiteKey: siteKey, Secret: secret}
}

// verify asks Cloudflare whether token is a passed check, for a visitor at ip.
// ok is false for a failed or used token; err when Cloudflare couldn't be asked.
func (t *Turnstile) verify(ctx context.Context, token, ip string) (ok bool, err error) {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 2048 {
		return false, nil
	}
	endpoint, client := t.VerifyURL, t.Client
	if endpoint == "" {
		endpoint = turnstileVerifyURL
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	form := url.Values{"secret": {t.Secret}, "response": {token}}
	if ip != "" {
		form.Set("remoteip", ip)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	var out struct {
		Success bool `json:"success"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, 64<<10)).Decode(&out); err != nil {
		return false, err
	}
	return out.Success, nil
}

// humanCheck refuses a request without a passed Turnstile check, when the
// server asks for one; true lets it go on.
func (s *Server) humanCheck(w http.ResponseWriter, r *http.Request, token string) bool {
	t := s.settings(r.Context()).turnstile
	if t == nil {
		return true
	}
	ok, err := t.verify(r.Context(), token, s.clientIP(r))
	if err != nil {
		s.opts.Logger.Warn("turnstile", "err", err)
		writeError(w, http.StatusBadGateway, "Couldn't check that you're human. Try again.")
		return false
	}
	if !ok {
		writeError(w, http.StatusForbidden, "Verify you are human, then try again.")
		return false
	}
	return true
}
