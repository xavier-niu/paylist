// Command paylist runs the Paylist web server and manages its accounts.
//
//	paylist [serve] [-addr host:port] [-data dir] [-static dir]
//	paylist user add -email you@example.com [-name "Your Name"] [-admin]
//	paylist user list
//	paylist user passwd -email you@example.com
//	paylist user delete -email you@example.com
//	paylist settings show
//	paylist settings turnstile off
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	_ "time/tzdata" // report time zones, on systems without a zone database

	"golang.org/x/term"

	"github.com/xavier-niu/paylist/internal/server"
	"github.com/xavier-niu/paylist/internal/store"
	"github.com/xavier-niu/paylist/web"
)

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "user":
		err = userCmd(args)
	case "settings":
		err = settingsCmd(args)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `Usage:
  paylist [serve] [-addr host:port] [-data dir] [-static dir]
  paylist user add -email EMAIL [-name NAME] [-admin]
  paylist user list
  paylist user passwd -email EMAIL
  paylist user delete -email EMAIL
  paylist settings show
  paylist settings turnstile off   stop asking "Verify you are human", when sign-in is stuck on it

Environment:
  PAYLIST_ADDR            listen address (default 127.0.0.1:8080)
  PAYLIST_DATA            data directory holding paylist.db and secret.key (default ./data)
  PAYLIST_SECRET          32-byte key (hex or base64) for encrypting stored API keys;
                            if unset, one is generated in the data directory
  PAYLIST_ADMIN_EMAIL     with PAYLIST_ADMIN_PASSWORD: create this admin on first start
  PAYLIST_SECURE_COOKIES  set to 1 to always mark the session cookie Secure (it is over TLS, or behind
                            a proxy sending X-Forwarded-Proto: https)
  PAYLIST_PUBLIC_URL      how people reach the server (e.g. https://pay.example.com): the MCP address,
                            and reports' links (else Settings → Server's, else the address the app
                            was last opened at)
  PAYLIST_TURNSTILE_SITE_KEY, PAYLIST_TURNSTILE_SECRET
                          Cloudflare Turnstile keys: ask "Verify you are human" on sign-in
                            (else as set in Settings → Server)
  PAYLIST_TRUSTED_PROXIES addresses or CIDR ranges of the reverse proxies whose X-Forwarded-For and
                            X-Forwarded-Proto are believed (default: any on loopback or a private address)
  PAYLIST_ALLOW_PRIVATE_URLS
                          1 lets channels and AI models be on private addresses (a local ntfy or
                            Ollama), 0 keeps them to public ones (else as set in Settings → Server)
  PAYLIST_PASSWORD        password for "user add" / "user passwd" instead of a prompt
  PAYLIST_DEV_FAKE        set to 1 to offer the offline demo model (demos and tests only)
  PAYLIST_DEMO_SEED       set to 1 to fill the PAYLIST_ADMIN_EMAIL account's empty table with demo data
`)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func openStore(dataDir string) (*store.Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	secret, err := store.LoadSecret(os.Getenv("PAYLIST_SECRET"), filepath.Join(dataDir, "secret.key"))
	if err != nil {
		return nil, err
	}
	return store.Open(filepath.Join(dataDir, "paylist.db"), secret)
}

// ---------------------------------------------------------------- serve

func serve(args []string) error {
	fl := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fl.String("addr", envOr("PAYLIST_ADDR", "127.0.0.1:8080"), "listen address")
	dataDir := fl.String("data", envOr("PAYLIST_DATA", "data"), "data directory")
	staticDir := fl.String("static", os.Getenv("PAYLIST_STATIC_DIR"), "serve the UI from this directory instead of the embedded copy (frontend development)")
	_ = fl.Parse(args)

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	st, err := openStore(*dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	allowFake := os.Getenv("PAYLIST_DEV_FAKE") == "1"
	if err := bootstrapAdmin(st, logger, allowFake); err != nil {
		return err
	}

	var static fs.FS = web.Static()
	if *staticDir != "" {
		static = os.DirFS(*staticDir)
		logger.Info("serving UI from disk", "dir", *staticDir)
	}
	if os.Getenv("PAYLIST_DEMO_SEED") == "1" && os.Getenv("PAYLIST_ADMIN_EMAIL") != "" {
		n, subs, err := seedDemo(context.Background(), st, os.Getenv("PAYLIST_ADMIN_EMAIL"))
		if err != nil {
			return err
		}
		if n > 0 || subs > 0 {
			logger.Info("filled the demo table", "entries", n, "subscriptions", subs)
		}
	}
	if allowFake {
		logger.Warn("demo model enabled (PAYLIST_DEV_FAKE=1); for development only")
	}

	proxies, err := server.ParseTrustedProxies(os.Getenv("PAYLIST_TRUSTED_PROXIES"))
	if err != nil {
		return err
	}
	var allowPrivate *bool // unset: Settings → Server says
	switch v := os.Getenv("PAYLIST_ALLOW_PRIVATE_URLS"); v {
	case "":
	case "1", "0":
		b := v == "1"
		allowPrivate = &b
	default:
		return fmt.Errorf("PAYLIST_ALLOW_PRIVATE_URLS is %q: use 1 or 0", v)
	}
	app := server.New(server.Options{
		Store: st, Static: static, AllowFake: allowFake, Logger: logger,
		SecureCookies:    os.Getenv("PAYLIST_SECURE_COOKIES") == "1",
		PublicURL:        os.Getenv("PAYLIST_PUBLIC_URL"),
		AllowPrivateURLs: allowPrivate,
		TrustedProxies:   proxies,
		Turnstile:        server.NewTurnstile(os.Getenv("PAYLIST_TURNSTILE_SITE_KEY"), os.Getenv("PAYLIST_TURNSTILE_SECRET")),
	})
	srv := &http.Server{
		Addr:              *addr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go purgeExpired(ctx, st, logger)
	go app.RunReports(ctx)
	errc := make(chan error, 1)
	go func() {
		logger.Info("Paylist listening", "url", "http://"+*addr, "data", *dataDir)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// bootstrapAdmin creates the first admin from env vars, or explains how to.
// In development mode (devMode) a short password is accepted, for quick demos.
func bootstrapAdmin(st *store.Store, logger *slog.Logger, devMode bool) error {
	ctx := context.Background()
	n, err := st.CountUsers(ctx)
	if err != nil {
		return err
	}
	email, pw := os.Getenv("PAYLIST_ADMIN_EMAIL"), os.Getenv("PAYLIST_ADMIN_PASSWORD")
	if n > 0 {
		// The env admin is only for a fresh database; say so if it was expected.
		if email != "" {
			if _, err := st.GetUserByEmail(ctx, email); err != nil {
				logger.Warn("PAYLIST_ADMIN_EMAIL ignored: the database already has accounts, and none with this email "+
					"(use another data directory, or add it with: paylist user add -admin -email ...)", "email", email)
			}
		}
		return nil
	}
	if email == "" || pw == "" {
		logger.Warn("no accounts yet: open the app in a browser to create the first admin " +
			"(or run: paylist user add -admin -email you@example.com). Until then, anyone who " +
			"reaches this server can do it, so finish setup now or set PAYLIST_ADMIN_EMAIL and PAYLIST_ADMIN_PASSWORD")
		return nil
	}
	create := st.CreateUser
	if devMode && store.ValidatePassword(pw) != nil {
		create = st.CreateDemoUser
		logger.Warn("demo admin has a short password; fine on your own machine, never on a shared server")
	}
	u, err := create(ctx, email, "", pw, true)
	if err != nil {
		return fmt.Errorf("create admin from PAYLIST_ADMIN_EMAIL: %w", err)
	}
	logger.Info("created the first admin", "email", u.Email)
	return nil
}

// purgeExpired deletes expired sessions, hourly.
func purgeExpired(ctx context.Context, st *store.Store, _ *slog.Logger) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		_ = st.PurgeExpiredSessions(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ---------------------------------------------------------------- user management

func userCmd(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("missing user subcommand")
	}
	sub, args := args[0], args[1:]
	fl := flag.NewFlagSet("user "+sub, flag.ExitOnError)
	dataDir := fl.String("data", envOr("PAYLIST_DATA", "data"), "data directory")
	email := fl.String("email", "", "account email")
	name := fl.String("name", "", "display name")
	admin := fl.Bool("admin", false, "make the account an admin")
	_ = fl.Parse(args)

	st, err := openStore(*dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()

	needEmail := func() error {
		if *email == "" {
			return fmt.Errorf("user %s needs -email", sub)
		}
		return nil
	}
	switch sub {
	case "add":
		if err := needEmail(); err != nil {
			return err
		}
		pw, err := readPassword("Password for " + *email)
		if err != nil {
			return err
		}
		u, err := st.CreateUser(ctx, *email, *name, pw, *admin)
		if err != nil {
			return err
		}
		role := "member"
		if u.IsAdmin {
			role = "admin"
		}
		fmt.Printf("Created %s (%s).\n", u.Email, role)
	case "list":
		users, err := st.ListUsers(ctx)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tEMAIL\tNAME\tROLE\tCREATED")
		for _, u := range users {
			role := "member"
			if u.IsAdmin {
				role = "admin"
			}
			fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", u.ID, u.Email, u.Name, role, u.CreatedAt)
		}
		return tw.Flush()
	case "passwd":
		if err := needEmail(); err != nil {
			return err
		}
		u, err := st.GetUserByEmail(ctx, *email)
		if err != nil {
			return fmt.Errorf("no account for %s", *email)
		}
		pw, err := readPassword("New password for " + u.Email)
		if err != nil {
			return err
		}
		if err := st.SetPassword(ctx, u.ID, pw, "", true); err != nil {
			return err
		}
		fmt.Printf("Changed the password for %s and signed them out everywhere.\n", u.Email)
	case "delete":
		if err := needEmail(); err != nil {
			return err
		}
		u, err := st.GetUserByEmail(ctx, *email)
		if err != nil {
			return fmt.Errorf("no account for %s", *email)
		}
		if err := st.DeleteUser(ctx, u.ID); err != nil {
			return err
		}
		fmt.Printf("Deleted %s and all of their data.\n", u.Email)
	default:
		usage()
		return fmt.Errorf("unknown user subcommand %q", sub)
	}
	return nil
}

// settingsCmd shows the server's settings kept in Settings → Server, or
// turns Turnstile off: the way back in when sign-in is stuck on it. A running
// server takes the change within a minute.
func settingsCmd(args []string) error {
	fl := flag.NewFlagSet("settings", flag.ExitOnError)
	dataDir := fl.String("data", envOr("PAYLIST_DATA", "data"), "data directory")
	var words []string // flags go before the words or after them
	for _ = fl.Parse(args); fl.NArg() > 0; _ = fl.Parse(args) {
		words, args = append(words, fl.Arg(0)), fl.Args()[1:]
	}
	args = words
	st, err := openStore(*dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	kept, err := st.ServerSettings(ctx)
	if err != nil {
		return err
	}
	switch strings.Join(args, " ") {
	case "show", "":
		turnstile := "off"
		if kept.TurnstileSiteKey != "" {
			turnstile = "on, site key " + kept.TurnstileSiteKey
		}
		fmt.Printf("Public URL:          %s\nPrivate addresses:   %v\nTurnstile:           %s\n", orNone(kept.SiteURL), kept.AllowPrivateURLs, turnstile)
		fmt.Println("(Environment variables, when set, win over these.)")
	case "turnstile off":
		kept.TurnstileSiteKey, kept.TurnstileSecret = "", ""
		if err := st.SaveServerSettings(ctx, kept); err != nil {
			return err
		}
		fmt.Println("Turned Turnstile off; a running server stops asking within a minute.")
		if os.Getenv("PAYLIST_TURNSTILE_SITE_KEY") != "" {
			fmt.Println("PAYLIST_TURNSTILE_SITE_KEY is set here too: unset it where Paylist runs, and restart it.")
		}
	default:
		usage()
		return fmt.Errorf("unknown settings command %q", strings.Join(args, " "))
	}
	return nil
}

func orNone(v string) string {
	if v == "" {
		return "(none)"
	}
	return v
}

// readPassword takes PAYLIST_PASSWORD, prompts without echo on a terminal, or
// reads one line from stdin when piped.
func readPassword(prompt string) (string, error) {
	if pw := os.Getenv("PAYLIST_PASSWORD"); pw != "" {
		return pw, store.ValidatePassword(pw)
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no password on stdin")
		}
		pw := strings.TrimRight(line, "\r\n")
		return pw, store.ValidatePassword(pw)
	}
	fmt.Fprintf(os.Stderr, "%s: ", prompt)
	first, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if err := store.ValidatePassword(string(first)); err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Repeat it: ")
	second, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(first) != string(second) {
		return "", errors.New("the passwords don't match")
	}
	return string(first), nil
}
