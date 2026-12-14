package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// ProviderConf is how to reach a model: the kind of API, where, which
// model, and for OpenRouter how it picks a provider. Never the key.
type ProviderConf struct {
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	// Routing is how OpenRouter picks the provider serving the model.
	Routing *Routing `json:"routing,omitempty"`
}

// Routing is OpenRouter's choice among a model's providers: what to prefer
// (price, throughput or latency; "" for OpenRouter's own balance), which
// to try first, and which never to use, by their slugs.
type Routing struct {
	Sort   string   `json:"sort,omitempty"`
	Order  []string `json:"order,omitempty"`
	Ignore []string `json:"ignore,omitempty"`
}

// SavedModel is one of a user's AI model setups. Preset is the service it
// was set up from (anthropic, openrouter, custom and so on). Name is the
// user's, or "" to be shown as "{service}/{model}", following the model.
type SavedModel struct {
	ID     string `json:"id"`
	Preset string `json:"preset"`
	Name   string `json:"name"`
	ProviderConf
	// HasKey says whether a key is kept for it; the key itself never
	// leaves the server.
	HasKey bool `json:"has_key"`
}

// ModelSettings is what the browser may see: the saved models and the
// default, the one used unless another is chosen ("" for none).
type ModelSettings struct {
	Default string       `json:"default"`
	Models  []SavedModel `json:"models"`
}

// MaxModels is how many models one user may save.
const MaxModels = 20

var (
	// ErrKeyAgain refuses to send a stored key to a new address.
	ErrKeyAgain = errors.New("a new base URL needs the API key again")
	// ErrTooManyModels refuses a model past MaxModels.
	ErrTooManyModels = errors.New("too many saved models")
)

// modelMu keeps one change to a user's models from losing another's.
var modelMu sync.Mutex

// loadModel reads a user's models and their keys, by model id. A user set
// up before models were saved by name has a setup per service: each is a
// saved model, its id the service's, so the keys kept by service fit; the
// one that was in use is the default. (The default is kept as "active".)
func (s *Store) loadModel(ctx context.Context, userID int64) (string, []SavedModel, map[string]string, error) {
	var active, providers string
	var models sql.NullString
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT active, providers, models, sealed_keys FROM model_settings WHERE user_id = ?`, userID).
		Scan(&active, &providers, &models, &sealed)
	keys := map[string]string{}
	if errors.Is(err, sql.ErrNoRows) {
		return "", []SavedModel{}, keys, nil
	}
	if err != nil {
		return "", nil, nil, err
	}
	if len(sealed) > 0 {
		plain, err := s.sealer.open(sealed, userID)
		if err != nil {
			return "", nil, nil, errors.New("stored API keys can't be decrypted; was PAYLIST_SECRET changed?")
		}
		_ = json.Unmarshal(plain, &keys)
	}
	list := []SavedModel{}
	if models.Valid {
		_ = json.Unmarshal([]byte(models.String), &list)
		return active, list, keys, nil
	}
	confs := map[string]ProviderConf{}
	_ = json.Unmarshal([]byte(providers), &confs)
	for preset, conf := range confs {
		list = append(list, SavedModel{ID: preset, Preset: preset, ProviderConf: conf})
	}
	sort.Slice(list, func(i, j int) bool { // the default first
		if (list[i].ID == active) != (list[j].ID == active) {
			return list[i].ID == active
		}
		return list[i].ID < list[j].ID
	})
	return active, list, keys, nil
}

func (s *Store) storeModel(ctx context.Context, userID int64, active string, list []SavedModel, keys map[string]string) error {
	for i := range list {
		list[i].HasKey = false // worked out on reading
	}
	mj, _ := json.Marshal(list)
	kj, _ := json.Marshal(keys)
	_, err := s.db.ExecContext(ctx, `INSERT INTO model_settings (user_id, active, models, sealed_keys) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET active = excluded.active, models = excluded.models, sealed_keys = excluded.sealed_keys`,
		userID, active, string(mj), s.sealer.seal(kj, userID))
	return err
}

func (s *Store) GetModelSettings(ctx context.Context, userID int64) (ModelSettings, error) {
	active, list, keys, err := s.loadModel(ctx, userID)
	if err != nil {
		return ModelSettings{}, err
	}
	for i := range list {
		list[i].HasKey = keys[list[i].ID] != ""
	}
	if indexOf(list, active) < 0 {
		active = ""
	}
	return ModelSettings{Default: active, Models: list}, nil
}

// ModelFor returns a saved model, the default when id is "", and its key.
func (s *Store) ModelFor(ctx context.Context, userID int64, id string) (SavedModel, string, error) {
	active, list, keys, err := s.loadModel(ctx, userID)
	if err != nil {
		return SavedModel{}, "", err
	}
	if id == "" {
		id = active
	}
	i := indexOf(list, id)
	if i < 0 {
		return SavedModel{}, "", ErrNotFound
	}
	return list[i], keys[id], nil
}

// ModelInput is a saved model as given: its service, name and setup.
type ModelInput struct {
	Preset string
	Name   string
	ProviderConf
}

// SaveModel saves a model, a new one when id is "". With no default, it
// becomes the default.
// key == nil keeps the stored key; a pointer to "" removes it. It returns
// the settings and the model's id.
func (s *Store) SaveModel(ctx context.Context, userID int64, id string, in ModelInput, key *string) (ModelSettings, string, error) {
	in.Preset = strings.TrimSpace(in.Preset)
	if in.Preset == "" || len(in.Preset) > 40 {
		return ModelSettings{}, "", errors.New("invalid provider")
	}
	in.Name = strings.TrimSpace(in.Name)
	if utf8.RuneCountInString(in.Name) > 60 {
		return ModelSettings{}, "", errors.New("a model's name is at most 60 characters")
	}
	modelMu.Lock()
	defer modelMu.Unlock()
	active, list, keys, err := s.loadModel(ctx, userID)
	if err != nil {
		return ModelSettings{}, "", err
	}
	var i int
	if id == "" {
		if len(list) >= MaxModels {
			return ModelSettings{}, "", ErrTooManyModels
		}
		for id == "" || indexOf(list, id) >= 0 {
			id = "m" + randomHex(4)
		}
		list = append(list, SavedModel{ID: id})
		i = len(list) - 1
	} else if i = indexOf(list, id); i < 0 {
		return ModelSettings{}, "", ErrNotFound
	} else if was := list[i]; key == nil && keys[id] != "" &&
		(strings.TrimRight(strings.TrimSpace(was.BaseURL), "/") != strings.TrimRight(strings.TrimSpace(in.BaseURL), "/") || was.Kind != in.Kind) {
		// A key goes only where it was given for: to a new address (or
		// kind of API), it is given again.
		return ModelSettings{}, "", ErrKeyAgain
	}
	list[i] = SavedModel{ID: id, Preset: in.Preset, Name: in.Name, ProviderConf: in.ProviderConf}
	if key != nil {
		if k := strings.TrimSpace(*key); k == "" {
			delete(keys, id)
		} else {
			keys[id] = k
		}
	}
	if indexOf(list, active) < 0 {
		active = id
	}
	if err := s.storeModel(ctx, userID, active, list, keys); err != nil {
		return ModelSettings{}, "", err
	}
	ms, err := s.GetModelSettings(ctx, userID)
	return ms, id, err
}

// SetDefaultModel makes a saved model the default.
func (s *Store) SetDefaultModel(ctx context.Context, userID int64, id string) (ModelSettings, error) {
	modelMu.Lock()
	defer modelMu.Unlock()
	_, list, keys, err := s.loadModel(ctx, userID)
	if err != nil {
		return ModelSettings{}, err
	}
	if indexOf(list, id) < 0 {
		return ModelSettings{}, ErrNotFound
	}
	if err := s.storeModel(ctx, userID, id, list, keys); err != nil {
		return ModelSettings{}, err
	}
	return s.GetModelSettings(ctx, userID)
}

// DeleteModel deletes a saved model and its key. Deleting the default
// makes the first one left the default, if any.
func (s *Store) DeleteModel(ctx context.Context, userID int64, id string) (ModelSettings, error) {
	modelMu.Lock()
	defer modelMu.Unlock()
	active, list, keys, err := s.loadModel(ctx, userID)
	if err != nil {
		return ModelSettings{}, err
	}
	i := indexOf(list, id)
	if i < 0 {
		return ModelSettings{}, ErrNotFound
	}
	list = append(list[:i], list[i+1:]...)
	delete(keys, id)
	if active == id || indexOf(list, active) < 0 {
		active = ""
		if len(list) > 0 {
			active = list[0].ID
		}
	}
	if err := s.storeModel(ctx, userID, active, list, keys); err != nil {
		return ModelSettings{}, err
	}
	return s.GetModelSettings(ctx, userID)
}

func indexOf(list []SavedModel, id string) int {
	if id == "" {
		return -1
	}
	for i, m := range list {
		if m.ID == id {
			return i
		}
	}
	return -1
}
