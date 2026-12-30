//go:build integration

package testutil

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
)

// CreateBlueprint saves g as a new blueprint of the group, as c, and returns its ID. A blueprint
// created with a graph starts disabled.
func (e *AppEnv) CreateBlueprint(t *testing.T, c *Client, groupID int64, name string, g blueprint.Graph) int64 {
	t.Helper()
	return c.Post(t, GroupPath(groupID, "blueprints"), map[string]any{"name": name, "graph": g}).
		MustStatus(t, http.StatusCreated).ID(t)
}

// EnableBlueprint creates g as a blueprint of the group, as c, and enables it.
func (e *AppEnv) EnableBlueprint(t *testing.T, c *Client, groupID int64, name string, g blueprint.Graph) int64 {
	t.Helper()
	id := e.CreateBlueprint(t, c, groupID, name, g)
	c.Patch(t, GroupPath(groupID, "blueprints", strconv.FormatInt(id, 10)), map[string]any{"enabled": true}).
		MustStatus(t, http.StatusOK)
	return id
}

// PlatformUpstream creates a platform LLM upstream with one model preset, as Root, and returns
// their IDs; protocol is e.g. "jev" or "openai-compatible".
func (e *AppEnv) PlatformUpstream(t *testing.T, name, protocol, baseURL, key, model string) (id, presetID int64) {
	t.Helper()
	root := e.Root(t)
	id = root.Post(t, "/api/root/llm-upstreams", map[string]any{"name": name, "protocol": protocol, "base_url": baseURL, "key": key}).
		MustStatus(t, http.StatusCreated).ID(t)
	presetID = root.Post(t, "/api/root/llm-upstreams/"+strconv.FormatInt(id, 10)+"/presets", map[string]any{"display_name": name + " preset", "model_id": model}).
		MustStatus(t, http.StatusCreated).ID(t)
	return id, presetID
}
