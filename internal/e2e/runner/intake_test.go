//go:build integration

package runner_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/intake"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

const (
	adminID    = int64(11)
	memberID   = int64(500)
	strangerID = int64(77)
	joinerID   = int64(600)
	applicant  = int64(700)
	jevDecide  = "/jev/v1/systemone"
)

// drop is one event intake dropped.
type drop struct {
	Group  int64
	Event  int64
	Reason string
}

// taskDrop is one queued task the runner dropped.
type taskDrop struct {
	Task   string
	Group  int64
	Event  int64
	Reason string
}

// dropLog is intake's or the runner's logger, keeping its lines with message msg ("intake dropped
// event", "runner dropped task"). Why an event or a task was dropped has no other exit than these
// debug lines, so the test reads it from there.
type dropLog struct {
	msg   string
	mu    sync.Mutex
	drops []taskDrop
}

func (l *dropLog) Enabled(context.Context, slog.Level) bool { return true }

func (l *dropLog) Handle(_ context.Context, r slog.Record) error {
	if r.Message != l.msg {
		return nil
	}
	var d taskDrop
	r.Attrs(func(a slog.Attr) bool {
		v := a.Value.Resolve()
		switch a.Key {
		case "task_id":
			d.Task = v.String()
		case "group_id":
			d.Group = v.Int64()
		case "event_id":
			d.Event = v.Int64()
		case "reason":
			d.Reason = v.String()
		}
		return true
	})
	l.mu.Lock()
	l.drops = append(l.drops, d)
	l.mu.Unlock()
	return nil
}

func (l *dropLog) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *dropLog) WithGroup(string) slog.Handler      { return l }

// tasks is what was dropped for the group so far, ordered by event ID.
func (l *dropLog) tasks(groupID int64) []taskDrop {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []taskDrop{}
	for _, d := range l.drops {
		if d.Group == groupID {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b taskDrop) int { return int(a.Event - b.Event) })
	return out
}

// of is tasks without the task IDs, which intake's lines do not carry.
func (l *dropLog) of(groupID int64) []drop {
	out := []drop{}
	for _, d := range l.tasks(groupID) {
		out = append(out, drop{Group: d.Group, Event: d.Event, Reason: d.Reason})
	}
	return out
}

// lockedBuffer collects the app's warnings, shown when a test fails: an event intake failed on (not
// dropped) leaves no drop line, only a warning.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type intakeFixture struct {
	*testutil.AppEnv

	llm   *fakellm.Server
	drops *dropLog
	// runnerDrops are the queued tasks the runner dropped.
	runnerDrops *dropLog
	g           testutil.ServedGroup
	owner       *testutil.Client
	up          int64
	pre         int64
}

// startIntake serves a group with an admin and a member, on an app whose intake and runner log into
// dropLogs.
func startIntake(t *testing.T, configure func(*config.Config)) *intakeFixture {
	t.Helper()
	f := &intakeFixture{llm: fakellm.New(t), drops: &dropLog{msg: "intake dropped event"}, runnerDrops: &dropLog{msg: "runner dropped task"}}
	logs := &lockedBuffer{}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("app log:\n%s", logs.String())
		}
	})
	f.AppEnv = testutil.StartApp(t, testutil.AppOptions{
		LLM:        f.llm,
		Configure:  configure,
		TuneIntake: func(o *intake.Options) { o.Log = slog.New(f.drops) },
		TuneRunner: func(o *runner.Options) { o.Log = slog.New(f.runnerDrops) },
		LogWriter:  logs,
	})
	f.g = f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Admins: []int64{adminID}, Members: []int64{memberID}})
	f.owner = f.Login(t, ownerID)
	f.up, f.pre = f.PlatformUpstream(t, "plat", fakellm.ProtocolJev, f.llm.JevURL(), fakellm.Key, "jev-latest")
	return f
}

// decision asks the platform LLM upstream; with a delete and a record after it, one execution shows in
// every place an execution leaves something (see effects).
func (f *intakeFixture) decision() bp.Node {
	return bp.Decision(bp.Platform(f.up, f.pre), bp.YesNo("spam", "垃圾?"))
}

// commitDebug commits g as the main blueprint and turns debug mode on, so that every execution, not
// only a failed one, leaves a temporary execution log.
func (f *intakeFixture) commitDebug(t *testing.T, g blueprint.Graph) bp.Committed {
	t.Helper()
	c := bp.CommitMain(t, f, f.g.ID, ownerID, g)
	f.owner.Patch(t, testutil.GroupPath(f.g.ID, "blueprints", strconv.FormatInt(c.Main, 10)), map[string]any{"debug": true}).
		MustStatus(t, http.StatusOK)
	return c
}

type disabledBody struct {
	Disabled bool `json:"disabled"`
}

// disable switches main blueprint disabled as c and checks the answer echoes it.
func disable(t *testing.T, c *testutil.Client, groupID int64, on bool) {
	t.Helper()
	var b disabledBody
	c.Put(t, testutil.GroupPath(groupID, "main-blueprint", "disabled"), map[string]any{"disabled": on}).
		MustStatus(t, http.StatusOK).JSON(t, &b)
	testutil.Eq(t, "PUT main-blueprint/disabled answer", b, disabledBody{Disabled: on})
}

func (f *intakeFixture) disabledColumn(t *testing.T) bool {
	t.Helper()
	var g store.Group
	if err := f.DB.Take(&g, f.g.ID).Error; err != nil {
		t.Fatal(err)
	}
	return g.MainBlueprintDisabled
}

func (f *intakeFixture) listedDisabled(t *testing.T, c *testutil.Client) bool {
	t.Helper()
	var l struct {
		MainDisabled *bool `json:"main_disabled"`
	}
	c.Get(t, testutil.GroupPath(f.g.ID, "blueprints")).MustStatus(t, http.StatusOK).JSON(t, &l)
	if l.MainDisabled == nil {
		t.Fatal("GET blueprints has no main_disabled")
	}
	return *l.MainDisabled
}

// traces is how many temporary execution logs the main blueprint has.
func (f *intakeFixture) traces(t *testing.T, mainID int64) int {
	t.Helper()
	return testutil.Do[tracePage](t, f.owner, http.MethodGet,
		testutil.GroupPath(f.g.ID, "blueprints", strconv.FormatInt(mainID, 10), "traces"), nil, http.StatusOK).Total
}

func (f *intakeFixture) actionLogs(t *testing.T) int64 {
	t.Helper()
	return testutil.Do[struct {
		Total int64 `json:"total"`
	}](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "action-logs"), nil, http.StatusOK).Total
}

func (f *intakeFixture) decisions() int {
	n := 0
	for _, r := range f.llm.Requests() {
		if r.Path == jevDecide {
			n++
		}
	}
	return n
}

// effects is everything one execution of the fixture's blueprints leaves behind.
type effects struct {
	Records, Traces, Decisions, Deletes int
	ActionLogs                          int64
}

func (f *intakeFixture) effects(t *testing.T, mainID int64) effects {
	t.Helper()
	return effects{
		Records: recordCount(t, f.AppEnv, f.g.ID), Traces: f.traces(t, mainID), Decisions: f.decisions(),
		Deletes: len(f.TG.Calls("deleteMessage", f.g.ChatID)), ActionLogs: f.actionLogs(t),
	}
}

// stagedTask is the ID of the one task intake staged; the key prefix is written out so that a change
// to it shows here.
func (f *intakeFixture) stagedTask(t *testing.T) string {
	t.Helper()
	keys := f.stagedKeys(t)
	if len(keys) != 1 {
		t.Fatalf("staged tasks %v, want one", keys)
	}
	return strings.TrimPrefix(keys[0], "mdm:task:")
}

func (f *intakeFixture) stagedKeys(t *testing.T) []string {
	t.Helper()
	keys, err := f.Valkey.Keys(context.Background(), "mdm:task:*").Result()
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func (f *intakeFixture) message(id int, text string) {
	f.TG.PushGroupMessage(f.g.ChatID, models.Message{ID: id, From: &models.User{ID: memberID, FirstName: "Mem"}, Text: text})
}

func (f *intakeFixture) joinRequest() {
	f.TG.PushJoinRequest(f.g.ChatID, models.User{ID: applicant, FirstName: "App"}, "bio", nil, 0)
}

// recordedMessages is the message ID each of the group's execution records is about, oldest first.
func (f *intakeFixture) recordedMessages(t *testing.T) []int {
	t.Helper()
	var rs []store.ExecutionRecord
	if err := f.DB.Where("group_id = ?", f.g.ID).Order("id").Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	out := []int{}
	for _, r := range rs {
		d := record(t, f.owner, f.g.ID, r.ID)
		switch {
		case d.Trace.Snapshot.Message != nil:
			out = append(out, d.Trace.Snapshot.Message.ID)
		case d.Trace.Snapshot.JoinRequest != nil:
			out = append(out, -int(d.Trace.Snapshot.JoinRequest.Applicant.ID))
		default:
			t.Fatalf("record %d is about neither a message nor a join request: %+v", r.ID, d.Trace.Snapshot)
		}
	}
	return out
}

// E1 主蓝图停用时三种事件都在 intake 丢弃（原因 main_disabled，先于 not_wired），runner 不执行、
// 不留执行链（调试模式开着也没有）；关掉停用后下一条照常执行，停用期间的事件不补跑。
func TestE1_DisabledMainBlueprintDropsEveryEventAtIntake(t *testing.T) {
	t.Parallel()
	f := startIntake(t, nil)
	c := f.commitDebug(t, bp.Main(
		bp.On(bp.Message, f.decision(), bp.Delete(), bp.Record()),
		bp.On(bp.JoinRequest, bp.Record()),
	))
	none := effects{}
	testutil.Eq(t, "effects before anything was sent", f.effects(t, c.Main), none)

	disable(t, f.owner, f.g.ID, true)
	f.message(9001, "停用时发的")
	f.TG.JoinMember(f.g.ChatID, joinerID, faketg.JoinOptions{})
	f.joinRequest()
	f.Settle(t)

	testutil.Eq(t, "intake drops while disabled", f.drops.of(f.g.ID), []drop{
		{f.g.ID, joinerID, "main_disabled"},
		{f.g.ID, applicant, "main_disabled"},
		{f.g.ID, 9001, "main_disabled"},
	})
	testutil.Eq(t, "effects while disabled", f.effects(t, c.Main), none)
	testutil.Eq(t, "runner drops while disabled", f.runnerDrops.tasks(f.g.ID), []taskDrop{})

	disable(t, f.owner, f.g.ID, false)
	f.message(9002, "启用后发的")
	f.WaitRecords(t, f.g.ID, 1, waitFor)
	f.Settle(t)

	testutil.Eq(t, "effects after enabling", f.effects(t, c.Main), effects{Records: 1, Traces: 1, Decisions: 1, Deletes: 1, ActionLogs: 1})
	testutil.Eq(t, "messages recorded", f.recordedMessages(t), []int{9002})
	testutil.Eq(t, "intake drops after enabling", f.drops.of(f.g.ID), []drop{
		{f.g.ID, joinerID, "main_disabled"},
		{f.g.ID, applicant, "main_disabled"},
		{f.g.ID, 9001, "main_disabled"},
	})
	testutil.Eq(t, "runner drops after enabling", f.runnerDrops.tasks(f.g.ID), []taskDrop{})
}

// E2 排队期间打开停用：事件过了 intake、在队列里等着时打开停用，runner 出队后丢弃，不执行、不留执行链。
// 先只起 http 和 bot，任务停在队列里，打开停用后才起 worker，所以「排队期间」是确定的。
func TestE2_DisabledWhileQueuedIsDroppedByRunner(t *testing.T) {
	t.Parallel()
	f := startIntake(t, func(c *config.Config) { c.App.Roles = []string{"http", "bot"} })
	c := f.commitDebug(t, bp.Chain(bp.Message, f.decision(), bp.Delete(), bp.Record()))

	f.message(9101, "排队时停用")
	if !testutil.Poll(waitFor, 10*time.Millisecond, func() bool {
		n, err := f.Valkey.LLen(context.Background(), "asynq:{default}:pending").Result()
		return err == nil && n == 1
	}) {
		t.Fatal("the message never waited in the queue")
	}
	testutil.Eq(t, "intake drops of the queued message", f.drops.of(f.g.ID), []drop{})
	task := f.stagedTask(t)

	disable(t, f.owner, f.g.ID, true)
	f.StartPeer(t, "worker")
	f.Settle(t)
	testutil.Eq(t, "effects of the queued message", f.effects(t, c.Main), effects{})
	queued := []taskDrop{{Task: task, Group: f.g.ID, Event: 9101, Reason: "main_disabled"}}
	testutil.Eq(t, "runner drops of the queued message", f.runnerDrops.tasks(f.g.ID), queued)
	testutil.Eq(t, "intake drops after the runner dropped it", f.drops.of(f.g.ID), []drop{})
	testutil.Eq(t, "staged tasks after the runner dropped it", f.stagedKeys(t), []string{})

	disable(t, f.owner, f.g.ID, false)
	f.message(9102, "启用后发的")
	f.WaitRecords(t, f.g.ID, 1, waitFor)
	f.Settle(t)
	testutil.Eq(t, "effects after enabling", f.effects(t, c.Main), effects{Records: 1, Traces: 1, Decisions: 1, Deletes: 1, ActionLogs: 1})
	testutil.Eq(t, "messages recorded", f.recordedMessages(t), []int{9102})
	testutil.Eq(t, "intake drops", f.drops.of(f.g.ID), []drop{})
	testutil.Eq(t, "runner drops after enabling", f.runnerDrops.tasks(f.g.ID), queued)
}

// E3 没接线的事件在 intake 丢弃（原因 not_wired）；接了线的照常执行。从没提交过的群（head 为空）
// 三种事件都是 not_wired。
func TestE3_UnwiredEventIsDroppedAtIntake(t *testing.T) {
	t.Parallel()
	t.Run("member join not wired", func(t *testing.T) {
		t.Parallel()
		f := startIntake(t, nil)
		c := f.commitDebug(t, bp.Main(
			bp.On(bp.Message, bp.Record()),
			bp.Loose(bp.Ban()),
		))
		f.TG.JoinMember(f.g.ChatID, joinerID, faketg.JoinOptions{})
		f.message(9201, "接了线")
		f.WaitRecords(t, f.g.ID, 1, waitFor)
		f.Settle(t)

		testutil.Eq(t, "intake drops", f.drops.of(f.g.ID), []drop{{f.g.ID, joinerID, "not_wired"}})
		testutil.Eq(t, "messages recorded", f.recordedMessages(t), []int{9201})
		testutil.Eq(t, "temporary execution logs", f.traces(t, c.Main), 1)
		testutil.Eq(t, "ban calls", len(f.TG.Calls("banChatMember", f.g.ChatID)), 0)
	})
	t.Run("no commit yet", func(t *testing.T) {
		t.Parallel()
		f := startIntake(t, nil)
		f.message(9301, "还没提交")
		f.TG.JoinMember(f.g.ChatID, joinerID, faketg.JoinOptions{})
		f.joinRequest()
		f.Settle(t)

		testutil.Eq(t, "intake drops", f.drops.of(f.g.ID), []drop{
			{f.g.ID, joinerID, "not_wired"},
			{f.g.ID, applicant, "not_wired"},
			{f.g.ID, 9301, "not_wired"},
		})
		testutil.Eq(t, "records", recordCount(t, f.AppEnv, f.g.ID), 0)
		testutil.Eq(t, "head", f.HeadCommitID(t, f.g.ID), int64(0))
	})
}

// 主蓝图停用只改群上的开关，不生成提交、不动 head 和版本；GET blueprints 带出停用状态；
// 群主和群管理员能改（「管」），成员和外人看不到这个群（404），开关不变。
func TestMainBlueprintDisabledSwitchWritesNoCommit(t *testing.T) {
	t.Parallel()
	f := startIntake(t, nil)
	bp.CommitMain(t, f, f.g.ID, ownerID, bp.Chain(bp.Message, bp.Record()))
	before := f.CommitState(t, f.g.ID)
	admin := f.Login(t, adminID)
	testutil.Eq(t, "listed before", f.listedDisabled(t, f.owner), false)

	disable(t, f.owner, f.g.ID, true)
	testutil.Eq(t, "column after the owner disabled", f.disabledColumn(t), true)
	testutil.Eq(t, "listed after the owner disabled", f.listedDisabled(t, admin), true)
	testutil.Eq(t, "commit state after disabling", f.CommitState(t, f.g.ID), before)

	disable(t, admin, f.g.ID, false)
	testutil.Eq(t, "column after the admin enabled", f.disabledColumn(t), false)
	testutil.Eq(t, "listed after the admin enabled", f.listedDisabled(t, f.owner), false)
	testutil.Eq(t, "commit state after enabling", f.CommitState(t, f.g.ID), before)

	for _, c := range []struct {
		name string
		cl   *testutil.Client
	}{{"member", f.Login(t, memberID)}, {"stranger", f.Login(t, strangerID)}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.cl.Put(t, testutil.GroupPath(f.g.ID, "main-blueprint", "disabled"), map[string]any{"disabled": true}).
				MustStatus(t, http.StatusNotFound)
			testutil.Eq(t, "column", f.disabledColumn(t), false)
			testutil.Eq(t, "commit state", f.CommitState(t, f.g.ID), before)
		})
	}
}
