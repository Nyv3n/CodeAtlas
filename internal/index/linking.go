package index

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Character classes with Python's Unicode meaning, for patterns carried over from the Python-era indexer: RE2's
// \w, \d, \s and \b are ASCII-only.
const (
	pyWord  = `\p{L}\p{N}_`
	pySpace = `\t\n\v\f\r\x1c-\x1f \x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`
)

// prims box Java primitives, so int and Integer parameters compare equal.
var prims = map[string]string{"int": "Integer", "long": "Long", "double": "Double", "float": "Float",
	"boolean": "Boolean", "char": "Character", "byte": "Byte", "short": "Short"}

var (
	reNonAlnum    = regexp.MustCompile(`[^A-Za-z0-9]+`)
	reLowerUpper  = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	reAcronym     = regexp.MustCompile(`([A-Z]+)([A-Z][a-z])`)
	reLiteral     = regexp.MustCompile(`"([^"\\]{3,60})"`)
	reParenTail   = regexp.MustCompile(`\(.*`)
	reTypeRecv    = regexp.MustCompile(`^[A-Z][` + pyWord + `]*(\.[A-Z][` + pyWord + `]*)*$`)
	reVarRecv     = regexp.MustCompile(`^[a-z_][` + pyWord + `]*$`)
	reVersionSeps = regexp.MustCompile(`[.\-+_]`)
)

// SplitIdent turns an identifier into lower-case words: "CommandBuilder#addSubCommand" → "command builder add
// sub command".
func SplitIdent(s string) string {
	s = reNonAlnum.ReplaceAllString(s, " ")
	s = reLowerUpper.ReplaceAllString(s, "${1} ${2}")
	s = reAcronym.ReplaceAllString(s, "${1} ${2}")
	return strip(strings.ToLower(s))
}

// StripGenerics removes everything between angle brackets.
func StripGenerics(t string) string {
	var b strings.Builder
	depth := 0
	for _, r := range t {
		switch {
		case r == '<':
			depth++
		case r == '>':
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return strip(b.String())
}

// NormType is a comparable type key: generics and qualifiers erased, primitives boxed, arrays kept.
func NormType(t string) string {
	t = strings.ReplaceAll(StripGenerics(strings.ReplaceAll(t, "...", "[]")), " ", "")
	arr := ""
	for strings.HasSuffix(t, "[]") {
		arr += "[]"
		t = t[:len(t)-2]
	}
	t = t[strings.LastIndex(t, ".")+1:]
	if p, ok := prims[t]; ok {
		t = p
	}
	return t + arr
}

// CompareVersions orders release versions: parts split at . - + _, numbers numerically and before words, so
// "6.9.10" > "6.9.3" and "6.9.3+mc1.16.5" sorts after "6.9.3".
func CompareVersions(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := range min(len(pa), len(pb)) {
		if c := comparePart(pa[i], pb[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(pa) < len(pb):
		return -1
	case len(pa) > len(pb):
		return 1
	}
	return 0
}

func versionParts(v string) []string {
	var out []string
	for _, p := range reVersionSeps.Split(v, -1) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func comparePart(a, b string) int {
	na, aNum := decimalDigits(a)
	nb, bNum := decimalDigits(b)
	switch {
	case aNum && bNum:
		na, nb = strings.TrimLeft(na, "0"), strings.TrimLeft(nb, "0")
		if len(na) != len(nb) {
			return cmpInt(len(na), len(nb))
		}
		return strings.Compare(na, nb)
	case aNum:
		return -1
	case bNum:
		return 1
	}
	return strings.Compare(a, b)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// decimalDigits returns s with every decimal digit (any script) as its ASCII digit, and whether s is non-empty and
// made only of decimal digits.
func decimalDigits(s string) (string, bool) {
	if s == "" {
		return "", false
	}
	var b strings.Builder
	for _, r := range s {
		d, ok := digitValue(r)
		if !ok {
			return "", false
		}
		b.WriteByte("0123456789"[d])
	}
	return b.String(), true
}

// digitValue is the value of a decimal digit of any script: Unicode places each script's digits 0 to 9 in a row.
func digitValue(r rune) (int, bool) {
	if r >= '0' && r <= '9' {
		return int(r - '0'), true
	}
	if !unicode.IsDigit(r) {
		return 0, false
	}
	start := r
	for unicode.IsDigit(start - 1) {
		start--
	}
	return int(r-start) % 10, true
}

// SymbolKey is a symbol's identity across releases: the fqn plus erased parameter types, so overloads stay apart.
func SymbolKey(s *Symbol) string {
	if s.Kind == "method" || s.Kind == "constructor" {
		types := make([]string, len(s.Params))
		for i, p := range s.Params {
			t := p.Type
			if p.Varargs {
				t += "[]"
			}
			types[i] = NormType(t)
		}
		return s.FQN() + "(" + strings.Join(types, ",") + ")"
	}
	return s.Kind + ":" + s.FQN()
}

// TypeRef names a type within a release: its package and its dotted type path.
type TypeRef struct{ Package, Path string }

// TypeDocs maps every type of a release to its symbol (a later declaration of the same path wins).
func TypeDocs(syms []*Symbol) map[TypeRef]*Symbol {
	m := map[TypeRef]*Symbol{}
	for _, s := range syms {
		if s.IsType() {
			m[TypeRef{s.Package, s.TypePath()}] = s
		}
	}
	return m
}

// Deprecation is nil if neither the symbol nor an enclosing type is marked deprecated, else the reason ("" if none
// is given). What counts as marked is the language's (@Deprecated in Java, [Obsolete] in C#).
func Deprecation(ext Extractor, s *Symbol, lines []string, typeDocs map[TypeRef]*Symbol) *string {
	if r, ok := ext.Deprecation(s, lines); ok {
		return &r
	}
	if s.Owner == "" {
		return nil
	}
	parts := strings.Split(s.Owner, ".")
	for i := len(parts); i > 0; i-- {
		t := typeDocs[TypeRef{s.Package, strings.Join(parts[:i], ".")}]
		if t == nil {
			continue
		}
		if r, ok := ext.Deprecation(t, lines); ok {
			out := strip(fmt.Sprintf("(enclosing type %s is deprecated) %s", t.Name, r))
			return &out
		}
	}
	return nil
}

// ContextText is the text an entry is searched by (keywords and embedding), built only from extracted facts.
func ContextText(s, owner *Symbol) string {
	qual := ""
	if s.Owner != "" {
		qual = s.Owner + "."
	}
	parts := []string{s.Kind + " " + qual + s.Name, SplitIdent(s.Name)}
	if s.Owner != "" {
		parts = append(parts, "in "+SplitIdent(s.Owner))
	}
	if len(s.Params) > 0 {
		ps := make([]string, len(s.Params))
		for i, p := range s.Params {
			ps[i] = p.Type + " " + p.Name
		}
		parts = append(parts, "takes "+strings.Join(ps, ", "))
	}
	if s.ReturnType != "" && s.Kind == "method" {
		parts = append(parts, "returns "+s.ReturnType)
	}
	if s.Javadoc != "" {
		parts = append(parts, headChars(s.Javadoc, 400))
	}
	if owner != nil && owner.Javadoc != "" && s != owner {
		first, _, _ := strings.Cut(owner.Javadoc, "\n")
		parts = append(parts, "class doc: "+headChars(first, 200))
	}
	if len(s.Calls) > 0 {
		words := make([]string, 0, min(len(s.Calls), 20))
		for _, c := range s.Calls[:min(len(s.Calls), 20)] {
			words = append(words, SplitIdent(c))
		}
		parts = append(parts, "uses "+strings.Join(words, " "))
	}
	found := reLiteral.FindAllStringSubmatch(s.Source, 6)
	lits := make([]string, 0, len(found))
	for _, m := range found {
		lits = append(lits, m[1])
	}
	if len(lits) > 0 {
		parts = append(parts, "strings "+strings.Join(unique(lits), " | "))
	}
	if len(s.Annotations) > 0 {
		parts = append(parts, strings.Join(s.Annotations, " "))
	}
	return strings.Join(parts, ". ")
}

// unique keeps the first of equal strings, in order.
func unique(xs []string) []string {
	seen := make(map[string]bool, len(xs))
	out := xs[:0:0]
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// Entry is what the store keeps per symbol beyond the facts.
type Entry struct {
	Key         string  // SymbolKey
	Context     string  // search text: ContextText plus a type's member names and annotation uses
	Deprecation *string // see Deprecation
}

// Entries derives the entry of every symbol of a release; sources are the release's files by path.
func Entries(ext Extractor, syms []*Symbol, sources map[string]string) []Entry {
	fileLines := make(map[string][]string, len(sources))
	for rel, text := range sources {
		fileLines[rel] = SplitLines(strings.ReplaceAll(text, "\r\n", "\n"))
	}
	typeDocs := TypeDocs(syms)
	memberNames := map[TypeRef][]string{}
	annotatedBy := map[string][]string{}
	for _, s := range syms {
		if v := s.Visibility(); !s.IsType() && (v == "public" || v == "protected") {
			ref := TypeRef{s.Package, s.Owner}
			memberNames[ref] = append(memberNames[ref], s.Name)
		}
		for _, a := range s.Annotations {
			name := strings.TrimLeft(reParenTail.ReplaceAllString(a, ""), "@")
			name = name[strings.LastIndex(name, ".")+1:]
			annotatedBy[name] = append(annotatedBy[name], s.Name)
		}
	}
	for _, names := range annotatedBy {
		slices.Sort(names) // independent of file order
	}
	out := make([]Entry, len(syms))
	for i, s := range syms {
		ctx := ContextText(s, typeDocs[TypeRef{s.Package, s.Owner}])
		if s.IsType() {
			if names := memberNames[TypeRef{s.Package, s.TypePath()}]; len(names) > 0 {
				words := make([]string, 0, min(len(names), 40))
				for _, n := range names[:min(len(names), 40)] {
					words = append(words, SplitIdent(n))
				}
				ctx += ". members " + strings.Join(unique(words), " ")
			}
			if users, ok := annotatedBy[s.Name]; ok {
				ctx += fmt.Sprintf(". annotation used on %d declarations: ", len(users)) +
					strings.Join(users[:min(len(users), 8)], " ")
			}
		}
		out[i] = Entry{Key: SymbolKey(s), Context: ctx, Deprecation: Deprecation(ext, s, fileLines[s.File], typeDocs)}
	}
	return out
}

// ResolvedCall is a call site and the release's symbol it calls, if one can be told.
type ResolvedCall struct {
	CallSite
	Target *Symbol // nil when the callee is outside the release or ambiguous
}

// ResolveCalls resolves every call site of a release against its symbols: by the receiver's type (imports, same
// package, a unique simple name), by a local variable's declared type, as a C# extension method, or by a name
// unique in the release. It returns the calls in file order and how many resolved.
func ResolveCalls(facts []FileFacts, syms []*Symbol) ([]ResolvedCall, int) {
	r := newResolver(syms)
	var out []ResolvedCall
	resolved := 0
	for i := range facts {
		f := &facts[i]
		for _, c := range f.Calls {
			target := r.resolve(f, c)
			if target != nil {
				resolved++
			}
			out = append(out, ResolvedCall{CallSite: c, Target: target})
		}
	}
	return out, resolved
}

type memberRef struct{ Package, Owner, Name string }

type resolver struct {
	typesBySimple map[string][]TypeRef
	members       map[memberRef][]*Symbol
	byName        map[string][]*Symbol
	byFQN         map[string]*Symbol
}

func newResolver(syms []*Symbol) *resolver {
	r := &resolver{typesBySimple: map[string][]TypeRef{}, members: map[memberRef][]*Symbol{},
		byName: map[string][]*Symbol{}, byFQN: map[string]*Symbol{}}
	for _, s := range syms {
		if s.IsType() {
			r.typesBySimple[s.Name] = append(r.typesBySimple[s.Name], TypeRef{s.Package, s.TypePath()})
		}
	}
	for _, s := range syms {
		r.byFQN[s.FQN()] = s
		if s.Kind == "method" || s.Kind == "constructor" {
			name := s.Name
			if s.Kind == "constructor" {
				name = "<init>"
			}
			ref := memberRef{s.Package, s.Owner, name}
			r.members[ref] = append(r.members[ref], s)
			r.byName[name] = append(r.byName[name], s)
		}
	}
	return r
}

func arityOK(s *Symbol, argc int) bool {
	if argc < 0 {
		return true
	}
	n := len(s.Params)
	return n == argc || (n > 0 && s.Params[n-1].Varargs && argc >= n-1)
}

// resolveType finds the release's type a simple (or dotted) name in file f refers to.
func (r *resolver) resolveType(simple string, f *FileFacts) (TypeRef, bool) {
	if first, _ := firstRune(simple); isPyUpper(first) {
		simple, _, _ = strings.Cut(simple, ".")
	}
	cands := r.typesBySimple[simple]
	for _, imp := range f.Imports {
		if strings.HasSuffix(imp, ".*") && !strings.HasPrefix(imp, "static ") { // a whole package / C# namespace
			for _, c := range cands {
				if c.Package == imp[:len(imp)-2] && c.Path == simple {
					return c, true
				}
			}
		} else if strings.HasSuffix(imp, "."+simple) {
			pkg := imp[:len(imp)-len(simple)-1]
			for _, c := range cands {
				if c.Package == pkg || imp == c.Package+"."+c.Path {
					return c, true
				}
			}
		}
	}
	for _, c := range cands {
		if c.Package == f.Package {
			return c, true
		}
	}
	if len(cands) == 1 {
		return cands[0], true
	}
	return TypeRef{}, false
}

const externalPackage = "<external>" // a typed receiver whose type is not in the release

func (r *resolver) resolve(f *FileFacts, c CallSite) *Symbol {
	var owner TypeRef
	hasOwner := false
	recv := c.Receiver
	switch {
	case c.Name == "<init>":
		owner, hasOwner = r.resolveType(lastPart(recv), f)
	case recv == "" || recv == "this":
		enc, _, _ := strings.Cut(c.Enclosing, "#")
		path := enc
		if f.Package != "" {
			path = enc[min(len(f.Package)+1, len(enc)):]
		}
		owner, hasOwner = TypeRef{f.Package, path}, true
	case reTypeRecv.MatchString(recv):
		if owner, hasOwner = r.resolveType(lastPart(recv), f); !hasOwner {
			owner, hasOwner = r.resolveType(recv, f)
		}
	case reVarRecv.MatchString(recv):
		// a local variable, parameter or field: its declared type in the enclosing source
		hay := ""
		if enc := r.byFQN[c.Enclosing]; enc != nil {
			hay = enc.Source
		}
		decl := regexp.MustCompile(`(?:^|[^` + pyWord + `])([A-Z][` + pyWord + `]*)(?:<[^;=()]*>)?(?:\[\])*[` +
			pySpace + `]+` + regexp.QuoteMeta(recv) + `(?:[^` + pyWord + `]|$)`)
		if m := decl.FindStringSubmatch(hay); m != nil {
			if owner, hasOwner = r.resolveType(m[1], f); !hasOwner {
				owner, hasOwner = TypeRef{externalPackage, m[1]}, true // typed, but not a release type: never guess
			}
		}
	}
	var target *Symbol
	if hasOwner {
		for _, s := range r.members[memberRef{owner.Package, owner.Path, c.Name}] {
			if arityOK(s, c.Argc) {
				target = s
				break
			}
		}
	}
	if target == nil && c.Name != "<init>" && recv != "" && (!hasOwner || owner.Package == externalPackage) {
		// a C# extension method: text.Colorize() calls static Colorize(this string raw)
		argc := -1
		if c.Argc >= 0 {
			argc = c.Argc + 1
		}
		var ext []*Symbol
		for _, s := range r.byName[c.Name] {
			if slices.Contains(s.Modifiers, "extension") && arityOK(s, argc) &&
				(!hasOwner || len(s.Params) > 0 && StripGenerics(s.Params[0].Type) == owner.Path) {
				ext = append(ext, s)
			}
		}
		if len(ext) == 1 {
			target = ext[0]
		}
	}
	if target == nil && c.Name != "<init>" && !hasOwner {
		var cands []*Symbol
		for _, s := range r.byName[c.Name] {
			if arityOK(s, c.Argc) {
				cands = append(cands, s)
			}
		}
		if len(cands) == 1 {
			target = cands[0]
		}
	}
	return target
}

func lastPart(s string) string { return s[strings.LastIndex(s, ".")+1:] }

func firstRune(s string) (rune, bool) {
	for _, r := range s {
		return r, true
	}
	return 0, false
}

// isPyUpper is Python's str.isupper for one character.
func isPyUpper(r rune) bool { return unicode.IsUpper(r) || unicode.Is(unicode.Other_Uppercase, r) }
