package index

import (
	"context"
	"database/sql"
	"encoding/binary"
	"math"
	"strings"

	"codeatlas/internal/embed"
)

// The channels that keep a vector per entry.
const (
	ChannelDescription = "description"
	ChannelBody        = "body"
)

// EmbedBatch is how many entries are embedded per write transaction.
const EmbedBatch = 256

// VectorKind is the vectors one search channel keeps: which entries have one, what text it is made from and the
// model that makes it.
type VectorKind struct {
	Channel string
	Emb     embed.Embedder
	// Recipe names how the embedded text is made; a new recipe makes the stored vectors stale.
	Recipe string
	// Where selects the entries that can have a vector: a condition on symbols s and its library l.
	Where string
	// Text is what an entry's vector is made from; "" when the entry has nothing for this channel.
	Text func(ctx context.Context, db *sql.DB, id int64) (string, error)
}

// Model is the id stored with every vector of the kind: the model and the recipe of its text. Vectors with another
// id are stale: they are not searched and are made again.
func (k VectorKind) Model() string { return k.Emb.Model() + "/" + k.Recipe }

// Vectors are the vector kinds of a service.
type Vectors []VectorKind

// Kind returns the kind of a channel.
func (vs Vectors) Kind(channel string) (VectorKind, bool) {
	for _, k := range vs {
		if k.Channel == channel {
			return k, true
		}
	}
	return VectorKind{}, false
}

// visibleWhere selects the entries a search can return: the public and protected ones, and in a project's own
// working copy every entry, so a private helper is found before it is written again.
const visibleWhere = `(s.visibility IN ('public','protected') OR l.kind = 'workspace')`

// NewVectors are the vector kinds of the search: descriptions, made by the text model, and method bodies, made by
// the code model. A nil model leaves its kind out.
func NewVectors(text, code embed.Embedder) Vectors {
	var vs Vectors
	if text != nil {
		vs = append(vs, VectorKind{Channel: ChannelDescription, Emb: text, Recipe: "prose-1", Where: visibleWhere, Text: DescriptionText})
	}
	if code != nil {
		vs = append(vs, VectorKind{Channel: ChannelBody, Emb: code, Recipe: "source-1",
			Where: visibleWhere + ` AND s.kind IN ('method','constructor')`, Text: BodyText})
	}
	return vs
}

// BodyText is what a method's body vector is made from: its source as extracted, declaration and body, without the
// doc comment. "" for a declaration without a body (an abstract or interface method), which has no code to compare.
func BodyText(ctx context.Context, db *sql.DB, id int64) (string, error) {
	var src string
	if err := db.QueryRowContext(ctx, `SELECT source FROM symbols WHERE id = ?`, id).Scan(&src); err != nil {
		return "", err
	}
	if !strings.Contains(src, "{") && !strings.Contains(src, "=>") {
		return "", nil
	}
	return src, nil
}

func (k VectorKind) missingSQL(sel string) string {
	return `SELECT ` + sel + ` FROM symbols s JOIN libraries l ON l.id = s.lib_id WHERE s.lib_id = ? AND ` + k.Where + `
		AND NOT EXISTS (SELECT 1 FROM vectors v WHERE v.symbol_id = s.id AND v.channel = ? AND v.model = ?)`
}

// MissingVectors counts a library's entries that still lack a current vector of any kind.
func MissingVectors(ctx context.Context, db *sql.DB, vs Vectors, lib int64) (int, error) {
	total := 0
	for _, k := range vs {
		var n int
		if err := db.QueryRowContext(ctx, k.missingSQL("COUNT(*)"), lib, k.Channel, k.Model()).Scan(&n); err != nil { //nolint:gosec // G202: fixed conditions
			return 0, err
		}
		total += n
	}
	return total, nil
}

// EmbedMissing makes the vectors a library's entries lack, for every kind; unchanged entries keep theirs. The model
// runs outside the write transaction; vectors are committed in batches, each bumping index_gen. It answers how many
// entries got a vector.
func EmbedMissing(ctx context.Context, db DB, vs Vectors, lib int64) (int, error) {
	total := 0
	for _, k := range vs {
		n, err := k.embedMissing(ctx, db, lib)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

func (k VectorKind) embedMissing(ctx context.Context, db DB, lib int64) (int, error) {
	ids, err := queryIDs(ctx, db.R, k.missingSQL("s.id")+` ORDER BY s.id`, lib, k.Channel, k.Model())
	if err != nil {
		return 0, err
	}
	model := k.Model()
	for i := 0; i < len(ids); i += EmbedBatch {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		chunk := ids[i:min(i+EmbedBatch, len(ids))]
		var texts []string
		var at []int // position in chunk of each text
		for j, id := range chunk {
			t, err := k.Text(ctx, db.R, id)
			if errorsIsNoRows(err) {
				continue // pruned meanwhile
			}
			if err != nil {
				return 0, err
			}
			if t != "" {
				texts, at = append(texts, t), append(at, j)
			}
		}
		blobs := make([][]byte, len(chunk)) // nil: nothing for this channel
		if len(texts) > 0 {
			vecs, err := k.Emb.Embed(texts)
			if err != nil {
				return 0, err
			}
			for n, j := range at {
				blobs[j] = VectorBytes(vecs[n])
			}
		}
		err = db.Tx.InTx(ctx, func(tx *sql.Tx) error {
			for j, id := range chunk {
				b := blobs[j]
				if b == nil {
					b = []byte{}
				}
				// the entry may have been pruned while the model ran
				if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO vectors (symbol_id, channel, lib_id, model, vec)
					SELECT ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM symbols WHERE id = ?)`, id, k.Channel, lib, model, b, id); err != nil {
					return err
				}
			}
			_, err := tx.ExecContext(ctx, `UPDATE libraries SET index_gen = index_gen + 1 WHERE id = ?`, lib)
			return err
		})
		if err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// VectorBytes encodes a vector as stored: little-endian float32 values.
func VectorBytes(v []float32) []byte {
	out := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(x))
	}
	return out
}

// VectorOf decodes a stored vector into dst; b holds at least len(dst) values.
func VectorOf(b []byte, dst []float32) {
	for i := range dst {
		dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
}

// EmbedStale makes the missing and stale vectors of every library, one library after the other; it is what brings
// an index made by an older version up to the current models and recipes while the service runs. Search keeps
// working meanwhile: an entry is found through the vectors it already has and through the channels without a
// model. report is told each library that needed vectors and how many it got.
func EmbedStale(ctx context.Context, db DB, vs Vectors, report func(lib int64, embedded int, err error)) {
	if len(vs) == 0 {
		return
	}
	libs, err := queryIDs(ctx, db.R, `SELECT id FROM libraries ORDER BY id`)
	if err != nil {
		report(0, 0, err)
		return
	}
	for _, lib := range libs {
		if ctx.Err() != nil {
			return
		}
		n, err := MissingVectors(ctx, db.R, vs, lib)
		if err == nil && n == 0 {
			continue
		}
		if err == nil {
			n, err = EmbedMissing(ctx, db, vs, lib)
		}
		if ctx.Err() != nil {
			return
		}
		report(lib, n, err)
	}
}
