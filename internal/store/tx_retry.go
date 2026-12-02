package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// WithRetryableWriteTx restarts the entire transaction on SQLite writer contention.
// A busy WAL snapshot cannot be promoted to a writer, even with busy_timeout set.
// The callback must be safe to repeat after a rollback.
func (s *Store) WithRetryableWriteTx(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	var cancel context.CancelFunc
	for delay := 5 * time.Millisecond; ; delay = min(2*delay, 100*time.Millisecond) {
		err := s.WithTx(ctx, false, func(tx *sql.Tx) error {
			return fn(ctx, tx)
		})
		var sqliteErr *sqlite.Error
		if !errors.As(err, &sqliteErr) || sqliteErr.Code()&0xff != sqlite3.SQLITE_BUSY {
			return err
		}
		if cancel == nil {
			ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(delay):
		}
	}
}
