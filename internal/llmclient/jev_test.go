package llmclient

import (
	"reflect"
	"testing"
)

func TestJevParse(t *testing.T) {
	choice := []Question{{ID: "kind", Type: TypeChoice, Instructions: "What is it?", Options: []Option{{Name: "spam"}, {Name: "ok"}}}}
	cases := []struct {
		name       string
		qs         []Question
		body       string
		want       map[string]Answer
		wantReason string
	}{
		{
			name: "noul 0.5 is yes",
			qs:   yesNoQuestion,
			body: `{"answers":{"q1":{"type":"noul","noul":0.5}}}`,
			want: map[string]Answer{"ad": {Yes: true, Probability: new(0.5)}},
		},
		{
			name: "noul 0.49 is no",
			qs:   yesNoQuestion,
			body: `{"answers":{"q1":{"type":"noul","noul":0.49}}}`,
			want: map[string]Answer{"ad": {Yes: false, Probability: new(0.49)}},
		},
		{
			name:       "noul above 1 is a bad answer",
			qs:         yesNoQuestion,
			body:       `{"answers":{"q1":{"type":"noul","noul":1.2}}}`,
			wantReason: "bad_answers",
		},
		{
			name:       "choice outside the option names is a bad answer",
			qs:         choice,
			body:       `{"answers":{"q1":{"type":"choice","choice":"other","confidence":0.9,"probabilities":{"spam":0.1}}}}`,
			wantReason: "bad_answers",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, reason := jevParse([]byte(c.body), c.qs)
			if reason != c.wantReason {
				t.Errorf("reason = %q, want %q", reason, c.wantReason)
			}
			if !reflect.DeepEqual(d.answers, c.want) {
				t.Errorf("answers = %+v, want %+v", d.answers, c.want)
			}
		})
	}
}
