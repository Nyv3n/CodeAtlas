package index

import (
	"regexp"
	"slices"
	"sort"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
	tsjava "github.com/tree-sitter/tree-sitter-java/bindings/go"
)

// javaExtractor extracts Java facts with the tree-sitter Java grammar.
type javaExtractor struct{}

var javaTypeDecls = map[string]string{
	"class_declaration":           "class",
	"interface_declaration":       "interface",
	"enum_declaration":            "enum",
	"record_declaration":          "record",
	"annotation_type_declaration": "annotation",
}

var (
	reJavadocLine  = regexp.MustCompile(`^\s*\*\s?`)
	reJavadocLink  = regexp.MustCompile(`\{@(?:link|linkplain|code)\s+([^}]*)\}`)
	reTag          = regexp.MustCompile(`<[^>]+>`)
	reGenericArgs  = regexp.MustCompile(`<.*>`)
	reDeprecatedAt = regexp.MustCompile(`@Deprecated\S*\s*//\s*(.+)`)
	reDeprecatedJD = regexp.MustCompile(`@deprecated\s+(.+)`)
	reJavaTypeDecl = regexp.MustCompile(`\b(class|interface|enum|record)\s+\w+`)
)

func (javaExtractor) Language() string     { return "java" }
func (javaExtractor) Extensions() []string { return []string{".java"} }
func (javaExtractor) DocComment() string   { return "Javadoc" }
func (javaExtractor) DocExample() string {
	return `/** Formats ticks as mm:ss. {@code formatTicks(1200) -> "01:00"} */`
}
func (javaExtractor) Checks() bool       { return true }
func (javaExtractor) SkipDirs() []string { return nil }

func cleanJavadoc(raw string) string {
	raw = strip(raw)
	if !strings.HasPrefix(raw, "/**") {
		return ""
	}
	body := raw[3:]
	if strings.HasSuffix(raw, "*/") {
		body = raw[3:max(3, len(raw)-2)] // "/**/" has an empty body, as Python's slice gives it
	}
	lines := SplitLines(body)
	for i, ln := range lines {
		lines[i] = rstrip(reJavadocLine.ReplaceAllString(ln, ""))
	}
	text := strip(strings.Join(lines, "\n"))
	text = reJavadocLink.ReplaceAllString(text, "$1")
	text = reTag.ReplaceAllString(text, "")
	return strip(text)
}

type javaFile struct {
	*tree
	rel     string
	pkg     string
	lines   []string
	symbols []Symbol
	calls   []CallSite
}

func (f *javaFile) javadocFor(n *ts.Node) string {
	prev := n.PrevSibling()
	for prev != nil && prev.Kind() == "line_comment" {
		prev = prev.PrevSibling()
	}
	if prev != nil && prev.Kind() == "block_comment" {
		return cleanJavadoc(f.text(prev))
	}
	return ""
}

func (f *javaFile) modifiers(n *ts.Node) (mods, annos []string) {
	mods, annos = []string{}, []string{}
	for _, ch := range children(n) {
		if ch.Kind() != "modifiers" {
			continue
		}
		for _, m := range children(ch) {
			switch m.Kind() {
			case "marker_annotation", "annotation":
				annos = append(annos, f.text(m))
			case "line_comment", "block_comment":
			default:
				mods = append(mods, f.text(m))
			}
		}
	}
	return mods, annos
}

func (f *javaFile) params(n *ts.Node) []Param {
	out := []Param{}
	plist := field(n, "parameters")
	if plist == nil {
		return out
	}
	for _, p := range namedChildren(plist) {
		switch p.Kind() {
		case "formal_parameter":
			t, nm, dims := field(p, "type"), field(p, "name"), field(p, "dimensions")
			name := "?"
			if nm != nil {
				name = f.text(nm)
			}
			out = append(out, Param{Type: normWS(f.text(t)) + f.text(dims), Name: name})
		case "spread_parameter":
			var t, d *ts.Node
			for _, c := range namedChildren(p) {
				if t == nil && c.Kind() != "modifiers" && c.Kind() != "variable_declarator" {
					t = c
				}
				if d == nil && c.Kind() == "variable_declarator" {
					d = c
				}
			}
			typ, name := "?", "?"
			if t != nil {
				typ = normWS(f.text(t))
			}
			if nm := field(d, "name"); nm != nil {
				name = f.text(nm)
			}
			out = append(out, Param{Type: typ, Name: name, Varargs: true})
		}
	}
	return out
}

// statementSnippet is the source lines of the statement around n (at most seven).
func (f *javaFile) statementSnippet(n *ts.Node) string {
	for n.Parent() != nil && !strings.HasSuffix(n.Kind(), "statement") &&
		n.Kind() != "local_variable_declaration" && n.Kind() != "field_declaration" {
		n = n.Parent()
	}
	a := int(n.StartPosition().Row)
	b := min(int(n.EndPosition().Row), a+6)
	return strip(strings.Join(sliceLines(f.lines, a, b+1), "\n"))
}

// sliceLines is Python's lines[a:b].
func sliceLines(lines []string, a, b int) []string {
	a, b = min(a, len(lines)), min(b, len(lines))
	if a >= b {
		return nil
	}
	return lines[a:b]
}

// collectCalls finds calls depth-first in the order the Python stack walk visits them.
func collectCalls(body *ts.Node, kinds ...string) []*ts.Node {
	var found []*ts.Node
	stack := []*ts.Node{body}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if slices.Contains(kinds, n.Kind()) {
			found = append(found, n)
		}
		stack = append(stack, children(n)...)
	}
	return found
}

func (f *javaFile) addCalls(body *ts.Node, enclosing string) {
	for _, c := range collectCalls(body, "method_invocation", "object_creation_expression", "method_reference") {
		var receiver, name string
		var args *ts.Node
		switch c.Kind() {
		case "method_invocation":
			obj := field(c, "object")
			args = field(c, "arguments")
			name = f.text(field(c, "name"))
			if obj != nil {
				receiver = normWS(f.text(obj))
			}
		case "object_creation_expression":
			args = field(c, "arguments")
			name = "<init>"
			receiver = reGenericArgs.ReplaceAllString(normWS(f.text(field(c, "type"))), "")
		default: // method_reference  Foo::bar
			parts := strings.Split(f.text(c), "::")
			receiver, name = normWS(parts[0]), strip(parts[len(parts)-1])
		}
		argc := -1
		if args != nil {
			argc = int(args.NamedChildCount())
		}
		f.calls = append(f.calls, CallSite{Receiver: receiver, Name: name, Argc: argc, File: f.rel,
			Line: startLine(c), Package: f.pkg, Enclosing: enclosing, Snippet: f.statementSnippet(c)})
	}
}

// callNames are the distinct names called from bodies whose enclosing fqn is fqn, sorted.
func callNames(calls []CallSite, fqn string) []string {
	set := map[string]bool{}
	for _, c := range calls {
		if c.Enclosing == fqn && c.Name != "<init>" {
			set[c.Name] = true
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (f *javaFile) walkType(node *ts.Node, owner string) {
	kind := javaTypeDecls[node.Kind()]
	name := f.text(field(node, "name"))
	mods, annos := f.modifiers(node)
	ext := []string{}
	for _, fld := range []string{"superclass", "interfaces"} {
		if x := field(node, fld); x != nil {
			ext = append(ext, normWS(f.text(x)))
		}
	}
	for _, x := range children(node) {
		if x.Kind() == "extends_interfaces" {
			ext = append(ext, normWS(f.text(x)))
		}
	}
	sym := Symbol{Kind: kind, Package: f.pkg, Owner: owner, Name: name, Modifiers: mods, File: f.rel,
		LineStart: startLine(node), LineEnd: endLine(node), Javadoc: f.javadocFor(node), Annotations: annos,
		TypeParams: f.text(field(node, "type_parameters")), Extends: ext, Style: "java"}
	f.symbols = append(f.symbols, sym)
	typePath, typeFQN := sym.TypePath(), sym.FQN()
	body := field(node, "body")
	if body == nil {
		return
	}
	members := namedChildren(body)
	// enum constants live directly in enum_body; class body declarations are nested one level
	for _, m := range slices.Clone(members) {
		if m.Kind() == "enum_body_declarations" {
			members = append(members, namedChildren(m)...)
		}
	}
	isInterface := node.Kind() == "interface_declaration"
	for _, m := range members {
		switch m.Kind() {
		case "class_declaration", "interface_declaration", "enum_declaration", "record_declaration",
			"annotation_type_declaration":
			f.walkType(m, typePath)
		case "method_declaration", "constructor_declaration", "compact_constructor_declaration":
			mmods, mannos := f.modifiers(m)
			if isInterface && !slices.Contains(mmods, "private") && !slices.Contains(mmods, "public") {
				mmods = append([]string{"public"}, mmods...)
				if field(m, "body") == nil && !slices.Contains(mmods, "abstract") {
					mmods = append(mmods, "abstract")
				}
			}
			isCtor := m.Kind() != "method_declaration"
			nm, ret, kindName := name, "", "constructor"
			if !isCtor {
				nm, kindName = f.text(field(m, "name")), "method"
				ret = normWS(f.text(field(m, "type"))) + f.text(field(m, "dimensions"))
			}
			throws := []string{}
			for _, x := range children(m) {
				if x.Kind() == "throws" {
					throws = []string{}
					for _, t := range namedChildren(x) {
						throws = append(throws, normWS(f.text(t)))
					}
				}
			}
			s := Symbol{Kind: kindName, Package: f.pkg, Owner: typePath, Name: nm, Modifiers: mmods, File: f.rel,
				LineStart: startLine(m), LineEnd: endLine(m), Javadoc: f.javadocFor(m), Annotations: mannos,
				TypeParams: f.text(field(m, "type_parameters")), ReturnType: ret, Params: f.params(m),
				Throws: throws, Source: headChars(f.text(m), MaxSource), Style: "java"}
			if mbody := field(m, "body"); mbody != nil {
				f.addCalls(mbody, s.FQN())
				s.Calls = callNames(f.calls, s.FQN())
			}
			f.symbols = append(f.symbols, s)
		case "annotation_type_element_declaration":
			// annotation member, e.g.  String path();  /  LoadOrder loadOrder() default LoadOrder.NORMAL;
			s := Symbol{Kind: "method", Package: f.pkg, Owner: typePath, Name: f.text(field(m, "name")),
				Modifiers: []string{"public"}, File: f.rel, LineStart: startLine(m), LineEnd: endLine(m),
				Javadoc: f.javadocFor(m), ReturnType: normWS(f.text(field(m, "type"))), Source: f.text(m),
				Style: "java"}
			if dv := field(m, "value"); dv == nil {
				s.Annotations = []string{"required"}
			} else {
				s.Annotations = []string{"default " + normWS(f.text(dv))}
			}
			f.symbols = append(f.symbols, s)
		case "field_declaration", "constant_declaration":
			fmods, fannos := f.modifiers(m)
			if isInterface {
				fmods = dedupe(append([]string{"public", "static", "final"}, fmods...))
			}
			ftype := normWS(f.text(field(m, "type")))
			for _, d := range namedChildren(m) {
				if d.Kind() != "variable_declarator" {
					continue
				}
				fn := f.text(field(d, "name"))
				f.symbols = append(f.symbols, Symbol{Kind: "field", Package: f.pkg, Owner: typePath, Name: fn,
					Modifiers: slices.Clone(fmods), File: f.rel, LineStart: startLine(m), LineEnd: endLine(m),
					Javadoc: f.javadocFor(m), Annotations: slices.Clone(fannos), ReturnType: ftype,
					Source: headChars(f.text(m), 600), Style: "java"})
				if val := field(d, "value"); val != nil {
					f.addCalls(val, typeFQN+"#"+fn)
				}
			}
		case "enum_constant":
			f.symbols = append(f.symbols, Symbol{Kind: "field", Package: f.pkg, Owner: typePath,
				Name: f.text(field(m, "name")), Modifiers: []string{"public", "static", "final"}, File: f.rel,
				LineStart: startLine(m), LineEnd: endLine(m), Javadoc: f.javadocFor(m), ReturnType: name,
				Source: headChars(f.text(m), 600), Style: "java"})
		case "static_initializer", "block":
			f.addCalls(m, typeFQN)
		}
	}
}

// dedupe keeps the first of each value, in order.
func dedupe(values []string) []string {
	out := []string{}
	for _, v := range values {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (javaExtractor) Parse(src []byte, rel string) (FileFacts, error) {
	src = []byte(strings.ReplaceAll(string(src), "\r\n", "\n")) // line endings must not create new versions
	t, err := parse(tsjava.Language(), src)
	if err != nil {
		return FileFacts{}, err
	}
	defer t.Close()
	f := &javaFile{tree: t, rel: rel, lines: SplitLines(decode(src))}
	imports := []string{}
	roots := children(t.root())
	for _, ch := range roots {
		switch ch.Kind() {
		case "package_declaration":
			f.pkg = strings.Trim(strings.TrimPrefix(normWS(f.text(ch)), "package"), " ;")
		case "import_declaration":
			imports = append(imports, strings.Trim(strings.TrimPrefix(normWS(f.text(ch)), "import"), " ;"))
		}
	}
	for _, ch := range roots {
		if _, ok := javaTypeDecls[ch.Kind()]; ok {
			f.walkType(ch, "")
		}
	}
	return FileFacts{Path: rel, Package: f.pkg, Imports: imports, Symbols: f.symbols, Calls: f.calls}, nil
}

func (javaExtractor) Deprecation(s *Symbol, lines []string) (string, bool) {
	marked := strings.Contains(s.Javadoc, "@deprecated")
	for _, a := range s.Annotations {
		marked = marked || strings.HasPrefix(a, "@Deprecated")
	}
	if !marked {
		return "", false
	}
	for _, ln := range sliceLines(lines, s.LineStart-1, s.LineStart+4) {
		if m := reDeprecatedAt.FindStringSubmatch(ln); m != nil {
			return strip(m[1]), true
		}
	}
	if m := reDeprecatedJD.FindStringSubmatch(s.Javadoc); m != nil {
		return strip(m[1]), true
	}
	return "", true
}

func (e javaExtractor) SketchMethods(code string) ([]Symbol, error) {
	return sketch(e, code, "sketch.java", reJavaTypeDecl.MatchString)
}
