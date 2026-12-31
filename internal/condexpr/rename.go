package condexpr

import "fmt"

func RenameRef(src, from, to string, template bool) (string, error) {
	if !template {
		out, iss := renameExpr(src, from, to)
		if iss != nil {
			return "", fmt.Errorf("condexpr: %s at %d-%d", iss.Code, iss.From, iss.To)
		}
		return out, nil
	}
	parts, iss := splitTemplate(src)
	if iss != nil {
		is := tplIssue(src, 0, *iss)
		return "", fmt.Errorf("condexpr: %s at %d-%d", is.Code, is.From, is.To)
	}
	var b []rune
	for _, p := range parts {
		if !p.expr {
			b = append(b, []rune(p.lit)...)
			continue
		}
		out, iss := renameExpr(p.src, from, to)
		if iss != nil {
			is := tplIssue(src, p.off, *iss)
			return "", fmt.Errorf("condexpr: %s at %d-%d", is.Code, is.From, is.To)
		}
		b = append(b, '{', '{')
		b = append(b, []rune(out)...)
		b = append(b, '}', '}')
	}
	return string(b), nil
}

// Slices by rune index: occurrencesAt reports rune positions, not bytes or UTF-16 units.
func renameExpr(src, from, to string) (string, *Issue) {
	occ, iss := occurrencesAt(src)
	if iss != nil {
		return "", iss
	}
	rs := []rune(src)
	var out []rune
	last := 0
	for _, o := range occ {
		if o.Root != from {
			continue
		}
		out = append(out, rs[last:o.From]...)
		out = append(out, []rune(to)...)
		last = o.To
	}
	return string(append(out, rs[last:]...)), nil
}
