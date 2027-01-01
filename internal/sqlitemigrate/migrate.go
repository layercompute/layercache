// Package sqlitemigrate upgrades standalone SQLite files owned by one store.
package sqlitemigrate

import (
	"context"
	"database/sql"
	"fmt"
)

// Apply serializes version reads with writes. A failed copy or invariant check
// rolls back the DDL and leaves the previous version openable.
func Apply(ctx context.Context, db *sql.DB, versions ...[]string) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// An upgraded WAL database can open while another handle is writing.
	// Recheck under the write lock before applying any pending migrations.
	var current int
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil || current == len(versions) {
		return err
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	if current < 0 || current > len(versions) {
		return fmt.Errorf("unsupported SQLite store version %d", current)
	}
	for i, statements := range versions[current:] {
		version := current + i + 1
		for _, sql := range statements {
			if _, err := conn.ExecContext(ctx, sql); err != nil {
				return fmt.Errorf("apply SQLite version %d: %w", version, err)
			}
		}
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", version)); err != nil {
			return err
		}
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	committed = err == nil
	return err
}
