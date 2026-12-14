package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Nyv3n/webmcp-kit/sqlitex"

	"codeatlas/internal/settings"
	"codeatlas/internal/storage/sqlite"
)

// Backup writes a consistent, integrity-checked copy of the whole state to target, which must not exist. It works
// while the service runs. It refuses a data directory without a current database.
func Backup(ctx context.Context, c settings.Config, target string) error {
	path := filepath.Join(c.Kit.DataDir, sqlite.DBFile)
	st, err := sqlite.Check(ctx, path)
	if err != nil {
		return err
	}
	if st != sqlitex.StateCurrent {
		return fmt.Errorf("backup: the database in %s is %s; back up with the version that wrote it", c.Kit.DataDir, st)
	}
	db, err := sqlite.Open(ctx, path)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	return sqlitex.Backup(ctx, db, target)
}

// Restore copies a backup into an empty data directory. It refuses a directory that already has a database, and a
// file that is not a CodeAtlas database, is newer than this version, or fails the integrity check. An older backup
// is brought forward when the service starts.
func Restore(ctx context.Context, c settings.Config, source string) error {
	dst := filepath.Join(c.Kit.DataDir, sqlite.DBFile)
	if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("restore: %s already holds a database; restore only into an empty data directory (a new volume)", c.Kit.DataDir)
	}
	if _, err := os.Stat(source); err != nil {
		return fmt.Errorf("restore: %s cannot be read", source)
	}
	st, err := sqlite.Check(ctx, source)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if st != sqlitex.StateCurrent && st != sqlitex.StateOlder {
		return fmt.Errorf("restore: %s is not a CodeAtlas backup this version can use (%s)", source, st)
	}
	if err := integrity(ctx, source); err != nil {
		return err
	}
	in, err := os.Open(source) //nolint:gosec // the operator names the backup
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp := dst + ".restore"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // inside the data directory
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func integrity(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&res); err != nil {
		return fmt.Errorf("restore: integrity check: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("restore: %s failed the integrity check: %s", path, res)
	}
	return nil
}
