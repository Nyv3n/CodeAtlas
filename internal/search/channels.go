package search

import (
	"context"
	"slices"
	"strings"

	"codeatlas/internal/index"
)

// Channel is one way of comparing a request with the index. It states three things: what it indexes per entry, how
// it turns the request into a query, and how it scores. Fusion, score adjustments and labels sit above and treat
// every channel alike; each channel hands over its own ranked list, so scores of different channels never mix.
type Channel interface {
	// Name is the channel's name in answers and explanations.
	Name() string
	// Weight is how often the channel's ranks count in the fusion.
	Weight() float64
	// Indexes is the vector kind the channel keeps per entry; nil for a channel that reads the extracted facts or
	// the keyword index.
	Indexes() *index.VectorKind
	// Ask turns the request into the channel's query; false when the request holds nothing for the channel.
	Ask(a *Asked) (any, bool)
	// Thresholds are the channel's own thresholds for an entry of a kind ("method", "class", ...); the zero value for
	// a channel that gives no labels.
	Thresholds(entryKind string) Thresholds
	// Rank answers the entries that match a query, best first.
	Rank(ctx context.Context, r *searchRun, query any) ([]int64, error)
}

// Asked is a request as the channels read it.
type Asked struct {
	Query, Code string  // trimmed
	RawQuery    string  // as sent
	Sketch      *Sketch // the code parsed as a method; nil when it is none
	Signature   string  // the type shape: as sent, else the sketch's
	Info        Obj     // what the inputs were turned into; channels add to it
}

// Registry chooses the channels of a request by language. The language version plays no part. A new language can
// bring its own channels; a new model is a new channel that can run beside the current one.
type Registry struct {
	Default    []Channel
	ByLanguage map[string][]Channel
}

// For returns the channels for a language ("" or unknown: the default ones), in the order they run.
func (r Registry) For(language string) []Channel {
	if cs, ok := r.ByLanguage[index.NormLanguage(language)]; ok {
		return cs
	}
	return r.Default
}

// DefaultChannels are the channels of every language so far, in the order they run: each input is compared with
// material of its own kind. The code model is a multi-language one, so the same channels serve Java and C#. The
// signature channel comes last because in a large scope it scores only the other channels' candidates.
func DefaultChannels(vs index.Vectors) []Channel {
	var out []Channel
	desc, hasDesc := vs.Kind(index.ChannelDescription)
	body, hasBody := vs.Kind(index.ChannelBody)
	if hasBody {
		out = append(out, code{body})
	}
	if hasDesc {
		out = append(out, description{desc})
	}
	out = append(out, keyword{})
	if hasBody {
		out = append(out, queryCode{body})
	}
	return append(out, signature{})
}

// code compares the code sketch with method bodies, both read by the code model.
type code struct{ kind index.VectorKind }

func (code) Name() string                 { return "code" }
func (code) Weight() float64              { return RankerWeights["code"] }
func (c code) Indexes() *index.VectorKind { return &c.kind }
func (code) Ask(a *Asked) (any, bool)     { return a.Code, a.Code != "" }

func (code) Thresholds(k string) Thresholds { return thresholdsOf("code", k) }

func (c code) Rank(ctx context.Context, r *searchRun, q any) ([]int64, error) {
	return r.byVector(ctx, c.kind, q.(string), r.e.SketchTokens)
}

// queryCode compares the query, the behaviour in plain language, with method bodies: it finds a method that has no
// description by what its code does.
type queryCode struct{ kind index.VectorKind }

func (queryCode) Name() string                 { return "query_code" }
func (queryCode) Weight() float64              { return 1 }
func (c queryCode) Indexes() *index.VectorKind { return &c.kind }
func (queryCode) Ask(a *Asked) (any, bool)     { return a.Query, a.Query != "" }

func (queryCode) Thresholds(k string) Thresholds { return thresholdsOf("query_code", k) }

func (c queryCode) Rank(ctx context.Context, r *searchRun, q any) ([]int64, error) {
	return r.byVector(ctx, c.kind, q.(string), 0)
}

// description compares the query, the behaviour in plain language, with the entries' descriptions: the doc
// comment's prose or a submitted description, then the queries the entry answered. An entry without any has no
// vector here and is found by the other channels.
type description struct{ kind index.VectorKind }

func (description) Name() string                 { return "description" }
func (description) Weight() float64              { return RankerWeights["description"] }
func (c description) Indexes() *index.VectorKind { return &c.kind }
func (description) Ask(a *Asked) (any, bool)     { return a.RawQuery, a.Query != "" }

func (description) Thresholds(k string) Thresholds { return thresholdsOf("description", k) }

func (c description) Rank(ctx context.Context, r *searchRun, q any) ([]int64, error) {
	return r.byVector(ctx, c.kind, q.(string), 0)
}

// keyword matches the query's words and the identifiers of the code sketch against name words, signature, doc
// comment and context (BM25, no model).
type keyword struct{}

func (keyword) Name() string               { return "keyword" }
func (keyword) Weight() float64            { return 1 }
func (keyword) Indexes() *index.VectorKind { return nil }
func (keyword) Ask(a *Asked) (any, bool) {
	text := a.RawQuery
	if words := CodeWords(a.Code); len(words) > 0 {
		text += " " + strings.Join(words, " ")
	}
	if strings.TrimSpace(text) == "" {
		return nil, false
	}
	fq := FTSQuery(text)
	a.Info["fts_query"] = fq
	return keywordQuery{query: a.RawQuery, sketch: CodeWords(a.Code), fts: fq}, fq != ""
}

// keywordQuery is a request for the keyword index: the query as sent, the words of the sketch's identifiers, and
// the FTS query of both together.
type keywordQuery struct {
	query  string
	sketch []string
	fts    string
}

func (keyword) Thresholds(string) Thresholds { return Thresholds{} }

func (keyword) Rank(ctx context.Context, r *searchRun, q any) ([]int64, error) {
	return r.byKeyword(ctx, q.(keywordQuery))
}

// signature compares parameter and return types with the type shape of the request.
type signature struct{}

func (signature) Name() string               { return "signature" }
func (signature) Weight() float64            { return 1 }
func (signature) Indexes() *index.VectorKind { return nil }
func (signature) Ask(a *Asked) (any, bool) {
	var sq sigQuery
	sq.params, sq.hasParams, sq.ret, sq.hasRet = ParseSignature(a.Signature)
	return sq, sq.hasParams || sq.hasRet
}

func (signature) Thresholds(string) Thresholds { return Thresholds{} }

func (signature) Rank(ctx context.Context, r *searchRun, q any) ([]int64, error) {
	sq := q.(sigQuery)
	e := r.e
	size := 0
	for _, rel := range r.releases {
		n, err := e.ReleaseSize(ctx, rel.id)
		if err != nil {
			return nil, err
		}
		size += n
	}
	var sigRows []*Entry
	if size <= SignatureScanMax || r.ranked == 0 {
		all, err := e.entries(ctx, r.rowSQL+" AND s.kind IN ('method','constructor')", r.args...)
		if err != nil {
			return nil, err
		}
		for i := range all {
			sigRows = append(sigRows, &all[i])
		}
	} else {
		if err := r.admit(ctx, r.pool); err != nil {
			return nil, err
		}
		seen := map[int64]bool{}
		for _, id := range r.pool {
			if !seen[id] && r.allowed[id] != nil {
				seen[id] = true
				sigRows = append(sigRows, r.allowed[id])
			}
		}
		r.info["signature_scope"] = "candidates"
	}
	var order []int64
	for _, row := range sigRows {
		if row.Kind != "method" && row.Kind != "constructor" {
			continue
		}
		if s := signatureScore(sq, row); s >= 0.5 {
			if _, ok := r.sigScores[row.ID]; !ok {
				order = append(order, row.ID)
			}
			r.sigScores[row.ID] = s
			if r.allowed[row.ID] == nil {
				r.allowed[row.ID] = row
			}
		}
	}
	rk := slices.Clone(order)
	slices.SortStableFunc(rk, func(a, b int64) int { return cmpDesc(r.sigScores[a], r.sigScores[b]) })
	return rk[:min(100, len(rk))], nil
}

// asked reads a request for the channels: the sketch is parsed in the request's language and gives the type shape
// when none was sent.
func asked(q Query, language string, info Obj) *Asked {
	a := &Asked{Query: strings.TrimSpace(q.Query), RawQuery: q.Query, Code: strings.TrimSpace(q.Code), Info: info,
		Sketch: ParseSketch(q.Code, language), Signature: q.Signature}
	if a.Sketch != nil {
		info["sketch"] = a.Sketch
	} else {
		info["sketch"] = nil
	}
	if a.Sketch != nil && strings.TrimSpace(a.Signature) == "" {
		a.Signature = a.Sketch.Signature
		info["signature_from_sketch"] = true
	}
	if a.Signature != "" {
		info["signature"] = a.Signature
	} else {
		info["signature"] = nil
	}
	return a
}
