//go:build integration

package export_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

const recordWait = 10 * time.Second

type env struct {
	*testutil.AppEnv

	G     testutil.ServedGroup
	Owner *testutil.Client
}

func start(t *testing.T, o testutil.AppOptions, g testutil.GroupOptions) *env {
	t.Helper()
	if o.Clock == nil {
		o.Clock = testutil.NewClock()
	}
	a := testutil.StartApp(t, o)
	sg := a.ServeGroup(t, g)
	return &env{AppEnv: a, G: sg, Owner: a.Login(t, sg.Owner)}
}

// settings replaces the record export settings as Root; zero fields take an all-day window,
// unlimited exports, no batch gap and 4 at a time, so a scenario only names what it tests.
type settings struct {
	WindowStart, WindowEnd string
	Concurrency, GapMin    int
	LimitCount             int
	LimitPeriod            string
	TTLDays                int
}

func (e *env) setSettings(t *testing.T, s settings) {
	t.Helper()
	if s.WindowStart == "" {
		s.WindowStart, s.WindowEnd = "00:00", "00:00"
	}
	if s.Concurrency == 0 {
		s.Concurrency = 4
	}
	if s.LimitCount == 0 {
		s.LimitCount = -1
	}
	if s.LimitPeriod == "" {
		s.LimitPeriod = "day"
	}
	if s.TTLDays == 0 {
		s.TTLDays = 7
	}
	e.Root(t).Put(t, "/api/root/record-export-settings", map[string]any{
		"window_start": s.WindowStart, "window_end": s.WindowEnd, "concurrency": s.Concurrency,
		"batch_gap_minutes": s.GapMin, "limit_count": s.LimitCount, "limit_period": s.LimitPeriod,
		"ttl_days": s.TTLDays, "max_bytes": 104857600,
	}).MustStatus(t, http.StatusOK)
}

// recordAll commits a main blueprint that records every message, as the owner.
func (e *env) recordAll(t *testing.T) {
	t.Helper()
	bp.CommitMain(t, e, e.G.ID, e.Owner.TelegramID, chainRecord())
}

// send pushes a text from a member and waits until the group has want records.
func (e *env) send(t *testing.T, from int64, text string, want int) {
	t.Helper()
	e.TG.PushGroupText(e.G.ChatID, from, text)
	e.WaitRecords(t, e.G.ID, want, recordWait)
}

func exportsPath(gid int64, rest ...string) string {
	return testutil.GroupPath(gid, append([]string{"record-exports"}, rest...)...)
}

type exportItem struct {
	ID                int64     `json:"id"`
	Status            string    `json:"status"`
	FailReason        *string   `json:"fail_reason"`
	Matched           int64     `json:"matched"`
	Records           *int64    `json:"records"`
	CountsTowardLimit bool      `json:"counts_toward_limit"`
	Redaction         *[]string `json:"redaction"`
	ExpiresAt         *time.Time
}

type exportList struct {
	Items []exportItem `json:"items"`
	Total int64        `json:"total"`
}

func (e *env) list(t *testing.T, c *testutil.Client) exportList {
	t.Helper()
	return testutil.Do[exportList](t, c, http.MethodGet, exportsPath(e.G.ID), nil, http.StatusOK)
}

func (e *env) item(t *testing.T, c *testutil.Client, id int64) exportItem {
	t.Helper()
	for _, it := range e.list(t, c).Items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("export %d not in the list", id)
	return exportItem{}
}

func (e *env) submit(t *testing.T, c *testutil.Client, body map[string]any) *testutil.Resp {
	t.Helper()
	if _, ok := body["limit"]; !ok {
		body["limit"] = map[string]any{"mode": "all"}
	}
	return c.Post(t, exportsPath(e.G.ID), body)
}

func (e *env) runBatch(t *testing.T) {
	t.Helper()
	if err := e.RecordExports.RunBatch(t.Context()); err != nil {
		t.Fatalf("RunBatch: %v", err)
	}
}

func (e *env) clean(t *testing.T) {
	t.Helper()
	if err := e.RecordExports.Clean(t.Context()); err != nil {
		t.Fatalf("Clean: %v", err)
	}
}

type pack struct {
	files    map[string][]byte
	order    []string
	manifest map[string]any
	lines    []map[string]any
}

func unzip(t *testing.T, data []byte) pack {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("not a zip (%d bytes): %v", len(data), err)
	}
	p := pack{files: map[string][]byte{}}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		p.files[f.Name] = b
		p.order = append(p.order, f.Name)
	}
	if err := json.Unmarshal(p.files["manifest.json"], &p.manifest); err != nil {
		t.Fatalf("manifest.json: %v", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(p.files["records.jsonl"]))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("records.jsonl: %v", err)
		}
		p.lines = append(p.lines, m)
	}
	return p
}

// download fetches a ready export through the API and unpacks it.
func (e *env) download(t *testing.T, c *testutil.Client, id int64) (pack, *testutil.Resp) {
	t.Helper()
	r := c.Get(t, exportsPath(e.G.ID, strconv.FormatInt(id, 10), "download")).MustStatus(t, http.StatusOK)
	return unzip(t, r.Body), r
}

func (p pack) names() []string {
	out := slices.Clone(p.order)
	slices.Sort(out)
	return out
}

// all is every byte of the package, file names included, for "nowhere in the package" checks.
func (p pack) all() string {
	var b strings.Builder
	for _, name := range p.order {
		b.WriteString(name)
		b.WriteByte('\n')
		b.Write(p.files[name])
		b.WriteByte('\n')
	}
	return b.String()
}

func (p pack) ids() []int64 {
	out := []int64{}
	for _, l := range p.lines {
		out = append(out, int64(l["id"].(float64)))
	}
	return out
}

// path walks a decoded JSON value by object keys and array indexes.
func path(t *testing.T, v any, keys ...any) any {
	t.Helper()
	cur := v
	for _, k := range keys {
		switch k := k.(type) {
		case string:
			m, ok := cur.(map[string]any)
			if !ok {
				t.Fatalf("at %q: %T is not an object", k, cur)
			}
			cur = m[k]
		case int:
			a, ok := cur.([]any)
			if !ok || k >= len(a) {
				t.Fatalf("at [%d]: %v is not an array that long", k, cur)
			}
			cur = a[k]
		}
	}
	return cur
}

func mustNotContain(t *testing.T, where, s string, secrets ...string) {
	t.Helper()
	for _, x := range secrets {
		if strings.Contains(s, x) {
			i := strings.Index(s, x)
			lo, hi := max(0, i-80), min(len(s), i+len(x)+80)
			t.Errorf("%s contains %q: …%s…", where, x, s[lo:hi])
		}
	}
}

func mustContain(t *testing.T, where, s string, wanted ...string) {
	t.Helper()
	for _, x := range wanted {
		if !strings.Contains(s, x) {
			t.Errorf("%s does not contain %q", where, x)
		}
	}
}

type recordItem struct {
	ID      int64    `json:"id"`
	Labels  []string `json:"labels"`
	Summary struct {
		Excerpt string `json:"excerpt"`
	} `json:"summary"`
}

// recordIDs maps each record's excerpt to its ID.
func (e *env) recordIDs(t *testing.T) map[string]int64 {
	t.Helper()
	page := testutil.Do[struct {
		Items []recordItem `json:"items"`
	}](t, e.Owner, http.MethodGet, testutil.GroupPath(e.G.ID, "records")+"?limit=100", nil, http.StatusOK)
	out := map[string]int64{}
	for _, it := range page.Items {
		out[it.Summary.Excerpt] = it.ID
	}
	return out
}
