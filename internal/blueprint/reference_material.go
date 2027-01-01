package blueprint

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"time"

	"github.com/madousho-ai/madoumaki/internal/llmclient"
	"github.com/madousho-ai/madoumaki/internal/material"
)

type RefMaterial struct {
	Blocks       map[string]material.FieldInfo `json:"blocks"`
	Structs      []material.StructInfo         `json:"structs"`
	SegmentTypes []string                      `json:"segment_types"`
	Example      RefMaterialExample            `json:"example"`
}

type RefMaterialExample struct {
	Blocks   []string        `json:"blocks"`
	Material json.RawMessage `json:"material"`
	Images   []string        `json:"images"`
	Requests []RefLLMRequest `json:"requests"`
}

type RefLLMRequest struct {
	Protocol   string            `json:"protocol"`
	Structured bool              `json:"structured"`
	Path       string            `json:"path"`
	Header     map[string]string `json:"header,omitempty"`
	Body       json.RawMessage   `json:"body"`
}

func materialReference() RefMaterial {
	return RefMaterial{Blocks: material.BlockRoots(), Structs: material.Structs(), SegmentTypes: material.SegmentTypes, Example: materialExample()}
}

func materialExample() RefMaterialExample {
	str := func(s string) *string { return &s }
	text := "接插画约稿，头像、立绘都能画，私聊 @example_bot"
	snap := material.Snapshot{
		V: material.SchemaVersion, Event: material.EventMessage,
		Chat: material.Chat{ID: -10001, Type: "supergroup", Title: "示例群"},
		Message: &material.Message{
			ID:            1,
			From:          &material.Person{ID: 10001, Name: "示例用户", Username: str("example_user")},
			Text:          material.OptString(text),
			ForwardOrigin: &material.Origin{Type: "channel", Name: "示例画室", Username: str("example_channel")},
			Buttons:       [][]material.Button{{{Text: "看看作品", URL: str("https://t.me/example_channel")}}},
		},
	}
	bio := "示例画室的画师，接约稿 @example_channel"
	channel := &material.RefProfile{Kind: "channel", Name: "示例画室", About: "这是一个虚构的示例频道", Audience: "100 subscribers"}
	refs := map[string]*material.RefProfile{
		"username:example_bot":     {Kind: "bot", Name: "示例 Bot", About: "这是一个虚构的示例 Bot"},
		"username:example_channel": channel,
		"username:example_user":    {Kind: "user", Name: "示例用户", About: bio},
	}
	const avatar = "img_0a1b2c3d"
	extra := material.Extra{
		SenderProfile: &material.Profile{Bio: &bio},
		References:    refs,
		BioLinks:      map[string][]material.BioLink{material.BlockSender: {{Text: "@example_channel", Profile: channel}}},
		Channel: map[string]*material.ChannelMaterial{material.BlockSender: {
			Title: "示例画室", Username: "example_channel", Subscribers: 100, Description: "这是一个虚构的示例频道",
			LatestPost: &material.ChannelPost{Date: time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC), Text: "这个月的约稿还有 3 个空位，私聊 @example_bot"},
		}},
		Images: map[string]material.ImageRefs{material.ImageSenderAvatar: {Image: avatar}},
	}
	blocks := []string{material.BlockSender, material.BlockReply, material.BlockMessage}
	mat, err := material.Render(snap, blocks, extra)
	if err != nil {
		panic(err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		panic(err)
	}
	req := llmclient.DecisionRequest{
		Content: mat,
		Images:  []llmclient.Image{{Ref: avatar, PNG: pngBuf.Bytes()}},
		Questions: []llmclient.Question{
			{ID: "promo", Type: llmclient.TypeYesNo, Instructions: "只看 `sender`：资料是否在招揽生意？",
				Yes: "`bio`、`links` 或 `personal_channel` 在介绍自己接的单、作品或价格", No: "只是普通的自我介绍或签名"},
			{ID: "topic", Type: llmclient.TypeChoice, Instructions: "只看 `message`：这条消息在卖什么？",
				Options: []llmclient.Option{{Name: "art", Description: "画稿、约稿"}, {Name: "goods", Description: "实物商品"}, {Name: "none", Description: "没有在卖东西"}}},
		},
	}
	out := RefMaterialExample{Blocks: blocks, Material: mat, Images: []string{avatar}}
	for _, p := range []struct {
		protocol, model string
		structured      bool
	}{{llmclient.ProtocolJev, "Sors-2B", false}, {llmclient.ProtocolOpenAI, "your-model", true}} {
		r := req
		r.ModelID = p.model
		path, header, body, err := llmclient.Request(p.protocol, r, p.structured)
		if err != nil {
			panic(err)
		}
		rr := RefLLMRequest{Protocol: p.protocol, Structured: p.structured, Path: path, Body: body}
		for k, v := range header {
			if rr.Header == nil {
				rr.Header = map[string]string{}
			}
			rr.Header[k] = v[0]
		}
		out.Requests = append(out.Requests, rr)
	}
	return out
}
