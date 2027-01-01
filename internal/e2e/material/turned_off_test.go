//go:build integration

package material

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

type turnedOff struct {
	NodeID string `json:"node_id"`
	Field  string `json:"field"`
}

var allTurnedOff = []turnedOff{
	{"message", "references"}, {"message", "public_pages"}, {"message", "images"}, {"message", "personal_channel"}, {"r1", "image_storage"},
}

type commitResp struct {
	Commit *struct {
		ID int64 `json:"id"`
	} `json:"commit"`
	TurnedOff map[string][]turnedOff `json:"turned_off"`
}

// MAT-2: switches the group is not granted are turned off on commit, in a fixed order, and stay off.
func TestMAT2_SaveTurnsOffUngrantedSwitches(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	src := bp.MessageSource().Enrich(nodes.EnrichReferences, nodes.EnrichPublicPages, nodes.EnrichImages, nodes.EnrichPersonalChannel)
	g := bp.ChainFrom(src, f.decision(), bp.Record().Set("image_storage", "stored"))

	var created commitResp
	f.owner.Post(t, testutil.GroupPath(f.g.ID, "blueprint-commits"), bp.HeadBody(t, f, f.g.ID).WithMain(g).WithMessage("")).
		MustStatus(t, http.StatusCreated).JSON(t, &created)
	if got := created.TurnedOff["main"]; len(created.TurnedOff) != 1 || !slices.Equal(got, allTurnedOff) {
		t.Fatalf("turned_off on the first commit %+v, want main: %+v", created.TurnedOff, allTurnedOff)
	}
	if created.Commit == nil {
		t.Fatal("the first commit wrote no commit")
	}

	// Committing the same graph again turns the switches off again, which leaves it equal to the head:
	// nothing is committed (contracts/commits.md C3).
	var again commitResp
	f.owner.Post(t, testutil.GroupPath(f.g.ID, "blueprint-commits"), bp.HeadBody(t, f, f.g.ID).WithMain(g).WithMessage("")).
		MustStatus(t, http.StatusOK).JSON(t, &again)
	if got := again.TurnedOff["main"]; len(again.TurnedOff) != 1 || !slices.Equal(got, allTurnedOff) {
		t.Fatalf("turned_off on the second commit %+v, want main: %+v", again.TurnedOff, allTurnedOff)
	}
	if again.Commit != nil {
		t.Fatalf("the second commit wrote commit %d, want none", again.Commit.ID)
	}

	var got struct {
		Blueprints []struct {
			Key   string `json:"key"`
			Graph struct {
				Nodes []struct {
					ID     string          `json:"id"`
					Config json.RawMessage `json:"config"`
				} `json:"nodes"`
			} `json:"graph"`
		} `json:"blueprints"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "blueprint-commits", itoa(created.Commit.ID))).MustStatus(t, http.StatusOK).JSON(t, &got)
	if len(got.Blueprints) != 1 || got.Blueprints[0].Key != "main" {
		t.Fatalf("commit %d holds %+v, want only the main blueprint", created.Commit.ID, got.Blueprints)
	}
	cfg := map[string]map[string]any{}
	for _, n := range got.Blueprints[0].Graph.Nodes {
		var c map[string]any
		if err := json.Unmarshal(n.Config, &c); err != nil {
			t.Fatal(err)
		}
		cfg[n.ID] = c
	}
	enrich, _ := cfg["message"]["enrich"].(map[string]any)
	for _, k := range []string{"references", "public_pages", "images", "personal_channel"} {
		if v, ok := enrich[k]; !ok || v != false {
			t.Errorf("committed message source enrich.%s = %v, want false", k, v)
		}
	}
	if v := cfg["r1"]["image_storage"]; v != "metadata" {
		t.Errorf("committed record image_storage = %v, want metadata", v)
	}
}
