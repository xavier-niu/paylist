package store

import (
	"context"
	"encoding/base64"
	"errors"
)

// ServerSettings are the settings of the server an admin keeps in the app
// (Settings → Server). The server's environment, when it sets one, wins.
type ServerSettings struct {
	// SiteURL is how people reach the app (e.g. https://pay.example.com),
	// for links in reports and the MCP address; "" for the requests' own.
	SiteURL string
	// AllowPrivateURLs lets channels and AI models be on private addresses.
	AllowPrivateURLs bool
	// Cloudflare Turnstile's keys, both set or neither; the secret is kept
	// encrypted.
	TurnstileSiteKey, TurnstileSecret string
}

const (
	setSiteURL         = "site_url"
	setAllowPrivate    = "allow_private_urls"
	setTurnstileKey    = "turnstile_site_key"
	setTurnstileSecret = "turnstile_secret"
)

// ServerSettings reads the settings the admins keep.
func (s *Store) ServerSettings(ctx context.Context) (ServerSettings, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM server_settings WHERE key IN (?, ?, ?, ?)`,
		setSiteURL, setAllowPrivate, setTurnstileKey, setTurnstileSecret)
	if err != nil {
		return ServerSettings{}, err
	}
	defer rows.Close()
	var out ServerSettings
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return ServerSettings{}, err
		}
		switch k {
		case setSiteURL:
			out.SiteURL = v
		case setAllowPrivate:
			out.AllowPrivateURLs = v == "1"
		case setTurnstileKey:
			out.TurnstileSiteKey = v
		case setTurnstileSecret:
			sealed, err := base64.StdEncoding.DecodeString(v)
			if err != nil {
				return ServerSettings{}, err
			}
			plain, err := s.sealer.openWith(sealed, serverAAD)
			if err != nil {
				return ServerSettings{}, errors.New("the Turnstile secret can't be read: was secret.key changed?")
			}
			out.TurnstileSecret = string(plain)
		}
	}
	if err := rows.Err(); err != nil {
		return ServerSettings{}, err
	}
	if out.TurnstileSiteKey == "" || out.TurnstileSecret == "" {
		out.TurnstileSiteKey, out.TurnstileSecret = "", ""
	}
	return out, nil
}

// SaveServerSettings keeps the settings, all at once.
func (s *Store) SaveServerSettings(ctx context.Context, in ServerSettings) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	put := func(k, v string) error {
		var err error
		if v == "" {
			_, err = tx.ExecContext(ctx, `DELETE FROM server_settings WHERE key = ?`, k)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO server_settings (key, value) VALUES (?, ?)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value`, k, v)
		}
		return err
	}
	allow := ""
	if in.AllowPrivateURLs {
		allow = "1"
	}
	key, secret := in.TurnstileSiteKey, ""
	if key != "" && in.TurnstileSecret != "" {
		secret = base64.StdEncoding.EncodeToString(s.sealer.sealWith([]byte(in.TurnstileSecret), serverAAD))
	} else {
		key = ""
	}
	for _, kv := range [][2]string{{setSiteURL, in.SiteURL}, {setAllowPrivate, allow}, {setTurnstileKey, key}, {setTurnstileSecret, secret}} {
		if err := put(kv[0], kv[1]); err != nil {
			return err
		}
	}
	return tx.Commit()
}
