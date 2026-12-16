package search

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"codeatlas/internal/domain"
	"codeatlas/internal/index"
)

// RankerWeights are how often a channel's ranks count in the fusion; a channel not named counts once. The vector
// channels count three times: a description or a code sketch carries the intent, a keyword or a type shape only
// agrees with it. The values are the ones tuned in the proof of concept on 16 hand-written cases (sketch MRR
// 0.66 → 0.83, query MRR 0.80 → 0.86); they are kept until measurements on private code show a clear difference.
var RankerWeights = map[string]float64{"code": 3, "description": 3}

// SignatureScanMax is the number of in-scope entries up to which the signature ranker scores every callable; above
// it, only the other rankers' candidates (D-033). A variable so tests can lower it.
var SignatureScanMax = 50_000

// DeprecatedFactor lowers deprecated entries a little, so a live alternative wins a close call, but no more: a
// wholly deprecated subsystem is still the answer when nothing replaces it.
const DeprecatedFactor = 0.9

// Thresholds turn a cosine into a label. Each vector channel carries its own, because the models differ and so does
// what is compared: a sketch lies closer to a method body than a sentence does.
type Thresholds struct{ Strong, Related float64 }

// Label is how close an entry is to the request in one channel: strong, related or weak ("probably not what you are
// looking for").
func (t Thresholds) Label(similarity float64) string {
	switch {
	case similarity >= t.Strong:
		return "strong"
	case similarity >= t.Related:
		return "related"
	}
	return "weak"
}

// ChannelThresholds are the thresholds of the vector channels, for members and, where types have a vector, for
// types. Measured on the demo library, Commons Lang and Guava (operations section 11): for requests whose answer is
// known, the cosine of the answer; for the same requests against a library about something else, the best cosine
// there. Related sits near the 90th percentile of "no answer", so the nothing-similar note is rarely withheld and an
// existing method is rarely called weak; strong sits at its 95th to 99th, where about half of the true answers
// lie. The code model's cosines are lower than the text model's. Provisional: public libraries are too well known
// to settle them, searches with a known outcome on private code will.
var ChannelThresholds = map[string]struct{ Member, Type Thresholds }{
	"description": {Member: Thresholds{0.75, 0.70}, Type: Thresholds{0.75, 0.64}},
	"code":        {Member: Thresholds{0.65, 0.61}},
	"query_code":  {Member: Thresholds{0.68, 0.60}},
}

func thresholdsOf(channel, entryKind string) Thresholds {
	t := ChannelThresholds[channel]
	if isType(entryKind) && t.Type != (Thresholds{}) {
		return t.Type
	}
	return t.Member
}

// LabelOrder orders the match labels, weakest first.
var LabelOrder = []string{"weak", "related", "strong"}

var wildcard = map[string]bool{"Object": true, "T": true, "E": true, "K": true, "V": true, "R": true, "U": true,
	"?": true, "*": true, "Any": true}

var interfacePrefix = regexp.MustCompile(`^I([A-Z])`)

// ParseSignature reads a type shape: "(String, int) -> Text", "(Player)", "-> boolean", "String,int->Text".
// params is nil when the shape names no parameters; ret is "" when it names no return type.
func ParseSignature(sig string) (params []string, hasParams bool, ret string, hasRet bool) {
	s := strings.TrimSpace(sig)
	if s == "" {
		return nil, false, "", false
	}
	if a, b, ok := strings.Cut(s, "->"); ok {
		s = a
		if r := strings.TrimSpace(b); r != "" {
			ret, hasRet = index.NormType(r), true
		}
	}
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "()"))
	switch {
	case s != "":
		var parts []string
		depth, cur := 0, ""
		for _, ch := range s {
			switch ch {
			case '<':
				depth++
			case '>':
				depth--
			}
			if ch == ',' && depth == 0 {
				parts = append(parts, cur)
				cur = ""
			} else {
				cur += string(ch)
			}
		}
		parts = append(parts, cur)
		params = []string{}
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				first, _, _ := strings.Cut(p, " ")
				params = append(params, index.NormType(first))
			}
		}
		hasParams = true
	case strings.HasPrefix(strings.TrimSpace(sig), "("):
		params, hasParams = []string{}, true
	}
	return params, hasParams, ret, hasRet
}

func typeMatch(q, t string) float64 {
	if q == t {
		return 1
	}
	if wildcard[q] || (len([]rune(t)) == 1 && unicode.IsUpper([]rune(t)[0])) {
		return 0.6
	}
	ql := strings.ToLower(interfacePrefix.ReplaceAllString(q, "$1"))
	tl := strings.ToLower(interfacePrefix.ReplaceAllString(t, "$1"))
	if strings.Contains(tl, ql) || strings.Contains(ql, tl) {
		return 0.5
	}
	return 0
}

type sigQuery struct {
	params    []string
	hasParams bool
	ret       string
	hasRet    bool
}

func simpleName(s string) string { return s[strings.LastIndex(s, ".")+1:] }

// signatureScore is 0..1; the receiver of an instance method counts as an optional first parameter.
func signatureScore(q sigQuery, en *Entry) float64 {
	var ps []struct {
		Type    string `json:"type"`
		Varargs bool   `json:"varargs"`
	}
	_ = json.Unmarshal([]byte(en.Params), &ps)
	params := make([]string, len(ps))
	for i, p := range ps {
		t := p.Type
		if p.Varargs {
			t += "[]"
		}
		params[i] = index.NormType(t)
	}
	variants := [][]string{params}
	if en.Kind == "method" && !en.IsStatic {
		variants = append(variants, append([]string{index.NormType(simpleName(en.Owner))}, params...))
	}
	retT := index.NormType(simpleName(en.Owner))
	if en.Kind != "constructor" {
		r := en.ReturnType
		if r == "" {
			r = "void"
		}
		retT = index.NormType(r)
	}
	best := 0.0
	for _, vs := range variants {
		score, weight := 0.0, 0.0
		if q.hasParams {
			weight += 2
			switch {
			case len(q.params) == 0 && len(vs) == 0:
				score += 2
			case len(q.params) > 0 && len(vs) > 0:
				remaining := slices.Clone(vs)
				hit := 0.0
				for _, qp := range q.params {
					bestScore, bestIdx := 0.0, -1
					for i, t := range remaining {
						// Python's max over (score, index): the highest score, the last of equals
						if s := typeMatch(qp, t); bestIdx < 0 || s >= bestScore {
							bestScore, bestIdx = s, i
						}
					}
					if bestScore > 0 {
						hit += bestScore
						remaining = slices.Delete(remaining, bestIdx, bestIdx+1)
					}
				}
				score += 2 * hit / float64(max(len(q.params), len(vs)))
			}
		}
		if q.hasRet {
			weight++
			score += typeMatch(q.ret, retT)
		}
		if weight > 0 {
			best = math.Max(best, score/weight)
		}
	}
	return best
}

// Sketch is a guessed method as parsed: its name, owner, derived signature and the calls it makes.
type Sketch struct {
	Name      string   `json:"name"`
	Owner     string   `json:"owner"`
	Signature string   `json:"signature"`
	Calls     []string `json:"calls"`
}

// ParseSketch reads a guessed method ("code sketch") as language ("" = Java); nil when it has no method.
func ParseSketch(code, language string) *Sketch {
	if strings.TrimSpace(code) == "" {
		return nil
	}
	if language == "" {
		language = "java"
	}
	ext, ok := index.ForLanguage(language)
	if !ok {
		return nil
	}
	ms, err := ext.SketchMethods(code)
	if err != nil || len(ms) == 0 {
		return nil
	}
	m := ms[0]
	ps := make([]string, len(m.Params))
	for i, p := range m.Params {
		ps[i] = p.Type
		if p.Varargs {
			ps[i] += "..."
		}
	}
	ret := m.ReturnType
	if m.Kind == "constructor" {
		ret = simpleName(m.Owner)
	} else if ret == "" {
		ret = "void"
	}
	owner := m.Owner
	if owner == "__Sketch" {
		owner = ""
	}
	calls := m.Calls
	if calls == nil {
		calls = []string{}
	}
	return &Sketch{Name: m.Name, Owner: owner, Signature: fmt.Sprintf("(%s) -> %s", strings.Join(ps, ", "), ret), Calls: calls}
}

var (
	ftsWord = regexp.MustCompile(`[A-Za-z0-9]+`)
	ftsStop = map[string]bool{"the": true, "a": true, "an": true, "to": true, "of": true, "and": true, "or": true,
		"for": true, "in": true, "on": true, "with": true, "is": true, "it": true, "that": true, "this": true, "from": true,
		"by": true, "as": true, "be": true, "are": true, "how": true, "do": true, "i": true, "me": true, "my": true,
		"get": true, "set": true}
)

// MaxCodeWords bounds the words the keyword channel takes from a code sketch.
const MaxCodeWords = 40

var (
	codeIdent = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	codeStop  = map[string]bool{}
)

func init() {
	// keywords and literals of Java and C#, and the types every signature names
	for _, w := range strings.Fields(`abstract as assert async await base bool boolean break byte case catch char checked
		class const continue decimal default delegate do double else enum event explicit extends extern false final
		finally fixed float for foreach goto if implements implicit import in instanceof int interface internal is lock
		long namespace native new null object operator out override package params private protected public readonly
		record ref return sbyte sealed short sizeof stackalloc static strictfp string struct super switch synchronized
		this throw throws transient true try typeof uint ulong unchecked unsafe ushort using var virtual void volatile
		while yield integer`) {
		codeStop[w] = true
	}
}

// CodeWords are the words of the identifiers in a code sketch, lower-case and split at identifier boundaries,
// without language keywords, in order of first appearance, at most MaxCodeWords.
func CodeWords(code string) []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range codeIdent.FindAllString(code, -1) {
		for _, w := range strings.Fields(index.SplitIdent(id)) {
			if len(w) < 2 || codeStop[w] || seen[w] {
				continue
			}
			seen[w] = true
			if out = append(out, w); len(out) == MaxCodeWords {
				return out
			}
		}
	}
	return out
}

// FTSQuery turns a request into an FTS5 query: its words, split at identifier boundaries, OR-ed.
func FTSQuery(text string) string {
	var words []string
	for _, w := range ftsWord.FindAllString(index.SplitIdent(text), -1) {
		if len(w) > 1 {
			words = append(words, w)
		}
	}
	var kept []string
	for _, w := range words {
		if !ftsStop[w] {
			kept = append(kept, w)
		}
	}
	if len(kept) == 0 {
		kept = words
	}
	var out []string
	seen := map[string]bool{}
	for _, w := range kept {
		if !seen[w] {
			seen[w] = true
			out = append(out, `"`+w+`"`)
		}
	}
	return strings.Join(out, " OR ")
}

// Query is one search request.
type Query struct {
	Query, Signature, Kind, Package, Code string
	StaticOnly, IncludePrivate            bool
	Limit                                 int
	Libraries                             []string
	Language, LanguageVersion             string
	Explain                               bool
}

// Result is a search answer: the results, what the inputs were turned into, and with Explain each result's ranks
// and factors.
type Result struct {
	Results []Obj
	Info    Obj
	Explain []Obj
	Ranks   []Obj // per result, its rank in every channel that ranked it: for the log, not for the answer
}

// BestMatch is the best label of the returned results ("" without similarity).
func (r Result) BestMatch() string {
	s, _ := r.Info["best_match"].(string)
	return s
}

// Search runs a hybrid search in the caller's scope.
func (e *Engine) Search(ctx context.Context, sc Scope, q Query) (Result, error) {
	rq, err := e.resolve(ctx, sc, q.Libraries, q.Language, q.LanguageVersion)
	if err != nil {
		return Result{}, err
	}
	return e.search(ctx, rq, q)
}

type searchRun struct {
	e         *Engine
	rq        *request
	rowSQL    string
	cond      string // the request's conditions on symbols s and symbol_versions sv
	args      []any
	info      Obj
	allowed   map[int64]*Entry
	seen      map[int64]bool
	channel   Channel // the channel that is ranking
	ahead     map[queryKey]*queryVec
	kwAhead   map[string]*keywordHits
	gens      map[int64]int64 // index generation per library, as read with the releases
	asks      []vecAsk        // the vector queries so far: labels come from the cosines to them
	pool      []int64
	ranked    int // channels that have ranked so far
	sigScores map[int64]float64
	releases  []struct{ id, lib int64 }
	libIDs    []int64
}

func (r *searchRun) admit(ctx context.Context, ids []int64) error {
	var todo []int64
	for _, id := range ids {
		if !r.seen[id] {
			r.seen[id] = true
			todo = append(todo, id)
		}
	}
	for i := 0; i < len(todo); i += 500 {
		chunk := todo[i:min(i+500, len(todo))]
		rows, err := r.e.entries(ctx, r.rowSQL+" AND s.id IN "+idList(chunk), r.args...)
		if err != nil {
			return err
		}
		for j := range rows {
			r.allowed[rows[j].ID] = &rows[j]
		}
	}
	return nil
}

// VectorCandidates is how many entries the vector ranker passes on; the first ExactHead of them are re-scored with
// the full-precision vectors (research R6), so the head of the ranking is exact.
const (
	VectorCandidates = 600
	ExactHead        = 128
)

// queryVec is a request text's vector, being made or made.
type queryVec struct {
	done chan struct{}
	vec  []float32
	err  error
}

type queryKey struct {
	model, text string
	cut         int
}

// embedAhead starts embedding a request text for a vector kind. The search starts all of its texts before it ranks,
// so they are embedded side by side, and by one run of a model where two channels share it.
func (r *searchRun) embedAhead(kind index.VectorKind, text string, cut int) {
	k := queryKey{kind.Model(), text, cut}
	if r.ahead == nil {
		r.ahead = map[queryKey]*queryVec{}
	}
	if r.ahead[k] != nil {
		return
	}
	q := &queryVec{done: make(chan struct{})}
	r.ahead[k] = q
	go func() {
		defer close(q.done)
		q.vec, q.err = r.e.requestVector(kind, text, cut)
	}()
}

func (r *searchRun) queryVector(kind index.VectorKind, text string, cut int) ([]float32, error) {
	r.embedAhead(kind, text, cut)
	q := r.ahead[queryKey{kind.Model(), text, cut}]
	<-q.done
	return q.vec, q.err
}

func (r *searchRun) byVector(ctx context.Context, kind index.VectorKind, text string, cut int) ([]int64, error) {
	type libScan struct {
		m  *matrix
		in []bool
	}
	var scans []libScan
	for _, lib := range r.libIDs {
		m, err := r.e.vectors(ctx, lib, kind, r.gens[lib])
		if err != nil {
			return nil, err
		}
		if len(m.ids) == 0 {
			continue
		}
		mask := make([]bool, len(m.ids))
		for _, rel := range r.releases {
			if rel.lib != lib {
				continue
			}
			k, err := r.e.releaseMask(ctx, m, kind.Channel, rel.id)
			if err != nil {
				return nil, err
			}
			for i, x := range k {
				mask[i] = mask[i] || x
			}
		}
		scans = append(scans, libScan{m, mask})
	}
	if len(scans) == 0 {
		return nil, nil
	}
	qv, err := r.queryVector(kind, text, cut)
	if err != nil {
		return nil, err
	}
	r.asks = append(r.asks, vecAsk{r.channel, kind, qv})
	type cand struct {
		id    int64
		pos   int // position over all scanned rows: the tie-break of a stable sort
		score float32
	}
	// the libraries are scanned side by side; a library's rows keep their place in the order of all rows
	perLib := make([][]cand, len(scans))
	offs := make([]int, len(scans))
	off := 0
	for i, s := range scans {
		offs[i] = off
		off += len(s.m.ids)
	}
	var wg sync.WaitGroup
	for i, s := range scans {
		wg.Go(func() {
			for _, h := range s.m.scored(qv, s.in, VectorCandidates) {
				perLib[i] = append(perLib[i], cand{s.m.ids[h.row], offs[i] + h.row, h.score})
			}
		})
	}
	wg.Wait()
	all := slices.Concat(perLib...)
	if len(all) == 0 {
		return nil, nil
	}
	slices.SortFunc(all, func(a, b cand) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		return a.pos - b.pos
	})
	all = all[:min(VectorCandidates, len(all))]
	head := make([]int64, min(ExactHead, len(all)))
	for i := range head {
		head[i] = all[i].id
	}
	exact, err := r.e.exactCosines(ctx, kind, head, qv)
	if err != nil {
		return nil, err
	}
	rescore(all, ExactHead, func(c cand) float32 { return exact[c.id] })
	ids := make([]int64, len(all))
	for i, c := range all {
		ids[i] = c.id
	}
	r.pool = append(r.pool, ids[:min(300, len(ids))]...)
	var out []int64
	for i := 0; i < len(ids); i += 150 {
		chunk := ids[i:min(i+150, len(ids))]
		if err := r.admit(ctx, chunk); err != nil {
			return nil, err
		}
		for _, id := range chunk {
			if r.allowed[id] != nil {
				out = append(out, id)
			}
		}
		if len(out) >= 100 {
			break
		}
	}
	return out[:min(100, len(out))], nil
}

// keywordSQL is one library's keyword query: its best 400 FTS hits, filtered, first 100 by (bm25, id).
const keywordSQL = `SELECT h.id, h.b FROM (SELECT rowid AS id, bm25(%s, 4.0, 1.0, 2.0, 1.0) AS b FROM %s WHERE %s MATCH ? ` +
	`ORDER BY b LIMIT 400) h CROSS JOIN symbols s ON s.id = h.id CROSS JOIN symbol_versions sv ON sv.symbol_id = h.id ` +
	`WHERE %s ORDER BY h.b, h.id LIMIT 100`

func (r *searchRun) byKeyword(ctx context.Context, kq keywordQuery) ([]int64, error) {
	r.keywordAhead(ctx, kq)
	k := r.kwAhead[kq.fts]
	<-k.done
	if k.err != nil {
		return nil, k.err
	}
	if len(k.common) > 0 { // sketch identifiers left out of at least one library's query as too common to tell
		r.info["fts_common"] = k.common
	}
	r.pool = append(r.pool, k.ids...)
	return k.ids, nil
}

// keywordHits is a keyword query being answered or answered.
type keywordHits struct {
	done   chan struct{}
	ids    []int64
	common []string
	err    error
}

// keywordAhead starts the keyword query. The search starts it before it ranks, so the keyword index is read while
// the vector channels scan: it reads only the request's fixed conditions.
func (r *searchRun) keywordAhead(ctx context.Context, kq keywordQuery) {
	fq := kq.fts
	if r.kwAhead == nil {
		r.kwAhead = map[string]*keywordHits{}
	}
	if r.kwAhead[fq] != nil {
		return
	}
	k := &keywordHits{done: make(chan struct{})}
	r.kwAhead[fq] = k
	libs, cond, args, gens := slices.Clone(r.libIDs), r.cond, slices.Clone(r.args), maps.Clone(r.gens)
	go func() {
		defer close(k.done)
		k.ids, k.common, k.err = r.e.keywordHits(ctx, libs, gens, cond, args, kq)
	}()
}

func (e *Engine) keywordHits(ctx context.Context, libIDs []int64, gens map[int64]int64, where string, args []any, kq keywordQuery) ([]int64, []string, error) {
	// One query per library, run in parallel on the read pool: each takes its library's best 400 FTS hits, keeps those
	// that pass the request's conditions and returns its first 100 by (bm25, id). Merging those by the same order
	// gives exactly the first 100 of the single UNION ALL query this replaced.
	type hit struct {
		id int64
		b  float64
	}
	parts := make([][]hit, len(libIDs))
	common := make([][]string, len(libIDs))
	errs := make([]error, len(libIDs))
	var wg sync.WaitGroup
	for i, lib := range libIDs {
		wg.Go(func() {
			// the sketch's identifiers that are common in this library are left out of its query; the query's own
			// words always stay
			fq := kq.fts
			kept, left, err := e.telling(ctx, lib, gens[lib], kq.sketch)
			if err != nil {
				errs[i] = err
				return
			}
			if len(left) > 0 {
				common[i] = left
				if fq = FTSQuery(kq.query + " " + strings.Join(kept, " ")); fq == "" {
					return
				}
			}
			t := fmt.Sprintf("fts_%d", lib)
			// CROSS JOIN fixes the join order: start from the few hundred hits, never from the releases' entries
			// integer table names and the request's fixed conditions; values are bound
			q := fmt.Sprintf(keywordSQL, t, t, t, where) //nolint:gosec // G201: see above
			rows, err := e.DB.QueryContext(ctx, q, append([]any{fq}, args...)...)
			if err != nil {
				errs[i] = err
				return
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var h hit
				if err := rows.Scan(&h.id, &h.b); err != nil {
					errs[i] = err
					return
				}
				parts[i] = append(parts[i], h)
			}
			errs[i] = rows.Err()
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, nil, err
	}
	left := slices.Concat(common...)
	slices.Sort(left)
	left = slices.Compact(left)
	all := slices.Concat(parts...)
	slices.SortFunc(all, func(x, y hit) int {
		if c := cmp.Compare(x.b, y.b); c != 0 {
			return c
		}
		return cmp.Compare(x.id, y.id)
	})
	out := make([]int64, 0, min(100, len(all)))
	for _, h := range all[:min(100, len(all))] {
		out = append(out, h.id)
	}
	return out, left, nil
}

// loadReleases reads the request's releases and answers their languages.
func (r *searchRun) loadReleases(ctx context.Context) (map[string]bool, error) {
	q := `SELECT v.id, v.lib_id, l.language, l.index_gen FROM versions v JOIN libraries l ON l.id = v.lib_id WHERE v.id IN ` + idList(r.rq.ids) //nolint:gosec // G202: integer id list
	rows, err := r.e.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	langs := map[string]bool{}
	for rows.Next() {
		var rel struct{ id, lib int64 }
		var lang string
		var gen int64
		if err := rows.Scan(&rel.id, &rel.lib, &lang, &gen); err != nil {
			return nil, err
		}
		r.gens[rel.lib] = gen // read once: every channel of the search sees the same state of a library
		r.releases = append(r.releases, rel)
		langs[lang] = true
		if !slices.Contains(r.libIDs, rel.lib) {
			r.libIDs = append(r.libIDs, rel.lib)
		}
	}
	return langs, rows.Err()
}

func (e *Engine) search(ctx context.Context, rq *request, q Query) (Result, error) {
	info := Obj{}
	res := Result{Results: []Obj{}, Info: info}
	if len(rq.ids) == 0 {
		return res, nil
	}
	where := []string{"sv.version_id IN " + idList(rq.ids)}
	var args []any
	if !q.IncludePrivate {
		// a project's own working copy is searched whole: a private helper there is found before it is written again
		var own []int64
		for _, en := range rq.all {
			if en.Alias == domain.WorkspaceAlias {
				own = append(own, en.LibraryID)
			}
		}
		where = append(where, "(s.visibility IN ('public','protected') OR s.lib_id IN "+idList(own)+")")
	}
	if q.Kind != "" {
		var kinds []string
		for _, k := range strings.Split(q.Kind, ",") {
			if k = strings.TrimSpace(k); k == "type" {
				kinds = append(kinds, index.TypeKinds...)
			} else if k != "" {
				kinds = append(kinds, k)
			}
		}
		if len(kinds) > 0 {
			where = append(where, "s.kind IN ("+strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",")+")")
			for _, k := range kinds {
				args = append(args, k)
			}
		}
	}
	if q.StaticOnly {
		where = append(where, "s.is_static = 1")
	}
	if q.Package != "" {
		where = append(where, "s.package LIKE ?")
		args = append(args, q.Package+"%")
	}
	cond := strings.Join(where, " AND ")
	r := &searchRun{e: e, rq: rq, cond: cond, args: args, info: info, allowed: map[int64]*Entry{}, seen: map[int64]bool{}, gens: map[int64]int64{},
		sigScores: map[int64]float64{},
		rowSQL: `SELECT s.id, s.lib_id, s.key, s.content_hash, s.kind, s.package, s.owner, s.name, s.fqn, s.signature,
			s.modifiers, s.visibility, s.is_static, s.return_type, s.params, s.throws, s.extends, s.javadoc, s.source,
			s.annotations, s.deprecated, sv.file, sv.line_start, sv.line_end, sv.usage_count, sv.version_id,
			v.version, ` + aliasSQL(rq.aliases, "l.id") + `, l.language, v.language_version
			FROM symbol_versions sv JOIN symbols s ON s.id = sv.symbol_id JOIN versions v ON v.id = sv.version_id
			JOIN libraries l ON l.id = v.lib_id WHERE ` + cond}
	langs, err := r.loadReleases(ctx)
	if err != nil {
		return res, err
	}
	if len(r.releases) == 0 {
		return res, nil
	}
	slices.Sort(r.libIDs)
	language := rq.lang
	if language == "" && len(langs) == 1 {
		for l := range langs {
			language = l
		}
	}

	var rankings [][]int64
	var names []string
	var weights []float64
	ask := asked(q, language, info)
	type asking struct {
		ch Channel
		q  any
	}
	var asks []asking
	for _, ch := range e.Channels.For(language) {
		cq, ok := ch.Ask(ask)
		if !ok {
			continue
		}
		asks = append(asks, asking{ch, cq})
		// what a channel can do without the run's shared state starts now and runs side by side: the model work of
		// the vector channels and the keyword query
		switch q := cq.(type) {
		case string:
			if kind := ch.Indexes(); kind != nil {
				cut := 0
				if _, ok := ch.(code); ok {
					cut = e.SketchTokens
				}
				r.embedAhead(*kind, q, cut)
			}
		case keywordQuery:
			r.keywordAhead(ctx, q)
		}
	}
	for _, a := range asks {
		ch, cq := a.ch, a.q
		r.ranked, r.channel = len(rankings), ch
		rk, err := ch.Rank(ctx, r, cq)
		if err != nil {
			return res, err
		}
		rankings, names, weights = append(rankings, rk), append(names, ch.Name()), append(weights, ch.Weight())
	}
	sigScores := r.sigScores

	fused := map[int64]float64{}
	var order []int64
	ranks := map[int64]Obj{}
	rankers := Obj{}
	for i, n := range names {
		rankers[n] = weights[i]
	}
	info["rankers"] = rankers
	for i, rk := range rankings {
		for pos, id := range rk {
			if _, ok := fused[id]; !ok {
				order = append(order, id)
				ranks[id] = Obj{}
			}
			fused[id] += weights[i] / float64(60+pos)
			ranks[id][names[i]] = pos + 1
		}
	}
	rrf := map[int64]float64{}
	for id, v := range fused {
		rrf[id] = v
	}
	if err := r.admit(ctx, order); err != nil {
		return res, err
	}
	factors := map[int64][]factor{}
	for _, id := range order {
		row := r.allowed[id]
		var f []factor
		f = append(f, factor{"usage", 1 + float64(min(row.UsageCount, 20))*0.01})
		if strings.Contains(row.Package, ".internal") || strings.Contains(row.Package, ".test") || strings.HasSuffix(row.Package, ".mixin") {
			f = append(f, factor{"internal_package", 0.7})
		}
		if row.Deprecated != nil {
			f = append(f, factor{"deprecated", DeprecatedFactor})
		}
		if len(sigScores) > 0 {
			f = append(f, factor{"signature_fit", 0.5 + sigScores[id]})
		}
		if rq.lv != "" {
			lang := row.LibLanguage
			lvf := index.RankFactor(parsed(lang, rq.lv), parsed(lang, strOr(row.LibLanguageVersion, "")))
			if lvf != 1 {
				f = append(f, factor{"language_version", lvf})
			}
		}
		for _, x := range f {
			fused[id] *= x.v
		}
		factors[id] = f
	}
	if len(rankings) == 0 {
		return res, nil
	}
	top := slices.Clone(order)
	slices.SortStableFunc(top, func(a, b int64) int { return cmpDesc(fused[a], fused[b]) })
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}
	top = top[:min(limit, len(top))]
	if q.Explain {
		for _, id := range top {
			fs := Obj{}
			for _, x := range factors[id] {
				fs[x.name] = round(x.v, 3)
			}
			res.Explain = append(res.Explain, Obj{"id": id, "ranks": ranks[id], "rrf": round(rrf[id]*100, 3),
				"factors": fs, "final": round(fused[id]*100, 3)})
		}
	}
	if rq.lv != "" {
		info["language_version"] = rq.lv
	} else {
		info["language_version"] = nil
	}
	for _, id := range top {
		res.Ranks = append(res.Ranks, ranks[id])
		vs, err := e.VersionsOf(ctx, id)
		if err != nil {
			return res, err
		}
		score := fused[id]
		var sig *float64
		if s, ok := sigScores[id]; ok {
			sig = &s
		}
		o := Summarize(r.allowed[id], &score, sig, vs, rq.lv)
		d, err := index.Summary(ctx, e.DB, id)
		if err != nil {
			return res, err
		}
		if d != "" {
			o["summary"] = d // written by an agent: a hint, the source is the truth
		}
		res.Results = append(res.Results, o)
	}
	sims, err := r.label(ctx, top, res.Results)
	if err != nil {
		return res, err
	}
	for i := range res.Explain { // one per result, in order
		if m := sims[top[i]]; m != nil {
			res.Explain[i]["similarities"] = m
		}
	}
	return res, nil
}

type factor struct {
	name string
	v    float64
}

func cmpDesc(a, b float64) int {
	switch {
	case a > b:
		return -1
	case a < b:
		return 1
	}
	return 0
}

func parsed(lang, v string) *float64 {
	if x, ok := index.ParseVersion(lang, v); ok {
		return &x
	}
	return nil
}

// vecAsk is one vector channel's query of a search.
type vecAsk struct {
	ch   Channel
	kind index.VectorKind
	q    []float32
}

// label gives each result its labels. Every vector channel that ran judges the result by its own thresholds, from
// the exact cosine of its query to the entry's vector; an entry without a vector in a channel (no description, no
// body) gets no label there, which is no information and not a weak match. The result's label is the best one, its
// similarity the cosine of the channel that gave it, and "channels" names every channel that matched (strong or
// related). The answer's best_match is the best label of all results: it is weak only when every channel is. It
// answers each result's cosine per channel, for the explanation.
func (r *searchRun) label(ctx context.Context, top []int64, results []Obj) (map[int64]Obj, error) {
	if len(r.asks) == 0 {
		return nil, nil
	}
	sims := map[int64]Obj{} // per result, the cosine in each channel: the explanation of the labels
	best := ""
	for _, a := range r.asks {
		exact, err := r.e.exactCosines(ctx, a.kind, top, a.q)
		if err != nil {
			return nil, err
		}
		for i, id := range top {
			c, ok := exact[id]
			if !ok {
				continue
			}
			o := results[i]
			sim := float64(c)
			if sims[id] == nil {
				sims[id] = Obj{}
			}
			sims[id][a.ch.Name()] = round(sim, 3)
			label := a.ch.Thresholds(o["kind"].(string)).Label(sim)
			had, _ := o["match"].(string)
			if slices.Index(LabelOrder, label) > slices.Index(LabelOrder, had) {
				o["match"], o["similarity"] = label, round(sim, 3)
			}
			if label != "weak" {
				m, _ := o["channels"].(Obj)
				if m == nil {
					m = Obj{}
					o["channels"] = m
				}
				m[a.ch.Name()] = label
			}
			if slices.Index(LabelOrder, label) > slices.Index(LabelOrder, best) {
				best = label
			}
		}
	}
	if best != "" {
		r.info["best_match"] = best
	} else {
		r.info["best_match"] = nil
	}
	r.info["similarity_source"] = "embedding"
	return sims, nil
}

// LanguageFields are the language of the release an entry comes from ("Java 8"), and requires_newer_language when
// that release needs a newer language version than the caller's target.
func LanguageFields(en *Entry, target string) Obj {
	lang, lv := en.LibLanguage, strOr(en.LibLanguageVersion, "")
	out := Obj{"language": index.Display(lang, lv)}
	if target != "" {
		if d, ok := index.Distance(parsed(lang, target), parsed(lang, lv)); ok && d < 0 {
			c, _ := index.Canonical(lang, target)
			out["requires_newer_language"] = fmt.Sprintf("built for %s, newer than your %s", index.Display(lang, lv), index.Display(lang, c))
		}
	}
	return out
}

// ImportLine is what to write to use an entry: "import pkg.Type;" in Java, "using Namespace;" in C#.
func ImportLine(language, pkg, owner, name string) string {
	if index.NormLanguage(language) == "csharp" {
		if pkg == "" {
			return ""
		}
		return "using " + pkg + ";"
	}
	top := name
	if owner != "" {
		top, _, _ = strings.Cut(owner, ".")
	}
	return "import " + pkg + "." + top + ";"
}

// Summarize is a result as answers show it.
func Summarize(en *Entry, score, sig *float64, versions []string, target string) Obj {
	ownerSimple := en.Name
	if en.Owner != "" {
		ownerSimple = simpleName(en.Owner)
	}
	doc, _, _ := strings.Cut(en.Javadoc, "\n\n")
	out := Obj{
		"fqn": en.FQN, "kind": en.Kind, "signature": en.Signature,
		"import":           ImportLine(en.LibLanguage, en.Package, en.Owner, en.Name),
		"library":          en.Lib + "@" + en.LibVersion,
		"doc":              cut(doc, 200),
		"used_in_codebase": en.UsageCount,
	}
	if len(versions) > 0 {
		out["in_versions"] = compactVersions(versions)
	}
	for k, v := range LanguageFields(en, target) {
		out[k] = v
	}
	if en.Deprecated != nil {
		out["deprecated"] = deprecatedValue(en.Deprecated)
	}
	if en.Kind == "method" {
		if en.IsStatic {
			out["call_as"] = ownerSimple + "." + en.Name + "(...)"
		} else {
			out["call_as"] = "<" + ownerSimple + ">." + en.Name + "(...)"
		}
	}
	if score != nil {
		out["score"] = round(*score*100, 2)
	}
	if sig != nil {
		out["signature_match"] = round(*sig, 2)
	}
	return out
}
