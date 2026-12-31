package nodes

import "strings"

const (
	RootEvt   = "evt"
	RootInput = "input"
	RootRun   = "run"
)

const (
	CodeRefType         = "ref_type"
	CodeRefUnknown      = "ref_unknown"
	CodeInputOutsideSub = "input_outside_sub"
	CodeRecordSubject   = "record_subject"
)

type PathInfo struct {
	Type     string
	Nullable bool
}

// ResolvePath reads a reference path, which is not a condition expression:
// only evt, evt.<property> and input.<plain input name> exist, so anything
// deeper or with spaces is unknown rather than a parse error.
func ResolvePath(ctx ParseContext, path string) (PathInfo, string) {
	root, rest, dotted := strings.Cut(path, ".")
	switch root {
	case RootEvt:
		ev, ok := Events[ctx.Event]
		if !ok || len(ev.Vars) == 0 {
			return PathInfo{}, CodeRefUnknown
		}
		if !dotted {
			return PathInfo{Type: ev.Vars[0].Type, Nullable: ev.Vars[0].Nullable}, ""
		}
		for _, v := range ev.Vars {
			if v.Name == rest {
				return PathInfo{Type: v.Type, Nullable: v.Nullable}, ""
			}
		}
	case RootInput:
		if !dotted || rest == "" || strings.Contains(rest, ".") {
			return PathInfo{}, CodeRefUnknown
		}
		if !ctx.InSub {
			return PathInfo{}, CodeInputOutsideSub
		}
		if in, ok := ctx.input(rest); ok {
			return PathInfo{Type: in.Type}, ""
		}
	}
	return PathInfo{}, CodeRefUnknown
}

func CheckPath(ctx ParseContext, path, want string) (PathInfo, string) {
	info, code := ResolvePath(ctx, path)
	if code != "" {
		return info, code
	}
	if !TypeAccepts(want, info.Type) {
		return info, CodeRefType
	}
	return info, ""
}
