package main

import (
	"context"
	"testing"

	"github.com/xavier-niu/paylist/internal/store"
)

// paylist settings turnstile off is the way back in when sign-in is stuck on the check.
func TestSettingsTurnstileOff(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PAYLIST_SECRET", "")
	t.Setenv("PAYLIST_TURNSTILE_SITE_KEY", "")
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveServerSettings(context.Background(), store.ServerSettings{TurnstileSiteKey: "site", TurnstileSecret: "shh"}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if err := settingsCmd([]string{"-data", dir, "turnstile", "off"}); err != nil {
		t.Fatal(err)
	}
	st, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got, _ := st.ServerSettings(context.Background()); got.TurnstileSiteKey != "" {
		t.Fatalf("still on: %+v", got)
	}
}
