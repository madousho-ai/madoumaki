package llmclient

import (
	"reflect"
	"testing"
)

type usage struct{ In, Out, Cache *int64 }

func usageOf(d decoded) usage { return usage{d.in, d.out, d.cache} }

var yesNoQuestion = []Question{{ID: "ad", Type: TypeYesNo, Instructions: "Is it an ad?"}}

func TestOpenAIUsage(t *testing.T) {
	cases := []struct {
		name string
		body string
		want usage
	}{
		{
			name: "cached tokens are taken out of the input count",
			body: `{"model":"m","choices":[{"finish_reason":"stop","message":{"content":"{\"q1\":\"yes\"}"}}],` +
				`"usage":{"prompt_tokens":120,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":100}}}`,
			want: usage{In: new(int64(20)), Out: new(int64(5)), Cache: new(int64(100))},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, reason := openaiParse([]byte(c.body), yesNoQuestion, true)
			if reason != "" {
				t.Fatalf("reason = %q, want none", reason)
			}
			if got := usageOf(d); !reflect.DeepEqual(got, c.want) {
				t.Errorf("usage = in %v out %v cache %v, want in %v out %v cache %v",
					deref(got.In), deref(got.Out), deref(got.Cache), deref(c.want.In), deref(c.want.Out), deref(c.want.Cache))
			}
		})
	}
}

func TestAnthropicUsage(t *testing.T) {
	cases := []struct {
		name string
		body string
		want usage
	}{
		{
			// 按代码: cache writes are billed as input, so they are added to input; only reads count as cache.
			name: "cache writes count as input and cache reads as cache",
			body: `{"model":"m","stop_reason":"end_turn","content":[{"type":"text","text":"{\"q1\":\"no\"}"}],` +
				`"usage":{"input_tokens":10,"output_tokens":3,"cache_creation_input_tokens":30,"cache_read_input_tokens":7}}`,
			want: usage{In: new(int64(40)), Out: new(int64(3)), Cache: new(int64(7))},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, reason := anthropicParse([]byte(c.body), yesNoQuestion, true)
			if reason != "" {
				t.Fatalf("reason = %q, want none", reason)
			}
			if got := usageOf(d); !reflect.DeepEqual(got, c.want) {
				t.Errorf("usage = in %v out %v cache %v, want in %v out %v cache %v",
					deref(got.In), deref(got.Out), deref(got.Cache), deref(c.want.In), deref(c.want.Out), deref(c.want.Cache))
			}
		})
	}
}

func deref(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
