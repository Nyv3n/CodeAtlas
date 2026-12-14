package sqlite

import (
	"context"
	"runtime"

	msqlite "modernc.org/sqlite"
)

// MmapBytes is how much of the database file each connection reads through a memory map instead of read calls into
// its own page cache. The mapped pages are the operating system's file cache, shared by all connections and
// reclaimable under memory pressure; they need no read call and no copy (research R5, measured with the load test).
const MmapBytes = 2 << 30

func init() {
	msqlite.RegisterConnectionHook(func(c msqlite.ExecQuerierContext, _ string) error {
		_, err := c.ExecContext(context.Background(), "PRAGMA mmap_size = 2147483648", nil)
		return err
	})
}

// readConns is the size of the read pool: one connection per CPU, at least the kit's 4 and at most 16, so concurrent
// searches do not queue for a connection.
func readConns() int { return min(16, max(4, runtime.GOMAXPROCS(0))) }
