package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/xavier-niu/paylist/internal/store"
)

const (
	sessionCookie = "paylist_session"
	sessionTTL    = 30 * 24 * time.Hour
)

type ctxKey int

const (
	userKey ctxKey = iota
	tokenKey
)

func currentUser(ctx context.Context) *store.User {
	u, _ := ctx.Value(userKey).(*store.User)
	return u
}

func currentToken(ctx context.Context) string {
	t, _ := ctx.Value(tokenKey).(string)
	return t
}

// requireUser rejects requests without a valid session.
func (s *Server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "Sign in to continue.")
			return
		}
		u, err := s.opts.Store.UserBySession(r.Context(), c.Value, sessionTTL)
		if err != nil {
			s.clearSessionCookie(w, r)
			writeError(w, http.StatusUnauthorized, "Your session has ended. Sign in again.")
			return
		}
		ctx := context.WithValue(context.WithValue(r.Context(), userKey, u), tokenKey, c.Value)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r.Context()).IsAdmin {
			writeError(w, http.StatusForbidden, "Only admins can manage accounts.")
			return
		}
		next(w, r)
	})
}

func (s *Server) secureCookie(r *http.Request) bool {
	return s.opts.SecureCookies || r.TLS != nil ||
		(s.fromProxy(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secureCookie(r),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secureCookie(r),
	})
}

// csrfGuard blocks cross-site writes. Session cookies are SameSite=Lax, and every
// state-changing request must either carry a JSON body (which a cross-site form
// can't send without a CORS preflight) or use a non-simple method; a present
// Origin header must match the host.
func csrfGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !strings.EqualFold(u.Host, r.Host) {
				writeError(w, http.StatusForbidden, "Cross-site request blocked.")
				return
			}
		}
		// Cross-site forms can only send form encodings and text/plain; JSON needs
		// a CORS preflight, which this server never grants.
		if r.Method == http.MethodPost && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeError(w, http.StatusUnsupportedMediaType, "Send JSON with Content-Type: application/json.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------- login throttling

// loginLimiter allows a few failed attempts per client IP and per email in a
// window. An attempt is counted from its start (begin), so many at once can't
// all slip through before the first fails, and settled when it ends (finish).
type loginLimiter struct {
	mu        sync.Mutex
	failures  map[string][]time.Time
	pending   map[string]int
	nextSweep time.Time
}

const (
	loginWindow      = 15 * time.Minute
	loginMaxFailures = 8
)

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{failures: map[string][]time.Time{}, pending: map[string]int{}}
}

func (l *loginLimiter) recent(key string, now time.Time) []time.Time {
	kept := l.failures[key][:0]
	for _, t := range l.failures[key] {
		if now.Sub(t) < loginWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.failures, key)
	} else {
		l.failures[key] = kept
	}
	return kept
}

// begin starts an attempt for keys: false (and nothing started) when one of
// them has had too many failures, counting the attempts underway as such.
func (l *loginLimiter) begin(keys ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if !now.Before(l.nextSweep) { // forget old failures, whoever they were for
		for k := range l.failures {
			l.recent(k, now)
		}
		l.nextSweep = now.Add(time.Minute)
	}
	for _, k := range keys {
		if l.pending[k]+len(l.recent(k, now)) >= loginMaxFailures {
			return false
		}
	}
	for _, k := range keys {
		l.pending[k]++
	}
	return true
}

// finish ends an attempt begun for keys: failed counts it against them; a
// success forgets the failures of all but an address's, which may be someone
// guessing who signs in to their own account between guesses.
func (l *loginLimiter) finish(failed bool, keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for _, k := range keys {
		if l.pending[k]--; l.pending[k] <= 0 {
			delete(l.pending, k)
		}
		switch {
		case failed:
			l.failures[k] = append(l.failures[k], now)
		case !strings.HasPrefix(k, "ip:"):
			delete(l.failures, k)
		}
	}
}

// release ends an attempt that didn't get as far as the password.
func (l *loginLimiter) release(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range keys {
		if l.pending[k]--; l.pending[k] <= 0 {
			delete(l.pending, k)
		}
	}
}

// clientIP is the address a request comes from. Behind a trusted reverse
// proxy it is the one the proxy added last to X-Forwarded-For, or its
// X-Real-IP; otherwise every visitor would share the proxy's address, and one
// person's failed sign-ins would lock everyone out. A client reaching the
// server some other way can't set it.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !s.fromProxy(r) {
		return host
	}
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		parts := strings.Split(xff[len(xff)-1], ",")
		if ip, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
			return ip.Unmap().String()
		}
	}
	if ip, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("X-Real-IP"))); err == nil {
		return ip.Unmap().String()
	}
	return host
}

// fromProxy reports whether a request comes from a reverse proxy in front of
// the server, whose X-Forwarded-* headers can be believed: from an address in
// TrustedProxies, or without those, from loopback or a private address.
func (s *Server) fromProxy(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	if s.opts.TrustedProxies != nil {
		for _, p := range s.opts.TrustedProxies {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate()
}

// ParseTrustedProxies reads PAYLIST_TRUSTED_PROXIES: addresses and CIDR
// ranges, separated by commas (nil for none given).
func ParseTrustedProxies(v string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.Split(v, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if p, err := netip.ParsePrefix(f); err == nil {
			out = append(out, p.Masked())
			continue
		}
		ip, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("PAYLIST_TRUSTED_PROXIES: %q is neither an address nor a CIDR range", f)
		}
		out = append(out, netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen()))
	}
	return out, nil
}

// ---------------------------------------------------------------- handlers

type loginRequest struct {
	Email     string `json:"email"`
	Password  string `json:"password"`
	Turnstile string `json:"turnstile"` // Cloudflare Turnstile's token, when the server asks for one
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !decode(w, r, &req) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	keys := []string{"ip:" + s.clientIP(r), "email:" + email}
	if !s.limiter.begin(keys...) {
		writeError(w, http.StatusTooManyRequests, "Too many failed attempts. Wait 15 minutes and try again.")
		return
	}
	if !s.humanCheck(w, r, req.Turnstile) {
		s.limiter.release(keys...)
		return
	}
	u, err := s.opts.Store.Authenticate(r.Context(), email, req.Password)
	if err != nil && !errors.Is(err, store.ErrInvalidCredentials) {
		s.limiter.release(keys...)
		s.internalError(w, err)
		return
	}
	s.limiter.finish(err != nil, keys...)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Email or password is incorrect.")
		return
	}
	token, err := s.opts.Store.CreateSession(r.Context(), u.ID, sessionTTL)
	if err != nil {
		s.internalError(w, err)
		return
	}
	s.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

// handleSetup is first-run setup: while the server has no accounts, anyone who
// reaches it can create the first admin (and is signed in as it). Once any
// account exists it refuses, so it can't be used to add more admins.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email     string `json:"email"`
		Name      string `json:"name"`
		Password  string `json:"password"`
		Turnstile string `json:"turnstile"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !s.needsSetup(r) {
		writeError(w, http.StatusConflict, "This server is already set up. Sign in instead.")
		return
	}
	if !s.humanCheck(w, r, req.Turnstile) {
		return
	}
	u, err := s.opts.Store.CreateFirstAdmin(r.Context(), req.Email, req.Name, req.Password)
	if errors.Is(err, store.ErrSetupDone) {
		writeError(w, http.StatusConflict, "This server is already set up. Sign in instead.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	s.opts.Logger.Info("created the first admin through first-run setup", "email", u.Email, "ip", s.clientIP(r))
	token, err := s.opts.Store.CreateSession(r.Context(), u.ID, sessionTTL)
	if err != nil {
		s.internalError(w, err)
		return
	}
	s.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = s.opts.Store.DeleteSession(r.Context(), c.Value)
	}
	s.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) internalError(w http.ResponseWriter, err error) {
	s.opts.Logger.Error("internal error", "err", err)
	writeError(w, http.StatusInternalServerError, "Something went wrong on the server. Try again.")
}
