//go:build integration

// Package timing_test measures request times for T156; it asserts nothing about time, only logs it, and
// runs only with MADOUMAKI_TIMING=1:
//
//	MADOUMAKI_TIMING=1 MADOUMAKI_TEST_DB=sqlite go test -count=1 -tags integration -run TestT156 -v ./internal/e2e/timing/
//	MADOUMAKI_TIMING=1 scripts/test-pg.sh go test -count=1 -tags integration -run TestT156 -v ./internal/e2e/timing/
package timing_test

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

const (
	ownerID = int64(10)
	adminID = int64(11)
	subs    = 10
	runs    = 5
)

func subKey(i int) string { return fmt.Sprintf("ksub%03d", i) }

// decision asks three questions; cond reads three answers of decision i and one of the one before.
func decision(up bp.Upstream, i int) bp.Node {
	return bp.Decision(up, bp.YesNo("q0", "第一个问题"), bp.YesNo("q1", "第二个问题"), bp.YesNo("q2", "第三个问题")).Ref("d" + strconv.Itoa(i))
}

func cond(i int) bp.Node {
	prev := max(i-1, 1)
	return bp.Condition(fmt.Sprintf("d%d.q0.prob > 0.5 && d%d.q1.prob < 0.9 && d%d.q2.prob > 0.1 && d%d.q0.prob > 0.2", i, i, i, prev)).Ref("c" + strconv.Itoa(i))
}

// mainGraph is 50 nodes: three sources, a quick condition, 15 rounds of decision → condition → call (the
// first 10) or labels, a record node. tag changes the last labels node, to make a new version.
func mainGraph(up bp.Upstream, tag string) blueprint.Graph {
	chain := []bp.Node{bp.Quick().Ref("q1")}
	for i := 1; i <= 15; i++ {
		x := bp.AddLabels("x" + strconv.Itoa(i)).Ref("x" + strconv.Itoa(i))
		if i <= subs {
			x = bp.Call(subKey(i)).Ref("x" + strconv.Itoa(i))
		} else if i == 15 {
			x = bp.AddLabels(tag).Ref("x15")
		}
		chain = append(chain, decision(up, i), cond(i), x)
	}
	return bp.Chain(bp.Message, append(chain, bp.Record().Ref("r1"))...)
}

// sub is 49 nodes: start, 16 rounds of decision → condition → labels; tag changes the first labels node.
func sub(up bp.Upstream, i int, tag string) bp.Blueprint {
	var chain []bp.Node
	for j := 1; j <= 16; j++ {
		l := "l" + strconv.Itoa(j)
		if j == 1 {
			l = tag
		}
		chain = append(chain, decision(up, j), cond(j), bp.AddLabels(l).Ref("l"+strconv.Itoa(j)))
	}
	return bp.Sub(subKey(i), bp.Message).Name("子蓝图" + strconv.Itoa(i)).Chain(chain...)
}

type stats struct{ d []time.Duration }

func (s *stats) time(f func()) {
	t := time.Now()
	f()
	s.d = append(s.d, time.Since(t))
}

func (s *stats) String() string {
	d := slices.Clone(s.d)
	slices.Sort(d)
	ms := func(x time.Duration) string { return strconv.FormatFloat(float64(x.Microseconds())/1000, 'f', 1, 64) }
	return fmt.Sprintf("n=%d median=%s ms max=%s ms", len(d), ms(d[len(d)/2]), ms(d[len(d)-1]))
}

func commitID(t *testing.T, r *testutil.Resp) int64 {
	t.Helper()
	var out struct {
		Commit struct {
			ID int64 `json:"id"`
		} `json:"commit"`
	}
	r.MustStatus(t, http.StatusCreated).JSON(t, &out)
	return out.Commit.ID
}

func TestT156_RequestTimesAtTheSizeLimits(t *testing.T) {
	if os.Getenv("MADOUMAKI_TIMING") == "" {
		t.Skip("timing only: set MADOUMAKI_TIMING=1")
	}
	llm := fakellm.New(t)
	env := testutil.StartApp(t, testutil.AppOptions{LLM: llm})
	g := env.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Admins: []int64{adminID}})
	owner, admin := env.Login(t, ownerID), env.Login(t, adminID)
	id, preset := env.PlatformUpstream(t, "plat", fakellm.ProtocolJev, llm.JevURL(), fakellm.Key, "jev-latest")
	up := bp.Platform(id, preset)
	path := func(rest ...string) string { return testutil.GroupPath(g.ID, rest...) }

	all := bp.Body(nil).WithMain(mainGraph(up, "v0"))
	for i := 1; i <= subs; i++ {
		all = all.WithSub(sub(up, i, "v0"))
	}

	var checkAll, checkOne, first, one, merge, history stats
	for range runs {
		checkAll.time(func() { owner.Post(t, path("blueprint-check"), all).MustStatus(t, http.StatusOK) })
	}
	var head int64
	first.time(func() { head = commitID(t, owner.Post(t, path("blueprint-commits"), all.WithMessage(""))) })

	n := 1
	commit := func(c *testutil.Client, w bp.Workspace, s *stats) int64 {
		var id int64
		s.time(func() { id = commitID(t, c.Post(t, path("blueprint-commits"), w.WithMessage(""))) })
		n++
		return id
	}
	// Each later commit changes a different blueprint: the subs in turn, then the main blueprint.
	change := func(base int64, k int) bp.Workspace {
		tag := "v" + strconv.Itoa(n)
		if k%(subs+1) == subs {
			return bp.Body(&base).WithMain(mainGraph(up, tag))
		}
		return bp.Body(&base).WithSub(sub(up, k%(subs+1)+1, tag))
	}
	for k := range runs {
		head = commit(owner, change(head, k), &one)
	}
	for range runs {
		w := bp.Body(&head).WithSub(sub(up, 1, "check"+strconv.Itoa(n)))
		checkOne.time(func() { admin.Post(t, path("blueprint-check"), w).MustStatus(t, http.StatusOK) })
	}
	// A merge: the owner commits on head, then the admin commits on the old head, changing another one.
	for k := range 3 {
		stale := head
		head = commit(owner, change(head, 2*k), &stats{})
		head = commit(admin, change(stale, 2*k+1), &merge)
	}
	for k := runs; n < 36; k++ {
		head = commit(owner, change(head, k), &stats{})
	}
	for range runs {
		history.time(func() { owner.Get(t, path("blueprint-commits")).MustStatus(t, http.StatusOK) })
	}
	var page struct {
		Items []struct {
			Changed []string `json:"changed"`
		} `json:"items"`
	}
	owner.Get(t, path("blueprint-commits")).MustStatus(t, http.StatusOK).JSON(t, &page)

	report := fmt.Sprintf("T156 db=%s\n"+
		"  check, all 11 blueprints changed:     %s\n"+
		"  check, main + 1 sub changed:          %s\n"+
		"  first commit of all 11:               %s\n"+
		"  commit changing one blueprint:        %s\n"+
		"  merge commit (stale base, no conflict): %s\n"+
		"  history list, %d commits on the page:  %s\n",
		dbName(), &checkAll, &checkOne, &first, &one, &merge, len(page.Items), &history)
	t.Log(report)
	fmt.Print(report)
}

func dbName() string {
	if v := os.Getenv("MADOUMAKI_TEST_DB"); v != "" {
		return v
	}
	return "sqlite"
}
