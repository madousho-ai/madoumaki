package material

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

const (
	SegText       = "text"
	SegMention    = "mention"
	SegLink       = "link"
	SegMedia      = "media"
	SegButtons    = "buttons"
	SegSource     = "source"
	SegEmojiPacks = "emoji_packs"
)

var SegmentTypes = []string{SegText, SegMention, SegLink, SegMedia, SegButtons, SegSource, SegEmojiPacks}

// FieldInfo describes one JSON field of the material. Type is string, number, bool, object, list or map;
// Of names the struct (or element kind) of an object, list or map.
type FieldInfo struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Of       string `json:"of,omitempty"`
	Nullable bool   `json:"nullable,omitempty"`
	Optional bool   `json:"optional,omitempty"`
}

type StructInfo struct {
	Name   string      `json:"name"`
	Fields []FieldInfo `json:"fields"`
}

var structNames = map[reflect.Type]string{
	reflect.TypeFor[senderMaterial]():      "participant",
	reflect.TypeFor[replyMaterial]():       "reply",
	reflect.TypeFor[Segment]():             "segment",
	reflect.TypeFor[ButtonRef]():           "button",
	reflect.TypeFor[MediaItem]():           "media",
	reflect.TypeFor[FrameRef]():            "frame",
	reflect.TypeFor[refProfileJSON]():      "profile",
	reflect.TypeFor[bioLinkJSON]():         "link",
	reflect.TypeFor[channelJSON]():         "channel",
	reflect.TypeFor[channelPostJSON]():     "channel_post",
	reflect.TypeFor[packJSON]():            "pack",
	reflect.TypeFor[joinMaterial]():        "join",
	reflect.TypeFor[addedBy]():             "added_by",
	reflect.TypeFor[joinRequestMaterial](): "join_request",
}

// json.RawMessage fields are filled from a struct the type does not show.
var rawFields = map[string]struct {
	info FieldInfo
	of   reflect.Type
}{
	"participant.personal_channel": {FieldInfo{Type: "object", Of: "channel", Nullable: true}, reflect.TypeFor[channelJSON]()},
	"segment.profile":              {FieldInfo{Type: "object", Of: "profile", Nullable: true}, reflect.TypeFor[refProfileJSON]()},
	"segment.profiles":             {FieldInfo{Type: "map", Of: "profile"}, reflect.TypeFor[refProfileJSON]()},
}

var scalarKinds = map[reflect.Kind]string{reflect.String: "string", reflect.Bool: "bool", reflect.Int: "number", reflect.Int64: "number"}

// BlockRoots: block → its top-level field in the material.
func BlockRoots() map[string]FieldInfo {
	return map[string]FieldInfo{
		BlockSender:      {Name: BlockSender, Type: "object", Of: "participant"},
		BlockReply:       {Name: BlockReply, Type: "object", Of: "reply", Nullable: true},
		BlockMessage:     {Name: BlockMessage, Type: "list", Of: "segment"},
		BlockMember:      {Name: BlockMember, Type: "object", Of: "participant"},
		BlockJoin:        {Name: BlockJoin, Type: "object", Of: "join"},
		BlockJoinRequest: {Name: BlockJoinRequest, Type: "object", Of: "join_request"},
	}
}

// Structs lists every object in the rendered material, read from the Go types Render marshals.
func Structs() []StructInfo {
	var out []StructInfo
	seen := map[string]bool{}
	queue := []reflect.Type{reflect.TypeFor[senderMaterial](), reflect.TypeFor[replyMaterial](), reflect.TypeFor[Segment](),
		reflect.TypeFor[joinMaterial](), reflect.TypeFor[joinRequestMaterial]()}
	for len(queue) > 0 {
		t := queue[0]
		queue = queue[1:]
		name := structName(t)
		if seen[name] {
			continue
		}
		seen[name] = true
		si := StructInfo{Name: name}
		for f := range t.Fields() {
			tag, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			fi, next := fieldInfo(name+"."+tag, f.Type)
			fi.Name, fi.Optional = tag, opts == "omitempty"
			if fi.Optional && f.Type.Kind() == reflect.Pointer {
				fi.Nullable = false
			}
			si.Fields = append(si.Fields, fi)
			queue = append(queue, next...)
		}
		out = append(out, si)
	}
	return out
}

func structName(t reflect.Type) string {
	n, ok := structNames[t]
	if !ok {
		panic(fmt.Sprintf("material: no reference name for %v", t))
	}
	return n
}

func fieldInfo(path string, t reflect.Type) (FieldInfo, []reflect.Type) {
	if t == reflect.TypeFor[json.RawMessage]() {
		r, ok := rawFields[path]
		if !ok {
			panic("material: no reference shape for raw field " + path)
		}
		return r.info, []reflect.Type{r.of}
	}
	if k, ok := scalarKinds[t.Kind()]; ok {
		return FieldInfo{Type: k}, nil
	}
	k := t.Kind()
	if k == reflect.Pointer {
		fi, next := fieldInfo(path, t.Elem())
		fi.Nullable = true
		return fi, next
	}
	if k == reflect.Struct {
		return FieldInfo{Type: "object", Of: structName(t)}, []reflect.Type{t}
	}
	if k == reflect.Slice || k == reflect.Map {
		kind := "list"
		if k == reflect.Map {
			kind = "map"
		}
		el := t.Elem()
		if el == reflect.TypeFor[json.RawMessage]() {
			return fieldInfo(path, el)
		}
		if el.Kind() == reflect.Pointer {
			el = el.Elem()
		}
		if el.Kind() == reflect.Struct {
			return FieldInfo{Type: kind, Of: structName(el)}, []reflect.Type{el}
		}
		inner, _ := fieldInfo(path, el)
		return FieldInfo{Type: kind, Of: inner.Type}, nil
	}
	panic(fmt.Sprintf("material: no reference shape for %s (%v)", path, t))
}
