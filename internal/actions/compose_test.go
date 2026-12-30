package actions

import (
	"reflect"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/telegram"
)

func TestComposeGroupMessage(t *testing.T) {
	cases := []struct {
		name     string
		mentions []Mention
		body     string
		want     Composed
	}{
		{
			name:     "a mention without username is a text mention whose length counts UTF-16 units",
			mentions: []Mention{{TgID: 7, Name: "😀张三"}},
			body:     "的消息已删除",
			want: Composed{
				Text:     "😀张三 的消息已删除",
				Entities: []telegram.Entity{{Offset: 0, Length: 4, UserID: 7}},
			},
		},
		{
			name:     "the same username in different case is mentioned once",
			mentions: []Mention{{Username: "@zhang"}, {Username: "ZHANG"}},
			body:     "x",
			want:     Composed{Text: "@zhang x"},
		},
		{
			name: "an over-long body is cut to 4096 with an ellipsis",
			body: strings.Repeat("a", 4097),
			want: Composed{Text: strings.Repeat("a", 4095) + "…", Truncated: true},
		},
		{
			name: "truncation does not split a surrogate pair",
			body: strings.Repeat("😀", 2049),
			want: Composed{Text: strings.Repeat("😀", 2047) + "…", Truncated: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ComposeGroup(tc.mentions, tc.body)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ComposeGroup() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestComposeDM(t *testing.T) {
	cases := []struct {
		name  string
		parts DMParts
		want  Composed
	}{
		{
			name: "Chinese DM has header, body, link and merged count in that order",
			parts: DMParts{
				Lang: "zh", GroupTitle: "测试群", BlueprintName: "广告", Body: "可疑",
				AboutURL: "https://t.me/c/1/2", Merged: 2,
			},
			want: Composed{Text: "来自群「测试群」的蓝图「广告」\n\n可疑\n\nhttps://t.me/c/1/2\n另有 2 条"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ComposeDM(tc.parts)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ComposeDM() = %+v, want %+v", got, tc.want)
			}
		})
	}
}
