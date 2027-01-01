//go:build integration

package images

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

const (
	memberID  = int64(42)
	waitFor   = 10 * time.Second
	jevDecide = "/jev/v1/systemone"
)

type env struct {
	*testutil.AppEnv

	llm    *fakellm.Server
	up     int64
	preset int64
}

// start brings up an instance whose grants allow images and image storage and whose LLM upstream
// accepts images.
func start(t *testing.T) *env {
	t.Helper()
	llm := fakellm.New(t)
	a := testutil.StartApp(t, testutil.AppOptions{LLM: llm, Clock: testutil.NewClock()})
	up, preset := a.PlatformUpstream(t, "Jev", fakellm.ProtocolJev, llm.JevURL(), fakellm.Key, "jev-latest")
	e := &env{AppEnv: a, llm: llm, up: up, preset: preset}
	e.Root(t).Patch(t, "/api/root/llm-upstreams/"+itoa(up), map[string]any{"allow_images": true}).MustStatus(t, http.StatusOK)
	e.Root(t).Put(t, "/api/root/grants", map[string]bool{
		"references": false, "public_pages": false, "images": true, "personal_channel": false, "image_storage": true,
	}).MustStatus(t, http.StatusOK)
	return e
}

type grp struct {
	testutil.ServedGroup

	owner *testutil.Client
	// head is the commit that made graph the group's main blueprint.
	head  int64
	graph blueprint.Graph
}

type groupOpts struct {
	owner int64
	// stored false gives the group a grant exception without image storage, so it only borrows from
	// the pool.
	stored   bool
	material string
	blocks   []string
}

func (e *env) group(t *testing.T, o groupOpts) *grp {
	t.Helper()
	storage := "metadata"
	if o.stored {
		storage = "stored"
	}
	decision := bp.Decision(bp.Platform(e.up, e.preset), bp.YesNo("spam", "是否广告"))
	if o.material != "" {
		decision = decision.Input("material", o.material)
	}
	if o.blocks != nil {
		decision = decision.Set("blocks", o.blocks)
	}
	graph := bp.ChainFrom(bp.MessageSource().Enrich(nodes.EnrichImages), decision, bp.Record().Set("image_storage", storage))
	return e.groupWith(t, o, graph)
}

// groupWith is group with graph as the main blueprint; o.material and o.blocks are not used.
func (e *env) groupWith(t *testing.T, o groupOpts, graph blueprint.Graph) *grp {
	t.Helper()
	g := e.ServeGroup(t, testutil.GroupOptions{Owner: o.owner, Members: []int64{memberID}})
	if !o.stored {
		e.denyStorage(t, g.ID)
	}
	c := e.Login(t, g.Owner)
	head := bp.CommitMain(t, e.AppEnv, g.ID, c.TelegramID, graph).Commit
	return &grp{ServedGroup: g, owner: c, head: head, graph: graph}
}

// denyStorage gives the group a grant exception without image storage.
func (e *env) denyStorage(t *testing.T, groupID int64) {
	t.Helper()
	e.Root(t).Put(t, "/api/root/groups/"+itoa(groupID)+"/grants", map[string]any{
		"references": nil, "public_pages": nil, "images": nil, "personal_channel": nil, "image_storage": false,
	}).MustStatus(t, http.StatusOK)
}

type recordDetail struct {
	ID    int64         `json:"id"`
	Trace records.Trace `json:"trace"`
	body  []byte
}

// send pushes m into the group and returns the group's nth execution record.
func (e *env) send(t *testing.T, g *grp, m models.Message, n int) recordDetail {
	t.Helper()
	if m.From == nil {
		m.From = &models.User{ID: memberID, FirstName: "Dee"}
	}
	e.TG.PushGroupMessage(g.ChatID, m)
	rs := e.WaitRecords(t, g.ID, n, waitFor)
	if len(rs) != n {
		t.Fatalf("group %d has %d execution records, want %d", g.ID, len(rs), n)
	}
	var d recordDetail
	r := g.owner.Get(t, testutil.GroupPath(g.ID, "records", itoa(rs[n-1].ID))).MustStatus(t, http.StatusOK)
	r.JSON(t, &d)
	d.body = r.Body
	return d
}

func (e *env) deleteRecords(t *testing.T, g *grp, ids ...int64) {
	t.Helper()
	var out struct {
		Deleted int `json:"deleted"`
	}
	g.owner.Post(t, testutil.GroupPath(g.ID, "records", "delete"), map[string]any{"ids": ids}).MustStatus(t, http.StatusOK).JSON(t, &out)
	if out.Deleted != len(ids) {
		t.Fatalf("deleted %d records, want %d", out.Deleted, len(ids))
	}
}

func (e *env) cleanup(t *testing.T, wantFiles int) {
	t.Helper()
	_, files, err := e.RunImageCleanup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if files != wantFiles {
		t.Fatalf("cleanup removed %d files, want %d", files, wantFiles)
	}
}

func (e *env) decisionBodies() [][]byte {
	var out [][]byte
	for _, r := range e.llm.Requests() {
		if r.Path == jevDecide {
			out = append(out, r.Body)
		}
	}
	return out
}

// sentImages is what the latest decision request carried.
func (e *env) sentImages(t *testing.T) []fakellm.Image {
	t.Helper()
	bs := e.decisionBodies()
	if len(bs) == 0 {
		t.Fatal("fakellm got no decision request")
	}
	return fakellm.Images(bs[len(bs)-1], fakellm.ProtocolJev)
}

func (e *env) onlySentImage(t *testing.T) []byte {
	t.Helper()
	sent := e.sentImages(t)
	if len(sent) != 1 {
		t.Fatalf("fakellm got %d images, want 1", len(sent))
	}
	return sent[0].PNG
}

func imageGet(t *testing.T, c *testutil.Client, g *grp, key string) *testutil.Resp {
	t.Helper()
	return c.Get(t, testutil.GroupPath(g.ID, "images", key))
}

func wantImage(t *testing.T, c *testutil.Client, g *grp, key string, want []byte) {
	t.Helper()
	r := imageGet(t, c, g, key).MustStatus(t, http.StatusOK)
	if !bytes.Equal(r.Body, want) {
		t.Fatalf("group %d image %s: %d bytes that differ from the %d bytes sent to the model", g.ID, key, len(r.Body), len(want))
	}
}

func wantNoImage(t *testing.T, c *testutil.Client, g *grp, key string) {
	t.Helper()
	imageGet(t, c, g, key).MustReason(t, http.StatusNotFound, "image_not_found")
}

type rows struct{ images, strong, weak, oversize int64 }

func (e *env) rows(t *testing.T) rows {
	t.Helper()
	var r rows
	for _, c := range []struct {
		q *int64
		m any
		w string
	}{
		{&r.images, &store.PoolImage{}, ""}, {&r.strong, &store.ImageRef{}, "strong"},
		{&r.weak, &store.ImageRef{}, "NOT strong"}, {&r.oversize, &store.OversizeMark{}, ""},
	} {
		q := e.DB.Model(c.m)
		if c.w != "" {
			q = q.Where(c.w)
		}
		if err := q.Count(c.q).Error; err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (e *env) poolFiles(t *testing.T, key string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(e.ImagesDir, "*", key+".png"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func (e *env) removePoolFile(t *testing.T, key string) {
	t.Helper()
	files := e.poolFiles(t, key)
	if len(files) != 1 {
		t.Fatalf("pool files for %s: %v, want 1", key, files)
	}
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 7)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// grayPNG is a w×h PNG that stays small on the wire however many pixels it has.
func grayPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func photoless(text string) models.Message { return models.Message{Text: text} }

func photo(fileID string, w, h int) models.Message {
	return models.Message{Caption: "图", Photo: []models.PhotoSize{{FileID: fileID, FileUniqueID: fileID + "-u", Width: w, Height: h}}}
}

func imageEntry(t *testing.T, tr records.Trace, kind string) records.ImageEntry {
	t.Helper()
	var out []records.ImageEntry
	for _, it := range tr.Images {
		if it.Kind == kind {
			out = append(out, it)
		}
	}
	if len(out) != 1 {
		t.Fatalf("trace has %d %s image entries, want 1: %+v", len(out), kind, tr.Images)
	}
	return out[0]
}

// dryRun dry-runs the group's main blueprint, sent as the workspace on top of its head commit, against
// the execution record.
func (e *env) dryRun(t *testing.T, g *grp, recordID int64) records.Trace {
	t.Helper()
	var v struct {
		Trace records.Trace `json:"trace"`
	}
	if err := json.Unmarshal(e.dryRunBody(t, g, recordID), &v); err != nil {
		t.Fatal(err)
	}
	return v.Trace
}

func (e *env) dryRunBody(t *testing.T, g *grp, recordID int64) []byte {
	t.Helper()
	raw, err := json.Marshal(bp.Body(&g.head).WithMain(g.graph).DryRun(map[string]any{"record_id": recordID}))
	if err != nil {
		t.Fatal(err)
	}
	return g.owner.Post(t, testutil.GroupPath(g.ID, "blueprint-dry-run"), raw).MustStatus(t, http.StatusOK).Body
}

// recordSteps gives the record key of each main-frame record step of the trace in body, by node ID, as
// the JSON has it: nil when the step carries no record key.
func recordSteps(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var d struct {
		Trace struct {
			Main struct {
				Steps []map[string]any `json:"steps"`
			} `json:"main"`
		} `json:"trace"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	for _, s := range d.Trace.Main.Steps {
		if s["kind"] == nodes.KindRecordSink {
			out[s["node_id"].(string)] = s["record"]
		}
	}
	return out
}
