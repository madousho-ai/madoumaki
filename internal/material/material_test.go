package material

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestMessageLink(t *testing.T) {
	username := "abc"
	cases := []struct {
		name string
		chat Chat
		id   int
		want string
	}{
		{
			name: "a public group links by username",
			chat: Chat{ID: -1001234567890, Type: "supergroup", Username: &username},
			id:   42,
			want: "https://t.me/abc/42",
		},
		{
			name: "a private supergroup links through /c/ without the -100 prefix",
			chat: Chat{ID: -1001234567890, Type: "supergroup"},
			id:   42,
			want: "https://t.me/c/1234567890/42",
		},
		{
			name: "a basic group has no message links",
			chat: Chat{ID: -5001, Type: "group"},
			id:   42,
			want: "",
		},
		{
			name: "a basic group id that happens to start with -100 still has no link",
			chat: Chat{ID: -1005001, Type: "group"},
			id:   42,
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MessageLink(tc.chat, tc.id); got != tc.want {
				t.Errorf("MessageLink(%+v, %d) = %q, want %q", tc.chat, tc.id, got, tc.want)
			}
		})
	}
}

func TestJoinMethod(t *testing.T) {
	member := Person{ID: 5, Name: "member"}
	admin := Person{ID: 9, Name: "admin"}
	cases := []struct {
		name string
		join Join
		want string
	}{
		{
			name: "an approved request wins even though an admin acted and an invite link is set",
			join: Join{Member: member, Actor: admin, InviteLink: &InviteLink{Name: "promo", Creator: admin}, ViaJoinRequest: true},
			want: JoinByRequest,
		},
		{
			name: "a chat folder link alone counts as an invite link",
			join: Join{Member: member, Actor: member, ViaChatFolderInviteLink: true},
			want: JoinByInviteLink,
		},
		{
			name: "someone else acting means the member was added",
			join: Join{Member: member, Actor: admin},
			want: JoinByAdded,
		},
		{
			name: "the member acting alone joined by themselves",
			join: Join{Member: member, Actor: member},
			want: JoinBySelf,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := JoinMethod(tc.join); got != tc.want {
				t.Errorf("JoinMethod() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEntityMentions(t *testing.T) {
	cases := []struct {
		name     string
		text     string
		entities []Entity
		want     []string
	}{
		{
			name:     "offsets are UTF-16 so the emoji counts as two units",
			text:     "😀 @abc",
			entities: []Entity{{Type: "mention", Offset: 3, Length: 4}},
			want:     []string{"@abc"},
		},
		{
			name:     "an offset inside a surrogate pair is dropped",
			text:     "😀 @abc",
			entities: []Entity{{Type: "mention", Offset: 1, Length: 4}},
			want:     []string{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EntityMentions(tc.text, tc.entities); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("EntityMentions(%q) = %#v, want %#v", tc.text, got, tc.want)
			}
		})
	}
}

// EntityLinks has no row in the overhaul list; these values are read from the code (按代码).
func TestEntityLinks(t *testing.T) {
	button := "https://b.example/btn"
	cases := []struct {
		name     string
		text     string
		entities []Entity
		buttons  [][]Button
		want     []string
	}{
		{
			name: "url entities, text links and then button urls, in that order",
			text: "😀 t.me/x see",
			entities: []Entity{
				{Type: "url", Offset: 3, Length: 6},
				{Type: "text_link", Offset: 10, Length: 3, URL: "https://a.example/"},
				{Type: "mention", Offset: 3, Length: 6},
			},
			buttons: [][]Button{{{Text: "go", URL: &button}, {Text: "cb"}}},
			want:    []string{"t.me/x", "https://a.example/", "https://b.example/btn"},
		},
		{
			name:     "no links gives an empty list, not nil",
			text:     "plain",
			entities: nil,
			want:     []string{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EntityLinks(tc.text, tc.entities, tc.buttons); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("EntityLinks(%q) = %#v, want %#v", tc.text, got, tc.want)
			}
		})
	}
}

func TestScanReferences(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []Target
	}{
		{
			name: "plain @mention and t.me invite inside Chinese text",
			text: "找我 @x 或者 t.me/+y",
			want: []Target{
				{Key: "username:x", Text: "@x", Layer: 1},
				{Key: "invite:y", Text: "t.me/+y", Layer: 1},
			},
		},
		{
			name: "a fullwidth at sign is folded and the username lowercased",
			text: "加 ＠Spam_Ch 了解",
			want: []Target{{Key: "username:spam_ch", Text: "@Spam_Ch", Layer: 1}},
		},
		{
			name: "tg://resolve is a username reference",
			text: "tg://resolve?domain=FooBar",
			want: []Target{{Key: "username:foobar", Text: "tg://resolve?domain=FooBar", Layer: 1}},
		},
		{
			name: "private message links, emails and sticker links are not references",
			text: "t.me/c/1 a@bcd.com t.me/addstickers/p",
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ScanReferences(tc.text); !slices.Equal(got, tc.want) {
				t.Errorf("ScanReferences(%q) = %+v, want %+v", tc.text, got, tc.want)
			}
		})
	}
}

func TestImageKey(t *testing.T) {
	cases := []struct {
		name   string
		id     string
		kind   string
		want   string
		wantOK bool
	}{
		{name: "first GIF frame gets a -first suffix", id: "abc", kind: KindGIFFirst, want: "abc-first", wantOK: true},
		{name: "last GIF frame gets a -last suffix", id: "abc", kind: KindGIFLast, want: "abc-last", wantOK: true},
		{name: "a photo keeps the file unique id", id: "abc", kind: KindPhoto, want: "abc", wantOK: true},
		{name: "a path-like id is refused", id: "../x", kind: KindPhoto, want: "", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ImageKey(tc.id, tc.kind)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("ImageKey(%q, %q) = (%q, %v), want (%q, %v)", tc.id, tc.kind, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestValidImageKeyGuardsPathTraversal(t *testing.T) {
	cases := []struct {
		name string
		key  string
		want bool
	}{
		{name: "70 characters is the limit", key: strings.Repeat("a", 70), want: true},
		{name: "71 characters is too long", key: strings.Repeat("a", 71), want: false},
		{name: "empty is refused", key: "", want: false},
		{name: "a dot is refused", key: "a.b", want: false},
		{name: "a slash is refused", key: "a/b", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidImageKey(tc.key); got != tc.want {
				t.Errorf("ValidImageKey(%q) = %v, want %v", tc.key, got, tc.want)
			}
		})
	}
}
