package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"codeatlas/internal/domain"
	"codeatlas/internal/index"
)

// Libraries lists the libraries of the caller's scope by alias, with their indexed releases.
func (e *Engine) Libraries(ctx context.Context, sc Scope) ([]Obj, error) {
	out := []Obj{}
	for _, en := range sc.Entries() {
		rs, err := e.Releases(ctx, en.LibraryID)
		if err != nil {
			return nil, err
		}
		vs := make([]Obj, 0, len(rs))
		for _, r := range rs {
			n, err := e.ReleaseSize(ctx, r.ID)
			if err != nil {
				return nil, err
			}
			vs = append(vs, Obj{"version": r.Version, "symbols": n, "language_version": r.LanguageVersion,
				"language_version_source": r.LanguageVersionSource})
		}
		o := Obj{"name": en.Alias, "language": en.Language, "latest": nil, "versions": vs}
		if len(rs) > 0 {
			o["latest"] = rs[len(rs)-1].Version
		}
		if en.Version != "" {
			o["pinned"] = en.Version
		}
		out = append(out, o)
	}
	return out, nil
}

// rowsFor finds the entries a name means in the request: an exact fqn, "Owner.member" or "pkg.Owner.member", else a
// type's simple name.
func (e *Engine) rowsFor(ctx context.Context, rq *request, fqn string) ([]Entry, error) {
	q := rq.scoped() + `SELECT ` + entryCols + ` FROM scoped `
	rows, err := e.entries(ctx, q+`WHERE fqn = ? ORDER BY id`, fqn)
	if err != nil || len(rows) > 0 || strings.Contains(fqn, "#") {
		return rows, err
	}
	if i := strings.LastIndex(fqn, "."); i >= 0 {
		owner, name := fqn[:i], fqn[i+1:]
		if rows, err = e.entries(ctx, q+`WHERE (package || '.' || owner) = ? AND name = ? ORDER BY id`, owner, name); err != nil || len(rows) > 0 {
			return rows, err
		}
		if rows, err = e.entries(ctx, q+`WHERE owner = ? AND name = ? AND kind IN ('method','constructor','field') ORDER BY id`,
			simpleName(owner), name); err != nil || len(rows) > 0 {
			return rows, err
		}
	}
	return e.entries(ctx, q+`WHERE name = ? AND kind IN `+typeKindsSQL+` ORDER BY id`, simpleName(fqn))
}

// Lookup names the libraries, language and language version a lookup reads.
type Lookup struct {
	Libraries                 []string
	Language, LanguageVersion string
}

func notesOf(ctx context.Context, db *sql.DB, lib int64, fqn string) ([]Obj, error) {
	rows, err := db.QueryContext(ctx, `SELECT text, author, kind, version_range FROM notes WHERE lib_id = ? AND fqn = ?
		ORDER BY created_at, id`, lib, fqn)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Obj
	for rows.Next() {
		var text, author, kind, versions string
		if err := rows.Scan(&text, &author, &kind, &versions); err != nil {
			return nil, err
		}
		out = append(out, Obj{"text": text, "author": author, "kind": kind, "versions": versions})
	}
	return out, rows.Err()
}

// Symbol is the full detail of a method or field (all overloads), or a type's outline for a type name.
func (e *Engine) Symbol(ctx context.Context, sc Scope, fqn string, includeSource bool, l Lookup) (Obj, error) {
	rq, err := e.resolve(ctx, sc, l.Libraries, l.Language, l.LanguageVersion)
	if err != nil {
		return nil, err
	}
	rows, err := e.rowsFor(ctx, rq, fqn)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		label, err := e.scopeLabel(ctx, rq)
		if err != nil {
			return nil, err
		}
		hist, err := e.history(ctx, rq, rq.libs, fqn)
		if err != nil {
			return nil, err
		}
		return Obj{"error": fmt.Sprintf("no symbol '%s' in scope", fqn), "scope": label,
			"hint": "use search; or the symbol may only exist in another version (see history)", "history": hist}, nil
	}
	if isType(rows[0].Kind) {
		return e.TypeOutline(ctx, sc, rows[0].FQN, false, l)
	}
	overloads := []Obj{}
	for i := range rows {
		r := &rows[i]
		vs, err := e.VersionsOf(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		o := Summarize(r, nil, nil, vs, rq.lv)
		var throws any
		_ = json.Unmarshal([]byte(r.Throws), &throws)
		o["modifiers"], o["throws"], o["location"] = r.Modifiers, throws, fmt.Sprintf("%s:%d", r.File, r.LineStart)
		if includeSource {
			o["source"] = r.Source
		}
		ex, err := e.callsites(ctx, `SELECT file, line, enclosing, snippet FROM callsites WHERE symbol_id = ? AND version_id IN `+
			idList(rq.ids)+` ORDER BY length(snippet), id LIMIT 3`, r.ID)
		if err != nil {
			return nil, err
		}
		o["usage_examples"] = ex
		notes, err := notesOf(ctx, e.DB, r.LibID, r.FQN)
		if err != nil {
			return nil, err
		}
		if len(notes) > 0 {
			o["notes"] = notes
		}
		d, err := index.Summary(ctx, e.DB, r.ID)
		if err != nil {
			return nil, err
		}
		if d != "" {
			o["summary"] = d // written by an agent: a hint, the source is the truth
		}
		overloads = append(overloads, o)
	}
	return Obj{"fqn": rows[0].FQN, "overloads": overloads}, nil
}

func (e *Engine) callsites(ctx context.Context, q string, args ...any) ([]Obj, error) {
	rows, err := e.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Obj{}
	for rows.Next() {
		var file, enclosing, snippet string
		var line int
		if err := rows.Scan(&file, &line, &enclosing, &snippet); err != nil {
			return nil, err
		}
		out = append(out, Obj{"file": file, "line": line, "enclosing": enclosing, "snippet": snippet})
	}
	return out, rows.Err()
}

func sigLine(m *Entry) string {
	if m.Deprecated != nil {
		return "[DEPRECATED] " + m.Signature
	}
	return m.Signature
}

// TypeOutline is a class, interface, enum or annotation outline: constructors, static and instance methods, fields,
// nested types, known subtypes, declarations using the annotation, and an example declaration.
func (e *Engine) TypeOutline(ctx context.Context, sc Scope, fqn string, includePrivate bool, l Lookup) (Obj, error) {
	rq, err := e.resolve(ctx, sc, l.Libraries, l.Language, l.LanguageVersion)
	if err != nil {
		return nil, err
	}
	rows, err := e.rowsFor(ctx, rq, fqn)
	if err != nil {
		return nil, err
	}
	var t *Entry
	for i := range rows {
		if isType(rows[i].Kind) {
			t = &rows[i]
			break
		}
	}
	if t == nil {
		label, err := e.scopeLabel(ctx, rq)
		if err != nil {
			return nil, err
		}
		hist, err := e.history(ctx, rq, rq.libs, fqn)
		if err != nil {
			return nil, err
		}
		return Obj{"error": fmt.Sprintf("no type '%s' in scope", fqn), "scope": label, "history": hist}, nil
	}
	path := t.Name
	if t.Owner != "" {
		path = t.Owner + "." + t.Name
	}
	vis := ""
	if !includePrivate {
		vis = "AND visibility IN ('public','protected')"
	}
	members, err := e.entries(ctx, rq.scoped()+`SELECT `+entryCols+` FROM scoped WHERE id IN (SELECT id FROM symbols
		WHERE lib_id = ? AND package = ? AND owner = ? `+vis+`) ORDER BY kind, line_start, id`, t.LibID, t.Package, path)
	if err != nil {
		return nil, err
	}
	cands, err := e.entries(ctx, rq.scoped()+`SELECT `+entryCols+` FROM scoped WHERE id IN (SELECT id FROM symbols
		WHERE lib_id = ? AND kind IN `+classlikeKindsSQL+` AND extends LIKE ?) ORDER BY version_id, id`, t.LibID, "%"+t.Name+"%")
	if err != nil {
		return nil, err
	}
	subtypes := []string{}
	for i := range cands {
		var ext []string
		_ = json.Unmarshal([]byte(cands[i].Extends), &ext)
		if mentions(index.StripGenerics(strings.Join(ext, " ")), t.Name) && len(subtypes) < 15 {
			subtypes = append(subtypes, cands[i].FQN)
		}
	}
	vs, err := e.VersionsOf(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	imp := ImportLine(t.LibLanguage, t.Package, t.Owner, t.Name)
	if strings.Contains(path, ".") {
		imp += "  // nested: " + path
	}
	out := Obj{"fqn": t.FQN, "kind": t.Kind, "declaration": t.Signature, "library": t.Lib + "@" + t.LibVersion,
		"in_versions": compactVersions(vs), "import": imp, "doc": t.Javadoc,
		"location": fmt.Sprintf("%s:%d", t.File, t.LineStart), "known_subtypes": subtypes}
	for k, v := range LanguageFields(t, rq.lv) {
		out[k] = v
	}
	if t.Deprecated != nil {
		out["deprecated"] = deprecatedValue(t.Deprecated)
	}
	ctors, statics, instance, fields, nested := []string{}, []string{}, []string{}, []string{}, []string{}
	for i := range members {
		m := &members[i]
		switch {
		case m.Kind == "constructor":
			ctors = append(ctors, sigLine(m))
		case m.Kind == "method" && m.IsStatic:
			statics = append(statics, sigLine(m))
		case m.Kind == "method":
			instance = append(instance, sigLine(m))
		case m.Kind == "field":
			fields = append(fields, sigLine(m))
		case isType(m.Kind):
			nested = append(nested, m.FQN)
		}
	}
	out["constructors"], out["static_methods"], out["instance_methods"], out["fields"], out["nested_types"] =
		ctors, statics, instance, fields, nested
	lines := map[string][]string{}
	var annotated []Obj
	if t.Kind == "annotation" {
		if annotated, err = e.annotatedWith(ctx, rq, t.LibID, t.Name, lines); err != nil {
			return nil, err
		}
		out["annotated_declarations"] = annotated[:min(10, len(annotated))]
	}
	if len(subtypes) > 0 || t.Kind == "annotation" {
		ex := ""
		if len(annotated) > 0 {
			ex = annotated[0]["fqn"].(string)
		} else if len(subtypes) > 0 {
			ex = subtypes[0]
		}
		if ex != "" {
			src, err := e.typeHead(ctx, rq, ex, lines)
			if err != nil {
				return nil, err
			}
			if src != "" {
				out["example_declaration"] = src
			}
		}
	}
	notes, err := notesOf(ctx, e.DB, t.LibID, t.FQN)
	if err != nil {
		return nil, err
	}
	if len(notes) > 0 {
		out["notes"] = notes
	}
	return out, nil
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// mentions reports whether name occurs in s as a whole name: not preceded by a word character or a dot, not
// followed by a word character.
func mentions(s, name string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], name)
		if j < 0 {
			return false
		}
		a, b := i+j, i+j+len(name)
		before, after := ' ', ' '
		if a > 0 {
			before = []rune(s[:a])[len([]rune(s[:a]))-1]
		}
		if b < len(s) {
			after = []rune(s[b:])[0]
		}
		if !isWord(before) && before != '.' && !isWord(after) {
			return true
		}
		i = a + 1
	}
}

func (e *Engine) fileLines(ctx context.Context, cache map[string][]string, release int64, file string) ([]string, error) {
	k := fmt.Sprintf("%d\x00%s", release, file)
	if l, ok := cache[k]; ok {
		return l, nil
	}
	var content string
	err := e.DB.QueryRowContext(ctx, `SELECT content FROM files WHERE version_id = ? AND path = ?`, release, file).Scan(&content)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	cache[k] = index.SplitLines(content)
	return cache[k], nil
}

func (e *Engine) annotatedWith(ctx context.Context, rq *request, lib int64, anno string, cache map[string][]string) ([]Obj, error) {
	rows, err := e.entries(ctx, rq.scoped()+`SELECT `+entryCols+` FROM scoped WHERE lib_id = ? AND kind IN
		('class','interface','enum','record','struct','method','field') ORDER BY file, version_id, id`, lib)
	if err != nil {
		return nil, err
	}
	re := regexp.MustCompile(`@` + regexp.QuoteMeta(anno) + `\b`)
	out := []Obj{}
	for i := range rows {
		r := &rows[i]
		lines, err := e.fileLines(ctx, cache, r.VersionID, r.File)
		if err != nil {
			return nil, err
		}
		var chunk []string
		for j := max(0, r.LineStart-1); j < min(len(lines), r.LineStart+7); j++ {
			chunk = append(chunk, lines[j])
			if strings.ContainsAny(lines[j], "{;") {
				break
			}
		}
		if re.MatchString(strings.Join(chunk, "\n")) {
			out = append(out, Obj{"fqn": r.FQN, "kind": r.Kind, "location": fmt.Sprintf("%s:%d", r.File, r.LineStart)})
		}
	}
	return out, nil
}

// typeHead is the declaration and first lines of a type's source (how it implements or annotates).
func (e *Engine) typeHead(ctx context.Context, rq *request, fqn string, cache map[string][]string) (string, error) {
	rows, err := e.entries(ctx, rq.scoped()+`SELECT `+entryCols+` FROM scoped WHERE fqn = ? ORDER BY id LIMIT 1`, fqn)
	if err != nil || len(rows) == 0 {
		return "", err
	}
	r := rows[0]
	lines, err := e.fileLines(ctx, cache, r.VersionID, r.File)
	if err != nil {
		return "", err
	}
	a := r.LineStart - 1
	b := min(r.LineEnd, a+40, len(lines))
	if a < 0 || a >= b {
		return "", nil
	}
	return strings.Join(lines[a:b], "\n"), nil
}

// Usages are real call sites of a method, or of any member of a type, inside the request's releases.
func (e *Engine) Usages(ctx context.Context, sc Scope, fqn string, limit int, l Lookup) ([]Obj, error) {
	rq, err := e.resolve(ctx, sc, l.Libraries, l.Language, l.LanguageVersion)
	if err != nil {
		return nil, err
	}
	rows, err := e.rowsFor(ctx, rq, fqn)
	if err != nil || len(rows) == 0 {
		return []Obj{}, err
	}
	if t := rows[0]; isType(t.Kind) {
		path := t.Name
		if t.Owner != "" {
			path = t.Owner + "." + t.Name
		}
		return e.callsites(ctx, `SELECT c.file, c.line, c.enclosing, c.snippet FROM callsites c JOIN symbols s ON s.id = c.symbol_id
			WHERE c.version_id IN `+idList(rq.ids)+` AND s.lib_id = ? AND s.package = ? AND s.owner = ? AND c.enclosing NOT LIKE ?
			ORDER BY c.file, c.id LIMIT ?`, t.LibID, t.Package, path, t.FQN+"%", limit)
	}
	ids := make([]int64, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	return e.callsites(ctx, `SELECT file, line, enclosing, snippet FROM callsites WHERE version_id IN `+idList(rq.ids)+
		` AND symbol_id IN `+idList(ids)+` ORDER BY id LIMIT ?`, limit)
}

// History lists every indexed variant of a name across all releases of the scope's libraries (narrowed by
// libraries), with the versions each exists in.
func (e *Engine) History(ctx context.Context, sc Scope, fqn string, libraries []string) ([]Obj, error) {
	rq := &request{aliases: map[int64]string{}}
	for _, en := range sc.Entries() {
		rq.aliases[en.LibraryID] = en.Alias
		rq.libs = append(rq.libs, en.LibraryID)
	}
	libs := rq.libs
	if len(libraries) > 0 {
		picked, err := domain.NarrowEntries(sc.Entries(), libraries)
		if err != nil {
			return nil, InputError(err.Error())
		}
		libs = nil
		for _, p := range picked {
			libs = append(libs, p.LibraryID)
		}
	}
	return e.history(ctx, rq, libs, fqn)
}

type symRow struct {
	id, lib             int64
	signature, fqn, key string
	deprecated          *string
}

func (e *Engine) symbols(ctx context.Context, q string, args ...any) ([]symRow, error) {
	rows, err := e.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []symRow
	for rows.Next() {
		var r symRow
		if err := rows.Scan(&r.id, &r.lib, &r.signature, &r.fqn, &r.key, &r.deprecated); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (e *Engine) history(ctx context.Context, rq *request, libs []int64, fqn string) ([]Obj, error) {
	const cols = `SELECT id, lib_id, signature, fqn, key, deprecated FROM symbols WHERE `
	rows, err := e.symbols(ctx, cols+`fqn = ? AND lib_id IN `+idList(libs)+` ORDER BY id`, fqn)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 && !strings.Contains(fqn, "#") {
		if i := strings.LastIndex(fqn, "."); i >= 0 {
			owner, name := fqn[:i], fqn[i+1:]
			if rows, err = e.symbols(ctx, cols+`lib_id IN `+idList(libs)+` AND (owner = ? OR (package || '.' || owner) = ?)
				AND name = ? ORDER BY id`, simpleName(owner), owner, name); err != nil {
				return nil, err
			}
		}
	}
	out := []Obj{}
	for _, r := range rows {
		vs, err := e.VersionsOf(ctx, r.id)
		if err != nil {
			return nil, err
		}
		if len(vs) == 0 {
			continue
		}
		o := Obj{"library": rq.aliases[r.lib], "signature": r.signature, "in_versions": compactVersions(vs)}
		if r.deprecated != nil {
			o["deprecated"] = deprecatedValue(r.deprecated)
		}
		out = append(out, o)
	}
	slices.SortStableFunc(out, func(a, b Obj) int { return strings.Compare(a["in_versions"].(string), b["in_versions"].(string)) })
	return out, nil
}

// DiffLimit bounds each list of a version diff.
const DiffLimit = 200

// Diff lists the public API changes between two indexed versions of one of the scope's libraries: added, removed,
// changed, newly deprecated.
func (e *Engine) Diff(ctx context.Context, sc Scope, library, from, to string) (Obj, error) {
	var en *domain.ScopeEntry
	for _, x := range sc.Entries() {
		if x.Alias == library {
			en = &x
			break
		}
	}
	if en == nil {
		return nil, inputf("%s '%s'", domain.ErrUnknownLibrary, library)
	}
	rs, err := e.Releases(ctx, en.LibraryID)
	if err != nil {
		return nil, err
	}
	byVersion := map[string]Release{}
	var names []string
	for _, r := range rs {
		byVersion[r.Version] = r
		names = append(names, r.Version)
	}
	for _, v := range []string{from, to} {
		if _, ok := byVersion[v]; !ok {
			return nil, inputf("%s has no indexed version '%s' (indexed: %s)", library, v, strings.Join(names, ", "))
		}
	}
	a, b := byVersion[from], byVersion[to]
	type api struct {
		id                                                                       int64
		fqn, signature, modifiers, throws, javadoc, source, annotations, extends string
		deprecated                                                               *string
	}
	read := func(release int64) (map[string]api, error) {
		rows, err := e.DB.QueryContext(ctx, `SELECT s.key, s.id, s.fqn, s.signature, s.modifiers, s.throws, s.javadoc, s.source,
			s.annotations, s.extends, s.deprecated FROM symbol_versions sv JOIN symbols s ON s.id = sv.symbol_id
			WHERE sv.version_id = ? AND s.visibility IN ('public','protected') ORDER BY sv.symbol_id`, release)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		out := map[string]api{}
		for rows.Next() {
			var k string
			var x api
			if err := rows.Scan(&k, &x.id, &x.fqn, &x.signature, &x.modifiers, &x.throws, &x.javadoc, &x.source,
				&x.annotations, &x.extends, &x.deprecated); err != nil {
				return nil, err
			}
			out[k] = x
		}
		return out, rows.Err()
	}
	av, err := read(a.ID)
	if err != nil {
		return nil, err
	}
	bv, err := read(b.ID)
	if err != nil {
		return nil, err
	}
	added, removed := []string{}, []string{}
	for _, k := range sortedStrings(bv) {
		if _, ok := av[k]; !ok {
			added = append(added, bv[k].fqn+"  "+bv[k].signature)
		}
	}
	for _, k := range sortedStrings(av) {
		if _, ok := bv[k]; !ok {
			removed = append(removed, av[k].fqn+"  "+av[k].signature)
		}
	}
	changed, deprecated := []Obj{}, []Obj{}
	for _, k := range sortedStrings(av) {
		y, ok := bv[k]
		x := av[k]
		if !ok || x.id == y.id {
			continue
		}
		if x.deprecated == nil && y.deprecated != nil {
			deprecated = append(deprecated, Obj{"fqn": y.fqn, "reason": *y.deprecated})
		}
		var what []string
		for _, f := range []struct {
			name string
			x, y string
		}{{"signature", x.signature, y.signature}, {"modifiers", x.modifiers, y.modifiers}, {"throws", x.throws, y.throws},
			{"javadoc", x.javadoc, y.javadoc}, {"source", x.source, y.source}, {"annotations", x.annotations, y.annotations},
			{"deprecated", strOr(x.deprecated, "\x00"), strOr(y.deprecated, "\x00")}, {"extends", x.extends, y.extends}} {
			if f.x != f.y {
				what = append(what, f.name)
			}
		}
		if len(what) == 0 {
			what = []string{"members/context"}
		}
		o := Obj{"fqn": y.fqn, "changed": what}
		if slices.Contains(what, "signature") || slices.Contains(what, "modifiers") {
			o["from"], o["to"] = x.signature, y.signature
		}
		changed = append(changed, o)
	}
	slices.Sort(added)
	slices.Sort(removed)
	// a removed overload often reappears with other parameter types: pair them up by fqn
	gone := map[string]bool{}
	for _, r := range removed {
		f, _, _ := strings.Cut(r, "  ")
		gone[f] = true
	}
	movedSet := map[string]bool{}
	for _, r := range added {
		if f, _, _ := strings.Cut(r, "  "); gone[f] {
			movedSet[f] = true
		}
	}
	moved := make([]string, 0, len(movedSet))
	for f := range movedSet {
		moved = append(moved, f)
	}
	slices.Sort(moved)
	slices.SortStableFunc(changed, func(p, q Obj) int { return strings.Compare(p["fqn"].(string), q["fqn"].(string)) })
	out := Obj{"library": library, "from": from, "to": to,
		"summary": Obj{"added": len(added), "removed": len(removed), "changed": len(changed), "newly_deprecated": len(deprecated)},
		"removed": removed[:min(DiffLimit, len(removed))], "added": added[:min(DiffLimit, len(added))],
		"signature_changed_same_name": moved[:min(DiffLimit, len(moved))],
		"newly_deprecated":            deprecated[:min(DiffLimit, len(deprecated))],
		"changed":                     changed[:min(DiffLimit, len(changed))]}
	if strOr(a.LanguageVersion, "\x00") != strOr(b.LanguageVersion, "\x00") {
		out["language_version"] = Obj{"from": a.LanguageVersion, "to": b.LanguageVersion}
	}
	return out, nil
}

func sortedStrings[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// LibrariesWith lists which of the libraries have an entry named exactly fqn.
func (e *Engine) LibrariesWith(ctx context.Context, libs []int64, fqn string) ([]int64, error) {
	q := `SELECT DISTINCT lib_id FROM symbols WHERE fqn = ? AND lib_id IN ` + idList(libs) + ` ORDER BY lib_id` //nolint:gosec // G202: integer id list
	rows, err := e.DB.QueryContext(ctx, q, fqn)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// KeysOf lists the distinct keys of a library's entries named fqn.
func (e *Engine) KeysOf(ctx context.Context, lib int64, fqn string) ([]string, error) {
	return e.strings(ctx, `SELECT DISTINCT key FROM symbols WHERE lib_id = ? AND fqn = ? ORDER BY key`, lib, fqn)
}
