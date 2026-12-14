package index

import (
	"regexp"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
	tsjava "github.com/tree-sitter/tree-sitter-java/bindings/go"
)

// CodeImport is one import declaration of checked code: Text is what follows "import", without the semicolon
// ("static a.b.C.m", "a.b.*").
type CodeImport struct {
	Line int
	Text string
}

// CodeCall is a method call on a receiver or an object creation in checked code.
type CodeCall struct {
	Line int
	// New marks an object creation: Name is then the created type's simple name.
	New bool
	// Receiver is the receiver's source text; ReceiverType the declared simple type when the receiver is a variable
	// visible at the call ("" when declared without a written type), nil when it is not declared in the code.
	Receiver     string
	ReceiverType *string
	Name         string
	Argc         int
}

var (
	identRe    = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)
	genericsRe = regexp.MustCompile(`<.*`)
)

// JavaCodeFacts parses Java code for check_code: its imports in order, and its calls and object creations in the
// order of a stack walk that pops the last node and pushes its children in order (the Python era's order).
func JavaCodeFacts(code string) ([]CodeImport, []CodeCall, error) {
	t, err := parse(tsjava.Language(), []byte(code))
	if err != nil {
		return nil, nil, err
	}
	defer t.Close()
	var imports []CodeImport
	for _, n := range t.children(t.root()) {
		if t.kind(n) != "import_declaration" {
			continue
		}
		imp := strings.Trim(strings.TrimPrefix(normWS(t.text(n)), "import"), " ;")
		imports = append(imports, CodeImport{Line: startLine(n), Text: imp})
	}
	var calls []CodeCall
	stack := []*ts.Node{t.root()}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		stack = append(stack, t.children(n)...)
		switch t.kind(n) {
		case "method_invocation":
			obj := field(n, "object")
			if obj == nil {
				continue
			}
			c := CodeCall{Line: startLine(n), Receiver: t.text(obj), Name: t.text(field(n, "name")),
				Argc: len(t.namedChildren(field(n, "arguments")))}
			if identRe.MatchString(c.Receiver) {
				c.ReceiverType = t.varType(n, c.Receiver)
			}
			calls = append(calls, c)
		case "object_creation_expression":
			name := genericsRe.ReplaceAllString(t.text(field(n, "type")), "")
			calls = append(calls, CodeCall{Line: startLine(n), New: true, Name: name[strings.LastIndex(name, ".")+1:],
				Argc: len(t.namedChildren(field(n, "arguments")))})
		}
	}
	return imports, calls, nil
}

// typeName is the simple name of a written type, without type arguments; "" without a type.
func (t *tree) typeName(n *ts.Node) string {
	if n == nil {
		return ""
	}
	s := genericsRe.ReplaceAllString(normWS(t.text(n)), "")
	return s[strings.LastIndex(s, ".")+1:]
}

// varType is the simple type of the variable name as it is visible at node, following Java scoping: locals declared
// earlier in an enclosing block, for, try-with-resources and catch variables, parameters of the enclosing method or
// lambda, then fields of the enclosing classes. "" means declared without a written type (lambda parameter,
// multi-catch); nil means not declared in this code (an inherited field, say). Arrays come back as "T[]".
func (t *tree) varType(node *ts.Node, name string) *string {
	found := func(s string) *string { return &s }
	named := func(n *ts.Node) bool {
		nm := field(n, "name")
		return nm != nil && t.text(nm) == name
	}
	dims := func(n *ts.Node) string {
		if field(n, "dimensions") != nil {
			return "[]"
		}
		return ""
	}
	fromDecl := func(d *ts.Node) *string {
		for _, v := range t.namedChildren(d) {
			if t.kind(v) == "variable_declarator" && t.text(field(v, "name")) == name {
				return found(t.typeName(field(d, "type")) + dims(v))
			}
		}
		return nil
	}
	pos := node.StartByte()
	for n := node.Parent(); n != nil; n = n.Parent() {
		kids := t.namedChildren(n)
		kind := t.kind(n)
		if kind == "switch_block" { // a local of an earlier case group is still in scope
			flat := make([]*ts.Node, 0, 2*len(kids))
			for _, g := range kids {
				flat = append(flat, g)
				flat = append(flat, t.namedChildren(g)...)
			}
			kids = flat
		}
		for _, c := range kids {
			if ck := t.kind(c); ck == "field_declaration" || (ck == "local_variable_declaration" && c.StartByte() < pos) {
				if r := fromDecl(c); r != nil {
					return r
				}
			}
		}
		switch kind {
		case "method_declaration", "constructor_declaration", "compact_constructor_declaration", "lambda_expression",
			"record_declaration":
			ps := field(n, "parameters")
			if ps == nil {
				continue
			}
			if t.kind(ps) == "identifier" {
				if t.text(ps) == name {
					return found("")
				}
				continue
			}
			for _, p := range t.namedChildren(ps) {
				switch t.kind(p) {
				case "identifier":
					if t.text(p) == name {
						return found("")
					}
				case "formal_parameter":
					if named(p) {
						return found(t.typeName(field(p, "type")) + dims(p))
					}
				case "spread_parameter":
					var decl, typ *ts.Node
					for _, x := range t.namedChildren(p) {
						switch k := t.kind(x); {
						case k == "variable_declarator" && decl == nil:
							decl = x
						case k != "modifiers" && k != "variable_declarator" && typ == nil:
							typ = x
						}
					}
					if decl != nil && named(decl) {
						return found(t.typeName(typ) + "[]")
					}
				}
			}
		case "enhanced_for_statement":
			if named(n) {
				return found(t.typeName(field(n, "type")))
			}
		case "catch_clause":
			for _, p := range t.namedChildren(n) {
				if t.kind(p) != "catch_formal_parameter" || !named(p) {
					continue
				}
				for _, ct := range t.namedChildren(p) {
					if t.kind(ct) == "catch_type" {
						if ns := t.namedChildren(ct); len(ns) == 1 {
							return found(t.typeName(ct))
						}
						return found("")
					}
				}
				return found("")
			}
		case "try_with_resources_statement":
			if rs := field(n, "resources"); rs != nil {
				for _, r := range t.namedChildren(rs) {
					if t.kind(r) == "resource" && named(r) {
						return found(t.typeName(field(r, "type")))
					}
				}
			}
		}
	}
	return nil
}
