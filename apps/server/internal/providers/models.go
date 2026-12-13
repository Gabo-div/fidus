package providers

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

type Model struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ModelList answers whether the address and key work, with the models they offer or why not.
type ModelList struct {
	OK     bool    `json:"ok"`
	Error  string  `json:"error,omitempty"`
	Models []Model `json:"models"`
}

// claudeAliases are offered by a claude service too old to list its models; Claude Code always accepts them.
var claudeAliases = []Model{{ID: "haiku", Name: "Haiku (latest)"}, {ID: "sonnet", Name: "Sonnet (latest)"}, {ID: "opus", Name: "Opus (latest)"}}

const maxModelsBody = 8 << 20

// ListModels asks an OpenAI-compatible API for its models with GET /models.
func ListModels(ctx context.Context, client *http.Client, kind Kind, baseURL, key string) ModelList {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if kind == KindClaudeCode {
		return claudeModels(ctx, client, baseURL, key)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/models", nil)
	if err != nil {
		return ModelList{Error: "The address is not valid.", Models: []Model{}}
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return ModelList{Error: "Could not reach " + req.URL.Host + ".", Models: []Model{}}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ModelList{Error: "The API key was rejected.", Models: []Model{}}
	case resp.StatusCode == http.StatusNotFound:
		return ModelList{Error: "No /models at this address; check the base URL (it usually ends in /v1).", Models: []Model{}}
	case resp.StatusCode/100 != 2:
		return ModelList{Error: fmt.Sprintf("The API answered %d.", resp.StatusCode), Models: []Model{}}
	}
	out, err := decodeModels(resp.Body)
	if err != nil {
		return ModelList{Error: "The address answered, but not like an OpenAI-compatible API.", Models: []Model{}}
	}
	return ModelList{OK: true, Models: out}
}

func decodeModels(r io.Reader) ([]Model, error) {
	var body struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r, maxModelsBody)).Decode(&body); err != nil {
		return nil, err
	}
	out := make([]Model, 0, len(body.Data))
	for _, m := range body.Data {
		if m.ID != "" {
			out = append(out, Model{ID: m.ID, Name: cmp.Or(m.Name, m.ID)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// claudeModels checks that the claude service answers and is signed in, then asks for the models it accepts.
func claudeModels(ctx context.Context, client *http.Client, baseURL, token string) ModelList {
	base := strings.TrimRight(baseURL, "/")
	get := func(path string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if err != nil {
			return nil, err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return client.Do(req)
	}
	health, err := get("/health")
	if err != nil {
		return ModelList{Error: "Could not reach the claude service; start it with docker compose up -d claude.", Models: []Model{}}
	}
	var state struct {
		LoggedIn bool `json:"logged_in"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(health.Body, 64<<10)).Decode(&state)
	_ = health.Body.Close()
	if decodeErr != nil {
		return ModelList{Error: "The address answered, but it is not the claude service.", Models: []Model{}}
	}
	if !state.LoggedIn || token == "" {
		return ModelList{Error: "The claude service is running but not signed in; paste a Claude Code token (claude setup-token).", Models: []Model{}}
	}
	resp, err := get("/models")
	if err != nil {
		return ModelList{Error: "Could not reach the claude service.", Models: []Model{}}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ModelList{OK: true, Models: claudeAliases}
	}
	out, err := decodeModels(resp.Body)
	if err != nil || resp.StatusCode/100 != 2 {
		return ModelList{Error: "The claude service could not list its models.", Models: []Model{}}
	}
	return ModelList{OK: true, Models: out}
}

// Models lists what an address offers. With no key typed, it uses the saved agent's key, but only for the
// address that agent already has, so a changed address never receives the saved key.
func (c *Checker) Models(ctx context.Context, kind Kind, baseURL, key string, providerID *int64) (ModelList, error) {
	if key == "" && providerID != nil {
		p, err := c.store.Get(ctx, *providerID)
		if err != nil {
			return ModelList{}, err
		}
		if strings.TrimRight(p.BaseURL, "/") == strings.TrimRight(baseURL, "/") {
			if key, err = c.store.APIKey(ctx, p.ID); err != nil {
				return ModelList{}, err
			}
		}
	}
	return ListModels(ctx, c.client, kind, baseURL, key), nil
}
