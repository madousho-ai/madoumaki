package condexpr

import (
	"slices"

	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/builtin"
	"github.com/expr-lang/expr/parser"
)

var fixedRoots = []string{"evt", "input", "run"}

func Reserved(name string) bool {
	if slices.Contains(fixedRoots, name) {
		return true
	}
	tree, err := parser.Parse(name)
	if err != nil {
		return true
	}
	id, ok := tree.Node.(*ast.IdentifierNode)
	if !ok || id.Value != name {
		return true
	}
	_, isBuiltin := builtin.Index[name]
	return isBuiltin
}
