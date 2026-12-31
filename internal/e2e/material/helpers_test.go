//go:build integration

package material

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

const (
	memberID   = int64(42)
	memberName = "Dee"
	waitFor    = 10 * time.Second
	jevDecide  = "/jev/v1/systemone"
)

type fixture struct {
	*testutil.AppEnv

	llm    *fakellm.Server
	g      testutil.ServedGroup
	owner  *testutil.Client
	up     int64
	preset int64
}

func start(t *testing.T, tune func(*testutil.AppOptions)) *fixture {
	t.Helper()
	llm := fakellm.New(t)
	o := testutil.AppOptions{LLM: llm, Clock: testutil.NewClock()}
	if tune != nil {
		tune(&o)
	}
	env := testutil.StartApp(t, o)
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{memberID}})
	env.TG.SetUserName(memberID, memberName, "")
	up, preset := env.PlatformUpstream(t, "Jev", fakellm.ProtocolJev, llm.JevURL(), fakellm.Key, "jev-latest")
	return &fixture{AppEnv: env, llm: llm, g: g, owner: env.Login(t, g.Owner), up: up, preset: preset}
}

type grantSet struct {
	References      bool `json:"references"`
	PublicPages     bool `json:"public_pages"`
	Images          bool `json:"images"`
	PersonalChannel bool `json:"personal_channel"`
	ImageStorage    bool `json:"image_storage"`
}

func (f *fixture) setGrants(t *testing.T, s grantSet) {
	t.Helper()
	var got grantSet
	f.Root(t).Put(t, "/api/root/grants", s).MustStatus(t, http.StatusOK).JSON(t, &got)
	if got != s {
		t.Fatalf("grants saved as %+v, want %+v", got, s)
	}
}

func (f *fixture) allowImages(t *testing.T) {
	t.Helper()
	f.Root(t).Patch(t, "/api/root/llm-upstreams/"+strconv.FormatInt(f.up, 10), map[string]any{"allow_images": true}).MustStatus(t, http.StatusOK)
}

func (f *fixture) decision() bp.Node {
	return bp.Decision(bp.Platform(f.up, f.preset), bp.YesNo("spam", "是否广告"))
}

func (f *fixture) pushText(text string) {
	f.TG.PushGroupText(f.g.ChatID, memberID, text)
}

func (f *fixture) pushMessage(m models.Message) {
	if m.From == nil {
		m.From = &models.User{ID: memberID, FirstName: memberName}
	}
	f.TG.PushGroupMessage(f.g.ChatID, m)
}

type recordDetail struct {
	ID     int64         `json:"id"`
	Labels []string      `json:"labels"`
	Trace  records.Trace `json:"trace"`
}

// record waits for the group's nth execution record and returns it as the API shows it.
func (f *fixture) record(t *testing.T, n int) recordDetail {
	t.Helper()
	rs := f.WaitRecords(t, f.g.ID, n, waitFor)
	if len(rs) != n {
		t.Fatalf("group has %d execution records, want %d", len(rs), n)
	}
	var d recordDetail
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "records", strconv.FormatInt(rs[n-1].ID, 10))).MustStatus(t, http.StatusOK).JSON(t, &d)
	return d
}

func (f *fixture) usernameLookups(name string) int {
	n := 0
	for _, c := range f.TG.Calls("getChat") {
		if strings.EqualFold(c.Params["chat_id"], "@"+name) {
			n++
		}
	}
	return n
}

func (f *fixture) allUsernameLookups() int {
	n := 0
	for _, c := range f.TG.Calls("getChat") {
		if strings.HasPrefix(c.Params["chat_id"], "@") {
			n++
		}
	}
	return n
}

func (f *fixture) decisionBodies() [][]byte {
	var out [][]byte
	for _, r := range f.llm.Requests() {
		if r.Path == jevDecide {
			out = append(out, r.Body)
		}
	}
	return out
}

func (f *fixture) lastDecisionBody(t *testing.T) []byte {
	t.Helper()
	bs := f.decisionBodies()
	if len(bs) == 0 {
		t.Fatal("fakellm got no decision request")
	}
	return bs[len(bs)-1]
}

func decisionStep(t *testing.T, tr records.Trace) records.Step {
	t.Helper()
	var out []records.Step
	for _, s := range tr.Main.Steps {
		if s.Decision != nil {
			out = append(out, s)
		}
	}
	if len(out) != 1 {
		t.Fatalf("trace has %d decision steps, want 1: %+v", len(out), tr.Main.Steps)
	}
	return out[0]
}

func step(t *testing.T, tr records.Trace, nodeID string) records.Step {
	t.Helper()
	for _, s := range tr.Main.Steps {
		if s.NodeID == nodeID {
			return s
		}
	}
	t.Fatalf("no step for node %s in %+v", nodeID, tr.Main.Steps)
	return records.Step{}
}

func profileUse(t *testing.T, tr records.Trace, kind, target string) records.ProfileUse {
	t.Helper()
	for _, u := range tr.Profiles {
		if u.Kind == kind && u.Target == target {
			return u
		}
	}
	t.Fatalf("no %s profile use for %q in %+v", kind, target, tr.Profiles)
	return records.ProfileUse{}
}

// channel makes a public channel @username that the main bot can read with getChat but the app never
// registers as a group.
func (f *fixture) channel(chatID int64, username, title, desc string) {
	f.TG.NewGroup(chatID, title, models.ChatTypeChannel)
	f.TG.SetChatUsername(chatID, username)
	f.TG.SetChatDescription(chatID, desc)
	f.TG.AddBotSilently(chatID, 1)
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

func pngSize(t *testing.T, b []byte) (int, int) {
	t.Helper()
	c, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || format != "png" {
		t.Fatalf("not a png: %v %q", err, format)
	}
	return c.Width, c.Height
}

func photo(fileID string, w, h int) models.Message {
	return models.Message{Caption: "图", Photo: []models.PhotoSize{{FileID: fileID, FileUniqueID: fileID + "-u", Width: w, Height: h}}}
}

// sideEffects is everything a dry run must leave as it was.
type sideEffects struct {
	records, actionLogs, kvKeys, kvItems, poolImages, imageRefs, oversize int64
	traces                                                                int
	calls                                                                 map[string]int
}

var actionMethods = []string{"deleteMessage", "banChatMember", "unbanChatMember", "restrictChatMember", "sendMessage"}

func (f *fixture) sideEffects(t *testing.T) sideEffects {
	t.Helper()
	s := sideEffects{calls: map[string]int{}}
	for _, c := range []struct {
		model any
		n     *int64
	}{
		{&store.ExecutionRecord{}, &s.records}, {&store.ActionLog{}, &s.actionLogs}, {&store.GroupKVKey{}, &s.kvKeys},
		{&store.GroupKVItem{}, &s.kvItems}, {&store.PoolImage{}, &s.poolImages}, {&store.ImageRef{}, &s.imageRefs},
		{&store.OversizeMark{}, &s.oversize},
	} {
		if err := f.DB.Model(c.model).Count(c.n).Error; err != nil {
			t.Fatal(err)
		}
	}
	keys, err := f.Valkey.Keys(context.Background(), kv.TraceKey("*")).Result()
	if err != nil {
		t.Fatal(err)
	}
	s.traces = len(keys)
	for _, m := range actionMethods {
		s.calls[m] = len(f.TG.Calls(m, f.g.ChatID))
	}
	return s
}

func (f *fixture) usage(t *testing.T, source string) int64 {
	t.Helper()
	var n int64
	if err := f.DB.Model(&store.UsageRecord{}).Where("source = ?", source).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

type dryResp struct {
	*testutil.Resp

	trace records.Trace
}

// dryRun dry-runs the workspace with main blueprint g, which need not be committed.
func (f *fixture) dryRun(t *testing.T, c *testutil.Client, g blueprint.Graph, sample map[string]any, images [][]byte) dryResp {
	t.Helper()
	body := bp.HeadBody(t, f, f.g.ID).WithMain(g).DryRun(sample)
	if images != nil {
		body.Images = images
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := c.Post(t, testutil.GroupPath(f.g.ID, "blueprint-dry-run"), raw)
	out := dryResp{Resp: r}
	if r.Status == http.StatusOK {
		var v struct {
			Trace records.Trace `json:"trace"`
		}
		r.JSON(t, &v)
		out.trace = v.Trace
	}
	return out
}

func formMessage(text string) map[string]any {
	return map[string]any{"form": map[string]any{"event": "message",
		"message": map[string]any{"text": text},
		"sender":  map[string]any{"name": "张三", "username": "zs"}}}
}

func recordSample(id int64) map[string]any { return map[string]any{"record_id": id} }
