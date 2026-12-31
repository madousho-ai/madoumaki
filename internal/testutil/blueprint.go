//go:build integration

package testutil

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

var _ bp.Env = (*AppEnv)(nil)

// BlueprintService is how bp.Commit reaches the running app.
func (e *AppEnv) BlueprintService() *blueprint.Service { return e.Blueprints }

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
