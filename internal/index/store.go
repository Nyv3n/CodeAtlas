package index

import (
	"context"
	"crypto/sha1" //nolint:gosec // G505: a content fingerprint for sharing unchanged entries, not a security hash
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// BuildFiles are the file names language-version detection reads (plus any *.csproj).
var BuildFiles = []string{"build.gradle", "build.gradle.kts", "pom.xml", "Directory.Build.props"}

// IsBuildFile reports whether path names a build file.
func IsBuildFile(path string) bool {
	name := path[strings.LastIndexAny(path, `/\`)+1:]
	return slices.Contains(BuildFiles, name) || strings.HasSuffix(strings.ToLower(name), ".csproj")
}

func ftsName(library int64) string { return "fts_" + strconv.FormatInt(library, 10) }

// Txer runs a function in one write transaction (the kit's sqlitex.DB).
type Txer interface {
	InTx(ctx context.Context, f func(*sql.Tx) error) error
}

// Release is one release to (re)build from source texts.
type Release struct {
	Library         int64
	Language        string            // the library's language
	Version         string            // the release's version
	Sources         map[string]string // relative path → file text; files the extractor does not handle are ignored
	BuildFiles      map[string]string // relative path → text, for language-version detection
	LanguageVersion string            // declared language version ("" = keep the release's, or detect)
	Channel         string            // upload, git, agent, api, hook (default upload)
	SourceRef       *string
	IndexedBy       *int64
	Now             func() time.Time // default time.Now
}

// Added is a public or protected entry the release did not have before (what hints link searches to).
type Added struct {
	Key, FQN, Kind, Name, Owner, Javadoc string
	ID                                   int64
}

// Report is what writing a release did.
type Report struct {
	Version, Language                      string
	LanguageVersion, LanguageVersionSource *string
	Files, Symbols                         int
	NewEntries, Reused, Removed            int
	Callsites, Resolved                    int
	Added                                  []Added
}

// WriteRelease (re)builds one release in one transaction: other readers see the old state or the new one, never a
// mix. Entries are matched by key and content hash, so unchanged code keeps its entry (and its vector) across
// re-indexing and releases; entries no release contains any more are pruned. Parsing happens before the transaction.
func WriteRelease(ctx context.Context, db Txer, rel Release) (Report, error) {
	ext, ok := ForLanguage(rel.Language)
	if !ok {
		return Report{}, fmt.Errorf("index: no extractor for %q", rel.Language)
	}
	var declared *string
	if rel.LanguageVersion != "" {
		c, ok := Canonical(rel.Language, rel.LanguageVersion)
		if !ok {
			return Report{}, fmt.Errorf("index: not a language version: %q", rel.LanguageVersion)
		}
		declared = &c
	}
	if rel.Channel == "" {
		rel.Channel = "upload"
	}
	if rel.Now == nil {
		rel.Now = time.Now
	}
	sources := map[string]string{}
	paths := make([]string, 0, len(rel.Sources))
	for p, text := range rel.Sources {
		if handles(ext, p) {
			sources[p] = text
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	facts := make([]FileFacts, 0, len(paths))
	for _, p := range paths {
		f, err := ext.Parse([]byte(sources[p]), p)
		if err != nil {
			return Report{}, fmt.Errorf("index: %s: %w", p, err)
		}
		facts = append(facts, f)
	}
	var syms []*Symbol
	for i := range facts {
		for j := range facts[i].Symbols {
			syms = append(syms, &facts[i].Symbols[j])
		}
	}
	w := &writer{rel: rel, ext: ext, sources: sources, paths: paths, facts: facts, syms: syms,
		entries: Entries(ext, syms, sources), declared: declared}
	w.calls, w.resolved = ResolveCalls(facts, syms)
	err := db.InTx(ctx, func(tx *sql.Tx) error { return w.write(ctx, tx) })
	return w.rep, err
}

func handles(ext Extractor, path string) bool {
	for _, e := range ext.Extensions() {
		if strings.HasSuffix(path, e) {
			return true
		}
	}
	return false
}

type writer struct {
	rel      Release
	ext      Extractor
	sources  map[string]string
	paths    []string
	facts    []FileFacts
	syms     []*Symbol
	entries  []Entry
	calls    []ResolvedCall
	resolved int
	declared *string
	rep      Report
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func list[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}

func (w *writer) write(ctx context.Context, tx *sql.Tx) error {
	lib, fts := w.rel.Library, ftsName(w.rel.Library)
	exec := func(q string, args ...any) (sql.Result, error) { return tx.ExecContext(ctx, q, args...) }
	if _, err := exec(`CREATE VIRTUAL TABLE IF NOT EXISTS ` + fts + ` USING fts5(name_words, signature, doc, context, tokenize='porter')`); err != nil {
		return err
	}
	var verID int64
	var oldLV *string
	err := tx.QueryRowContext(ctx, `SELECT id, language_version FROM versions WHERE lib_id = ? AND version = ?`, lib, w.rel.Version).Scan(&verID, &oldLV)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var lv, lvSrc *string
	switch {
	case w.declared != nil:
		src := "declared"
		lv, lvSrc = w.declared, &src
	case exists && oldLV != nil && *oldLV != "":
		// keep what the release has
	default:
		if v, src := DetectLanguageVersion(w.rel.Language, w.sources, w.rel.BuildFiles); v != "" {
			lv, lvSrc = &v, &src
		}
	}
	now := w.rel.Now().UnixMilli()
	before := map[string]bool{}
	if exists {
		if before, err = releaseKeys(ctx, tx, verID); err != nil {
			return err
		}
		for _, t := range []string{"symbol_versions", "callsites", "files"} {
			if _, err := exec(`DELETE FROM `+t+` WHERE version_id = ?`, verID); err != nil {
				return err
			}
		}
		if _, err := exec(`UPDATE versions SET indexed_at = ?, status = 'ready', channel = ?, source_ref = ?, indexed_by = ? WHERE id = ?`,
			now, w.rel.Channel, w.rel.SourceRef, w.rel.IndexedBy, verID); err != nil {
			return err
		}
		if lv != nil {
			if _, err := exec(`UPDATE versions SET language_version = ?, language_version_source = ? WHERE id = ?`, lv, lvSrc, verID); err != nil {
				return err
			}
		}
	} else {
		res, err := exec(`INSERT INTO versions (lib_id, version, status, indexed_at, language_version, language_version_source, channel,
            source_ref, indexed_by) VALUES (?, ?, 'ready', ?, ?, ?, ?, ?, ?)`, lib, w.rel.Version, now, lv, lvSrc, w.rel.Channel,
			w.rel.SourceRef, w.rel.IndexedBy)
		if err != nil {
			return err
		}
		if verID, err = res.LastInsertId(); err != nil {
			return err
		}
	}
	for _, p := range w.paths {
		if _, err := exec(`INSERT INTO files (version_id, path, content) VALUES (?, ?, ?)`, verID, p, w.sources[p]); err != nil {
			return err
		}
	}
	existing, err := existingEntries(ctx, tx, lib)
	if err != nil {
		return err
	}
	ids := make(map[*Symbol]int64, len(w.syms))
	newEntries := 0
	for i, s := range w.syms {
		e := w.entries[i]
		row := []any{s.Kind, s.Package, s.Owner, s.Name, s.FQN(), s.Signature(), strings.Join(s.Modifiers, " "), s.Visibility(),
			boolInt(s.IsStatic()), s.ReturnType, jsonOf(list(s.Params)), jsonOf(list(s.Throws)), jsonOf(list(s.Extends)), s.Javadoc,
			s.Source, jsonOf(list(s.Calls)), e.Context, jsonOf(list(s.Annotations)), e.Deprecation}
		sum := sha1.Sum([]byte(jsonOf(row))) //nolint:gosec // G401: content fingerprint
		hash := hex.EncodeToString(sum[:])
		sid, ok := existing[e.Key+"\x00"+hash]
		if !ok {
			res, err := exec(`INSERT INTO symbols (lib_id, key, content_hash, kind, package, owner, name, fqn, signature, modifiers, visibility,
                is_static, return_type, params, throws, extends, javadoc, source, calls, search_text, annotations, deprecated)
                VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, append([]any{lib, e.Key, hash}, row...)...)
			if err != nil {
				return err
			}
			if sid, err = res.LastInsertId(); err != nil {
				return err
			}
			existing[e.Key+"\x00"+hash] = sid
			newEntries++
			doc, err := ftsDoc(ctx, tx, lib, e.Key, hash, s.Javadoc)
			if err != nil {
				return err
			}
			if _, err := exec(`INSERT INTO `+fts+` (rowid, name_words, signature, doc, context) VALUES (?, ?, ?, ?, ?)`, sid,
				SplitIdent(s.Owner+" "+s.Name)+" "+s.Name, s.Signature(), doc, e.Context); err != nil {
				return err
			}
		}
		ids[s] = sid
		if _, err := exec(`INSERT OR IGNORE INTO symbol_versions (symbol_id, version_id, file, line_start, line_end) VALUES (?, ?, ?, ?, ?)`,
			sid, verID, s.File, s.LineStart, s.LineEnd); err != nil {
			return err
		}
	}
	for _, c := range w.calls {
		var target any
		if c.Target != nil {
			target = ids[c.Target]
		}
		if _, err := exec(`INSERT INTO callsites (version_id, symbol_id, receiver, name, argc, file, line, enclosing, snippet)
            VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, verID, target, c.Receiver, c.Name, c.Argc, c.File, c.Line, c.Enclosing, c.Snippet); err != nil {
			return err
		}
	}
	if _, err := exec(`UPDATE symbol_versions SET usage_count = (SELECT count(*) FROM callsites c
        WHERE c.symbol_id = symbol_versions.symbol_id AND c.version_id = ?) WHERE version_id = ?`, verID, verID); err != nil {
		return err
	}
	removed, err := pruneOrphans(ctx, tx, lib)
	if err != nil {
		return err
	}
	if _, err := exec(`UPDATE libraries SET index_gen = index_gen + 1 WHERE id = ?`, lib); err != nil {
		return err
	}
	rep := Report{Version: w.rel.Version, Language: w.rel.Language, Files: len(w.facts), Symbols: len(w.syms),
		NewEntries: newEntries, Removed: removed, Callsites: len(w.calls), Resolved: w.resolved}
	if err := tx.QueryRowContext(ctx, `SELECT language_version, language_version_source FROM versions WHERE id = ?`, verID).
		Scan(&rep.LanguageVersion, &rep.LanguageVersionSource); err != nil {
		return err
	}
	unique := map[int64]bool{}
	for _, id := range ids {
		unique[id] = true
	}
	rep.Reused = len(unique) - newEntries
	for i, s := range w.syms {
		if v := s.Visibility(); (v == "public" || v == "protected") && !before[w.entries[i].Key] {
			rep.Added = append(rep.Added, Added{Key: w.entries[i].Key, FQN: s.FQN(), Kind: s.Kind, Name: s.Name, Owner: s.Owner,
				Javadoc: s.Javadoc, ID: ids[s]})
		}
	}
	w.rep = rep
	return nil
}

func releaseKeys(ctx context.Context, tx *sql.Tx, version int64) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT s.key FROM symbol_versions sv JOIN symbols s ON s.id = sv.symbol_id WHERE sv.version_id = ?`, version)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func existingEntries(ctx context.Context, tx *sql.Tx, lib int64) (map[string]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, key, content_hash FROM symbols WHERE lib_id = ?`, lib)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var id int64
		var key, hash string
		if err := rows.Scan(&id, &key, &hash); err != nil {
			return nil, err
		}
		out[key+"\x00"+hash] = id
	}
	return out, rows.Err()
}

// ftsDoc is the keyword-indexed doc column: the doc comment, the description, and the queries this entry answered.
func ftsDoc(ctx context.Context, tx *sql.Tx, lib int64, key, hash, javadoc string) (string, error) {
	var parts []string
	if j := strings.TrimSpace(javadoc); j != "" {
		parts = append(parts, j)
	}
	var desc string
	err := tx.QueryRowContext(ctx, `SELECT text FROM summaries WHERE lib_id = ? AND key = ? AND content_hash = ?`, lib, key, hash).Scan(&desc)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if desc != "" {
		parts = append(parts, desc)
	}
	rows, err := tx.QueryContext(ctx, `SELECT query FROM query_links WHERE lib_id = ? AND key = ? AND query <> '' ORDER BY at`, lib, key)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	var aliases []string
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return "", err
		}
		if q = strings.TrimSpace(q); !slices.Contains(aliases, q) && len(aliases) < 12 {
			aliases = append(aliases, q)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(aliases) > 0 {
		parts = append(parts, "searched for as: "+strings.Join(aliases, " | "))
	}
	return strings.Join(parts, "\n"), nil
}

// pruneOrphans deletes the entries (with their keyword rows; vectors go by cascade) that no release contains.
func pruneOrphans(ctx context.Context, tx *sql.Tx, lib int64) (int, error) {
	const orphans = `SELECT id FROM symbols WHERE lib_id = ? AND id NOT IN (SELECT symbol_id FROM symbol_versions)`
	if _, err := tx.ExecContext(ctx, `DELETE FROM `+ftsName(lib)+` WHERE rowid IN (`+orphans+`)`, lib); err != nil { //nolint:gosec // G202: integer table name
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM symbols WHERE id IN (`+orphans+`)`, lib)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
