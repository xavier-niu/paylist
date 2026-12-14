package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// Saved models: the first is the default, any can be made the default,
// and deleting the default makes another the default, or none.
func TestSavedModels(t *testing.T) {
	ctx := context.Background()
	st, u := newStore(t)
	key := "sk-a"
	a := ModelInput{Preset: "openrouter", ProviderConf: ProviderConf{Kind: "openai", BaseURL: "https://openrouter.ai/api/v1", Model: "x/a"}}
	_, idA, err := st.SaveModel(ctx, u.ID, "", a, &key)
	if err != nil {
		t.Fatal(err)
	}
	b := ModelInput{Preset: "anthropic", Name: "Work", ProviderConf: ProviderConf{Kind: "anthropic", Model: "claude-opus-5-5"}}
	ms, idB, err := st.SaveModel(ctx, u.ID, "", b, nil)
	if err != nil || ms.Default != idA || len(ms.Models) != 2 || idA == idB {
		t.Fatalf("second model: %+v %v", ms, err)
	}
	if !ms.Models[0].HasKey || ms.Models[1].HasKey || ms.Models[1].Name != "Work" {
		t.Errorf("models: %+v", ms.Models)
	}
	if m, _, _ := st.ModelFor(ctx, u.ID, idB); m.Name != "Work" {
		t.Errorf("by id: %+v", m)
	}
	if ms, err = st.SetDefaultModel(ctx, u.ID, idB); err != nil || ms.Default != idB {
		t.Fatalf("make default: %+v %v", ms, err)
	}
	if m, k, _ := st.ModelFor(ctx, u.ID, ""); m.ID != idB || k != "" {
		t.Errorf("the default: %+v %q", m, k)
	}
	if m, k, _ := st.ModelFor(ctx, u.ID, idA); m.Model != "x/a" || k != "sk-a" {
		t.Errorf("another: %+v %q", m, k)
	}
	if _, err := st.SetDefaultModel(ctx, u.ID, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a model not saved as the default: %v", err)
	}
	if _, _, err := st.ModelFor(ctx, u.ID, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a model not saved: %v", err)
	}
	if ms, err = st.DeleteModel(ctx, u.ID, idB); err != nil || ms.Default != idA || len(ms.Models) != 1 {
		t.Fatalf("delete the default: %+v %v", ms, err)
	}
	if ms, err = st.DeleteModel(ctx, u.ID, idA); err != nil || ms.Default != "" || len(ms.Models) != 0 {
		t.Fatalf("delete the last: %+v %v", ms, err)
	}
	if _, _, err := st.ModelFor(ctx, u.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("no default: %v", err)
	}
	for i := range MaxModels {
		if _, _, err := st.SaveModel(ctx, u.ID, "", b, nil); err != nil {
			t.Fatalf("model %d: %v", i+1, err)
		}
	}
	if _, _, err := st.SaveModel(ctx, u.ID, "", b, nil); !errors.Is(err, ErrTooManyModels) {
		t.Errorf("past the limit: %v", err)
	}
}

// A user set up before models were saved by name: each service's setup is
// a saved model, with its key, and the one in use is the default.
func TestSavedModelsFromSetupsByService(t *testing.T) {
	ctx := context.Background()
	st, u := newStore(t)
	providers, _ := json.Marshal(map[string]ProviderConf{
		"anthropic":  {Kind: "anthropic", Model: "claude-opus-5-5"},
		"openrouter": {Kind: "openai", BaseURL: "https://openrouter.ai/api/v1", Model: "x/a", Routing: &Routing{Sort: "price"}},
	})
	keys, _ := json.Marshal(map[string]string{"anthropic": "sk-ant", "openrouter": "sk-or"})
	if _, err := st.db.Exec(`INSERT INTO model_settings (user_id, active, providers, sealed_keys) VALUES (?, 'openrouter', ?, ?)`,
		u.ID, string(providers), st.sealer.seal(keys, u.ID)); err != nil {
		t.Fatal(err)
	}
	ms, err := st.GetModelSettings(ctx, u.ID)
	if err != nil || ms.Default != "openrouter" || len(ms.Models) != 2 {
		t.Fatalf("read: %+v %v", ms, err)
	}
	if m := ms.Models[0]; m.ID != "openrouter" || m.Preset != "openrouter" || m.Routing == nil || m.Routing.Sort != "price" || !m.HasKey {
		t.Errorf("the default, first: %+v", m)
	}
	if m, k, _ := st.ModelFor(ctx, u.ID, ""); m.Model != "x/a" || k != "sk-or" {
		t.Errorf("the default: %+v %q", m, k)
	}
	// Saved again, in the new form, the keys stay with their models.
	in := ModelInput{Preset: "anthropic", Name: "Claude", ProviderConf: ProviderConf{Kind: "anthropic", Model: "claude-sonnet-5-5"}}
	if _, _, err := st.SaveModel(ctx, u.ID, "anthropic", in, nil); err != nil {
		t.Fatal(err)
	}
	if m, k, _ := st.ModelFor(ctx, u.ID, "anthropic"); m.Name != "Claude" || m.Model != "claude-sonnet-5-5" || k != "sk-ant" {
		t.Errorf("edited: %+v %q", m, k)
	}
	ms, _ = st.GetModelSettings(ctx, u.ID)
	if ms.Default != "openrouter" || len(ms.Models) != 2 || !ms.Models[0].HasKey || !ms.Models[1].HasKey {
		t.Errorf("after saving: %+v", ms)
	}
}
