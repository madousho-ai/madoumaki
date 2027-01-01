package intake

import (
	"testing"

	"github.com/madousho-ai/madoumaki/internal/material"
)

func TestEventID(t *testing.T) {
	chat := material.Chat{ID: -1001234567890, Type: "supergroup"}
	cases := []struct {
		name   string
		snap   material.Snapshot
		want   int64
		wantOK bool
	}{
		{"message is its message ID, not the sender's",
			material.Snapshot{Event: "message", Chat: chat, Message: &material.Message{ID: 777, From: &material.Person{ID: 500}}},
			777, true},
		{"member join is the joining member, not who added them",
			material.Snapshot{Event: "member_join", Chat: chat, Join: &material.Join{Member: material.Person{ID: 600}, Actor: material.Person{ID: 601}}},
			600, true},
		{"join request is the applicant",
			material.Snapshot{Event: "join_request", Chat: chat, JoinRequest: &material.JoinRequest{Applicant: material.Person{ID: 700}, Bio: "hi"}},
			700, true},
		{"empty snapshot", material.Snapshot{}, 0, false},
		{"message event without a message", material.Snapshot{Event: "message", Chat: chat}, 0, false},
		{"member join event without the join", material.Snapshot{Event: "member_join", Chat: chat}, 0, false},
		{"join request event without the request", material.Snapshot{Event: "join_request", Chat: chat}, 0, false},
		{"event kind and payload disagree",
			material.Snapshot{Event: "member_join", Chat: chat, Message: &material.Message{ID: 777}},
			0, false},
		{"unknown event kind",
			material.Snapshot{Event: "edited_message", Chat: chat, Message: &material.Message{ID: 777}},
			0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := EventID(c.snap)
			if got != c.want || ok != c.wantOK {
				t.Errorf("EventID = %d, %v; want %d, %v", got, ok, c.want, c.wantOK)
			}
		})
	}
}
