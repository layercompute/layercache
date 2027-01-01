package artifact

import (
	"context"
	"database/sql"
	"fmt"
)

// Match the original quota calculation, including SQLite's length semantics
// for text keys and BLOB metadata. row is a fixed SQL alias, NEW or OLD.
func entryChargeSQL(row string) string {
	return fmt.Sprintf(`(length(%[1]s.integration) + length(%[1]s.project) +
		length(%[1]s.compatibility) + length(%[1]s.native_key) + length(%[1]s.version) +
		length(%[1]s.ref_scope) + length(%[1]s.digest) + length(%[1]s.metadata_json) + 160)`, row)
}

// Every cold Put used to sum both tables under writeMu. Keep the totals in
// SQLite so ignored inserts, rollback, eviction and writers using an older
// binary all account for exactly the rows that commit. Count bytes once per
// digest, but charge metadata for every alias. LRU touches change neither.
func initializeUsage(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS artifact_usage (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		blob_bytes INTEGER NOT NULL CHECK (blob_bytes >= 0),
		metadata_bytes INTEGER NOT NULL CHECK (metadata_bytes >= 0)
	)`); err != nil {
		return err
	}
	// The row and triggers commit together. Once present, a second handle
	// can open without contending for the current writer's WAL lock.
	var ready bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM artifact_usage WHERE id = 1)`).Scan(&ready); err != nil || ready {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Recheck under the write lock in case another opener migrated first.
	for _, statement := range []string{
		`INSERT INTO artifact_usage(id, blob_bytes, metadata_bytes)
			SELECT 1, (SELECT COALESCE(SUM(size), 0) FROM artifacts),
				(SELECT COALESCE(SUM(` + entryChargeSQL("e") + `), 0) FROM cache_entries AS e)
			WHERE NOT EXISTS (SELECT 1 FROM artifact_usage WHERE id = 1)`,
		`CREATE TRIGGER IF NOT EXISTS artifact_usage_insert AFTER INSERT ON artifacts BEGIN
			UPDATE artifact_usage SET blob_bytes = blob_bytes + NEW.size WHERE id = 1;
		END`,
		`CREATE TRIGGER IF NOT EXISTS artifact_usage_delete AFTER DELETE ON artifacts BEGIN
			UPDATE artifact_usage SET blob_bytes = blob_bytes - OLD.size WHERE id = 1;
		END`,
		`CREATE TRIGGER IF NOT EXISTS artifact_usage_size AFTER UPDATE OF size ON artifacts BEGIN
			UPDATE artifact_usage SET blob_bytes = blob_bytes - OLD.size + NEW.size WHERE id = 1;
		END`,
		`CREATE TRIGGER IF NOT EXISTS entry_usage_insert AFTER INSERT ON cache_entries BEGIN
			UPDATE artifact_usage SET metadata_bytes = metadata_bytes + ` + entryChargeSQL("NEW") + ` WHERE id = 1;
		END`,
		`CREATE TRIGGER IF NOT EXISTS entry_usage_delete AFTER DELETE ON cache_entries BEGIN
			UPDATE artifact_usage SET metadata_bytes = metadata_bytes - ` + entryChargeSQL("OLD") + ` WHERE id = 1;
		END`,
		`CREATE TRIGGER IF NOT EXISTS entry_usage_update AFTER UPDATE OF
			integration, project, compatibility, native_key, version, ref_scope, digest, metadata_json ON cache_entries BEGIN
			UPDATE artifact_usage SET metadata_bytes = metadata_bytes - ` + entryChargeSQL("OLD") + ` + ` + entryChargeSQL("NEW") + ` WHERE id = 1;
		END`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return tx.Commit()
}
