//go:build integration

package examples_test

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

const (
	reporterID      = int64(43)
	otherReporterID = int64(44)

	hamReply  = "未检测到广告，疑似广告消息已记录。"
	openaiURL = "/openai/v1/chat/completions"
	jevURL    = "/jev/v1/systemone"
)

// jevQuiet is the Jev answer that leaves an ordinary message alone: F2 and F1 under the 0.5 review
// floor, so autospam ends on its quiet branch with no second question and no record.
var jevQuiet = jevAnswer("0.01", "0.01")

// openAIAllNo answers every one of report's four yes/no questions (q1..q4 in the node's order) with no.
var openAIAllNo = map[string]string{"q1": "no", "q2": "no", "q3": "no", "q4": "no"}

// push gives m the next message ID, sends it into the group and returns it as a reply can quote it.
func (f *fixture) push(m models.Message) models.Message {
	m.ID = int(900000 + msgSeq.Add(1))
	f.TG.PushGroupMessage(f.Group.ChatID, m)
	m.Chat = models.Chat{ID: f.Group.ChatID, Type: models.ChatTypeSupergroup}
	return m
}

func user(id int64) *models.User {
	return &models.User{ID: id, FirstName: "u" + strconv.FormatInt(id, 10)}
}

// report sends from's /report in reply to target and returns the /report message's ID.
func (f *fixture) report(from int64, target models.Message) int {
	return f.push(models.Message{From: user(from), Text: "/report", ReplyToMessage: &target}).ID
}

// allRecords is every execution record of the group now, without waiting for any.
func (f *fixture) allRecords(t *testing.T) []store.ExecutionRecord {
	t.Helper()
	return f.WaitRecords(t, f.Group.ID, 0, waitFor)
}

func (f *fixture) deleteKV(t *testing.T, name string) {
	t.Helper()
	f.Owner.Post(t, f.path("kv", "edit"), map[string]any{"op": "delete", "name": name}).MustStatus(t, http.StatusOK)
}

type botReply struct {
	Text    string
	ReplyTo int
}

// replies is what the bot sent into the group, each with the message it replied to (0 for none).
func (f *fixture) replies() []botReply {
	out := []botReply{}
	for _, m := range f.TG.Sent(f.Group.ChatID) {
		r := botReply{Text: m.Text}
		if m.ReplyParameters != nil {
			r.ReplyTo = m.ReplyParameters.MessageID
		}
		out = append(out, r)
	}
	return out
}

type reportedEntry struct {
	Value     *string    `json:"value"`
	ExpiresAt *time.Time `json:"expires_at"`
}

// A member's /report of another member's photo that the LLM finds no ad in: the photo stays, the bot
// tells the reporter in a reply to the /report, and the photo is recorded as reported_spam, llm-ham, with the
// photo stored.
func TestTheAntispamFactsReportOfHamRepliesAndRecordsWithoutDeleting(t *testing.T) {
	t.Parallel()
	f := start(t)
	f.Root(t).Put(t, "/api/root/grants", map[string]bool{
		"references": false, "public_pages": false, "images": false, "personal_channel": false, "image_storage": true,
	}).MustStatus(t, http.StatusOK)
	f.importAntispamFacts(t)
	f.TG.AddMemberSilently(f.Group.ChatID, reporterID, models.ChatMemberTypeMember)
	src := photoPNG(t)
	f.TG.AddFile("p1", "p1-u", src)
	f.LLM.Script(jevQuiet)
	f.LLM.SetAnswers(openAIAllNo)

	photo := f.push(models.Message{From: user(memberID), Caption: "图",
		Photo: []models.PhotoSize{{FileID: "p1", FileUniqueID: "p1-u", Width: 300, Height: 200}}})
	f.Settle(t)
	testutil.Eq(t, "records before the report", len(f.allRecords(t)), 0)

	reportID := f.report(reporterID, photo)
	rs := f.WaitRecords(t, f.Group.ID, 1, waitFor)
	f.Settle(t)
	testutil.Eq(t, "records", len(f.WaitRecords(t, f.Group.ID, 1, waitFor)), 1)

	rec := testutil.Do[markedRecord](t, f.Owner, http.MethodGet, f.path("records", strconv.FormatInt(rs[0].ID, 10)), nil, http.StatusOK)
	testutil.Eq(t, "labels", rec.Labels, []string{"reported_spam", "llm-ham"})
	testutil.Eq(t, "trace subject", rec.Trace.Subject, "reply")
	w, h, n, key, media := 300, 200, int64(len(src)), "p1-u", 0
	testutil.Eq(t, "trace images", rec.Trace.Images, []records.ImageEntry{{ID: "i1", Kind: material.KindPhoto, Owner: records.ImageOwnerMessage,
		Media: &media, FileID: "p1", FileUniqueID: "p1-u", Width: &w, Height: &h, Bytes: &n, Key: &key, Status: "ok", Stored: true}})
	testutil.Eq(t, "photo left", f.TG.HasMessage(f.Group.ChatID, photo.ID), true)
	testutil.Eq(t, "bot replies", f.replies(), []botReply{{Text: hamReply, ReplyTo: reportID}})
	testutil.Eq(t, "OpenAI calls", f.LLM.Count(openaiURL), 1)
	testutil.Eq(t, "Jev calls", f.LLM.Count(jevURL), 1)
	r := f.Owner.Get(t, f.path("images", "p1-u")).MustStatus(t, http.StatusOK)
	testutil.Eq(t, "stored image bytes", r.Body, src)
}

// A reported message is accepted once: after the first /report, the same message reported by another
// member, or by the first reporter once their cooldown is gone, asks no LLM, records nothing and gets no
// reply. Control: the first reporter's /report of a different message, with the cooldown gone again, is
// accepted. The 5 s cooldown is removed through the group KV API instead of waiting it out.
func TestTheAntispamFactsReportAcceptsEachReportedMessageOnce(t *testing.T) {
	t.Parallel()
	f := start(t)
	f.importAntispamFacts(t)
	f.TG.AddMemberSilently(f.Group.ChatID, reporterID, models.ChatMemberTypeMember)
	f.TG.AddMemberSilently(f.Group.ChatID, otherReporterID, models.ChatMemberTypeMember)
	f.LLM.Script(jevQuiet, jevQuiet)
	f.LLM.SetAnswers(openAIAllNo)

	target := f.push(models.Message{From: user(memberID), Text: "今天天气不错"})
	other := f.push(models.Message{From: user(memberID), Text: "晚上吃什么"})
	f.Settle(t)

	first := f.report(reporterID, target)
	f.WaitRecords(t, f.Group.ID, 1, waitFor)
	f.Settle(t)

	f.report(otherReporterID, target)
	f.Settle(t)
	f.deleteKV(t, "spam:report_cd:"+strconv.FormatInt(reporterID, 10))
	f.report(reporterID, target)
	f.Settle(t)

	type state struct {
		Records     int
		Labels      [][]string
		Replies     []botReply
		OpenAICalls int
		JevCalls    int
	}
	labels := func() [][]string {
		out := [][]string{}
		for _, r := range f.allRecords(t) {
			out = append(out, f.record(t, r.ID).Labels)
		}
		return out
	}
	testutil.Eq(t, "after the repeated reports", state{
		Records: len(f.allRecords(t)), Labels: labels(), Replies: f.replies(),
		OpenAICalls: f.LLM.Count(openaiURL), JevCalls: f.LLM.Count(jevURL),
	}, state{
		Records: 1, Labels: [][]string{{"reported_spam", "llm-ham"}}, Replies: []botReply{{Text: hamReply, ReplyTo: first}},
		OpenAICalls: 1, JevCalls: 2,
	})

	e := testutil.Do[reportedEntry](t, f.Owner, http.MethodGet,
		f.path("kv", "entry")+"?name="+url.QueryEscape("spam:reported:"+strconv.Itoa(target.ID)), nil, http.StatusOK)
	// The entry is written with a 30-day expiry at the first report, moments ago.
	left := time.Until(*e.ExpiresAt)
	testutil.Eq(t, "reported entry", struct {
		Value      string
		Expires30d bool
	}{*e.Value, left > 30*24*time.Hour-time.Minute && left <= 30*24*time.Hour}, struct {
		Value      string
		Expires30d bool
	}{strconv.FormatInt(reporterID, 10), true})

	f.deleteKV(t, "spam:report_cd:"+strconv.FormatInt(reporterID, 10))
	control := f.report(reporterID, other)
	f.WaitRecords(t, f.Group.ID, 2, waitFor)
	f.Settle(t)
	testutil.Eq(t, "after the control report", state{
		Records: len(f.allRecords(t)), Labels: labels(), Replies: f.replies(),
		OpenAICalls: f.LLM.Count(openaiURL), JevCalls: f.LLM.Count(jevURL),
	}, state{
		Records: 2, Labels: [][]string{{"reported_spam", "llm-ham"}, {"reported_spam", "llm-ham"}},
		Replies:     []botReply{{Text: hamReply, ReplyTo: first}, {Text: hamReply, ReplyTo: control}},
		OpenAICalls: 2, JevCalls: 2,
	})
}
