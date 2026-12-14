// Package sqlite is CodeAtlas's storage: the schema (the kit reference tables plus CodeAtlas's), the start-up
// state check, the effective scope (the only place it is built) and the repositories.
package sqlite

import (
	"context"
	"embed"
	"io/fs"
	"testing/fstest"

	"github.com/Nyv3n/webmcp-kit/sqlitex"
)

// DBFile is the database's file name inside the data directory.
const DBFile = "atlas.db"

// AppID is the database's PRAGMA application_id ("ATLS"): a database without it is foreign and never touched.
const AppID = 0x41544c53

//go:embed migrations/*.sql
var own embed.FS

// Migrations are the forward steps: 0001 the kit reference schema, then CodeAtlas's own.
func Migrations() fs.FS {
	m := fstest.MapFS{"0001_kit.sql": {Data: []byte(sqlitex.ReferenceSchema)}}
	entries, err := fs.ReadDir(own, "migrations")
	if err != nil {
		panic(err) // embedded at build time
	}
	for _, e := range entries {
		data, err := fs.ReadFile(own, "migrations/"+e.Name())
		if err != nil {
			panic(err)
		}
		m[e.Name()] = &fstest.MapFile{Data: data}
	}
	return m
}

func options() sqlitex.Options {
	return sqlitex.Options{AppID: AppID, Migrations: Migrations(), ReadConns: readConns()}
}

// Open opens the database, creating it on an empty volume or applying pending forward steps; it refuses a foreign
// database (sqlitex.ErrForeign) or a newer one (sqlitex.ErrNewer) and changes nothing then.
func Open(ctx context.Context, path string) (*sqlitex.DB, error) {
	return sqlitex.Open(ctx, path, options())
}

// Check reports the database's state (empty, current, older, foreign, newer) without changing it.
func Check(ctx context.Context, path string) (sqlitex.State, error) {
	return sqlitex.Check(ctx, path, options())
}
