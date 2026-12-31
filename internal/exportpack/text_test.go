package exportpack

import (
	"reflect"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/records"
)

func replacerRow(opts []string, chatTitle string, from material.Person, text string, ents []material.Entity) *row {
	l := newLinerWith(graphSource{})
	l.redaction = &opts
	l.group = groupInfo{ChatID: -1001234567890, Title: "测试群", Username: new("mygroup")}
	t := records.Trace{Snapshot: material.Snapshot{
		V: 1, Event: "message",
		Chat:    material.Chat{ID: -1001234567890, Type: "supergroup", Title: chatTitle, Username: new("mygroup")},
		Message: &material.Message{ID: 5, From: &from, Text: material.OptString(text), Entities: ents},
	}}
	return l.newRow(t, nil)
}

var alice = material.Person{ID: 42, Name: "Alice", Username: new("alice")}

func TestReplacerApply(t *testing.T) {
	cases := []struct {
		name     string
		opts     []string
		title    string
		from     material.Person
		text     string
		ents     []material.Entity
		want     string
		wantEnts []material.Entity
	}{
		{"names: a mention after an emoji is renamed and entities move in UTF-16 units",
			[]string{"names"}, "测试群", alice, "😀 @alice hi",
			[]material.Entity{{Type: "mention", Offset: 3, Length: 6}, {Type: "bold", Offset: 10, Length: 2}},
			"😀 @user_1 hi",
			[]material.Entity{{Type: "mention", Offset: 3, Length: 7}, {Type: "bold", Offset: 11, Length: 2}}},
		{"names and user_ids: whole words and whole numbers only, usernames ignore case",
			[]string{"names", "user_ids"}, "测试群", alice, "Alice 42 142 @ALICE @alice2 t.me/Alice", nil,
			"user_1 1 142 @user_1 @alice2 t.me/user_1", nil},
		{"group: title, message link chat id, username and full chat id",
			[]string{"group"}, "测试群", alice, "欢迎来测试群 https://t.me/c/1234567890/5 @mygroup -1001234567890", nil,
			"欢迎来group_1 https://t.me/c/1/5 @group_1 1", nil},
		{"contacts and links: tagged phone, email and url are numbered",
			[]string{"contacts", "links"}, "测试群", alice, "call +8613800138000 a@b.cc https://ex.com/p",
			[]material.Entity{{Type: "phone_number", Offset: 5, Length: 14}, {Type: "email", Offset: 20, Length: 6}, {Type: "url", Offset: 27, Length: 16}},
			"call phone_1 email_1 https://link.invalid/1",
			[]material.Entity{{Type: "phone_number", Offset: 5, Length: 7}, {Type: "email", Offset: 13, Length: 7}, {Type: "url", Offset: 21, Length: 22}}},
		{"an entity cut through by a replacement is dropped",
			[]string{"names"}, "测试群", alice, "x @alice y",
			[]material.Entity{{Type: "bold", Offset: 0, Length: 4}, {Type: "italic", Offset: 9, Length: 1}},
			"x @user_1 y",
			[]material.Entity{{Type: "italic", Offset: 10, Length: 1}}},
		{"nothing to replace keeps text and entities",
			[]string{"names"}, "测试群", alice, "😀 hi",
			[]material.Entity{{Type: "bold", Offset: 3, Length: 2}},
			"😀 hi",
			[]material.Entity{{Type: "bold", Offset: 3, Length: 2}}},
		{"no option chosen replaces nothing",
			[]string{}, "测试群", alice, "Alice 42 @alice 测试群", nil,
			"Alice 42 @alice 测试群", nil},
		{"user_ids alone replaces the id but not the name",
			[]string{"user_ids"}, "测试群", alice, "Alice 42 @alice", nil,
			"Alice 1 @alice", nil},
		{"names alone replaces the name but not the id",
			[]string{"names"}, "测试群", alice, "Alice 42 @alice", nil,
			"user_1 42 @user_1", nil},
		{"t.me keeps the casing it was written in",
			[]string{"names"}, "测试群", alice, "T.me/ALICE", nil,
			"T.me/user_1", nil},
		{"a one-character name is not replaced in text",
			[]string{"names"}, "测试群", material.Person{ID: 43, Name: "A"}, "A 说 Alice", nil,
			"A 说 Alice", nil},
		{"the longer of two overlapping titles is replaced whole",
			[]string{"group"}, "测试群2", alice, "欢迎来测试群2", nil,
			"欢迎来group_1", nil},
		{"contacts alone leaves links alone",
			[]string{"contacts"}, "测试群", alice, "call +8613800138000 a@b.cc https://ex.com/p",
			[]material.Entity{{Type: "phone_number", Offset: 5, Length: 14}, {Type: "email", Offset: 20, Length: 6}, {Type: "url", Offset: 27, Length: 16}},
			"call phone_1 email_1 https://ex.com/p",
			[]material.Entity{{Type: "phone_number", Offset: 5, Length: 7}, {Type: "email", Offset: 13, Length: 7}, {Type: "url", Offset: 21, Length: 16}}},
		{"links alone leaves phone and email alone",
			[]string{"links"}, "测试群", alice, "call +8613800138000 a@b.cc https://ex.com/p",
			[]material.Entity{{Type: "phone_number", Offset: 5, Length: 14}, {Type: "email", Offset: 20, Length: 6}, {Type: "url", Offset: 27, Length: 16}},
			"call +8613800138000 a@b.cc https://link.invalid/1",
			[]material.Entity{{Type: "phone_number", Offset: 5, Length: 14}, {Type: "email", Offset: 20, Length: 6}, {Type: "url", Offset: 27, Length: 22}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := replacerRow(c.opts, c.title, c.from, c.text, c.ents)
			got, gotEnts := r.rep.apply(c.text, c.ents)
			if got != c.want {
				t.Fatalf("text = %q, want %q", got, c.want)
			}
			if !reflect.DeepEqual(gotEnts, c.wantEnts) {
				t.Fatalf("entities = %+v, want %+v", gotEnts, c.wantEnts)
			}
		})
	}
}

func TestReasonCode(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"a dotted code is kept", "upstream.timeout", "upstream.timeout"},
		{"digits, underscore and hyphen are kept", "http_429-retry", "http_429-retry"},
		{"empty is kept", "", ""},
		{"a raw error with spaces and a colon is other", "dial tcp: refused", "other"},
		{"upper case is other", "Timeout", "other"},
		{"64 characters is kept", strings.Repeat("a", 64), "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{"65 characters is other", strings.Repeat("a", 65), "other"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := reasonCode(c.in); got != c.want {
				t.Fatalf("reasonCode(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
