package index

import (
	"bytes"
	"html"
	"regexp"
	"slices"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
	tscsharp "github.com/tree-sitter/tree-sitter-c-sharp/bindings/go"
)

// csharpExtractor extracts C# facts with the tree-sitter C# grammar. It maps C# onto the shared model: a namespace
// is the package, an XML doc comment (///) the javadoc, attributes the annotations, a using directive an import.
// Properties, events and constants are fields (properties carry their accessors); a delegate is a class with one
// Invoke method; a positional record gets a constructor and one { get; init; } property per parameter. Default
// accessibility follows C#: members without a modifier are private, top-level types internal, interface members
// public.
type csharpExtractor struct{}

var csharpTypeDecls = map[string]string{
	"class_declaration":         "class",
	"interface_declaration":     "interface",
	"enum_declaration":          "enum",
	"record_declaration":        "record",
	"record_struct_declaration": "record",
	"struct_declaration":        "struct",
}

var csharpAccess = []string{"public", "protected", "private", "internal"}

var (
	reDocLine      = regexp.MustCompile(`^\s*///\s?`)
	reDocSee       = regexp.MustCompile(`<(?:see|seealso)\s+(?:cref|href|langword)="([^"]*)"\s*/>`)
	reDocParamRef  = regexp.MustCompile(`<(?:paramref|typeparamref)\s+name="([^"]*)"\s*/>`)
	reDocParam     = regexp.MustCompile(`<param\s+name="([^"]*)"\s*>`)
	reDocReturns   = regexp.MustCompile(`<returns>`)
	reDocException = regexp.MustCompile(`<exception\s+cref="([^"]*)"\s*>`)
	reInnerGeneric = regexp.MustCompile(`<[^<>]*>`)
	reObsolete     = regexp.MustCompile(`^(?:System\.)?Obsolete(?:Attribute)?\b(.*)`)
	reQuoted       = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
	reCsTypeDecl   = regexp.MustCompile(`\b(class|interface|struct|record)\s+\w+`)
)

func (csharpExtractor) Language() string     { return "csharp" }
func (csharpExtractor) Extensions() []string { return []string{".cs"} }
func (csharpExtractor) DocComment() string   { return "XML doc comment" }
func (csharpExtractor) DocExample() string {
	return `/// <summary>Formats ticks as mm:ss, e.g. FormatTicks(1200) -> "01:00".</summary>`
}
func (csharpExtractor) Checks() bool       { return false }
func (csharpExtractor) SkipDirs() []string { return []string{"bin", "obj"} }

// cleanDoc turns '/// <summary>Sends <c>text</c>.</summary>' lines into plain text, params and returns as lines.
func cleanDoc(lines []string) string {
	stripped := make([]string, len(lines))
	for i, ln := range lines {
		stripped[i] = reDocLine.ReplaceAllString(ln, "")
	}
	raw := strings.Join(stripped, "\n")
	raw = reDocSee.ReplaceAllStringFunc(raw, func(m string) string {
		v := reDocSee.FindStringSubmatch(m)[1]
		return v[strings.LastIndex(v, ":")+1:]
	})
	raw = reDocParamRef.ReplaceAllString(raw, "$1")
	raw = reDocParam.ReplaceAllString(raw, "\n@param $1 ")
	raw = reDocReturns.ReplaceAllString(raw, "\n@return ")
	raw = reDocException.ReplaceAllString(raw, "\n@throws $1 ")
	raw = reTag.ReplaceAllString(raw, "")
	text := html.UnescapeString(raw)
	var out []string
	for _, ln := range SplitLines(text) {
		if s := strip(ln); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "\n")
}

type csharpFile struct {
	*tree
	rel     string
	lines   []string
	imports []string
	symbols []Symbol
	calls   []CallSite
	firstNS []string
}

func (f *csharpFile) docFor(n *ts.Node) string {
	var lines []string
	prev := n.PrevSibling()
	for prev != nil && prev.Kind() == "comment" {
		t := f.text(prev)
		if !strings.HasPrefix(strings.TrimLeftFunc(t, isSpace), "///") {
			break
		}
		lines = append([]string{t}, lines...)
		prev = prev.PrevSibling()
	}
	if len(lines) == 0 {
		return ""
	}
	return cleanDoc(lines)
}

func (f *csharpFile) modifiers(n *ts.Node) (mods, attrs []string) {
	mods, attrs = []string{}, []string{}
	for _, ch := range children(n) {
		switch ch.Kind() {
		case "modifier":
			mods = append(mods, f.text(ch))
		case "attribute_list":
			for _, a := range namedChildren(ch) {
				if a.Kind() == "attribute" {
					attrs = append(attrs, normWS(f.text(a)))
				}
			}
		}
	}
	return mods, attrs
}

func (f *csharpFile) param(p *ts.Node, varargs bool) (Param, []string) {
	mods := []string{}
	for _, c := range children(p) {
		if c.Kind() == "modifier" {
			mods = append(mods, f.text(c))
		}
		if c.Kind() == "params" {
			varargs = true
		}
	}
	varargs = varargs || slices.Contains(mods, "params")
	ty, name := "?", "?"
	if t := field(p, "type"); t != nil {
		ty = normWS(f.text(t))
	}
	if n := field(p, "name"); n != nil {
		name = f.text(n)
	}
	var prefix []string
	for _, m := range mods {
		if m == "ref" || m == "out" || m == "in" {
			prefix = append(prefix, m)
		}
	}
	if len(prefix) > 0 {
		ty = strings.Join(prefix, " ") + " " + ty
	}
	return Param{Type: ty, Name: name, Varargs: varargs}, mods
}

// params returns the parameters and whether the first one is `this` (an extension method).
func (f *csharpFile) params(plist *ts.Node) ([]Param, bool) {
	out, extension := []Param{}, false
	if plist == nil {
		return out, extension
	}
	kids := children(plist)
	index := func(n *ts.Node) int {
		for i, k := range kids {
			if k.Id() == n.Id() {
				return i
			}
		}
		return -1
	}
	for i := 0; i < len(kids); i++ {
		c := kids[i]
		switch c.Kind() {
		case "parameter":
			p, mods := f.param(c, false)
			extension = extension || (len(out) == 0 && slices.Contains(mods, "this"))
			out = append(out, p)
		case "params":
			// `params object[] args`: some grammar versions put the type and name straight into the list
			var t, n *ts.Node
			for _, k := range kids[i+1:] {
				if t == nil && k.IsNamed() && k.Kind() != "identifier" {
					t = k
				}
				if n == nil && k.Kind() == "identifier" {
					n = k
				}
			}
			if t != nil && t.Kind() == "parameter" {
				p, _ := f.param(t, true)
				out = append(out, p)
				i = index(t)
			} else {
				ty, name := "?", "?"
				if t != nil {
					ty = normWS(f.text(t))
				}
				if n != nil {
					name = f.text(n)
					i = index(n)
				}
				out = append(out, Param{Type: ty, Name: name, Varargs: true})
			}
		}
	}
	return out, extension
}

func (f *csharpFile) statementSnippet(n *ts.Node) string {
	for n.Parent() != nil && !strings.HasSuffix(n.Kind(), "statement") && n.Kind() != "field_declaration" &&
		n.Kind() != "property_declaration" && n.Kind() != "arrow_expression_clause" {
		n = n.Parent()
	}
	a := int(n.StartPosition().Row)
	b := min(int(n.EndPosition().Row), a+6)
	return strip(strings.Join(sliceLines(f.lines, a, b+1), "\n"))
}

// nameOf turns 'Go<int>' into 'Go'.
func (f *csharpFile) nameOf(n *ts.Node) string {
	if n.Kind() == "generic_name" {
		for _, c := range children(n) {
			if c.Kind() == "identifier" {
				return f.text(c)
			}
		}
		name, _, _ := strings.Cut(f.text(n), "<")
		return name
	}
	return f.text(n)
}

func stripGenericArgs(s string) string {
	for {
		next := reInnerGeneric.ReplaceAllString(s, "")
		if next == s {
			return s
		}
		s = next
	}
}

func (f *csharpFile) addCalls(body *ts.Node, pkg, enclosing string) {
	stack := []*ts.Node{body}
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		stack = append(stack, children(c)...)
		var receiver, name string
		var args *ts.Node
		switch c.Kind() {
		case "invocation_expression":
			fn := field(c, "function")
			args = field(c, "arguments")
			if fn == nil {
				continue
			}
			switch fn.Kind() {
			case "member_access_expression":
				obj, nm := field(fn, "expression"), field(fn, "name")
				if obj != nil {
					receiver = normWS(f.text(obj))
				}
				if nm != nil {
					name = f.nameOf(nm)
				}
			case "member_binding_expression": // a?.B()
				nm := field(fn, "name")
				cond := fn.Parent()
				for cond != nil && cond.Kind() != "conditional_access_expression" {
					cond = cond.Parent()
				}
				if cond != nil && cond.NamedChildCount() > 0 {
					receiver = normWS(f.text(cond.NamedChild(0)))
				}
				if nm != nil {
					name = f.nameOf(nm)
				}
			case "identifier", "generic_name":
				name = f.nameOf(fn)
			default:
				continue
			}
		case "object_creation_expression":
			args = field(c, "arguments")
			name = "<init>"
			if t := field(c, "type"); t != nil {
				receiver = stripGenericArgs(normWS(f.text(t)))
			}
		default:
			continue
		}
		if name == "" {
			continue
		}
		argc := -1
		if args != nil {
			argc = 0
			for _, a := range namedChildren(args) {
				if a.Kind() == "argument" {
					argc++
				}
			}
		}
		f.calls = append(f.calls, CallSite{Receiver: receiver, Name: name, Argc: argc, File: f.rel,
			Line: startLine(c), Package: pkg, Enclosing: enclosing, Snippet: f.statementSnippet(c)})
	}
}

func (f *csharpFile) member(kind, pkg, owner, name string, n *ts.Node, mods, attrs []string, s Symbol) *Symbol {
	s.Kind, s.Package, s.Owner, s.Name, s.Modifiers, s.File = kind, pkg, owner, name, mods, f.rel
	s.LineStart, s.LineEnd, s.Javadoc, s.Annotations, s.Style = startLine(n), endLine(n), f.docFor(n), attrs, "csharp"
	f.symbols = append(f.symbols, s)
	return &f.symbols[len(f.symbols)-1]
}

func defaultAccess(mods []string, inInterface, nested bool) []string {
	for _, m := range mods {
		if slices.Contains(csharpAccess, m) {
			return mods
		}
	}
	if inInterface {
		return append([]string{"public"}, mods...)
	}
	if nested {
		return append([]string{"private"}, mods...)
	}
	return append([]string{"internal"}, mods...)
}

func (f *csharpFile) walkType(node *ts.Node, pkg, owner string, inInterface bool) {
	kind := csharpTypeDecls[node.Kind()]
	name := f.text(field(node, "name"))
	mods, attrs := f.modifiers(node)
	mods = defaultAccess(mods, inInterface, owner != "")
	ext := []string{}
	var rplist *ts.Node
	for _, x := range children(node) {
		if x.Kind() == "base_list" {
			ext = append(ext, normWS(f.text(x)))
		}
		if rplist == nil && x.Kind() == "parameter_list" {
			rplist = x
		}
	}
	sym := Symbol{Kind: kind, Package: pkg, Owner: owner, Name: name, Modifiers: mods, File: f.rel,
		LineStart: startLine(node), LineEnd: endLine(node), Javadoc: f.docFor(node), Annotations: attrs,
		TypeParams: f.text(field(node, "type_parameters")), Extends: ext, Style: "csharp"}
	f.symbols = append(f.symbols, sym)
	path, typeFQN := sym.TypePath(), sym.FQN()
	iface := kind == "interface"

	// positional record: record Point(int X, int Y) -> a constructor and one init-only property per parameter
	if rplist != nil {
		ps, _ := f.params(rplist)
		f.member("constructor", pkg, path, name, node, []string{"public"}, []string{},
			Symbol{Params: ps, Source: normWS(f.text(rplist))})
		for _, p := range ps {
			prop := f.member("field", pkg, path, p.Name, node, []string{"public"}, []string{},
				Symbol{ReturnType: p.Type, Accessors: "{ get; init; }", Source: p.Type + " " + p.Name})
			prop.Javadoc = "" // the record's comment describes the record, not each property
		}
	}

	body := field(node, "body")
	if body == nil {
		return
	}
	for _, m := range namedChildren(body) {
		switch t := m.Kind(); t {
		case "class_declaration", "interface_declaration", "enum_declaration", "record_declaration",
			"record_struct_declaration", "struct_declaration":
			f.walkType(m, pkg, path, iface)
		case "delegate_declaration":
			f.walkDelegate(m, pkg, path, iface)
		case "method_declaration", "constructor_declaration", "indexer_declaration":
			mmods, mattrs := f.modifiers(m)
			mmods = defaultAccess(mmods, iface, true)
			isCtor := t == "constructor_declaration"
			mbody := field(m, "body")
			if mbody == nil {
				mbody = field(m, "value")
			}
			if iface && mbody == nil && !slices.Contains(mmods, "abstract") && !slices.Contains(mmods, "static") {
				mmods = append(mmods, "abstract")
			}
			ps, extension := f.params(field(m, "parameters"))
			if extension {
				mmods = append(mmods, "extension")
			}
			var nm string
			switch {
			case t == "indexer_declaration":
				nm = "this[]"
			case isCtor:
				nm = name
			default:
				nm = f.text(field(m, "name"))
			}
			rtype := field(m, "returns")
			if rtype == nil {
				rtype = field(m, "type")
			}
			ret, k := "", "constructor"
			if !isCtor {
				k, ret = "method", "void"
				if rtype != nil {
					ret = normWS(f.text(rtype))
				}
			}
			s := f.member(k, pkg, path, nm, m, mmods, mattrs, Symbol{TypeParams: f.text(field(m, "type_parameters")),
				ReturnType: ret, Params: ps, Source: headChars(f.text(m), MaxSource)})
			if mbody != nil {
				fqn := s.FQN()
				f.addCalls(mbody, pkg, fqn)
				f.symbols[len(f.symbols)-1].Calls = callNames(f.calls, fqn)
			}
		case "property_declaration":
			pmods, pattrs := f.modifiers(m)
			pmods = defaultAccess(pmods, iface, true)
			acc := field(m, "accessors")
			accessors := "{ get; }" // expression-bodied: int X => ...;
			if acc != nil {
				var parts []string
				for _, a := range namedChildren(acc) {
					if a.Kind() != "accessor_declaration" {
						continue
					}
					var words []string
					kw := ""
					for _, c := range children(a) {
						if c.Kind() == "modifier" {
							words = append(words, f.text(c))
						}
						if kw == "" && (c.Kind() == "get" || c.Kind() == "set" || c.Kind() == "init") {
							kw = f.text(c)
						}
					}
					if kw == "" {
						kw = f.text(field(a, "name"))
					}
					parts = append(parts, strings.Join(append(words, kw), " ")+";")
				}
				accessors = "{ " + strings.Join(parts, " ") + " }"
			}
			s := f.member("field", pkg, path, f.text(field(m, "name")), m, pmods, pattrs,
				Symbol{ReturnType: normWS(f.text(field(m, "type"))), Accessors: accessors,
					Source: headChars(f.text(m), 600)})
			fqn := s.FQN()
			for _, part := range []*ts.Node{field(m, "value"), acc} {
				if part != nil {
					f.addCalls(part, pkg, fqn)
				}
			}
		case "field_declaration", "event_field_declaration":
			fmods, fattrs := f.modifiers(m)
			fmods = defaultAccess(fmods, iface, true)
			if slices.Contains(fmods, "const") && !slices.Contains(fmods, "static") {
				fmods = append(fmods, "static") // a C# constant is implicitly static
			}
			if t == "event_field_declaration" {
				fmods = append(fmods, "event")
			}
			var decl *ts.Node
			for _, c := range namedChildren(m) {
				if c.Kind() == "variable_declaration" {
					decl = c
					break
				}
			}
			if decl == nil {
				continue
			}
			ftype := normWS(f.text(field(decl, "type")))
			for _, d := range namedChildren(decl) {
				if d.Kind() != "variable_declarator" {
					continue
				}
				nm := field(d, "name")
				if nm == nil {
					for _, c := range children(d) {
						if c.Kind() == "identifier" {
							nm = c
							break
						}
					}
				}
				fn := f.text(nm)
				f.member("field", pkg, path, fn, m, slices.Clone(fmods), slices.Clone(fattrs),
					Symbol{ReturnType: ftype, Source: headChars(f.text(m), 600)})
				f.addCalls(d, pkg, typeFQN+"#"+fn)
			}
		case "event_declaration":
			emods, eattrs := f.modifiers(m)
			f.member("field", pkg, path, f.text(field(m, "name")), m,
				append(defaultAccess(emods, iface, true), "event"), eattrs,
				Symbol{ReturnType: normWS(f.text(field(m, "type"))), Source: headChars(f.text(m), 600)})
		case "enum_member_declaration":
			_, eattrs := f.modifiers(m)
			f.member("field", pkg, path, f.text(field(m, "name")), m, []string{"public", "static", "const"}, eattrs,
				Symbol{ReturnType: name, Source: headChars(f.text(m), 600)})
		}
	}
}

// walkDelegate models `delegate void Handler(int x);` as class Handler with one Invoke(int x) method.
func (f *csharpFile) walkDelegate(node *ts.Node, pkg, owner string, inInterface bool) {
	mods, attrs := f.modifiers(node)
	mods = append(defaultAccess(mods, inInterface, owner != ""), "delegate")
	name := f.text(field(node, "name"))
	ps, _ := f.params(field(node, "parameters"))
	rtype := field(node, "type")
	if rtype == nil {
		rtype = field(node, "returns")
	}
	ret := "void"
	if rtype != nil {
		ret = normWS(f.text(rtype))
	}
	// the type's signature reads like the declaration: public delegate void MessageSent(Message message)
	sym := f.member("class", pkg, owner, name, node, mods, attrs, Symbol{TypeParams: f.text(field(node, "type_parameters")),
		ReturnType: ret, Params: ps, Source: f.text(node)})
	f.member("method", pkg, sym.TypePath(), "Invoke", node, []string{"public"}, []string{},
		Symbol{Params: slices.Clone(ps), ReturnType: ret, Source: f.text(node)})
}

// walkScope visits the members of a compilation unit or namespace body. A file-scoped namespace applies to what
// follows it.
func (f *csharpFile) walkScope(nodes []*ts.Node, pkg string) {
	for _, ch := range nodes {
		switch t := ch.Kind(); t {
		case "using_directive":
			f.imports = append(f.imports, f.using(ch))
		case "namespace_declaration":
			ns := f.text(field(ch, "name"))
			full := ns
			if pkg != "" {
				full = pkg + "." + ns
			}
			f.firstNS = append(f.firstNS, full)
			if body := field(ch, "body"); body != nil {
				f.walkScope(namedChildren(body), full)
			}
		case "file_scoped_namespace_declaration":
			pkg = f.text(field(ch, "name"))
			f.firstNS = append(f.firstNS, pkg)
			f.walkScope(namedChildren(ch), pkg) // grammars that nest the rest of the file inside it
		case "delegate_declaration":
			f.walkDelegate(ch, pkg, "", false)
		default:
			if _, ok := csharpTypeDecls[t]; ok {
				f.walkType(ch, pkg, "", false)
			}
		}
	}
}

func (f *csharpFile) using(node *ts.Node) string {
	var names []*ts.Node
	isStatic := false
	for _, c := range children(node) {
		if c.IsNamed() && (c.Kind() == "identifier" || c.Kind() == "qualified_name" || c.Kind() == "generic_name") {
			names = append(names, c)
		}
		if c.Kind() == "static" {
			isStatic = true
		}
	}
	target := ""
	if len(names) > 0 {
		target = normWS(f.text(names[len(names)-1]))
	}
	switch {
	case field(node, "name") != nil:
		return target // using Txt = Demo.Text.Text;  -> the type itself
	case isStatic:
		return "static " + target + ".*" // a type's statics
	default:
		return target + ".*" // a whole namespace
	}
}

func (csharpExtractor) Parse(src []byte, rel string) (FileFacts, error) {
	src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf")) // a BOM is normal in C# sources
	t, err := parse(tscsharp.Language(), src)
	if err != nil {
		return FileFacts{}, err
	}
	defer t.Close()
	f := &csharpFile{tree: t, rel: rel, lines: SplitLines(decode(src)), imports: []string{}}
	f.walkScope(children(t.root()), "")
	pkg := ""
	if len(f.firstNS) > 0 {
		pkg = f.firstNS[0]
	}
	return FileFacts{Path: rel, Package: pkg, Imports: f.imports, Symbols: f.symbols, Calls: f.calls}, nil
}

func (csharpExtractor) Deprecation(s *Symbol, _ []string) (string, bool) {
	for _, a := range s.Annotations {
		if m := reObsolete.FindStringSubmatch(a); m != nil {
			if r := reQuoted.FindStringSubmatch(m[1]); r != nil {
				return r[1], true
			}
			return "", true
		}
	}
	return "", false
}

func (e csharpExtractor) SketchMethods(code string) ([]Symbol, error) {
	return sketch(e, code, "Sketch.cs", reCsTypeDecl.MatchString)
}
