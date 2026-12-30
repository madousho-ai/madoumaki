//go:build integration

package material

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

type turnedOff struct {
	NodeID string `json:"node_id"`
	Field  string `json:"field"`
}

var allTurnedOff = []turnedOff{
	{"src", "references"}, {"src", "public_pages"}, {"src", "images"}, {"src", "personal_channel"}, {"r1", "image_storage"},
}

// MAT-2: switches the group is not granted are turned off on save, in a fixed order, and stay off.
func TestMAT2_SaveTurnsOffUngrantedSwitches(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	src := bp.MessageSource().Set("references", true).Set("public_pages", true).Set("images", true).Set("personal_channel", true)
	g := bp.ChainFrom(src, f.decision(), bp.Record().Set("image_storage", "stored"))

	var created struct {
		ID        int64       `json:"id"`
		TurnedOff []turnedOff `json:"turned_off"`
	}
	f.owner.Post(t, testutil.GroupPath(f.g.ID, "blueprints"), map[string]any{"name": "allon", "graph": g}).
		MustStatus(t, http.StatusCreated).JSON(t, &created)
	if !slices.Equal(created.TurnedOff, allTurnedOff) {
		t.Fatalf("turned_off on create %+v, want %+v", created.TurnedOff, allTurnedOff)
	}

	var saved struct {
		TurnedOff []turnedOff `json:"turned_off"`
	}
	f.owner.Post(t, testutil.GroupPath(f.g.ID, "blueprints", itoa(created.ID), "versions"), map[string]any{"base_version": 1, "graph": g}).
		MustStatus(t, http.StatusCreated).JSON(t, &saved)
	if !slices.Equal(saved.TurnedOff, allTurnedOff) {
		t.Fatalf("turned_off on save %+v, want %+v", saved.TurnedOff, allTurnedOff)
	}

	var got struct {
		Graph struct {
			Nodes []struct {
				ID     string          `json:"id"`
				Config json.RawMessage `json:"config"`
			} `json:"nodes"`
		} `json:"graph"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "blueprints", itoa(created.ID))).MustStatus(t, http.StatusOK).JSON(t, &got)
	cfg := map[string]map[string]any{}
	for _, n := range got.Graph.Nodes {
		var c map[string]any
		if err := json.Unmarshal(n.Config, &c); err != nil {
			t.Fatal(err)
		}
		cfg[n.ID] = c
	}
	for _, k := range []string{"references", "public_pages", "images", "personal_channel"} {
		if v, ok := cfg["src"][k]; !ok || v != false {
			t.Errorf("saved source %s = %v, want false", k, v)
		}
	}
	if v := cfg["r1"]["image_storage"]; v != "metadata" {
		t.Errorf("saved record image_storage = %v, want metadata", v)
	}
}
