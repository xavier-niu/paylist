package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/xavier-niu/paylist/internal/provider"
	"github.com/xavier-niu/paylist/internal/store"
)

// ---------------------------------------------------------------- me, profile, password

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	s.noteURL(r) // the app is opening: this is where people reach it
	model, err := s.opts.Store.GetModelSettings(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "model": model})
}

func (s *Server) handlePrefs(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	var req store.Prefs
	if !decode(w, r, &req) {
		return
	}
	p := u.Prefs
	if c := strings.ToUpper(strings.TrimSpace(req.Currency)); currencyRe.MatchString(c) {
		p.Currency = c
	}
	if req.Theme == "system" || req.Theme == "light" || req.Theme == "dark" {
		p.Theme = req.Theme
	}
	if req.Language == "system" || req.Language == "en" || req.Language == "zh" {
		p.Language = req.Language
	}
	if req.LedgerID != 0 {
		if _, err := s.opts.Store.GetLedger(r.Context(), u.ID, req.LedgerID); err != nil {
			writeError(w, http.StatusNotFound, "No such ledger.")
			return
		}
		p.LedgerID = req.LedgerID
	}
	switch req.LedgerOrder {
	case "date-asc", "date-desc", "amount-desc", "amount-asc", "name":
		p.LedgerOrder = req.LedgerOrder
	}
	switch req.RenewalOrder {
	case "date-asc", "date-desc", "amount-desc", "amount-asc", "name":
		p.RenewalOrder = req.RenewalOrder
	}
	if req.PaceAgainst == "last" || req.PaceAgainst == "usual" {
		p.PaceAgainst = req.PaceAgainst
	}
	// Given, the widths replace those kept: the columns known, each within reason; none, each its own again.
	if req.RenewalColumns != nil {
		p.RenewalColumns = nil
		for k, w := range req.RenewalColumns {
			if renewalColumns[k] {
				if p.RenewalColumns == nil {
					p.RenewalColumns = map[string]int{}
				}
				p.RenewalColumns[k] = min(max(w, minColumn), maxColumn)
			}
		}
	}
	p, err := s.opts.Store.UpdatePrefs(r.Context(), u.ID, p)
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

var currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)

// The Subscriptions page's columns that can be given a width, and how narrow and wide.
var renewalColumns = map[string]bool{"name": true, "type": true, "amount": true, "cycle": true, "date": true, "card": true, "actions": true}

const minColumn, maxColumn = 20, 800

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decode(w, r, &req) {
		return
	}
	// Throttled like sign-in, so a stolen session can't be used to guess the password.
	key := "change:" + strconv.FormatInt(u.ID, 10)
	if !s.limiter.begin(key) {
		writeError(w, http.StatusTooManyRequests, "Too many failed attempts. Wait 15 minutes and try again.")
		return
	}
	_, err := s.opts.Store.Authenticate(r.Context(), u.Email, req.Current)
	if err != nil && !errors.Is(err, store.ErrInvalidCredentials) {
		s.limiter.release(key)
		s.internalError(w, err)
		return
	}
	s.limiter.finish(err != nil, key)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Your current password is incorrect.")
		return
	}
	// Every session ends, this one too: it goes on under a new token.
	if err := s.opts.Store.SetPassword(r.Context(), u.ID, req.New, "", false); err != nil {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	token, err := s.opts.Store.CreateSession(r.Context(), u.ID, sessionTTL)
	if err != nil {
		s.internalError(w, err)
		return
	}
	s.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------------------------------------------------------------- model settings

type modelRequest struct {
	Preset  string  `json:"preset"`
	Kind    string  `json:"kind"`
	BaseURL string  `json:"base_url"`
	Model   string  `json:"model"`
	APIKey  *string `json:"api_key"` // omitted: keep the stored key; "": remove it
	// Routing, through OpenRouter: how it picks among the model's providers.
	Routing *store.Routing `json:"routing"`
}

// cleanRouting checks OpenRouter routing as given: a sort it knows, and
// providers by slug (lower case, each once). None when it says nothing.
func cleanRouting(r *store.Routing) (*store.Routing, error) {
	if r == nil {
		return nil, nil
	}
	sort := strings.ToLower(strings.TrimSpace(r.Sort))
	if !slices.Contains(provider.Sorts, sort) {
		return nil, fmt.Errorf("unknown routing %q: price, throughput or latency", r.Sort)
	}
	slugs := func(in []string) ([]string, error) {
		var out []string
		for _, s := range in {
			s = strings.ToLower(strings.TrimSpace(s))
			if s == "" || slices.Contains(out, s) {
				continue
			}
			if len(s) > 60 || strings.ContainsAny(s, " ,") {
				return nil, fmt.Errorf("%q isn't a provider's slug, such as deepinfra", s)
			}
			out = append(out, s)
		}
		if len(out) > 20 {
			return nil, errors.New("name at most 20 providers")
		}
		return out, nil
	}
	order, err := slugs(r.Order)
	if err != nil {
		return nil, err
	}
	ignore, err := slugs(r.Ignore)
	if err != nil {
		return nil, err
	}
	if sort == "" && len(order) == 0 && len(ignore) == 0 {
		return nil, nil
	}
	return &store.Routing{Sort: sort, Order: order, Ignore: ignore}, nil
}

func (s *Server) handleSaveModel(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	var req modelRequest
	if !decode(w, r, &req) {
		return
	}
	switch req.Kind {
	case "openai", "anthropic":
	case "fake":
		if !s.opts.AllowFake {
			writeError(w, http.StatusBadRequest, "The fake provider is not enabled on this server.")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "Choose a provider.")
		return
	}
	conf := store.ProviderConf{Kind: req.Kind, BaseURL: strings.TrimSpace(req.BaseURL), Model: strings.TrimSpace(req.Model)}
	if req.Kind == "openai" {
		routing, err := cleanRouting(req.Routing)
		if err != nil {
			writeError(w, http.StatusBadRequest, sentence(err))
			return
		}
		conf.Routing = routing
	}
	ms, err := s.opts.Store.SaveProvider(r.Context(), u.ID, req.Preset, conf, req.APIKey)
	if errors.Is(err, store.ErrKeyAgain) {
		writeError(w, http.StatusBadRequest, "Enter the API key again for the new base URL.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	writeJSON(w, http.StatusOK, ms)
}

// providerClient builds a client from the signed-in user's saved provider and key.
func (s *Server) providerClient(r *http.Request) (provider.Client, provider.Config, error) {
	return s.providerClientFor(r.Context(), currentUser(r.Context()).ID)
}

// providerClientFor is the model a user has chosen, with their key.
func (s *Server) providerClientFor(ctx context.Context, userID int64) (provider.Client, provider.Config, error) {
	_, conf, key, err := s.opts.Store.ActiveProvider(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, provider.Config{}, &provider.Error{Msg: "Choose an AI model and add your API key in Settings first.", Status: http.StatusBadRequest}
	}
	if err != nil {
		return nil, provider.Config{}, &provider.Error{Msg: sentence(err), Status: http.StatusInternalServerError}
	}
	cfg := provider.Config{Kind: conf.Kind, BaseURL: conf.BaseURL, Model: conf.Model, APIKey: key}
	if r := conf.Routing; r != nil {
		cfg.Routing = &provider.Routing{Sort: r.Sort, Order: r.Order, Ignore: r.Ignore}
	}
	client, err := provider.New(cfg, s.opts.AllowFake, s.http)
	return client, cfg, err
}

// ---------------------------------------------------------------- admin: accounts

type userRequest struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Password string `json:"password"`
	IsAdmin  bool   `json:"is_admin"`
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.opts.Store.ListUsers(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req userRequest
	if !decode(w, r, &req) {
		return
	}
	u, err := s.opts.Store.CreateUser(r.Context(), req.Email, req.Name, req.Password, req.IsAdmin)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrEmailTaken) || errors.Is(err, store.ErrNameTaken) {
			status = http.StatusConflict
		}
		writeError(w, status, sentence(err))
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

func pathUserID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "No such account.")
		return 0, false
	}
	return id, true
}

func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUserID(w, r)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	keep := ""
	if id == currentUser(r.Context()).ID {
		keep = currentToken(r.Context())
	}
	// A reset may follow the account being taken: its agent tokens go too.
	if err := s.opts.Store.SetPassword(r.Context(), id, req.Password, keep, true); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, sentence(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUserID(w, r)
	if !ok {
		return
	}
	if id == currentUser(r.Context()).ID {
		writeError(w, http.StatusBadRequest, "You can't delete your own account while signed in to it.")
		return
	}
	if err := s.opts.Store.DeleteUser(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "No such account.")
			return
		}
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------------------------------------------------------------- agent tokens (MCP)

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.opts.Store.ListAgentTokens(r.Context(), currentUser(r.Context()).ID)
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	token, rec, err := s.opts.Store.CreateAgentToken(r.Context(), currentUser(r.Context()).ID, req.Name)
	if errors.Is(err, store.ErrTooManyTokens) {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	// The only time the token is ever sent: the browser shows it once.
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "info": rec, "endpoint": s.publicURL(r) + "/mcp"})
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err == nil {
		err = s.opts.Store.DeleteAgentToken(r.Context(), currentUser(r.Context()).ID, id)
	}
	if err != nil {
		writeError(w, http.StatusNotFound, "That token doesn't exist.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleSetName: {name}, the user's own name (unique; empty shows the email).
func (s *Server) handleSetName(w http.ResponseWriter, r *http.Request) {
	s.setName(w, r, currentUser(r.Context()).ID)
}

// handleSetUserName: {name}, an admin naming an account.
func (s *Server) handleSetUserName(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUserID(w, r)
	if !ok {
		return
	}
	if _, err := s.opts.Store.GetUser(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "No such account.")
		return
	}
	s.setName(w, r, id)
}

func (s *Server) setName(w http.ResponseWriter, r *http.Request, userID int64) {
	var req struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	u, err := s.opts.Store.SetUserName(r.Context(), userID, req.Name)
	if errors.Is(err, store.ErrNameTaken) {
		writeError(w, http.StatusConflict, sentence(err))
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, sentence(err))
		return
	}
	writeJSON(w, http.StatusOK, u)
}
