package store

import (
	"context"
	"strings"
	"testing"
)

func TestServerSettingsSealed(t *testing.T) {
	ctx := context.Background()
	st, _ := newStore(t)
	in := ServerSettings{SiteURL: "https://pay.example.com", AllowPrivateURLs: true, TurnstileSiteKey: "site", TurnstileSecret: "shh-secret"}
	if err := st.SaveServerSettings(ctx, in); err != nil {
		t.Fatal(err)
	}
	raw, err := st.Setting(ctx, setTurnstileSecret)
	if err != nil || raw == "" || strings.Contains(raw, "shh-secret") {
		t.Fatalf("kept as %q (%v)", raw, err)
	}
	got, err := st.ServerSettings(ctx)
	if err != nil || got != in {
		t.Fatalf("read back %+v %v", got, err)
	}
	if err := st.SaveServerSettings(ctx, ServerSettings{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.ServerSettings(ctx); got != (ServerSettings{}) {
		t.Fatalf("cleared: %+v", got)
	}
}
