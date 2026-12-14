package store

import (
	"context"
	"errors"
	"testing"
)

// A stored key or webhook header goes only where it was given for.
func TestCredentialsStayWithTheirAddress(t *testing.T) {
	ctx := context.Background()
	st, u := newStore(t)

	key := "sk-secret"
	in := ModelInput{Preset: "custom", ProviderConf: ProviderConf{Kind: "openai", BaseURL: "https://api.example.com/v1", Model: "m"}}
	_, id, err := st.SaveModel(ctx, u.ID, "", in, &key)
	if err != nil {
		t.Fatal(err)
	}
	in.Model = "m2" // the same address: the key stays
	if _, _, err := st.SaveModel(ctx, u.ID, id, in, nil); err != nil {
		t.Fatal(err)
	}
	moved := in
	moved.BaseURL = "https://evil.example.net/v1"
	if _, _, err := st.SaveModel(ctx, u.ID, id, moved, nil); !errors.Is(err, ErrKeyAgain) {
		t.Fatalf("moved without the key: %v", err)
	}
	other := "sk-other"
	if _, _, err := st.SaveModel(ctx, u.ID, id, moved, &other); err != nil {
		t.Fatal(err)
	}
	if _, k, _ := st.ModelFor(ctx, u.ID, ""); k != "sk-other" {
		t.Fatalf("key: %q", k)
	}

	kind, name, url := "webhook", "Hook", "https://hooks.example.com/a"
	c, err := st.AddChannel(ctx, u.ID, ChannelInput{Kind: &kind, Name: &name, URL: &url, Headers: &[]Header{{"Authorization", "Bearer s3cret"}}})
	if err != nil {
		t.Fatal(err)
	}
	renamed := "Renamed"
	if _, err := st.UpdateChannel(ctx, u.ID, c.ID, ChannelInput{Name: &renamed}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	evil := "https://evil.example.net/"
	if _, err := st.UpdateChannel(ctx, u.ID, c.ID, ChannelInput{URL: &evil}); err == nil {
		t.Fatal("moved without the headers")
	}
	if _, err := st.UpdateChannel(ctx, u.ID, c.ID, ChannelInput{URL: &evil, Headers: &[]Header{{"Authorization", ""}}}); err == nil {
		t.Fatal("moved keeping the header's value")
	}
	got, err := st.UpdateChannel(ctx, u.ID, c.ID, ChannelInput{URL: &evil, Headers: &[]Header{{"Authorization", "Bearer new"}}})
	if err != nil || got.URL != evil || got.Headers[0].Value != "Bearer new" {
		t.Fatalf("moved with new headers: %+v %v", got, err)
	}
}

func TestResetRevokesTokens(t *testing.T) {
	ctx := context.Background()
	st, u := newStore(t)
	tok, _, err := st.CreateAgentToken(ctx, u.ID, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetPassword(ctx, u.ID, "password2", "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UserByAgentToken(ctx, tok); err != nil {
		t.Fatalf("a change kept the token: %v", err)
	}
	if err := st.SetPassword(ctx, u.ID, "password3", "", true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UserByAgentToken(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a reset left the token: %v", err)
	}
}

// Leaving a ledger ends one's conversations shared with it.
func TestLeavingEndsShares(t *testing.T) {
	ctx := context.Background()
	st, owner := newStore(t)
	m, err := st.CreateUser(ctx, "m@example.com", "", "password1", false)
	if err != nil {
		t.Fatal(err)
	}
	l := personal(t, st, owner)
	if _, err := st.AddLedgerMember(ctx, l, "m@example.com", RoleEditor); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveChat(ctx, m.ID, "abcdef12", "Hi", "", []byte(`[]`)); err != nil {
		t.Fatal(err)
	}
	share, err := st.ShareChat(ctx, m.ID, "abcdef12", l)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveLedgerMember(ctx, l, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.SharedChat(ctx, share); !errors.Is(err, ErrNotFound) {
		t.Fatalf("still shared: %v", err)
	}
}
