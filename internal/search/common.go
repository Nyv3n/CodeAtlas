// Package search is CodeAtlas's retrieval core: hybrid search (keyword, embeddings, type signature, code sketch,
// fused by weighted rank), the lookups (entries, type outlines, usages, history, version diffs) and the code check.
// Every call runs inside a request scope resolved from a caller's scope (Engine.Resolve): queries read only the
// in-scope releases, so data outside the scope influences neither results, order, counts nor messages.
package search

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"codeatlas/internal/index"
)

// InputError is a problem with the request itself (unknown library, version or language); tools answer it as
// {"error": message}.
type InputError string

func (e InputError) Error() string { return string(e) }

func inputf(format string, args ...any) error { return InputError(fmt.Sprintf(format, args...)) }

// Engine runs retrieval over the index database's read pool.
type Engine struct {
	DB *sql.DB
	// Channels chooses the channels of a search by language.
	Channels Registry
	// CommonWordShare: an identifier of a code sketch found in more than this share of a library's entries is left
	// out of that library's keyword query, in libraries of at least CommonWordMin entries; 0 or 1 leaves none out. The query's own words are never left out.
	CommonWordShare float64
	// CommonWordMin is the smallest library, in entries, to which CommonWordShare applies (CommonWordMinEntries).
	CommonWordMin int
	// SketchTokens cuts the code sketch of a request at this many tokens before the code model reads it; 0 is the
	// model's input length. Indexed method bodies are not affected.
	SketchTokens int
	vec          vectorCache

	reqMu sync.Mutex
	req   *requestCache // vectors of request texts; nil: none kept

	wordMu sync.Mutex
	words  map[wordKey]int64

	sizeMu sync.Mutex
	sizes  map[int64][2]int64 // release id → {index_gen of its library, entry count}
}

// New returns an engine over the read pool db with the default channels over the given vector kinds (none: keyword
// and signature only).
func New(db *sql.DB, vs index.Vectors) *Engine {
	return &Engine{DB: db, Channels: Registry{Default: DefaultChannels(vs)}, vec: newVectorCache(), sizes: map[int64][2]int64{},
		words: map[wordKey]int64{}, CommonWordMin: CommonWordMinEntries}
}

// Entry is one entry as a lookup reads it: the symbol and the release it is read from.
type Entry struct {
	ID, LibID                                    int64
	Key, ContentHash, Kind, Package, Owner, Name string
	FQN, Signature, Modifiers, Visibility        string
	IsStatic                                     bool
	ReturnType, Params, Throws, Extends, Javadoc string
	Source, Annotations                          string
	Deprecated                                   *string
	File                                         string
	LineStart, LineEnd, UsageCount               int
	VersionID                                    int64
	LibVersion, Lib, LibLanguage                 string
	LibLanguageVersion                           *string
}

// entryCols are the columns scanEntry reads, from a row of symbols s, symbol_versions sv, versions v and
// libraries l (or the scoped view, which has the same names).
const entryCols = `id, lib_id, key, content_hash, kind, package, owner, name, fqn, signature, modifiers, visibility,
	is_static, return_type, params, throws, extends, javadoc, source, annotations, deprecated, file, line_start, line_end,
	usage_count, version_id, lib_version, lib, lib_language, lib_language_version`

type scanner interface{ Scan(dest ...any) error }

func scanEntry(r scanner) (Entry, error) {
	var e Entry
	err := r.Scan(&e.ID, &e.LibID, &e.Key, &e.ContentHash, &e.Kind, &e.Package, &e.Owner, &e.Name, &e.FQN, &e.Signature,
		&e.Modifiers, &e.Visibility, &e.IsStatic, &e.ReturnType, &e.Params, &e.Throws, &e.Extends, &e.Javadoc, &e.Source,
		&e.Annotations, &e.Deprecated, &e.File, &e.LineStart, &e.LineEnd, &e.UsageCount, &e.VersionID, &e.LibVersion,
		&e.Lib, &e.LibLanguage, &e.LibLanguageVersion)
	return e, err
}

func (e *Engine) entries(ctx context.Context, q string, args ...any) ([]Entry, error) {
	rows, err := e.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Entry
	for rows.Next() {
		en, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, en)
	}
	return out, rows.Err()
}

// aliasSQL is an SQL expression giving a library's alias in the caller's scope. Aliases are validated identifiers;
// quotes are doubled all the same.
func aliasSQL(aliases map[int64]string, column string) string {
	if len(aliases) == 0 {
		return "''"
	}
	ids := sortedKeys(aliases)
	var b strings.Builder
	b.WriteString("CASE " + column)
	for _, id := range ids {
		fmt.Fprintf(&b, " WHEN %d THEN '%s'", id, strings.ReplaceAll(aliases[id], "'", "''"))
	}
	b.WriteString(" ELSE '' END")
	return b.String()
}

func idList(ids []int64) string {
	if len(ids) == 0 {
		return "(-1)"
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return "(" + strings.Join(parts, ",") + ")"
}

func isType(kind string) bool {
	for _, k := range index.TypeKinds {
		if k == kind {
			return true
		}
	}
	return false
}

const (
	typeKindsSQL      = "('class','interface','enum','record','annotation','struct')"
	classlikeKindsSQL = "('class','interface','enum','record','struct')"
)

// round is Python's round(x, n): the nearest decimal with n places, ties to even on the exact binary value.
func round(x float64, n int) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', n, 64), 64)
	return v
}

// pyRepr writes a string as Python's repr does, for messages carried over from the Python era.
func pyRepr(s string) string {
	q := "'"
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		q = `"`
	}
	var b strings.Builder
	b.WriteString(q)
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case string(r) == q:
			b.WriteString(`\` + q)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteString(q)
	return b.String()
}

// cut returns the first n characters of s.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func sortedKeys[V any](m map[int64]V) []int64 {
	out := make([]int64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// compactVersions writes a version list as the Python era did: all of up to three, else first .. last (n versions).
func compactVersions(vs []string) string {
	if len(vs) <= 3 {
		return strings.Join(vs, ", ")
	}
	return fmt.Sprintf("%s .. %s (%d versions)", vs[0], vs[len(vs)-1], len(vs))
}

// Obj is an answer object; JSON writes its keys sorted.
type Obj = map[string]any

// strOr returns *p, or alt when p is nil.
func strOr(p *string, alt string) string {
	if p == nil {
		return alt
	}
	return *p
}

// deprecatedValue is what answers show for a deprecated entry: the reason, or true without one.
func deprecatedValue(p *string) any {
	if *p == "" {
		return true
	}
	return *p
}
