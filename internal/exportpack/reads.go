package exportpack

import (
	"strconv"
	"strings"

	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

const (
	classKeep           = "keep"
	classText           = "text"
	classUserIDs        = "user_ids"
	classNames          = "names"
	classProfiles       = "profiles"
	classLinks          = "links"
	classContacts       = "contacts"
	classMessageID      = "message_id"
	classMessageLink    = "message_link"
	classInviteLinkName = "invite_link_name"
	classDecision       = "decision"
	classKV             = "kv"
)

var readFieldClass = map[string]map[string]string{
	nodes.TypeParticipant: {
		"id":               classUserIDs,
		"name":             classNames,
		"username":         classNames,
		"is_bot":           classKeep,
		"is_premium":       classKeep,
		"is_channel":       classKeep,
		"is_admin":         classKeep,
		"bio":              classProfiles,
		"personal_channel": classProfiles,
	},
	nodes.TypeMessage: {
		"id":                   classMessageID,
		"text":                 classText,
		"date":                 classKeep,
		"link":                 classMessageLink,
		"is_forward":           classKeep,
		"is_automatic_forward": classKeep,
		"is_edited":            classKeep,
		"has_media":            classKeep,
		"links":                classLinks,
		"mentions":             classContacts,
	},
	nodes.TypeMemberJoin: {
		"method":           classKeep,
		"invite_link_name": classInviteLinkName,
		"added_by_admin":   classKeep,
	},
	nodes.TypeJoinRequest: {
		"bio":              classProfiles,
		"invite_link_name": classInviteLinkName,
	},
}

// classifyRead finds how to redact the value a read path got, in the frame being copied. It also
// returns the evt property the value belongs to (input.<name> is followed back to the property the
// caller passed in), which names and IDs are aliased by. A path it cannot place is not classified,
// and its value is not exported.
func (r *row) classifyRead(path string) (string, string, bool) {
	if path == "" {
		return "", "", false
	}
	segs := strings.Split(path, ".")
	switch segs[0] {
	case nodes.RootRun:
		return classKeep, "", true
	case nodes.RootEvt:
		if len(segs) < 3 {
			return "", "", false
		}
		return r.classifyProp(segs[1], segs[2:])
	case nodes.RootInput:
		if len(segs) < 2 {
			return "", "", false
		}
		got, ok := r.inputs[segs[1]]
		switch {
		case !ok:
			return "", "", false
		case got.Snapshot != "":
			if len(segs) < 3 {
				return "", "", false
			}
			return r.classifyProp(got.Snapshot, segs[2:])
		case len(segs) == 2:
			return classText, "", true
		}
		return "", "", false
	}
	if r.graph == nil {
		return "", "", false
	}
	for _, n := range r.graph.Nodes {
		if n.Ref != segs[0] {
			continue
		}
		switch n.Kind {
		case nodes.KindDecision:
			return classDecision, "", true
		case nodes.KindKVRead, nodes.KindKVWrite:
			return classKV, "", true
		}
		return "", "", false
	}
	return "", "", false
}

func (r *row) classifyProp(prop string, fields []string) (string, string, bool) {
	typ := ""
	for _, v := range nodes.Events[r.event].Vars {
		if v.Name == prop {
			typ = v.Type
		}
	}
	class, ok := readFieldClass[typ][fields[0]]
	if !ok {
		return "", "", false
	}
	if len(fields) > 1 && (typ != nodes.TypeParticipant || fields[0] != "personal_channel") {
		return "", "", false
	}
	return class, prop, true
}

func (r *row) whoOf(v string) (ident, bool, bool) {
	snap := r.snap
	var p *material.Person
	switch v {
	case nodes.VarSender, nodes.VarReplySender:
		m := snap.Message
		if m != nil && v == nodes.VarReplySender {
			m = m.Reply
		}
		if m == nil {
			return ident{}, false, false
		}
		if c := m.SenderChat; c != nil {
			if r.isGroupChat(c.ID) {
				return ident{}, true, true
			}
			return chatIdent(*c), false, true
		}
		p = m.From
	case nodes.VarMember:
		if snap.Join != nil {
			p = &snap.Join.Member
		}
	case nodes.VarInviter:
		if snap.Join != nil {
			p = &snap.Join.Actor
		}
	case nodes.VarApplicant:
		if snap.JoinRequest != nil {
			p = &snap.JoinRequest.Applicant
		}
	}
	if p == nil {
		return ident{}, false, false
	}
	return personIdent(*p), false, true
}

func (r *row) varMessageID(v string) (int, bool) {
	m := r.snap.Message
	if v == nodes.VarReplyMessage && m != nil {
		m = m.Reply
	}
	if m == nil || (v != nodes.VarMessage && v != nodes.VarReplyMessage) {
		return 0, false
	}
	return m.ID, true
}

func (r *row) textValue(v any) any {
	switch x := v.(type) {
	case string:
		return r.text(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = r.textValue(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = r.textValue(e)
		}
		return out
	}
	return v
}

func (r *row) readValue(class, v string, val any) (any, bool) {
	s, isStr := val.(string)
	switch class {
	case classText, classDecision, classKV:
		return r.textValue(val), true
	case classProfiles:
		if r.on(optProfiles) {
			return nil, false
		}
		return r.textValue(val), true
	case classUserIDs:
		n, ok := val.(float64)
		if !ok || !r.on(optUserIDs) && !r.on(optGroup) {
			return val, true
		}
		who, isGroup, found := r.whoOf(v)
		switch {
		case isGroup || r.isGroupChat(int64(n)):
			return float64(r.groupID(int64(n))), true
		case !found:
			who = ident{}
		}
		who.id, who.hasID = int64(n), true
		return float64(r.idOf(who)), true
	case classNames:
		if !isStr {
			return val, true
		}
		who, isGroup, found := r.whoOf(v)
		switch {
		case isGroup:
			return r.groupName(s), true
		case !found:
			return r.text(s), true
		}
		return r.nameOf(who, s), true
	case classLinks:
		if list, ok := val.([]any); ok {
			out := make([]any, len(list))
			for i, e := range list {
				if es, ok := e.(string); ok {
					out[i] = r.link(es)
				} else {
					out[i] = e
				}
			}
			return out, true
		}
		if isStr {
			return r.link(s), true
		}
	case classContacts:
		list, ok := val.([]any)
		if !ok || !r.on(optContacts) {
			return r.textValue(val), true
		}
		out := make([]any, len(list))
		for i, e := range list {
			if u, ok := e.(string); ok && strings.HasPrefix(u, "@") {
				out[i] = "@" + r.mentionAlias(u[1:])
			} else {
				out[i] = r.textValue(e)
			}
		}
		return out, true
	case classMessageID:
		if n, ok := val.(float64); ok {
			return float64(r.messageID(int(n))), true
		}
	case classMessageLink:
		if !isStr || s == "" || !r.on(optGroup) {
			return val, true
		}
		if id, ok := r.varMessageID(v); ok {
			return "https://t.me/group_1/" + strconv.Itoa(r.messageID(id)), true
		}
		return r.text(s), true
	case classInviteLinkName:
		if isStr {
			return r.snapInviteName(s), true
		}
	}
	return val, true
}
