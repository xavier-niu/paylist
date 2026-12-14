// Package server exposes the HTTP API, the MCP server and the web UI.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/xavier-niu/paylist/internal/fx"
	"github.com/xavier-niu/paylist/internal/netguard"
	"github.com/xavier-niu/paylist/internal/store"
)

const maxBodyBytes = 2 << 20 // 2 MiB

type Options struct {
	Store         *store.Store // users, sessions and their tables
	Static        fs.FS        // web UI files
	AllowFake     bool         // enable the offline "fake" model (demos and tests)
	SecureCookies bool         // mark the session cookie Secure (set when served over HTTPS)
	// PublicURL is how people reach the app (e.g. https://pay.example.com); shown
	// as the MCP address. When empty, the admins' (Settings → Server), or else
	// worked out from each request.
	PublicURL string
	Logger    *slog.Logger
	// FX finds exchange rates, for an entry paid in another currency; a live
	// one (fx.New) when nil.
	FX *fx.Rates
	// AllowPrivateURLs, given, says whether channels and AI models may be on
	// loopback or private addresses (a local ntfy or Ollama); nil leaves it to
	// the admins, who allow only public internet addresses unless they choose.
	AllowPrivateURLs *bool
	// Turnstile, when set, asks for Cloudflare Turnstile's "Verify you are
	// human" on sign-in and first-run setup; nil leaves it to the admins.
	Turnstile *Turnstile
	// TurnstileVerifyURL is where Turnstile's tokens are checked, for tests;
	// Cloudflare's when empty.
	TurnstileVerifyURL string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For and
	// X-Forwarded-Proto are believed; nil: any on loopback or a private address.
	TrustedProxies []netip.Prefix
}

type Server struct {
	opts    Options
	http    *http.Client
	limiter *loginLimiter
	runs    agentRuns // agent turns underway

	toolNamesOnce sync.Once
	toolNames     []string // the MCP tools' names

	seenMu  sync.Mutex
	seenURL *string // the address the app was last opened at; nil until read from the store

	siteMu sync.Mutex
	site   *siteSettings // the server's settings in force; nil until read from the store
	siteAt time.Time     // when they were
}

func New(opts Options) *Server {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.FX == nil {
		opts.FX = fx.New()
	}
	s := &Server{opts: opts, limiter: newLoginLimiter()}
	// No overall timeout: agent replies stream. Contexts bound each request.
	// For the addresses people type in (channels, AI models): kept off the
	// server's own network unless private ones are allowed, and not
	// redirected, which would take a webhook's headers or a model's key
	// elsewhere.
	s.http = &http.Client{
		Transport:     netguard.Transport(func() bool { return s.settings(context.Background()).allowPrivate }),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/config", s.handleConfig)

	// Accounts
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("POST /api/auth/setup", s.handleSetup)
	mux.HandleFunc("GET /api/me", s.requireUser(s.handleMe))
	mux.HandleFunc("GET /api/fx", s.requireUser(s.handleFX))
	mux.HandleFunc("PUT /api/me/prefs", s.requireUser(s.handlePrefs))
	mux.HandleFunc("PUT /api/me/password", s.requireUser(s.handleChangePassword))
	mux.HandleFunc("PUT /api/me/name", s.requireUser(s.handleSetName))
	mux.HandleFunc("PUT /api/me/model", s.requireUser(s.handleSaveModel))
	mux.HandleFunc("POST /api/me/models", s.requireUser(s.handleAddModel))
	mux.HandleFunc("PUT /api/me/models/{id}", s.requireUser(s.handleEditModel))
	mux.HandleFunc("POST /api/me/models/{id}/default", s.requireUser(s.handleDefaultModel))
	mux.HandleFunc("DELETE /api/me/models/{id}", s.requireUser(s.handleDeleteModel))
	mux.HandleFunc("GET /api/me/tokens", s.requireUser(s.handleListTokens))
	mux.HandleFunc("POST /api/me/tokens", s.requireUser(s.handleCreateToken))
	mux.HandleFunc("DELETE /api/me/tokens/{id}", s.requireUser(s.handleDeleteToken))
	mux.HandleFunc("GET /api/channels", s.requireUser(s.handleListChannels))
	mux.HandleFunc("POST /api/channels", s.requireUser(s.handleAddChannel))
	mux.HandleFunc("PUT /api/channels/{id}", s.requireUser(s.handleUpdateChannel))
	mux.HandleFunc("DELETE /api/channels/{id}", s.requireUser(s.handleDeleteChannel))
	mux.HandleFunc("POST /api/channels/{id}/test", s.requireUser(s.handleTestChannel))
	mux.HandleFunc("GET /api/admin/users", s.requireAdmin(s.handleListUsers))
	mux.HandleFunc("POST /api/admin/users", s.requireAdmin(s.handleCreateUser))
	mux.HandleFunc("PUT /api/admin/users/{id}/password", s.requireAdmin(s.handleResetPassword))
	mux.HandleFunc("PUT /api/admin/users/{id}/name", s.requireAdmin(s.handleSetUserName))
	mux.HandleFunc("DELETE /api/admin/users/{id}", s.requireAdmin(s.handleDeleteUser))
	mux.HandleFunc("GET /api/admin/settings", s.requireAdmin(s.handleGetServerSettings))
	mux.HandleFunc("PUT /api/admin/settings", s.requireAdmin(s.handleSaveServerSettings))

	// Ledgers, and who has them
	mux.HandleFunc("GET /api/ledgers", s.requireUser(s.handleListLedgers))
	mux.HandleFunc("POST /api/ledgers", s.requireUser(s.handleCreateLedger))
	mux.HandleFunc("PUT /api/ledgers/{lid}", s.requireUser(s.handleUpdateLedger))
	mux.HandleFunc("DELETE /api/ledgers/{lid}", s.requireUser(s.handleDeleteLedger))
	mux.HandleFunc("GET /api/ledgers/{lid}/members", s.requireUser(s.handleListLedgerMembers))
	mux.HandleFunc("POST /api/ledgers/{lid}/members", s.requireUser(s.handleAddLedgerMember))
	mux.HandleFunc("PUT /api/ledgers/{lid}/members/{uid}", s.requireUser(s.handleSetLedgerMemberRole))
	mux.HandleFunc("DELETE /api/ledgers/{lid}/members/{uid}", s.requireUser(s.handleRemoveLedgerMember))

	// A ledger's entries, types and cards, statistics, refunds and subscriptions (the ledger is the request's; true: it changes it)
	mux.HandleFunc("GET /api/entries", s.withLedger(false, s.handleListEntries))
	mux.HandleFunc("GET /api/entries/suggest", s.withLedger(false, s.handleSuggestEntries))
	mux.HandleFunc("POST /api/entries", s.withLedger(true, s.handleCreateEntry))
	mux.HandleFunc("POST /api/entries/delete", s.withLedger(true, s.handleDeleteEntries))
	mux.HandleFunc("POST /api/entries/restore", s.withLedger(true, s.handleRestoreEntries))
	mux.HandleFunc("PUT /api/entries/{id}", s.withLedger(true, s.handleUpdateEntry))
	mux.HandleFunc("GET /api/entries/{id}/history", s.withLedger(false, s.handleEntryHistory))
	mux.HandleFunc("DELETE /api/entries/{id}", s.withLedger(true, s.handleDeleteEntry))
	mux.HandleFunc("GET /api/export.csv", s.withLedger(false, s.handleExportCSV))
	mux.HandleFunc("GET /api/options", s.withLedger(false, s.handleListOptions))
	mux.HandleFunc("POST /api/options", s.withLedger(true, s.handleCreateOption))
	mux.HandleFunc("PUT /api/options/order", s.withLedger(true, s.handleReorderOptions))
	mux.HandleFunc("PUT /api/options/{id}", s.withLedger(true, s.handleUpdateOption))
	mux.HandleFunc("DELETE /api/options/{id}", s.withLedger(true, s.handleDeleteOption))
	mux.HandleFunc("GET /api/stats", s.withLedger(false, s.handleStats))
	mux.HandleFunc("GET /api/months", s.withLedger(false, s.handleMonths))
	mux.HandleFunc("GET /api/refund/matches", s.withLedger(false, s.handleRefundMatches))
	mux.HandleFunc("POST /api/refund", s.withLedger(true, s.handleRefund))
	mux.HandleFunc("GET /api/subscriptions", s.withSubscriptions(false, s.handleListSubscriptions))
	mux.HandleFunc("POST /api/subscriptions", s.withSubscriptions(true, s.handleCreateSubscription))
	mux.HandleFunc("PUT /api/subscriptions/{id}", s.withSubscriptions(true, s.handleUpdateSubscription))
	mux.HandleFunc("DELETE /api/subscriptions/{id}", s.withSubscriptions(true, s.handleDeleteSubscription))
	mux.HandleFunc("GET /api/subscriptions/{id}/renewals", s.withSubscriptions(false, s.handleRenewals))
	mux.HandleFunc("GET /api/subscriptions/{id}/history", s.withSubscriptions(false, s.handleSubscriptionHistory))
	mux.HandleFunc("POST /api/subscriptions/{id}/renew", s.withSubscriptions(true, s.handleRenew))
	mux.HandleFunc("POST /api/subscriptions/{id}/undo", s.withSubscriptions(true, s.handleUndoRenewal))
	mux.HandleFunc("PUT /api/subscriptions/{id}/renewals/{renewal}", s.withSubscriptions(true, s.handleUpdateRenewal))
	mux.HandleFunc("POST /api/subscriptions/{id}/renewals/{renewal}/extra", s.withSubscriptions(true, s.handleAddRenewalExtra))
	mux.HandleFunc("POST /api/subscriptions/{id}/renewals/{renewal}/refund", s.withSubscriptions(true, s.handleRefundRenewal))
	mux.HandleFunc("POST /api/subscriptions/{id}/renewals/{renewal}/restore", s.withSubscriptions(true, s.handleRestoreRenewal))
	mux.HandleFunc("GET /api/renewals", s.withSubscriptions(false, s.handleLedgerRenewals))
	mux.HandleFunc("GET /api/renewals.csv", s.withSubscriptions(false, s.handleExportRenewals))
	// A member's reports of the ledger; a viewer may have them too.
	mux.HandleFunc("GET /api/reports", s.withLedger(false, s.handleGetReports))
	mux.HandleFunc("PUT /api/reports", s.withLedger(false, s.handleSaveReports))
	mux.HandleFunc("POST /api/reports/send", s.withLedger(false, s.handleSendReport))

	// The agent page: conversations, and a turn run with the user's own key
	mux.HandleFunc("GET /api/chats", s.requireUser(s.handleListChats))
	mux.HandleFunc("GET /api/chats/{id}", s.requireUser(s.handleGetChat))
	mux.HandleFunc("DELETE /api/chats/{id}", s.requireUser(s.handleDeleteChat))
	mux.HandleFunc("GET /api/chats/{id}/stream", s.requireUser(s.handleChatStream))
	mux.HandleFunc("POST /api/chats/{id}/stop", s.requireUser(s.handleStopChat))
	// A conversation shared with a ledger's members, to read
	mux.HandleFunc("POST /api/chats/{id}/share", s.withLedger(false, s.handleShareChat))
	mux.HandleFunc("DELETE /api/chats/{id}/share", s.requireUser(s.handleUnshareChat))
	mux.HandleFunc("GET /api/shared-chats/{share}", s.requireUser(s.handleSharedChat))
	mux.HandleFunc("POST /api/agent/chat", s.withLedger(false, s.handleAgentChat))

	// The table as an MCP server (Streamable HTTP), for agents that speak MCP.
	mcpHandler := s.mcpHandler()
	for _, method := range []string{"POST", "GET", "DELETE"} {
		mux.Handle(method+" /mcp", mcpHandler)
	}

	if s.opts.Static != nil {
		mux.HandleFunc("GET /{$}", s.handleIndex)
		mux.Handle("GET /", http.FileServerFS(s.opts.Static))
	}
	return s.logRequests(securityHeaders(csrfGuard(mux)))
}

// securityHeaders keeps other sites from framing the app (clickjacking) and
// browsers from guessing what a response is.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		// What the API answers is someone's own (spending, tokens): no cache keeps it.
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
			s.opts.Logger.Info("request", "method", r.Method, "path", r.URL.Path, "dur", time.Since(start).Round(time.Millisecond))
		}
	})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	siteKey := ""
	if t := s.settings(r.Context()).turnstile; t != nil {
		siteKey = t.SiteKey
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"allow_fake":  s.opts.AllowFake,
		"needs_setup": s.needsSetup(r),
		"colors":      store.Colors,
		// Cloudflare Turnstile's site key: the sign-in page asks "Verify you are human" with it ("": it doesn't).
		"turnstile_site_key": siteKey,
	})
}

// needsSetup reports whether no accounts exist yet, so the sign-in page offers
// first-run setup instead.
func (s *Server) needsSetup(r *http.Request) bool {
	n, err := s.opts.Store.CountUsers(r.Context())
	return err == nil && n == 0
}

// seenURLKey is the server setting keeping the address people last opened
// the app at.
const seenURLKey = "public_url"

// noteURL remembers the address the app is opened at, for links in what the
// server sends unasked (reports), when no public URL is set.
func (s *Server) noteURL(r *http.Request) {
	if s.settings(r.Context()).publicURL != "" {
		return
	}
	u := s.publicURL(r)
	s.seenMu.Lock()
	defer s.seenMu.Unlock()
	if s.seenURL != nil && *s.seenURL == u {
		return
	}
	if err := s.opts.Store.SetSetting(r.Context(), seenURLKey, u); err != nil {
		s.opts.Logger.Warn("remember the address", "err", err)
		return
	}
	s.seenURL = &u
}

// linkBase is the address to link to from what the server sends unasked:
// the public URL set, or else the one the app was last opened at ("" when
// it hasn't been).
func (s *Server) linkBase(ctx context.Context) string {
	if u := s.settings(ctx).publicURL; u != "" {
		return u
	}
	s.seenMu.Lock()
	defer s.seenMu.Unlock()
	if s.seenURL == nil {
		v, err := s.opts.Store.Setting(ctx, seenURLKey)
		if err != nil {
			return ""
		}
		s.seenURL = &v
	}
	return *s.seenURL
}

// publicURL is how people reach this server.
func (s *Server) publicURL(r *http.Request) string {
	if u := s.settings(r.Context()).publicURL; u != "" {
		return u
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s", scheme, r.Host)
}

// ---------------------------------------------------------------- helpers

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeUpTo(w, r, v, maxBodyBytes)
}

// decodeUpTo is decode for a body of up to limit bytes.
func decodeUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "Request is too large.")
		} else {
			writeError(w, http.StatusBadRequest, "Invalid JSON body.")
		}
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

// sentence capitalises an error for display ("password must be…" -> "Password must be….").
func sentence(err error) string {
	msg := err.Error()
	if msg == "" {
		return msg
	}
	msg = strings.ToUpper(msg[:1]) + msg[1:]
	if !strings.HasSuffix(msg, ".") && !strings.HasSuffix(msg, "?") {
		msg += "."
	}
	return msg
}

// keepAliveEvery is how long a held response stays silent before it sends
// a byte that means nothing, to show it is alive: proxies close a
// connection silent for long (Cloudflare after 100 seconds, nginx after
// 60) and answer the browser themselves, while a slow model is thinking.
var keepAliveEvery = 15 * time.Second

// held is a response that waits on something slow: its headers go at once,
// then beat whenever it has been silent for keepAliveEvery, until close,
// which the handler calls before it returns.
type held struct {
	mu     sync.Mutex
	w      http.ResponseWriter
	rc     *http.ResponseController
	beat   []byte
	last   time.Time
	closed bool
	stop   chan struct{}
}

func newHeld(w http.ResponseWriter, contentType, beat string) *held {
	h := &held{w: w, rc: http.NewResponseController(w), beat: []byte(beat), last: time.Now(), stop: make(chan struct{})}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = h.rc.Flush()
	go h.keepAlive()
	return h
}

func (h *held) keepAlive() {
	tick := time.NewTicker(max(keepAliveEvery/3, time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case <-h.stop:
			return
		case <-tick.C:
			h.mu.Lock()
			var err error
			if !h.closed && time.Since(h.last) >= keepAliveEvery {
				err = h.writeLocked(h.beat)
			}
			h.mu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

func (h *held) writeLocked(b []byte) error {
	if h.closed {
		return http.ErrHandlerTimeout
	}
	h.last = time.Now()
	if _, err := h.w.Write(b); err != nil {
		return err
	}
	return h.rc.Flush()
}

func (h *held) write(b []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.writeLocked(b)
}

// close ends the keep-alive; nothing is written after it.
func (h *held) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		h.closed = true
		close(h.stop)
	}
}

// ndjson streams newline-delimited JSON, flushing after each line; between
// lines, while silent, a bare newline keeps it alive.
type ndjson struct{ *held }

func newNDJSON(w http.ResponseWriter) ndjson {
	return ndjson{newHeld(w, "application/x-ndjson; charset=utf-8", "\n")}
}

func (n ndjson) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return n.write(append(b, '\n'))
}
