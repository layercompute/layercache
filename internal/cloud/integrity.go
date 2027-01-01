package cloud

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// These are the keys used by retention, eviction and upload recovery. A cache
// entry's surrogate id and an Actions reservation id identify different things.
var integrityIndexes = []struct {
	name, definition string
	unique           bool
}{
	{"layercache_reservation_project_v2", "layercache_actions_reservations_v1(project_id,reservation_id)", true},
	{"layercache_artifact_size_v2", "layercache_artifacts_v1(project_id,digest,size_bytes)", true},
	{"layercache_entry_artifact_v2", "layercache_entries_v1(project_id,digest,size_bytes)", false},
	{"layercache_upload_receipt_v2", "layercache_uploads_v1(project_id,retained_receipt_id) WHERE retained_receipt_id IS NOT NULL", false},
}

var integrityConstraints = []struct{ table, name, definition string }{
	{"layercache_entry_pins_v1", "pin_entry_v2", `FOREIGN KEY(project_id,entry_id)
        REFERENCES layercache_entries_v1(project_id,entry_id) ON DELETE CASCADE`},
	{"layercache_entries_v1", "entry_artifact_v2", `FOREIGN KEY(project_id,digest,size_bytes)
        REFERENCES layercache_artifacts_v1(project_id,digest,size_bytes) ON DELETE RESTRICT`},
	{"layercache_actions_chunks_v1", "chunk_reservation_v2", `FOREIGN KEY(project_id,reservation_id)
        REFERENCES layercache_actions_reservations_v1(project_id,reservation_id) ON DELETE CASCADE`},
	{"layercache_actions_chunks_v1", "chunk_length_v2", `CHECK(end_offset-start_offset = size_bytes-1)`},
	{"layercache_actions_reservations_v1", "reservation_limits_v2", `CHECK(expires_at > created_at AND
        (expected_size IS NULL OR expected_size BETWEEN 0 AND maximum_size))`},
	{"layercache_uploads_v1", "upload_receipt_v2", `FOREIGN KEY(project_id,retained_receipt_id)
        REFERENCES layercache_retained_receipts_v1(project_id,receipt_id) ON DELETE RESTRICT`},
	// Proxied uploads acquire their digest at staging. Direct uploads declare
	// both digest and size up front and bind the principal to one entry.
	{"layercache_uploads_v1", "upload_identity_v2", `CHECK(
        (principal IS NULL) = (entry_resource IS NULL) AND
        (principal IS NULL OR (principal <> '' AND entry_resource <> '' AND retained_receipt_id IS NULL)) AND
        ((digest IS NULL AND size_bytes IS NULL AND state='uploading' AND principal IS NULL) OR
         (digest IS NOT NULL AND digest ~ '^[0-9a-f]{64}$' AND size_bytes IS NOT NULL AND size_bytes >= 0)))`},
	{"layercache_blob_read_leases_v1", "read_identity_v2", `CHECK(
        (principal IS NULL AND entry_resource IS NULL) OR
        (principal IS NOT NULL AND principal <> '' AND entry_resource IS NOT NULL AND entry_resource <> ''))`},
}

// Build indexes outside transactions. One dedicated session owns the lock
// across commits, including cancellation. It is never returned to a pool.
func (store *Store) migrateIntegrity(ctx context.Context) error {
	var done bool
	// A dropped transfer column also drops its CHECK. addMissingColumns
	// restores the column, but a prior v2 marker cannot attest to the check.
	const completed = `SELECT EXISTS (SELECT FROM layercache_schema_migrations WHERE version=2)
		AND EXISTS (SELECT FROM pg_constraint WHERE conrelid='layercache_uploads_v1'::regclass
			AND conname='upload_identity_v2' AND convalidated)
		AND EXISTS (SELECT FROM pg_constraint WHERE conrelid='layercache_blob_read_leases_v1'::regclass
			AND conname='read_identity_v2' AND convalidated)`
	if err := store.database.QueryRowContext(ctx, completed).Scan(&done); err != nil || done {
		return err
	}
	conn, err := pgx.Connect(ctx, store.config.PostgresURL)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	wait, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// A blocking advisory-lock query holds a snapshot that CREATE INDEX
	// CONCURRENTLY must wait for. Release each waiter's snapshot between
	// attempts, and keep the bootstrap transaction lock independent.
	for {
		var locked bool
		if err = conn.QueryRow(wait, "SELECT pg_try_advisory_lock($1)", schemaMigrationAdvisoryLock+1).Scan(&locked); err != nil {
			return err
		}
		if locked {
			break
		}
		select {
		case <-wait.Done():
			return wait.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if err = conn.QueryRow(wait, completed).Scan(&done); err != nil || done {
			return err
		}
	}
	if err = conn.QueryRow(ctx, completed).Scan(&done); err != nil || done {
		return err
	}
	for _, idx := range integrityIndexes {
		var unique string
		if idx.unique {
			unique = "UNIQUE "
		}
		if _, err = conn.Exec(ctx, "CREATE "+unique+"INDEX CONCURRENTLY IF NOT EXISTS "+idx.name+" ON "+idx.definition); err != nil {
			return err
		}
		var valid bool
		if err = conn.QueryRow(ctx, `SELECT indisvalid FROM pg_index WHERE indexrelid=to_regclass($1)`, idx.name).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return fmt.Errorf("invalid index %s requires concurrent rebuild", idx.name)
		}
	}
	// Concurrent index builds wait for existing writers and old snapshots.
	// Only bound lock waits for the table alterations that follow.
	if _, err = conn.Exec(ctx, "SET lock_timeout = '2s'"); err != nil {
		return err
	}
	// Each ADD releases its DDL lock before validation scans historical data.
	// Retry an interrupted upgrade without removing guards on newer writes.
	for _, c := range integrityConstraints {
		var present bool
		if err = conn.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_constraint WHERE conrelid=to_regclass($1) AND conname=$2)`, c.table, c.name).Scan(&present); err != nil {
			return err
		}
		if !present {
			if _, err = conn.Exec(ctx, "ALTER TABLE "+c.table+" ADD CONSTRAINT "+c.name+" "+c.definition+" NOT VALID"); err != nil {
				return err
			}
		}
		if _, err = conn.Exec(ctx, "ALTER TABLE "+c.table+" VALIDATE CONSTRAINT "+c.name); err != nil {
			return err
		}
	}
	_, err = conn.Exec(ctx, `INSERT INTO layercache_schema_migrations(version) VALUES(2) ON CONFLICT (version) DO NOTHING`)
	return err
}
