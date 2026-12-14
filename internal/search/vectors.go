package search

import (
	"cmp"
	"container/heap"
	"context"
	"math"
	"runtime"
	"slices"
	"sync"

	"codeatlas/internal/embed"
	"codeatlas/internal/index"
)

// VectorCacheBytes bounds the vector matrices kept in memory; the least recently used library goes first.
const VectorCacheBytes = 512 << 20

// matrix is one library's vectors in entry id order: each unit-length row as embed.Dim int8 values and one float32
// scale (symmetric, scale = max|x|/127), a quarter of the float32 size (research R6). Scores from it rank; shown
// similarities and the head of the ranking are re-scored exactly from the stored float32 vectors.
type matrix struct {
	gen   int64
	ids   []int64
	q     []int8    // len(ids) × embed.Dim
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
	var d int32
	for i := range a {
		d += int32(a[i]) * int32(b[i])
	}
	return float32(d) * sa * sb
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

// scanChunk is the fewest rows one goroutine scans.
const scanChunk = 4096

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
				x := hit{i, int8Score(qq, sq, m.q[i*embed.Dim:(i+1)*embed.Dim], m.scale[i])}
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

type vectorCache struct {
	mu    sync.Mutex
	libs  map[int64]*matrix
	masks map[int64]*mask
	clock uint64
}

func newVectorCache() vectorCache {
	return vectorCache{libs: map[int64]*matrix{}, masks: map[int64]*mask{}}
}

func (e *Engine) indexGen(ctx context.Context, lib int64) (int64, error) {
	var gen int64 = -1
	rows, err := e.DB.QueryContext(ctx, `SELECT index_gen FROM libraries WHERE id = ?`, lib)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		if err := rows.Scan(&gen); err != nil {
			return 0, err
		}
	}
	return gen, rows.Err()
}

// vectors returns a library's matrix, read again when the library changed.
func (e *Engine) vectors(ctx context.Context, lib int64) (*matrix, error) {
	gen, err := e.indexGen(ctx, lib)
	if err != nil {
		return nil, err
	}
	c := &e.vec
	c.mu.Lock()
	if m, ok := c.libs[lib]; ok && m.gen == gen {
		c.clock++
		m.used = c.clock
		c.mu.Unlock()
		return m, nil
	}
	c.mu.Unlock()
	rows, err := e.DB.QueryContext(ctx, `SELECT symbol_id, vec FROM embeddings WHERE lib_id = ? ORDER BY symbol_id`, lib)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	m := &matrix{gen: gen}
	v := make([]float32, embed.Dim)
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
	c.libs[lib] = m
	total := 0
	for _, x := range c.libs {
		total += x.bytes()
	}
	for total > VectorCacheBytes {
		var oldest int64 = -1
		for id, x := range c.libs {
			if id != lib && (oldest < 0 || x.used < c.libs[oldest].used) {
				oldest = id
			}
		}
		if oldest < 0 {
			break
		}
		total -= c.libs[oldest].bytes()
		delete(c.libs, oldest)
	}
	return m, nil
}

// releaseMask tells for each row of the library's matrix whether that entry exists in the release.
func (e *Engine) releaseMask(ctx context.Context, m *matrix, release int64) ([]bool, error) {
	c := &e.vec
	c.mu.Lock()
	if k, ok := c.masks[release]; ok && k.gen == m.gen && k.n == len(m.ids) {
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
		c.masks = map[int64]*mask{}
	}
	c.masks[release] = &mask{gen: m.gen, n: len(m.ids), in: in}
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

// exactCosines are the full-precision similarities of q to the stored vectors of ids; ids without a vector are absent.
func (e *Engine) exactCosines(ctx context.Context, ids []int64, q []float32) (map[int64]float32, error) {
	out := map[int64]float32{}
	for i := 0; i < len(ids); i += 500 {
		if err := e.exactChunk(ctx, ids[i:min(i+500, len(ids))], q, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (e *Engine) exactChunk(ctx context.Context, ids []int64, q []float32, out map[int64]float32) error {
	rows, err := e.DB.QueryContext(ctx, `SELECT symbol_id, vec FROM embeddings WHERE symbol_id IN `+idList(ids)) //nolint:gosec // integer ids
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	v := make([]float32, embed.Dim)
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
