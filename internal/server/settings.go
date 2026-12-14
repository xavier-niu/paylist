package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/xavier-niu/paylist/internal/store"
)

// The server's settings: a public URL, whether channels and AI models may be
// on private addresses, and Cloudflare Turnstile. The admins keep them in the
// app (Settings → Server); one the server's environment sets wins, and the
// admins see it locked.
//
//   GET /api/admin/settings    the settings, each with whether it is locked
//   PUT /api/admin/settings    {public_url?, allow_private_urls?, turnstile?}
//
// Turnstile is turned on, or its keys changed, only with a token from its
// widget drawn with the new site key, which the new secret must pass: wrong
// keys would keep everyone from signing in, the admins too.

// siteSettings are the server's settings in force.
type siteSettings struct {
	publicURL    string // "" for the requests' own
	allowPrivate bool
	turnstile    *Turnstile // nil: not asked
}

// settingsFresh is how long the settings read are kept: a change made from
// the command line (paylist settings) applies within it.
const settingsFresh = time.Minute

// settings are the server's settings in force: the environment's, else the
// admins'. They are read from the store again after a save, or a minute.
func (s *Server) settings(ctx context.Context) siteSettings {
	s.siteMu.Lock()
	defer s.siteMu.Unlock()
	if s.site != nil && time.Since(s.siteAt) < settingsFresh {
		return *s.site
	}
	var kept store.ServerSettings
	if s.opts.Store != nil {
		var err error
		if kept, err = s.opts.Store.ServerSettings(ctx); err != nil {
			// Not kept, so read again next time; meanwhile the safe side.
			s.opts.Logger.Error("server settings", "err", err)
			return s.merge(store.ServerSettings{})
		}
	}
	site := s.merge(kept)
	s.site, s.siteAt = &site, time.Now()
	return site
}

// merge is the settings in force with the admins' kept: the environment's win.
func (s *Server) merge(kept store.ServerSettings) siteSettings {
	out := siteSettings{publicURL: strings.TrimRight(kept.SiteURL, "/"), allowPrivate: kept.AllowPrivateURLs}
	if s.opts.PublicURL != "" {
		out.publicURL = strings.TrimRight(s.opts.PublicURL, "/")
	}
	if s.opts.AllowPrivateURLs != nil {
		out.allowPrivate = *s.opts.AllowPrivateURLs
	}
	switch {
	case s.opts.Turnstile != nil:
		out.turnstile = s.opts.Turnstile
	case kept.TurnstileSiteKey != "":
		out.turnstile = s.turnstileWith(kept.TurnstileSiteKey, kept.TurnstileSecret)
	}
	return out
}

func (s *Server) turnstileWith(siteKey, secret string) *Turnstile {
	return &Turnstile{SiteKey: siteKey, Secret: secret, VerifyURL: s.opts.TurnstileVerifyURL}
}

// settingsChanged forgets the settings in force, to read them again, and the
// connections made under the old ones.
func (s *Server) settingsChanged() {
	s.siteMu.Lock()
	s.site = nil
	s.siteMu.Unlock()
	if t, ok := s.http.Transport.(interface{ CloseIdleConnections() }); ok {
		t.CloseIdleConnections()
	}
}

type lockedString struct {
	Value  string `json:"value"`
	Locked bool   `json:"locked"` // set by the server's environment
}

type lockedBool struct {
	Value  bool `json:"value"`
	Locked bool `json:"locked"`
}

type turnstileSetting struct {
	SiteKey   string `json:"site_key"`   // "" when it's off
	HasSecret bool   `json:"has_secret"` // the secret is never sent
	Locked    bool   `json:"locked"`
}

type serverSettingsOut struct {
	PublicURL        lockedString     `json:"public_url"`
	AllowPrivateURLs lockedBool       `json:"allow_private_urls"`
	Turnstile        turnstileSetting `json:"turnstile"`
}

func (s *Server) serverSettingsOut(ctx context.Context) (serverSettingsOut, error) {
	kept, err := s.opts.Store.ServerSettings(ctx)
	if err != nil {
		return serverSettingsOut{}, err
	}
	in := s.merge(kept)
	out := serverSettingsOut{
		PublicURL:        lockedString{Value: in.publicURL, Locked: s.opts.PublicURL != ""},
		AllowPrivateURLs: lockedBool{Value: in.allowPrivate, Locked: s.opts.AllowPrivateURLs != nil},
		Turnstile:        turnstileSetting{Locked: s.opts.Turnstile != nil},
	}
	if in.turnstile != nil {
		out.Turnstile.SiteKey, out.Turnstile.HasSecret = in.turnstile.SiteKey, in.turnstile.Secret != ""
	}
	return out, nil
}

func (s *Server) handleGetServerSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.serverSettingsOut(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

var errLockedSetting = errors.New("This is set on the server, so it can't be changed here.")

func (s *Server) handleSaveServerSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PublicURL        *string `json:"public_url"`
		AllowPrivateURLs *bool   `json:"allow_private_urls"`
		Turnstile        *struct {
			Off     bool   `json:"off"`
			SiteKey string `json:"site_key"`
			Secret  string `json:"secret"` // "" keeps the one kept
			Token   string `json:"token"`  // from the widget drawn with site_key
		} `json:"turnstile"`
	}
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	kept, err := s.opts.Store.ServerSettings(ctx)
	if err != nil {
		s.internalError(w, err)
		return
	}
	if req.PublicURL != nil {
		if s.opts.PublicURL != "" {
			writeError(w, http.StatusConflict, errLockedSetting.Error())
			return
		}
		u, err := cleanSiteURL(*req.PublicURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		kept.SiteURL = u
	}
	if req.AllowPrivateURLs != nil {
		if s.opts.AllowPrivateURLs != nil {
			writeError(w, http.StatusConflict, errLockedSetting.Error())
			return
		}
		kept.AllowPrivateURLs = *req.AllowPrivateURLs
	}
	if ts := req.Turnstile; ts != nil {
		if s.opts.Turnstile != nil {
			writeError(w, http.StatusConflict, errLockedSetting.Error())
			return
		}
		if ts.Off {
			kept.TurnstileSiteKey, kept.TurnstileSecret = "", ""
		} else {
			key, secret := strings.TrimSpace(ts.SiteKey), strings.TrimSpace(ts.Secret)
			if secret == "" {
				secret = kept.TurnstileSecret
			}
			if key == "" || secret == "" || len(key) > 200 || len(secret) > 200 || strings.ContainsAny(key+secret, " \t\r\n") {
				writeError(w, http.StatusBadRequest, "Enter the site key and the secret key from Cloudflare.")
				return
			}
			ok, err := s.turnstileWith(key, secret).verify(ctx, ts.Token, s.clientIP(r))
			if err != nil {
				s.opts.Logger.Warn("turnstile", "err", err)
				writeError(w, http.StatusBadGateway, "Couldn't check that you're human. Try again.")
				return
			}
			if !ok {
				writeError(w, http.StatusBadRequest, "Pass the check with these keys before saving them.")
				return
			}
			kept.TurnstileSiteKey, kept.TurnstileSecret = key, secret
		}
	}
	if err := s.opts.Store.SaveServerSettings(ctx, kept); err != nil {
		s.internalError(w, err)
		return
	}
	s.settingsChanged()
	s.opts.Logger.Info("server settings changed", "by", currentUser(ctx).Email)
	out, err := s.serverSettingsOut(ctx)
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// cleanSiteURL checks a public URL: http(s), a host, and nothing after the
// path; "" for none.
func cleanSiteURL(v string) (string, error) {
	v = strings.TrimRight(strings.TrimSpace(v), "/")
	if v == "" {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(v) > 300 {
		return "", errors.New("The public URL is the address people open Paylist at, such as https://pay.example.com.")
	}
	return v, nil
}
