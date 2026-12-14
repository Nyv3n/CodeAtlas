package search

import (
	"context"
	"math"
	"sync"

	"codeatlas/internal/embed"
	"codeatlas/internal/index"
)

// VectorCacheBytes bounds the vector matrices kept in memory; the least recently used library goes first.
const VectorCacheBytes = 512 << 20

// matrix is one library's vectors: entry ids and unit-length rows, in entry id order.
type matrix struct {
	gen  int64
	ids  []int64
	rows []float32 // len(ids) × embed.Dim
	used uint64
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
		index.VectorOf(b, v)
		var norm float32
		for _, x := range v {
			norm += x * x
		}
		n := float32(math.Sqrt(float64(norm))) + 1e-9
		for i := range v {
			v[i] /= n
		}
		m.ids = append(m.ids, id)
		m.rows = append(m.rows, v...)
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
		total += 4 * len(x.rows)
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
		total -= 4 * len(c.libs[oldest].rows)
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

// cosines are the dot products of q with every row.
func cosines(m *matrix, q []float32) []float32 {
	out := make([]float32, len(m.ids))
	for i := range m.ids {
		row := m.rows[i*embed.Dim : (i+1)*embed.Dim]
		var s float32
		for j, x := range row {
			s += x * q[j]
		}
		out[i] = s
	}
	return out
}
