package search

import (
	"cmp"
	"container/heap"
	"context"
	"math"
	"runtime"
	"slices"
	"sync"

	"codeatlas/internal/index"
)

// VectorCacheBytes bounds the vector matrices kept in memory; the least recently used library goes first. 500,000
// entries need about 550 MiB: 384 values for each description and 768 for each method body, one byte a value, plus
// ids and scales. A smaller bound would make searches over that many entries read matrices again and again. The
// matrices are Go heap: the bound stays well below GOMEMLIMIT (tasks.config).
const VectorCacheBytes = 640 << 20

// matrix is one library's vectors of one channel in entry id order: each unit-length row as dim int8 values and one float32
// scale (symmetric, scale = max|x|/127), a quarter of the float32 size (research R6). Scores from it rank; shown
// similarities and the head of the ranking are re-scored exactly from the stored float32 vectors.
type matrix struct {
	gen   int64
	dim   int
	model string
	ids   []int64
	q     []int8    // len(ids) × dim
	scale []float32 // one per row
	used  uint64
}

// add appends a unit-length row.
func (m *matrix) add(id int64, v []float32) {
	q, s := quantise(v)
	m.ids = append(m.ids, id)
	m.q = append(m.q, q...)
	m.scale = append(m.scale, s)
}

// bytes is the matrix's memory: int8 rows, scales and ids.
func (m *matrix) bytes() int { return len(m.q) + 4*len(m.scale) + 8*len(m.ids) }

// quantise maps v to int8 with one symmetric scale; the zero vector has scale 0.
func quantise(v []float32) ([]int8, float32) {
	var top float32
	for _, x := range v {
		top = max(top, float32(math.Abs(float64(x))))
	}
	q := make([]int8, len(v))
	if top == 0 {
		return q, 0
	}
	s := top / 127
	for i, x := range v {
		q[i] = int8(max(-127, min(127, math.Round(float64(x/s)))))
	}
	return q, s
}

// int8Score approximates the dot product of two quantised vectors.
func int8Score(a []int8, sa float32, b []int8, sb float32) float32 {
	return float32(dotInt8(a, b)) * sa * sb
}

// dotPlain is dotInt8 without the processor's vector instructions, eight values a step into four sums so that a step
// does not wait for the one before. Whole numbers: every way of adding gives the same result.
func dotPlain(a, b []int8) int32 {
	b = b[:len(a)]
	var d0, d1, d2, d3 int32
	for len(a) >= 8 {
		x, y := a[:8], b[:8]
		d0 += int32(x[0])*int32(y[0]) + int32(x[4])*int32(y[4])
		d1 += int32(x[1])*int32(y[1]) + int32(x[5])*int32(y[5])
		d2 += int32(x[2])*int32(y[2]) + int32(x[6])*int32(y[6])
		d3 += int32(x[3])*int32(y[3]) + int32(x[7])*int32(y[7])
		a, b = a[8:], b[8:]
	}
	for i := range a {
		d0 += int32(a[i]) * int32(b[i])
	}
	return d0 + d1 + d2 + d3
}

// hit is a row and its approximate score.
type hit struct {
	row   int
	score float32
}

// better orders hits: higher score first, then the lower row (the order of a stable sort by score).
func better(a, b hit) bool { return a.score > b.score || a.score == b.score && a.row < b.row }

// worstFirst is a heap with the weakest kept hit on top.
type worstFirst []hit

func (h worstFirst) Len() int           { return len(h) }
func (h worstFirst) Less(i, j int) bool { return better(h[j], h[i]) }
func (h worstFirst) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *worstFirst) Push(x any)        { *h = append(*h, x.(hit)) }
func (h *worstFirst) Pop() any          { old := *h; x := old[len(old)-1]; *h = old[:len(old)-1]; return x }

// scanChunk is the fewest rows one goroutine scans. A row takes some ten nanoseconds, so a smaller part costs more
// to start, and to keep its own best k, than it saves; the libraries of a search are scanned side by side anyway.
const scanChunk = 65536

// scored returns the best k rows inside the mask by approximate score, best first. Row chunks are scanned in
// parallel, each keeping its own top k; the heaps are merged.
func (m *matrix) scored(q []float32, in []bool, k int) []hit {
	if k <= 0 || len(m.ids) == 0 {
		return nil
	}
	qq, sq := quantise(q)
	n := len(m.ids)
	parts := max(1, min(runtime.GOMAXPROCS(0), n/scanChunk))
	per := (n + parts - 1) / parts
	tops := make([][]hit, parts)
	var wg sync.WaitGroup
	for p := range parts {
		wg.Go(func() {
			h := worstFirst{}
			for i := p * per; i < min(n, (p+1)*per); i++ {
				if !in[i] {
					continue
				}
				x := hit{i, int8Score(qq, sq, m.q[i*m.dim:(i+1)*m.dim], m.scale[i])}
				if h.Len() < k {
					heap.Push(&h, x)
				} else if better(x, h[0]) {
					h[0] = x
					heap.Fix(&h, 0)
				}
			}
			tops[p] = h
		})
	}
	wg.Wait()
	all := slices.Concat(tops...)
	slices.SortFunc(all, func(a, b hit) int {
		if better(a, b) {
			return -1
		}
		return 1
	})
	return all[:min(k, len(all))]
}

// scan is scored without the scores.
func (m *matrix) scan(q []float32, in []bool, k int) []int {
	hs := m.scored(q, in, k)
	out := make([]int, len(hs))
	for i, h := range hs {
		out[i] = h.row
	}
	return out
}

// rescore orders the first n of order by their exact score, best first, ties in their present order.
func rescore[T any](order []T, n int, exact func(T) float32) {
	head := order[:min(n, len(order))]
	s := make(map[int]float32, len(head))
	idx := make([]int, len(head))
	for i, x := range head {
		s[i], idx[i] = exact(x), i
	}
	slices.SortStableFunc(idx, func(a, b int) int { return cmp.Compare(s[b], s[a]) })
	sorted := make([]T, len(head))
	for i, j := range idx {
		sorted[i] = head[j]
	}
	copy(head, sorted)
}

type mask struct {
	gen int64
	n   int
	in  []bool
}

// vecKey names a cached matrix or mask: a library (or a release) and a channel.
type vecKey struct {
	id      int64
	channel string
}

type vectorCache struct {
	mu    sync.Mutex
	libs  map[vecKey]*matrix
	masks map[vecKey]*mask
	clock uint64
}

func newVectorCache() vectorCache {
	return vectorCache{libs: map[vecKey]*matrix{}, masks: map[vecKey]*mask{}}
}

// vectors returns a library's matrix of one vector kind, read again when the library changed: gen is the library's
// index generation as the caller read it. Vectors of another model than the kind's are stale and left out.
func (e *Engine) vectors(ctx context.Context, lib int64, k index.VectorKind, gen int64) (*matrix, error) {
	key := vecKey{lib, k.Channel}
	c := &e.vec
	c.mu.Lock()
	if m, ok := c.libs[key]; ok && m.gen == gen && m.model == k.Model() {
		c.clock++
		m.used = c.clock
		c.mu.Unlock()
		return m, nil
	}
	c.mu.Unlock()
	dim := k.Emb.Dim()
	rows, err := e.DB.QueryContext(ctx, `SELECT symbol_id, vec FROM vectors WHERE lib_id = ? AND channel = ? AND model = ?
		AND length(vec) = ? ORDER BY symbol_id`, lib, k.Channel, k.Model(), 4*dim)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	m := &matrix{gen: gen, dim: dim, model: k.Model()}
	v := make([]float32, dim)
	for rows.Next() {
		var id int64
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			return nil, err
		}
		unitRow(b, v)
		m.add(id, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clock++
	m.used = c.clock
	c.libs[key] = m
	total := 0
	for _, x := range c.libs {
		total += x.bytes()
	}
	for total > VectorCacheBytes {
		var oldest vecKey
		found := false
		for id, x := range c.libs {
			if id != key && (!found || x.used < c.libs[oldest].used) {
				oldest, found = id, true
			}
		}
		if !found {
			break
		}
		total -= c.libs[oldest].bytes()
		delete(c.libs, oldest)
	}
	return m, nil
}

// releaseMask tells for each row of the library's matrix whether that entry exists in the release.
func (e *Engine) releaseMask(ctx context.Context, m *matrix, channel string, release int64) ([]bool, error) {
	c := &e.vec
	key := vecKey{release, channel}
	c.mu.Lock()
	if k, ok := c.masks[key]; ok && k.gen == m.gen && k.n == len(m.ids) {
		c.mu.Unlock()
		return k.in, nil
	}
	c.mu.Unlock()
	rows, err := e.DB.QueryContext(ctx, `SELECT symbol_id FROM symbol_versions WHERE version_id = ?`, release)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	own := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		own[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	in := make([]bool, len(m.ids))
	for i, id := range m.ids {
		in[i] = own[id]
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.masks) > 2000 {
		c.masks = map[vecKey]*mask{}
	}
	c.masks[key] = &mask{gen: m.gen, n: len(m.ids), in: in}
	return in, nil
}

// unitRow decodes a stored vector into v at unit length, as the similarity has always been computed.
func unitRow(b []byte, v []float32) {
	index.VectorOf(b, v)
	var norm float32
	for _, x := range v {
		norm += x * x
	}
	n := float32(math.Sqrt(float64(norm))) + 1e-9
	for i := range v {
		v[i] /= n
	}
}

// exactCosines are the full-precision similarities of q to the stored vectors of ids in one vector kind; ids
// without a current vector are absent.
func (e *Engine) exactCosines(ctx context.Context, k index.VectorKind, ids []int64, q []float32) (map[int64]float32, error) {
	out := map[int64]float32{}
	for i := 0; i < len(ids); i += 500 {
		if err := e.exactChunk(ctx, k, ids[i:min(i+500, len(ids))], q, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (e *Engine) exactChunk(ctx context.Context, k index.VectorKind, ids []int64, q []float32, out map[int64]float32) error {
	query := `SELECT symbol_id, vec FROM vectors WHERE channel = ? AND model = ? AND length(vec) = ? AND symbol_id IN ` + idList(ids) //nolint:gosec // G202: integer ids
	rows, err := e.DB.QueryContext(ctx, query, k.Channel, k.Model(), 4*len(q))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	v := make([]float32, len(q))
	for rows.Next() {
		var id int64
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			return err
		}
		unitRow(b, v)
		var s float32
		for j, x := range v {
			s += x * q[j]
		}
		out[id] = s
	}
	return rows.Err()
}
