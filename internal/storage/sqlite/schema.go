// Package sqlite is CodeAtlas's storage: the schema (the kit reference tables plus CodeAtlas's), the start-up
// state check, the effective scope (the only place it is built) and the repositories.
package sqlite

import (
	"context"
	"embed"
	"fmt"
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

func options() sqlitex.Options { return sqlitex.Options{AppID: AppID, Migrations: Migrations()} }

// Open opens the database, creating it on an empty volume or applying pending forward steps; it refuses a foreign
// database (sqlitex.ErrForeign) or a newer one (sqlitex.ErrNewer) and changes nothing then. The state is checked
// read-only first: opening for writing switches the file to WAL before the kit can tell whose it is.
func Open(ctx context.Context, path string) (*sqlitex.DB, error) {
	st, err := Check(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("database %s: %w", path, err)
	}
	switch st {
	case sqlitex.StateForeign:
		return nil, fmt.Errorf("%w: %s was not created by CodeAtlas (for example a Python-era database); start on an "+
			"empty data directory, it is left unchanged", sqlitex.ErrForeign, path)
	case sqlitex.StateNewer:
		return nil, fmt.Errorf("%w: %s was written by a newer CodeAtlas; run that version or restore a backup, it is "+
			"left unchanged", sqlitex.ErrNewer, path)
	}
	return sqlitex.Open(ctx, path, options())
}

// Check reports the database's state (empty, current, older, foreign, newer) without changing it.
func Check(ctx context.Context, path string) (sqlitex.State, error) {
	return sqlitex.Check(ctx, path, options())
}
