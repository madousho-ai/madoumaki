//go:build integration

package blueprint

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil/testdb"
)

// Resolve reads the base commit, its items and their versions from the
// database, so these cases run under the integration tag with a testdb
// database; the commit is written straight through store, not through Commit.

type baseFixture struct {
	svc     *Service
	db      *gorm.DB
	groupID int64
	commit  int64
	mainVer int64
	adVer   int64
	welVer  int64
}

var fixtureAt = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func storedGraph(nodesAndEdges string) string {
	return fmt.Sprintf(`{"schema":%d,%s}`, GraphSchemaVersion, nodesAndEdges)
}

// The stored main graph lacks the join_request source on purpose: decoding a
// version has to fill it in.
var (
	baseMainGraph = storedGraph(`"nodes":[
		{"id":"message","kind":"event_source","ref":"","pos":[0,0],"config":{}},
		{"id":"member_join","kind":"event_source","ref":"","pos":[0,160],"config":{}},
		{"id":"d1","kind":"delete_message","ref":"a1","pos":[240,0],"config":{},"inputs":{"message":{"ref":"evt.message"}}}
	],"edges":[{"from":"message","port":"out","to":"d1"}]`)
	baseAdGraph = storedGraph(`"nodes":[
		{"id":"st","kind":"start","ref":"","pos":[0,0],"config":{}},
		{"id":"ad1","kind":"delete_message","ref":"a1","pos":[240,0],"config":{}}
	],"edges":[{"from":"st","port":"out","to":"ad1"}]`)
	baseWelcomeGraph = storedGraph(`"nodes":[
		{"id":"st","kind":"start","ref":"","pos":[0,0],"config":{}}
	],"edges":[]`)
)

func insertVersion(t *testing.T, ctx context.Context, db *gorm.DB, groupID, blueprintID int64, version int, graph string) int64 {
	t.Helper()
	v := &store.BlueprintVersion{BlueprintID: blueprintID, GroupID: groupID, Version: version, Graph: graph, SavedBy: 1, SavedAt: fixtureAt}
	if err := store.InsertVersion(ctx, db, v); err != nil {
		t.Fatalf("insert version: %v", err)
	}
	return v.ID
}

func insertGroup(t *testing.T, ctx context.Context, db *gorm.DB, chatID int64) int64 {
	t.Helper()
	g := &store.Group{ChatID: chatID, Title: "测试群", Type: "supergroup", BotStatus: store.BotStatusPresent, JoinedAt: fixtureAt}
	if err := store.CreateGroup(ctx, db, g); err != nil {
		t.Fatalf("create group: %v", err)
	}
	return g.ID
}

// seedBase writes one group whose head commit holds the main blueprint, the
// sub blueprint k3f9a2「广告检测」in folder f1 and k77xq1「欢迎」in folder f2.
func seedBase(t *testing.T) baseFixture {
	t.Helper()
	ctx := context.Background()
	db := testdb.Open(t)
	f := baseFixture{svc: New(Options{DB: db, Clock: func() time.Time { return fixtureAt }}), db: db}
	f.groupID = insertGroup(t, ctx, db, -1001000000001)

	main, err := store.EnsureMainBlueprint(ctx, db, f.groupID, 1, "")
	if err != nil {
		t.Fatalf("ensure main blueprint: %v", err)
	}
	ad := &store.Blueprint{GroupID: f.groupID, Key: "k3f9a2", NextVersion: 2, CreatedBy: 1}
	wel := &store.Blueprint{GroupID: f.groupID, Key: "k77xq1", NextVersion: 2, CreatedBy: 1}
	for _, b := range []*store.Blueprint{ad, wel} {
		if err := store.InsertBlueprint(ctx, db, b); err != nil {
			t.Fatalf("insert blueprint %s: %v", b.Key, err)
		}
	}
	// An older main version first, so version IDs differ from blueprint IDs.
	insertVersion(t, ctx, db, f.groupID, main.ID, 1, storedGraph(`"nodes":[],"edges":[]`))
	f.mainVer = insertVersion(t, ctx, db, f.groupID, main.ID, 2, baseMainGraph)
	f.adVer = insertVersion(t, ctx, db, f.groupID, ad.ID, 1, baseAdGraph)
	f.welVer = insertVersion(t, ctx, db, f.groupID, wel.ID, 1, baseWelcomeGraph)

	f1, f2 := "f1", "f2"
	c := &store.BlueprintCommit{
		GroupID: f.groupID, Kind: store.CommitKindNormal, CommittedBy: 1, CreatedAt: fixtureAt,
		Folders:     `[{"key":"f1","name":"反垃圾"},{"key":"f2","name":"迎新"}]`,
		WiredEvents: `["message"]`,
	}
	items := []store.BlueprintCommitItem{
		{BlueprintID: main.ID, VersionID: f.mainVer, Name: "主蓝图"},
		{BlueprintID: ad.ID, VersionID: f.adVer, Name: "广告检测", FolderKey: &f1},
		{BlueprintID: wel.ID, VersionID: f.welVer, Name: "欢迎", FolderKey: &f2},
	}
	if err := store.InsertCommit(ctx, db, c, items); err != nil {
		t.Fatalf("insert commit: %v", err)
	}
	if ok, err := store.AdvanceHead(db, f.groupID, nil, c.ID); err != nil || !ok {
		t.Fatalf("advance head: ok=%v err=%v", ok, err)
	}
	f.commit = c.ID
	return f
}

// editedMain is a main blueprint graph as the browser sends it, with only the
// message source in it.
func editedMain() Graph {
	return Graph{
		Schema: GraphSchemaVersion,
		Nodes: []GraphNode{
			{ID: "message", Kind: "event_source", Config: []byte(`{}`)},
			{ID: "b1", Kind: "ban", Name: "封禁", Ref: "a2", Config: []byte(`{}`)},
		},
		Edges: []Edge{{From: "message", Port: "out", To: "b1"}},
	}
}

func versionOf(b SetBlueprint) string {
	if b.VersionID == nil {
		return "changed"
	}
	return fmt.Sprintf("version %d", *b.VersionID)
}

func TestResolveTakesBlueprintsMissingFromTheRequestFromTheBaseCommit(t *testing.T) {
	f := seedBase(t)
	base := f.commit
	req := WorkspaceBody{
		Base: &base,
		Blueprints: map[string]WorkspaceBlueprint{
			"main": {Name: "主蓝图", Graph: editedMain()},
		},
		Deleted: []string{},
		Folders: map[string]string{"f1": "反垃圾", "f2": "迎新"},
	}

	s, err := f.svc.Resolve(context.Background(), f.groupID, &base, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if s.Base == nil || *s.Base != f.commit {
		t.Fatalf("Base = %v, want %d", s.Base, f.commit)
	}
	if got, want := setKeys(s), []string{"k3f9a2", "k77xq1", "main"}; !slices.Equal(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	ad := s.Blueprints["k3f9a2"]
	if ad.Name != "广告检测" || ad.Folder != "f1" {
		t.Fatalf("k3f9a2 name, folder = %q, %q; want 广告检测, f1", ad.Name, ad.Folder)
	}
	if got, want := versionOf(ad), fmt.Sprintf("version %d", f.adVer); got != want {
		t.Fatalf("k3f9a2 = %s, want %s", got, want)
	}
	if got, want := nodeSummary(ad.Graph), []string{"st:start", "ad1:delete_message"}; !slices.Equal(got, want) {
		t.Fatalf("k3f9a2 nodes = %v, want %v", got, want)
	}
	if got, want := edgeSummary(ad.Graph), []string{"st/out->ad1"}; !slices.Equal(got, want) {
		t.Fatalf("k3f9a2 edges = %v, want %v", got, want)
	}
	wel := s.Blueprints["k77xq1"]
	if wel.Name != "欢迎" || wel.Folder != "f2" {
		t.Fatalf("k77xq1 name, folder = %q, %q; want 欢迎, f2", wel.Name, wel.Folder)
	}
	if got, want := versionOf(wel), fmt.Sprintf("version %d", f.welVer); got != want {
		t.Fatalf("k77xq1 = %s, want %s", got, want)
	}

	m := s.Blueprints["main"]
	if m.Name != "主蓝图" || m.Folder != "" {
		t.Fatalf("main name, folder = %q, %q; want 主蓝图, none", m.Name, m.Folder)
	}
	if got := versionOf(m); got != "changed" {
		t.Fatalf("main = %s, want changed", got)
	}
	wantMain := []string{"b1:ban", "join_request:event_source", "member_join:event_source", "message:event_source"}
	if got := sortedNodeSummary(m.Graph); !slices.Equal(got, wantMain) {
		t.Fatalf("main nodes = %v, want %v", got, wantMain)
	}
	if got, want := edgeSummary(m.Graph), []string{"message/out->b1"}; !slices.Equal(got, want) {
		t.Fatalf("main edges = %v, want %v", got, want)
	}
}

func TestResolveDropsDeletedBlueprints(t *testing.T) {
	f := seedBase(t)
	base := f.commit
	req := WorkspaceBody{
		Base:       &base,
		Blueprints: map[string]WorkspaceBlueprint{},
		Deleted:    []string{"k77xq1"},
		Folders:    map[string]string{"f1": "反垃圾", "f2": "迎新"},
	}

	s, err := f.svc.Resolve(context.Background(), f.groupID, &base, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if got, want := setKeys(s), []string{"k3f9a2", "main"}; !slices.Equal(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	if got, want := versionOf(s.Blueprints["main"]), fmt.Sprintf("version %d", f.mainVer); got != want {
		t.Fatalf("main = %s, want %s", got, want)
	}
	if got, want := versionOf(s.Blueprints["k3f9a2"]), fmt.Sprintf("version %d", f.adVer); got != want {
		t.Fatalf("k3f9a2 = %s, want %s", got, want)
	}
}

func TestResolveUsesTheRequestVersionOfABlueprintPresentInBoth(t *testing.T) {
	f := seedBase(t)
	base := f.commit
	sub := Graph{
		Schema: GraphSchemaVersion,
		Nodes:  []GraphNode{{ID: "st", Kind: "start", Config: []byte(`{}`)}},
		Edges:  []Edge{},
	}
	req := WorkspaceBody{
		Base: &base,
		Blueprints: map[string]WorkspaceBlueprint{
			"k3f9a2": {Name: "广告检测v2", Folder: "", Graph: sub},
		},
		Deleted: []string{},
		Folders: map[string]string{"f1": "反垃圾", "f2": "迎新"},
	}

	s, err := f.svc.Resolve(context.Background(), f.groupID, &base, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	ad := s.Blueprints["k3f9a2"]
	if ad.Name != "广告检测v2" || ad.Folder != "" {
		t.Fatalf("k3f9a2 name, folder = %q, %q; want 广告检测v2, none", ad.Name, ad.Folder)
	}
	if got := versionOf(ad); got != "changed" {
		t.Fatalf("k3f9a2 = %s, want changed", got)
	}
	if got, want := nodeSummary(ad.Graph), []string{"st:start"}; !slices.Equal(got, want) {
		t.Fatalf("k3f9a2 nodes = %v, want %v", got, want)
	}
}

func TestResolveReplacesTheFolderTableWithTheRequestOne(t *testing.T) {
	f := seedBase(t)
	base := f.commit
	req := WorkspaceBody{
		Base:       &base,
		Blueprints: map[string]WorkspaceBlueprint{},
		Deleted:    []string{},
		Folders:    map[string]string{"f1": "广告类", "f3": "新建的"},
	}

	s, err := f.svc.Resolve(context.Background(), f.groupID, &base, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	want := map[string]string{"f1": "广告类", "f3": "新建的"}
	if !maps.Equal(s.Folders, want) {
		t.Fatalf("Folders = %v, want %v", s.Folders, want)
	}
	// The request does not send k77xq1, so it comes from the base, where it
	// sits in the dropped folder f2: deleting the folder takes it out.
	if got := s.Blueprints["k77xq1"].Folder; got != "" {
		t.Fatalf("k77xq1 folder = %q, want none", got)
	}
	if got := s.Blueprints["k3f9a2"].Folder; got != "f1" {
		t.Fatalf("k3f9a2 folder = %q, want f1", got)
	}
}

// Leaving a folder only changes the item: a base blueprint taken out of a
// dropped folder keeps its version.
func TestResolveKeepsTheVersionOfABlueprintTakenOutOfADroppedFolder(t *testing.T) {
	f := seedBase(t)
	base := f.commit
	req := WorkspaceBody{Base: &base, Blueprints: map[string]WorkspaceBlueprint{}, Deleted: []string{}, Folders: map[string]string{"f1": "反垃圾"}}

	s, err := f.svc.Resolve(context.Background(), f.groupID, &base, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	wel := s.Blueprints["k77xq1"]
	if got, want := [2]string{wel.Folder, versionOf(wel)}, [2]string{"", fmt.Sprintf("version %d", f.welVer)}; got != want {
		t.Fatalf("k77xq1 folder, version = %q; want %q", got, want)
	}
	if got, want := [2]string{s.Blueprints["k3f9a2"].Folder, versionOf(s.Blueprints["k3f9a2"])}, [2]string{"f1", fmt.Sprintf("version %d", f.adVer)}; got != want {
		t.Fatalf("k3f9a2 folder, version = %q; want %q", got, want)
	}
}

// A blueprint the request sends is taken as sent: still naming the dropped
// folder f2, it keeps pointing at it and the check reports folder_missing on
// it; the base blueprint k77xq1, not sent, is still taken out of f2.
func TestResolveLeavesASentBlueprintInADroppedFolderToTheCheck(t *testing.T) {
	f := seedBase(t)
	base := f.commit
	sub := Graph{
		Schema: GraphSchemaVersion,
		Nodes:  []GraphNode{{ID: "st", Kind: "start", Config: []byte(`{}`)}},
		Edges:  []Edge{},
	}
	req := WorkspaceBody{
		Base:       &base,
		Blueprints: map[string]WorkspaceBlueprint{"k3f9a2": {Name: "广告检测", Folder: "f2", Graph: sub}},
		Deleted:    []string{},
		Folders:    map[string]string{"f1": "反垃圾"},
	}

	s, err := f.svc.Resolve(context.Background(), f.groupID, &base, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if got := s.Blueprints["k3f9a2"].Folder; got != "f2" {
		t.Fatalf("k3f9a2 folder = %q, want f2 as sent", got)
	}
	if got := s.Blueprints["k77xq1"].Folder; got != "" {
		t.Fatalf("k77xq1 folder = %q, want none", got)
	}
	res := ValidateSet(context.Background(), s, ValidateOptions{})
	assertIssues(t, "k3f9a2 folder_missing", issuesWithCode(res, "k3f9a2", "folder_missing"), []issue{{sevError, "folder", "folder_missing"}})
}

func TestResolveWithAnEmptyFolderTableDropsEveryFolder(t *testing.T) {
	f := seedBase(t)
	base := f.commit
	req := WorkspaceBody{Base: &base, Blueprints: map[string]WorkspaceBlueprint{}, Deleted: []string{}, Folders: map[string]string{}}

	s, err := f.svc.Resolve(context.Background(), f.groupID, &base, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if len(s.Folders) != 0 {
		t.Fatalf("Folders = %v, want none", s.Folders)
	}
}

func TestResolveFillsEventSourcesMissingFromAStoredMainGraph(t *testing.T) {
	f := seedBase(t)
	base := f.commit
	req := WorkspaceBody{Base: &base, Blueprints: map[string]WorkspaceBlueprint{}, Deleted: []string{}, Folders: map[string]string{"f1": "反垃圾", "f2": "迎新"}}

	s, err := f.svc.Resolve(context.Background(), f.groupID, &base, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	m := s.Blueprints["main"]
	want := []string{"d1:delete_message", "join_request:event_source", "member_join:event_source", "message:event_source"}
	if got := sortedNodeSummary(m.Graph); !slices.Equal(got, want) {
		t.Fatalf("main nodes = %v, want %v", got, want)
	}
	if got, want := edgeSummary(m.Graph), []string{"message/out->d1"}; !slices.Equal(got, want) {
		t.Fatalf("main edges = %v, want %v", got, want)
	}
	if got, want := nodeSummary(s.Blueprints["k77xq1"].Graph), []string{"st:start"}; !slices.Equal(got, want) {
		t.Fatalf("k77xq1 nodes = %v, want %v (a sub blueprint gets no event source)", got, want)
	}
}

func TestResolveWithoutABaseStartsFromTheEmptySet(t *testing.T) {
	ctx := context.Background()
	db := testdb.Open(t)
	svc := New(Options{DB: db, Clock: func() time.Time { return fixtureAt }})
	groupID := insertGroup(t, ctx, db, -1001000000002)
	sub := Graph{
		Schema: GraphSchemaVersion,
		Nodes:  []GraphNode{{ID: "st", Kind: "start", Config: []byte(`{}`)}},
		Edges:  []Edge{},
	}
	req := WorkspaceBody{
		Blueprints: map[string]WorkspaceBlueprint{"knew01": {Name: "新子蓝图", Folder: "f1", Graph: sub}},
		Deleted:    []string{},
		Folders:    map[string]string{"f1": "反垃圾"},
	}

	s, err := svc.Resolve(ctx, groupID, nil, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if s.Base != nil {
		t.Fatalf("Base = %d, want nil", *s.Base)
	}
	if got, want := setKeys(s), []string{"knew01", "main"}; !slices.Equal(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	m := s.Blueprints["main"]
	if got := versionOf(m); got != "changed" {
		t.Fatalf("main = %s, want changed (it has no version yet)", got)
	}
	wantMain := []string{"join_request:event_source", "member_join:event_source", "message:event_source"}
	if got := sortedNodeSummary(m.Graph); !slices.Equal(got, wantMain) {
		t.Fatalf("main nodes = %v, want %v", got, wantMain)
	}
	n := s.Blueprints["knew01"]
	if n.Name != "新子蓝图" || n.Folder != "f1" || n.VersionID != nil {
		t.Fatalf("knew01 = %q, %q, %s; want 新子蓝图, f1, changed", n.Name, n.Folder, versionOf(n))
	}
	if !maps.Equal(s.Folders, map[string]string{"f1": "反垃圾"}) {
		t.Fatalf("Folders = %v, want map[f1:反垃圾]", s.Folders)
	}
}

func TestResolveReportsAPurgedBaseAsGone(t *testing.T) {
	f := seedBase(t)
	ctx := context.Background()
	old := &store.BlueprintCommit{GroupID: f.groupID, Kind: store.CommitKindNormal, CommittedBy: 1, CreatedAt: fixtureAt, Folders: `[]`, WiredEvents: `[]`}
	if err := store.InsertCommit(ctx, f.db, old, nil); err != nil {
		t.Fatalf("insert commit: %v", err)
	}
	if err := f.db.Delete(&store.BlueprintCommit{}, old.ID).Error; err != nil {
		t.Fatalf("purge commit: %v", err)
	}
	gone := old.ID
	req := WorkspaceBody{Base: &gone, Blueprints: map[string]WorkspaceBlueprint{}, Deleted: []string{}, Folders: map[string]string{}}

	_, err := f.svc.Resolve(ctx, f.groupID, &gone, req)

	if !errors.Is(err, ErrBaseGone) {
		t.Fatalf("Resolve with a purged base: err = %v, want ErrBaseGone", err)
	}
}

func TestResolveDoesNotReadAnotherGroupsCommitAsTheBase(t *testing.T) {
	f := seedBase(t)
	other := insertGroup(t, context.Background(), f.db, -1001000000003)
	base := f.commit
	req := WorkspaceBody{Base: &base, Blueprints: map[string]WorkspaceBlueprint{}, Deleted: []string{}, Folders: map[string]string{}}

	_, err := f.svc.Resolve(context.Background(), other, &base, req)

	if !errors.Is(err, ErrBaseGone) {
		t.Fatalf("Resolve with another group's commit: err = %v, want ErrBaseGone", err)
	}
}
