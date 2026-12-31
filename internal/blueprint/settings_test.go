//go:build integration

package blueprint

import (
	"context"
	"errors"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/store"
)

// mainSwitchState is what SetMainDisabled may and may not touch in a group.
type mainSwitchState struct {
	Disabled bool
	Head     int64
	Commits  int64
	Versions int64
}

func readMainSwitchState(t *testing.T, f baseFixture, groupID int64) mainSwitchState {
	t.Helper()
	var g store.Group
	if err := f.db.Take(&g, groupID).Error; err != nil {
		t.Fatal(err)
	}
	st := mainSwitchState{Disabled: g.MainBlueprintDisabled}
	if g.HeadCommitID != nil {
		st.Head = *g.HeadCommitID
	}
	if err := f.db.Model(&store.BlueprintCommit{}).Where("group_id = ?", groupID).Count(&st.Commits).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&store.BlueprintVersion{}).Where("group_id = ?", groupID).Count(&st.Versions).Error; err != nil {
		t.Fatal(err)
	}
	return st
}

func TestSetMainDisabledFlipsOnlyTheGroupColumn(t *testing.T) {
	f := seedBase(t)
	ctx := context.Background()
	other := insertGroup(t, ctx, f.db, -1001000000002)
	// seedBase: one commit holding four versions (two of the main blueprint, one per sub blueprint).
	want := mainSwitchState{Disabled: false, Head: f.commit, Commits: 1, Versions: 4}
	if got := readMainSwitchState(t, f, f.groupID); got != want {
		t.Fatalf("before: %+v, want %+v", got, want)
	}

	for _, step := range []bool{true, false} {
		if err := f.svc.SetMainDisabled(ctx, f.groupID, 10, step); err != nil {
			t.Fatalf("SetMainDisabled(%v): %v", step, err)
		}
		want.Disabled = step
		if got := readMainSwitchState(t, f, f.groupID); got != want {
			t.Errorf("after SetMainDisabled(%v): %+v, want %+v", step, got, want)
		}
		if got := readMainSwitchState(t, f, other); got != (mainSwitchState{}) {
			t.Errorf("other group after SetMainDisabled(%v): %+v, want untouched", step, got)
		}
	}
}

// Setting the value the group already has is not a missing group: SQLite and PostgreSQL count the
// matched row as affected.
func TestSetMainDisabledToTheValueItHasSucceeds(t *testing.T) {
	f := seedBase(t)
	ctx := context.Background()
	for _, on := range []bool{false, true, true, false} {
		if err := f.svc.SetMainDisabled(ctx, f.groupID, 10, on); err != nil {
			t.Fatalf("SetMainDisabled(%v): %v", on, err)
		}
		if got := readMainSwitchState(t, f, f.groupID).Disabled; got != on {
			t.Errorf("after SetMainDisabled(%v): disabled %v", on, got)
		}
	}
}

func TestSetMainDisabledOfMissingGroupIsNotFound(t *testing.T) {
	f := seedBase(t)
	ctx := context.Background()
	for _, on := range []bool{true, false} {
		if err := f.svc.SetMainDisabled(ctx, f.groupID+1000, 10, on); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("SetMainDisabled(missing, %v) = %v, want store.ErrNotFound", on, err)
		}
	}
	want := mainSwitchState{Disabled: false, Head: f.commit, Commits: 1, Versions: 4}
	if got := readMainSwitchState(t, f, f.groupID); got != want {
		t.Errorf("existing group: %+v, want %+v", got, want)
	}
}
