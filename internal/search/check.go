package search

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"codeatlas/internal/index"
)

// objectMethods and enumMethods are members every type (every enum) has without declaring them.
var (
	objectMethods = []string{"toString", "equals", "hashCode", "getClass", "notify", "notifyAll", "wait"}
	enumMethods   = []string{"values", "valueOf", "name", "ordinal", "compareTo", "getDeclaringClass", "describeConstable"}
	supertypeName = regexp.MustCompile(`(?:\w+\.)*([A-Z]\w*)`)
)

// CheckCode checks source against the request's releases without indexing it: imports of types that do not exist,
// calls to methods that do not exist (and in which versions they do), wrong argument counts, instance methods called
// statically; it warns about deprecated APIs and releases built for a newer language version. Only references into
// indexed packages are judged. Languages without a checker answer checked: false.
func (e *Engine) CheckCode(ctx context.Context, sc Scope, code string, l Lookup) (Obj, error) {
	rq, err := e.resolve(ctx, sc, l.Libraries, l.Language, l.LanguageVersion)
	if err != nil {
		return nil, err
	}
	label, err := e.scopeLabel(ctx, rq)
	if err != nil {
		return nil, err
	}
	lang := rq.lang
	if lang == "" {
		lang = "java"
	}
	if ext, ok := index.ForLanguage(lang); !ok || !ext.Checks() {
		var supported []string
		for _, x := range index.Languages() {
			if ext, _ := index.ForLanguage(x); ext.Checks() {
				supported = append(supported, index.Display(x, ""))
			}
		}
		return Obj{"scope": label, "checked": false, "language": index.Display(lang, ""),
			"note": fmt.Sprintf("check_code supports %s only so far; this %s code was not checked",
				strings.Join(supported, ", "), index.Display(lang, "")),
			"checked_references": 0, "indexed_imports": []string{}, "problems": []Obj{}, "warnings": []Obj{},
			"references": []string{}, "verdict": "not checked"}, nil
	}
	c := &checker{e: e, rq: rq, ctx: ctx}
	return c.run(code, label)
}

type checker struct {
	e   *Engine
	rq  *request
	ctx context.Context //nolint:containedctx // one check, one request
}

func (c *checker) has(q string, args ...any) (bool, error) {
	rows, err := c.e.DB.QueryContext(c.ctx, c.rq.scoped()+q, args...)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	return rows.Next(), rows.Err()
}

func (c *checker) one(q string, args ...any) (*Entry, error) {
	rows, err := c.e.entries(c.ctx, c.rq.scoped()+`SELECT `+entryCols+` FROM scoped WHERE `+q+` ORDER BY version_id, id LIMIT 1`, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (c *checker) otherVersions(fqnLike string) (Obj, error) {
	h, err := c.e.history(c.ctx, c.rq, c.rq.libs, fqnLike)
	if err != nil || len(h) == 0 {
		return nil, err
	}
	vs := make([]string, len(h))
	for i, x := range h {
		vs[i] = x["in_versions"].(string)
	}
	return Obj{"exists_in_other_versions": vs}, nil
}

func merge(dst, src Obj) Obj {
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func (c *checker) run(code string, label []string) (Obj, error) {
	pkgs, err := c.e.strings(c.ctx, c.rq.scoped()+`SELECT DISTINCT package FROM scoped`)
	if err != nil {
		return nil, err
	}
	allPkgs, err := c.e.strings(c.ctx, `SELECT DISTINCT package FROM symbols WHERE lib_id IN `+idList(c.rq.libs))
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, p := range allPkgs {
		if parts := strings.Split(p, "."); len(parts) >= 2 {
			roots = append(roots, parts[0]+"."+parts[1])
		}
	}
	type imported struct{ pkg, path string }
	imports := map[string]imported{}
	problems, ok := []Obj{}, []string{}
	refs := map[string]bool{}
	var newer []Obj
	newerSeen := map[string]bool{}
	if strings.HasPrefix(code, "\ufeff") {
		problems = append(problems, Obj{"line": 1, "problem": "file starts with a UTF-8 BOM; javac rejects it " +
			"(PowerShell 5 Set-Content/Out-File -Encoding utf8 adds one)"})
	}
	imps, calls, err := index.JavaCodeFacts(code)
	if err != nil {
		return nil, err
	}
	for _, im := range imps {
		imp := im.Text
		static := strings.HasPrefix(imp, "static ")
		imp = strings.TrimSpace(strings.ReplaceAll(imp, "static ", ""))
		if !slices.ContainsFunc(roots, func(r string) bool { return strings.HasPrefix(imp, r) }) {
			continue
		}
		if p, found := strings.CutSuffix(imp, ".*"); found {
			if !slices.Contains(pkgs, p) {
				problems = append(problems, Obj{"line": im.Line, "problem": fmt.Sprintf("package %s not in scope", p)})
			}
			continue
		}
		parts := strings.Split(imp, ".")
		pkg, rest := "", []string(nil)
		for i := len(parts) - 1; i > 0; i-- {
			if p := strings.Join(parts[:i], "."); slices.Contains(pkgs, p) {
				pkg, rest = p, parts[i:]
				break
			}
		}
		if rest == nil {
			sugg, err := c.suggestType(parts[len(parts)-1])
			if err != nil {
				return nil, err
			}
			ov, err := c.otherVersions(imp)
			if err != nil {
				return nil, err
			}
			problems = append(problems, merge(Obj{"line": im.Line, "problem": fmt.Sprintf("import %s: package not in scope", imp),
				"suggest": sugg}, ov))
			continue
		}
		if r := []rune(rest[0]); len(r) > 0 && unicode.IsLower(r[0]) { // a sub-package that does not exist
			sugg, err := c.suggestType(parts[len(parts)-1])
			if err != nil {
				return nil, err
			}
			problems = append(problems, Obj{"line": im.Line, "problem": fmt.Sprintf("import %s: package %s not in scope",
				imp, strings.Join(parts[:len(parts)-1], ".")), "suggest": sugg})
			continue
		}
		t, err := c.one(`package = ? AND name = ? AND kind IN `+typeKindsSQL, pkg, rest[0])
		if err != nil {
			return nil, err
		}
		if t == nil {
			sugg, err := c.suggestType(rest[0])
			if err != nil {
				return nil, err
			}
			ov, err := c.otherVersions(pkg + "." + rest[0])
			if err != nil {
				return nil, err
			}
			problems = append(problems, merge(Obj{"line": im.Line, "problem": fmt.Sprintf("import %s: no type %s in %s", imp, rest[0], pkg),
				"suggest": sugg}, ov))
			continue
		}
		if req, has := LanguageFields(t, c.rq.lv)["requires_newer_language"]; has {
			if lbl := t.Lib + "@" + t.LibVersion; !newerSeen[lbl] {
				newerSeen[lbl] = true
				newer = append(newer, Obj{"line": im.Line, "severity": "warning", "problem": fmt.Sprintf("%s is %s", lbl, req)})
			}
		}
		if static {
			member := rest[len(rest)-1]
			exists, err := c.has(`SELECT 1 FROM scoped WHERE package = ? AND owner = ? AND name = ?`, pkg,
				strings.Join(rest[:len(rest)-1], "."), member)
			if err != nil {
				return nil, err
			}
			if !exists && member != "*" {
				problems = append(problems, Obj{"line": im.Line, "problem": fmt.Sprintf("static import %s: no member %s", imp, member)})
			}
			continue
		}
		imports[rest[len(rest)-1]] = imported{pkg, strings.Join(rest, ".")}
		ok = append(ok, imp)
		refs[pkg+"."+strings.Join(rest, ".")] = true
	}
	checked := 0
	for _, call := range calls {
		if call.New {
			im, found := imports[call.Name]
			if !found {
				continue
			}
			checked++
			found2, err := c.checkMember(im.pkg, im.path, "<init>", call.Argc, false, call.Line)
			if err != nil {
				return nil, err
			}
			problems = append(problems, found2...)
			continue
		}
		tname, typed := call.Receiver, true
		if _, isImport := imports[call.Receiver]; !isImport {
			if call.ReceiverType == nil {
				typed = false
			} else {
				tname = *call.ReceiverType
			}
		}
		im, found := imports[tname]
		if !typed || tname == "" || !found {
			continue
		}
		checked++
		_, staticCall := imports[call.Receiver]
		got, err := c.checkMember(im.pkg, im.path, call.Name, call.Argc, staticCall, call.Line)
		if err != nil {
			return nil, err
		}
		problems = append(problems, got...)
		if !slices.ContainsFunc(got, func(p Obj) bool { return p["severity"] != "warning" }) {
			refs[im.pkg+"."+im.path+"#"+call.Name] = true
		}
	}
	problems = append(newer, problems...)
	warnings, errs := []Obj{}, []Obj{}
	for _, p := range problems {
		if p["severity"] == "warning" {
			warnings = append(warnings, p)
		} else {
			errs = append(errs, p)
		}
	}
	references := make([]string, 0, len(refs))
	for r := range refs {
		references = append(references, r)
	}
	slices.Sort(references)
	verdict := "ok"
	if len(errs) > 0 {
		verdict = fmt.Sprintf("%d problem(s)", len(errs))
	}
	return Obj{"scope": label, "checked": true, "checked_references": checked, "indexed_imports": ok, "problems": errs,
		"warnings": warnings, "references": references, "verdict": verdict}, nil
}

type typePath struct{ pkg, path string }

const pathExpr = `(owner || CASE WHEN owner = '' THEN '' ELSE '.' END || name)`

// supertypes are the indexed supertypes of a type, resolved by simple name within the request. external receives
// the names of supertypes that are not indexed (a JDK class, say): their members are unknown, so a member missing
// from the indexed part is not an error.
func (c *checker) supertypes(pkg, path string, depth int, external *[]string) ([]typePath, error) {
	if depth > 5 {
		*external = append(*external, "...") // hierarchy not followed to the end: unknown
		return nil, nil
	}
	row, err := c.one(`package = ? AND `+pathExpr+` = ? AND kind IN `+classlikeKindsSQL, pkg, path)
	if err != nil || row == nil {
		return nil, err
	}
	var clauses []string
	_ = json.Unmarshal([]byte(row.Extends), &clauses)
	var out []typePath
	for _, clause := range clauses {
		for _, nm := range supertypeNames(index.StripGenerics(clause)) {
			t, err := c.one(`name = ? AND kind IN ('class','interface','enum','record')`, nm)
			if err != nil {
				return nil, err
			}
			if t == nil {
				*external = append(*external, nm)
				continue
			}
			tp := typePath{t.Package, t.Name}
			if t.Owner != "" {
				tp.path = t.Owner + "." + t.Name
			}
			out = append(out, tp)
			more, err := c.supertypes(tp.pkg, tp.path, depth+1, external)
			if err != nil {
				return nil, err
			}
			out = append(out, more...)
		}
	}
	return out, nil
}

// supertypeNames finds the simple names of the (possibly qualified) types a clause names, as the Python era's
// (?<![\w.])(?:\w+\.)*([A-Z]\w*) did.
func supertypeNames(s string) []string {
	var out []string
	for pos := 0; pos <= len(s); {
		loc := supertypeName.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		start := pos + loc[0]
		if start > 0 {
			if prev := s[start-1]; prev == '.' || prev == '_' || prev >= '0' && prev <= '9' || prev >= 'a' && prev <= 'z' || prev >= 'A' && prev <= 'Z' {
				pos = start + 1
				continue
			}
		}
		out = append(out, s[pos+loc[2]:pos+loc[3]])
		pos += max(loc[1], loc[0]+1)
	}
	return out
}

func (c *checker) checkMember(pkg, path, name string, argc int, staticCall bool, line int) ([]Obj, error) {
	var external []string
	owners := []typePath{{pkg, path}}
	if name != "<init>" {
		more, err := c.supertypes(pkg, path, 0, &external)
		if err != nil {
			return nil, err
		}
		owners = append(owners, more...)
		if slices.Contains(objectMethods, name) {
			return nil, nil
		}
		if slices.Contains(enumMethods, name) {
			for _, o := range owners {
				isEnum, err := c.has(`SELECT 1 FROM scoped WHERE package = ? AND `+pathExpr+` = ? AND kind = 'enum'`, o.pkg, o.path)
				if err != nil {
					return nil, err
				}
				if isEnum {
					return nil, nil
				}
			}
		}
	}
	var cands []Entry
	for _, o := range owners {
		var rows []Entry
		var err error
		if name == "<init>" {
			rows, err = c.e.entries(c.ctx, c.rq.scoped()+`SELECT `+entryCols+` FROM scoped WHERE package = ? AND owner = ?
				AND kind = 'constructor' ORDER BY version_id, id`, o.pkg, o.path)
		} else {
			rows, err = c.e.entries(c.ctx, c.rq.scoped()+`SELECT `+entryCols+` FROM scoped WHERE package = ? AND owner = ?
				AND name = ? AND kind = 'method' ORDER BY version_id, id`, o.pkg, o.path, name)
		}
		if err != nil {
			return nil, err
		}
		cands = append(cands, rows...)
	}
	label := path + "." + name
	if len(cands) == 0 {
		if name == "<init>" || len(external) > 0 {
			return nil, nil // implicit default constructor, or inherited from a supertype that is not indexed
		}
		names, err := c.e.strings(c.ctx, c.rq.scoped()+`SELECT DISTINCT name FROM scoped WHERE package = ? AND owner = ? AND kind = 'method'`, pkg, path)
		if err != nil {
			return nil, err
		}
		slices.Sort(names)
		slices.SortStableFunc(names, func(a, b string) int { return cmpDesc(similar(a, name), similar(b, name)) })
		issue := Obj{"line": line, "problem": label + ": no such method in scope", "did_you_mean": names[:min(5, len(names))]}
		hist, err := c.e.history(c.ctx, c.rq, c.rq.libs, pkg+"."+path+"."+name)
		if err != nil {
			return nil, err
		}
		if len(hist) > 0 {
			var vs []string
			for _, h := range hist {
				vs = append(vs, fmt.Sprintf("%s  [%s]", h["signature"], h["in_versions"]))
			}
			issue["exists_in_other_versions"] = vs
		}
		return []Obj{issue}, nil
	}
	var fits []Entry
	sigs := func(es []Entry) []string {
		out := make([]string, len(es))
		for i := range es {
			out[i] = es[i].Signature
		}
		return out
	}
	for _, cd := range cands {
		var ps []struct {
			Varargs bool `json:"varargs"`
		}
		_ = json.Unmarshal([]byte(cd.Params), &ps)
		if len(ps) == argc || (len(ps) > 0 && ps[len(ps)-1].Varargs && argc >= len(ps)-1) {
			fits = append(fits, cd)
		}
	}
	if len(fits) == 0 {
		if len(external) > 0 && name != "<init>" {
			return nil, nil // a supertype that is not indexed may declare the overload with this arity
		}
		return []Obj{{"line": line, "problem": fmt.Sprintf("%s: no overload takes %d argument(s)", label, argc), "overloads": sigs(cands)}}, nil
	}
	if !slices.ContainsFunc(fits, func(f Entry) bool { return f.Visibility != "private" }) {
		return []Obj{{"line": line, "problem": label + " is private"}}, nil
	}
	if staticCall && name != "<init>" && !slices.ContainsFunc(fits, func(f Entry) bool { return f.IsStatic }) {
		return []Obj{{"line": line, "problem": label + " is an instance method, called statically", "overloads": sigs(fits)}}, nil
	}
	if !slices.ContainsFunc(fits, func(f Entry) bool { return f.Deprecated == nil }) {
		p := label + " is deprecated"
		if r := *fits[0].Deprecated; r != "" {
			p += ": " + r
		}
		return []Obj{{"line": line, "severity": "warning", "problem": p}}, nil
	}
	return nil, nil
}

func (c *checker) suggestType(name string) ([]string, error) {
	rows, err := c.e.DB.QueryContext(c.ctx, c.rq.scoped()+`SELECT fqn, name FROM scoped WHERE kind IN `+typeKindsSQL+` ORDER BY version_id, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	type cand struct {
		fqn   string
		score float64
	}
	var cs []cand
	for rows.Next() {
		var fqn, nm string
		if err := rows.Scan(&fqn, &nm); err != nil {
			return nil, err
		}
		cs = append(cs, cand{fqn, similar(nm, name)})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(cs, func(a, b cand) int { return cmpDesc(a.score, b.score) })
	out := []string{}
	for _, x := range cs[:min(3, len(cs))] {
		out = append(out, x.fqn)
	}
	return out, nil
}
