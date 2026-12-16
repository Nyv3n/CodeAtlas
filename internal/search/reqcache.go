package search

import (
	"container/list"
	"context"
	"fmt"
	"sync"

	"codeatlas/internal/embed"
	"codeatlas/internal/index"
)

// requestKey names a request vector: the model and recipe of the vector kind it is compared with, the cut of the
// text in tokens (0: the model's input length) and the exact text. A vector of another model, recipe or cut has
// another key and is never served.
type requestKey struct {
	model string
	cut   int
	text  string
}

type requestEntry struct {
	key   requestKey
	vec   []float32
	bytes int
}

// requestCache keeps the vectors of request texts (queries and code sketches), least recently used out first,
// within a bound in bytes. A model gives the same vector for the same text, so a cached vector changes no result.
// The vectors are shared between searches and never written to.
type requestCache struct {
	mu    sync.Mutex
	max   int
	used  int
	order *list.List // front: most recently used
	byKey map[requestKey]*list.Element
	hits  uint64
	asked uint64
}

func newRequestCache(maxBytes int) *requestCache {
	return &requestCache{max: maxBytes, order: list.New(), byKey: map[requestKey]*list.Element{}}
}

// requestEntryOverhead is what an entry costs beside its text and its vector: the key, the list element, the map slot.
const requestEntryOverhead = 160

func (c *requestCache) get(k requestKey) ([]float32, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked++
	el, ok := c.byKey[k]
	if !ok {
		return nil, false
	}
	c.hits++
	c.order.MoveToFront(el)
	return el.Value.(*requestEntry).vec, true
}

func (c *requestCache) put(k requestKey, v []float32) {
	e := &requestEntry{key: k, vec: v, bytes: len(k.text) + len(k.model) + 4*len(v) + requestEntryOverhead}
	if e.bytes > c.max {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.byKey[k]; ok {
		c.order.MoveToFront(el)
		return
	}
	c.byKey[k] = c.order.PushFront(e)
	c.used += e.bytes
	for c.used > c.max {
		last := c.order.Back()
		old := last.Value.(*requestEntry)
		c.order.Remove(last)
		delete(c.byKey, old.key)
		c.used -= old.bytes
	}
}

// SetRequestCache bounds the memory of the cached request vectors; 0 turns the cache off. It empties the cache.
func (e *Engine) SetRequestCache(maxBytes int) {
	e.reqMu.Lock()
	defer e.reqMu.Unlock()
	e.req = nil
	if maxBytes > 0 {
		e.req = newRequestCache(maxBytes)
	}
}

// RequestCacheStats are the bytes held by the cached request vectors and how many of the lookups so far were hits.
func (e *Engine) RequestCacheStats() (bytes int, hits, lookups uint64) {
	c := e.requestCache()
	if c == nil {
		return 0, 0, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.used, c.hits, c.asked
}

func (e *Engine) requestCache() *requestCache {
	e.reqMu.Lock()
	defer e.reqMu.Unlock()
	return e.req
}

// requestVector is the vector of a request text for a vector kind, cut at cut tokens where the model can cut
// (0: its input length), from the cache when it is there.
func (e *Engine) requestVector(kind index.VectorKind, text string, cut int) ([]float32, error) {
	cutter, canCut := kind.Emb.(embed.Cutter)
	if !canCut {
		cut = 0
	}
	c, k := e.requestCache(), requestKey{kind.Model(), cut, text}
	if c != nil {
		if v, ok := c.get(k); ok {
			return v, nil
		}
	}
	var v []float32
	var err error
	if cut > 0 {
		v, err = cutter.QueryCut(text, cut)
	} else {
		v, err = kind.Emb.Query(text)
	}
	if err != nil {
		return nil, err
	}
	if c != nil {
		c.put(k, v)
	}
	return v, nil
}

// wordKey names a count in a library's keyword index at one index generation; word "" is the number of entries.
type wordKey struct {
	lib, gen int64
	word     string
}

// maxWordCounts bounds the kept counts; beyond it all are dropped and counted again as they are asked for.
const maxWordCounts = 200_000

// wordCount is the number of a library's entries that hold a word (an FTS query of one word), or with "" the number
// of entries. A count is read once per state of the library's index.
func (e *Engine) wordCount(ctx context.Context, lib, gen int64, word string) (int64, error) {
	k := wordKey{lib, gen, word}
	e.wordMu.Lock()
	n, ok := e.words[k]
	e.wordMu.Unlock()
	if ok {
		return n, nil
	}
	t := fmt.Sprintf("fts_%d", lib)
	var err error
	if word == "" {
		err = e.DB.QueryRowContext(ctx, "SELECT count(*) FROM "+t).Scan(&n) //nolint:gosec // G202: integer table name
	} else {
		err = e.DB.QueryRowContext(ctx, "SELECT count(*) FROM "+t+" WHERE "+t+" MATCH ?", word).Scan(&n) //nolint:gosec // G202: integer table name
	}
	if err != nil {
		return 0, err
	}
	e.wordMu.Lock()
	if len(e.words) >= maxWordCounts {
		e.words = map[wordKey]int64{}
	}
	e.words[k] = n
	e.wordMu.Unlock()
	return n, nil
}

// CommonWordMinEntries is the smallest library in which sketch identifiers are left out as common. In a small
// library a share says little (a word in 40 of 70 entries can still tell them apart), and scoring all of its
// entries costs next to nothing.
const CommonWordMinEntries = 1000

// telling splits the identifiers' words of a code sketch into those worth a keyword query in a library and the
// common ones: a word found in more than CommonWordShare of the library's entries, in a library of at least
// CommonWordMin entries. BM25 gives such a word next to
// no weight, and every entry that holds it has to be scored.
func (e *Engine) telling(ctx context.Context, lib, gen int64, words []string) (kept, common []string, err error) {
	if e.CommonWordShare <= 0 || e.CommonWordShare >= 1 || len(words) == 0 {
		return words, nil, nil
	}
	total, err := e.wordCount(ctx, lib, gen, "")
	if err != nil {
		return nil, nil, err
	}
	if total < int64(e.CommonWordMin) {
		return words, nil, nil
	}
	for _, w := range words {
		q := FTSQuery(w)
		if q == "" {
			continue
		}
		n, err := e.wordCount(ctx, lib, gen, q)
		if err != nil {
			return nil, nil, err
		}
		if float64(n) > e.CommonWordShare*float64(total) {
			common = append(common, w)
		} else {
			kept = append(kept, w)
		}
	}
	return kept, common, nil
}
