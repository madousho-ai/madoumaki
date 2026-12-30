package llmupstreams

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/store"
)

func TestAcceptPlatform(t *testing.T) {
	const upstreamID = 9
	cases := []struct {
		name       string
		preset     string
		node       string
		wantModel  string
		wantParams string
		wantErr    *RejectionError
	}{
		{
			name:       "1.0 in the node matches 1 in the preset and the preset params are used",
			preset:     `{"n":1}`,
			node:       `{"n":1.0}`,
			wantModel:  "gpt-x",
			wantParams: `{"n":1}`,
		},
		{
			name:    "integers beyond float64 precision are compared exactly",
			preset:  `{"n":9007199254740992}`,
			node:    `{"n":9007199254740993}`,
			wantErr: &RejectionError{Reason: "params_not_in_preset", Params: []string{"n"}},
		},
		{
			name:    "a parameter the preset does not have is rejected",
			preset:  `{"n":1}`,
			node:    `{"n":1,"temperature":0.2}`,
			wantErr: &RejectionError{Reason: "params_not_in_preset", Params: []string{"temperature"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			preset := &store.LLMUpstreamPreset{ID: 5, LLMUpstreamID: upstreamID, ModelID: "gpt-x", ExtraParams: c.preset}
			choice := ModelChoice{PresetID: 5, ExtraParams: json.RawMessage(c.node)}
			model, params, rej := Accept(store.LLMUpstreamKindPlatform, store.ProtocolOpenAI, choice, preset, upstreamID)
			if model != c.wantModel || string(params) != c.wantParams {
				t.Errorf("Accept = (%q, %s), want (%q, %s)", model, params, c.wantModel, c.wantParams)
			}
			if !reflect.DeepEqual(rej, c.wantErr) {
				t.Errorf("rejection = %+v, want %+v", rej, c.wantErr)
			}
		})
	}
}
