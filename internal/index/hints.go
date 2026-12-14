package index

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"codeatlas/internal/embed"
)

// EmbedBatch is how many entries are embedded per write transaction.
const EmbedBatch = 256

// maxEmbedText bounds the text an entry's vector is made from, in characters.
const maxEmbedText = 1500

// MissingEmbeddings counts a library's public and protected entries that have no vector yet.
func MissingEmbeddings(ctx context.Context, db *sql.DB, lib int64) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM symbols WHERE lib_id = ? AND visibility IN ('public','protected')
		AND id NOT IN (SELECT symbol_id FROM embeddings WHERE lib_id = ?)`, lib, lib).Scan(&n)
	return n, err
}

// DB is the index database: write transactions and the read pool (the kit's sqlitex.DB gives both).
type DB struct {
	Tx Txer
	R  *sql.DB
}

// EmbedMissing embeds the public and protected entries of a library that have no vector yet; unchanged entries keep
// theirs. The model runs outside the write transaction; vectors are committed in batches, each bumping index_gen.
func EmbedMissing(ctx context.Context, db DB, emb embed.Embedder, lib int64) (int, error) {
	if emb == nil {
		return 0, nil
	}
	ids, err := queryIDs(ctx, db.R, `SELECT id FROM symbols WHERE lib_id = ? AND visibility IN ('public','protected')
		AND id NOT IN (SELECT symbol_id FROM embeddings WHERE lib_id = ?) ORDER BY id`, lib, lib)
	if err != nil {
		return 0, err
	}
	for i := 0; i < len(ids); i += EmbedBatch {
		chunk := ids[i:min(i+EmbedBatch, len(ids))]
		texts := make([]string, len(chunk))
		for j, id := range chunk {
			if texts[j], err = EmbedText(ctx, db.R, id); err != nil {
				return 0, err
			}
		}
		vecs, err := emb.Embed(texts)
		if err != nil {
			return 0, err
		}
		err = db.Tx.InTx(ctx, func(tx *sql.Tx) error {
			for j, id := range chunk {
				// the entry may have been pruned while the model ran
				if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO embeddings (symbol_id, lib_id, vec)
					SELECT ?, ?, ? WHERE EXISTS (SELECT 1 FROM symbols WHERE id = ?)`, id, lib, VectorBytes(vecs[j]), id); err != nil {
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

// VectorOf decodes a stored vector into dst (len embed.Dim).
func VectorOf(b []byte, dst []float32) {
	for i := range dst {
		dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
}

// EmbedText is what an entry's vector is made from: the queries it answered and its description first, then the facts.
func EmbedText(ctx context.Context, db *sql.DB, id int64) (string, error) {
	var searchText, key string
	var lib int64
	if err := db.QueryRowContext(ctx, `SELECT search_text, key, lib_id FROM symbols WHERE id = ?`, id).Scan(&searchText, &key, &lib); err != nil {
		return "", err
	}
	desc, err := Summary(ctx, db, id)
	if err != nil {
		return "", err
	}
	aliases, err := queryAliases(ctx, db, lib, key)
	if err != nil {
		return "", err
	}
	var head []string
	if len(aliases) > 0 {
		head = append(head, "Used for: "+strings.Join(aliases, "; ")+".")
	}
	if desc != "" {
		head = append(head, desc)
	}
	text := searchText
	if h := strings.Join(head, " "); h != "" {
		text = h + " " + searchText
	}
	if r := []rune(text); len(r) > maxEmbedText {
		text = string(r[:maxEmbedText])
	}
	return text, nil
}

// Summary is the description of an entry ("" when none): written by an agent, a hint, never a fact.
func Summary(ctx context.Context, db *sql.DB, id int64) (string, error) {
	var text string
	err := db.QueryRowContext(ctx, `SELECT d.text FROM symbols s JOIN summaries d
		ON d.lib_id = s.lib_id AND d.key = s.key AND d.content_hash = s.content_hash WHERE s.id = ?`, id).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return text, err
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func queryAliases(ctx context.Context, db querier, lib int64, key string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT query FROM query_links WHERE lib_id = ? AND key = ? AND query <> '' ORDER BY at, id`, lib, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return nil, err
		}
		if q = strings.TrimSpace(q); !slices.Contains(out, q) && len(out) < 12 {
			out = append(out, q)
		}
	}
	return out, rows.Err()
}

func queryIDs(ctx context.Context, db querier, q string, args ...any) ([]int64, error) {
	rows, err := db.QueryContext(ctx, q, args...)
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

type docEntry struct {
	id                 int64
	key, hash, javadoc string
}

func docEntries(ctx context.Context, tx *sql.Tx, lib int64, where string, args ...any) ([]docEntry, error) {
	q := `SELECT id, key, content_hash, javadoc FROM symbols s WHERE s.lib_id = ? AND ` + where //nolint:gosec // G202: fixed conditions
	rows, err := tx.QueryContext(ctx, q, append([]any{lib}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []docEntry
	for rows.Next() {
		var e docEntry
		if err := rows.Scan(&e.id, &e.key, &e.hash, &e.javadoc); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// refreshDocs rebuilds the keyword doc of the matching entries and drops their vectors (embedded again afterwards).
func refreshDocs(ctx context.Context, tx *sql.Tx, lib int64, where string, args ...any) error {
	todo, err := docEntries(ctx, tx, lib, where, args...)
	if err != nil {
		return err
	}
	for _, e := range todo {
		doc, err := ftsDoc(ctx, tx, lib, e.key, e.hash, e.javadoc)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE `+ftsName(lib)+` SET doc = ? WHERE rowid = ?`, doc, e.id); err != nil { //nolint:gosec // G202: integer table name
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM embeddings WHERE symbol_id = ?`, e.id); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE libraries SET index_gen = index_gen + 1 WHERE id = ?`, lib)
	return err
}

// Description is one description an agent wrote for an entry it read.
type Description struct{ Key, ContentHash, Text string }

// SetSummaries stores descriptions; only entries that exist in the library with that content are accepted. A
// description joins the keyword index and the embedded text of its entries. It answers how many were stored.
func SetSummaries(ctx context.Context, db DB, emb embed.Embedder, lib int64, items []Description, origin *int64, model string, now time.Time) (int, error) {
	n := 0
	err := db.Tx.InTx(ctx, func(tx *sql.Tx) error {
		for _, it := range items {
			var one int
			err := tx.QueryRowContext(ctx, `SELECT 1 FROM symbols WHERE lib_id = ? AND key = ? AND content_hash = ?`, lib, it.Key, it.ContentHash).Scan(&one)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO summaries (lib_id, key, content_hash, text, origin_account_id, model, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, lib, it.Key, it.ContentHash, it.Text, origin, model, now.UnixMilli()); err != nil {
				return err
			}
			if err := refreshDocs(ctx, tx, lib, `s.key = ? AND s.content_hash = ?`, it.Key, it.ContentHash); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	_, err = EmbedMissing(ctx, db, emb, lib)
	return n, err
}

// QueryLink records that a request led to an entry; its query becomes an alias of the entry.
type QueryLink struct {
	Request         int64
	Library         int64
	Key, FQN, Query string
	How             string // created or used
	Score           float64
	Account         *int64
	At              time.Time
}

// AddQueryLink stores a link and refreshes the entry's keyword doc and vector; it answers whether the link is new.
func AddQueryLink(ctx context.Context, db DB, emb embed.Embedder, l QueryLink) (bool, error) {
	added := false
	err := db.Tx.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO query_links (request_id, lib_id, key, fqn, query, how, score, at, account_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, l.Request, l.Library, l.Key, l.FQN, l.Query, l.How, math.Round(l.Score*1000)/1000, l.At.UnixMilli(), l.Account)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		added = true
		return refreshDocs(ctx, tx, l.Library, `s.key = ?`, l.Key)
	})
	if err != nil || !added {
		return false, err
	}
	_, err = EmbedMissing(ctx, db, emb, l.Library)
	return true, err
}

// Undescribed is an entry without a description yet.
type Undescribed struct {
	ID                                                  int64
	Key, ContentHash, FQN, Kind, Signature, Doc, Source string
}

const undescribedWhere = `s.lib_id = ? AND s.visibility IN ('public','protected') AND s.kind <> 'field'
	AND NOT EXISTS (SELECT 1 FROM summaries d WHERE d.lib_id = s.lib_id AND d.key = s.key AND d.content_hash = s.content_hash)`

// UndescribedEntries lists up to limit entries of a library without a description, after the entry id after.
func UndescribedEntries(ctx context.Context, db *sql.DB, lib int64, limit int, after int64) ([]Undescribed, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.id, s.key, s.content_hash, s.fqn, s.kind, s.signature, s.javadoc, s.source
		FROM symbols s WHERE `+undescribedWhere+` AND s.id > ? ORDER BY s.id LIMIT ?`, lib, after, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Undescribed
	for rows.Next() {
		var u Undescribed
		if err := rows.Scan(&u.ID, &u.Key, &u.ContentHash, &u.FQN, &u.Kind, &u.Signature, &u.Doc, &u.Source); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountUndescribed counts a library's entries without a description.
func CountUndescribed(ctx context.Context, db *sql.DB, lib int64) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM symbols s WHERE `+undescribedWhere, lib).Scan(&n)
	return n, err
}

// ReleaseSources reads the stored source files of a release (none when it does not exist yet).
func ReleaseSources(ctx context.Context, db *sql.DB, lib int64, version string) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT f.path, f.content FROM files f JOIN versions v ON v.id = f.version_id
		WHERE v.lib_id = ? AND v.version = ?`, lib, version)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var p, c string
		if err := rows.Scan(&p, &c); err != nil {
			return nil, err
		}
		out[p] = c
	}
	return out, rows.Err()
}
