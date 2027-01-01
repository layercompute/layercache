package cloud

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestUpgradeCloudRelationshipsAgainstPostgres(t *testing.T) {
	endpoint := os.Getenv("LAYER_CACHE_QA_POSTGRES_URL")
	if endpoint == "" {
		t.Skip("requires LAYER_CACHE_QA_POSTGRES_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	schema := fmt.Sprintf("relationship_qa_%d", time.Now().UnixNano())
	admin, err := sql.Open("pgx", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	scoped, err := postgresURLWithSearchPath(endpoint, schema)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", scoped)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &Store{database: db, config: Config{PostgresURL: scoped}}
	run := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range schemaStatements {
		run(q)
	}
	run(`INSERT INTO layercache_projects_v1(project_id,quota_bytes,metadata_quota_bytes,created_at,updated_at)
       VALUES('one',100,100,now(),now()),('two',100,100,now(),now())`)
	run(`INSERT INTO layercache_artifacts_v1 VALUES('one',repeat('a',64),5,'bytes','key',1,now(),now(),NULL)`)
	run(`INSERT INTO layercache_entries_v1 VALUES(12,'one','turbo','linux','native','','',repeat('a',64),5,'{}',2,now(),now())`)
	run(`INSERT INTO layercache_entry_pins_v1 VALUES('two','ns','owner',12,now())`)
	run(`INSERT INTO layercache_actions_reservations_v1 VALUES(7,'one','org/repo','linux','main','k','v',5,10,now(),now()+interval '1 hour')`)
	run(`INSERT INTO layercache_actions_chunks_v1 VALUES('one',7,0,4,'chunk',repeat('b',64),5,now())`)
	run(`INSERT INTO layercache_uploads_v1(upload_id,project_id,object_key,state,created_at,expires_at)
        VALUES('upload','one','staging','uploading',now(),now()+interval '1 hour')`)
	if err := store.migrate(ctx); err == nil {
		t.Fatal("cross-project legacy pin passed validation")
	}
	// Repair the fixture explicitly. An upgrade must never infer an owner.
	run(`UPDATE layercache_entry_pins_v1 SET project_id='one' WHERE project_id='two'`)
	for range 2 {
		if err := store.migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		"UPDATE layercache_entry_pins_v1 SET project_id='two'",
		"UPDATE layercache_entries_v1 SET size_bytes=4",
		"UPDATE layercache_actions_chunks_v1 SET project_id='two'",
		"UPDATE layercache_actions_chunks_v1 SET end_offset=8",
		"UPDATE layercache_actions_reservations_v1 SET expected_size=11",
		"UPDATE layercache_uploads_v1 SET retained_receipt_id=repeat('a',64)",
		"UPDATE layercache_uploads_v1 SET state='staged'",
		"UPDATE layercache_uploads_v1 SET digest=repeat('a',64)",
		"UPDATE layercache_uploads_v1 SET principal='alice'",
		"UPDATE layercache_uploads_v1 SET digest=repeat('z',64),size_bytes=5",
	} {
		if _, err := db.ExecContext(ctx, q); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
	run(`UPDATE layercache_uploads_v1 SET state='staged',digest=repeat('a',64),size_bytes=5`)
	// Dropping the entry column loses a direct upload's identity. Neither
	// the v2 marker nor an installed but unvalidated CHECK can clear it.
	run(`UPDATE layercache_uploads_v1 SET principal='alice',entry_resource='item'`)
	run(`ALTER TABLE layercache_uploads_v1 DROP COLUMN entry_resource`)
	for range 2 {
		if err := store.migrate(ctx); err == nil {
			t.Fatal("repair accepted an upload missing its entry")
		}
	}
	run(`UPDATE layercache_uploads_v1 SET entry_resource='item'`)
	if err := store.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	run(`DELETE FROM layercache_actions_reservations_v1 WHERE reservation_id=7`)
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM layercache_actions_chunks_v1").Scan(&count); err != nil || count != 0 {
		t.Fatal("orphaned chunk", err)
	}
}

func TestConcurrentIndexWaitsForPublication(t *testing.T) {
	store := newDirectFixture(t, 1<<20).store
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if _, err := store.database.ExecContext(ctx, `DELETE FROM layercache_schema_migrations WHERE version=2;
		DROP INDEX layercache_entry_artifact_v2`); err != nil {
		t.Fatal(err)
	}
	writer, err := store.database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	var pid int
	if err := writer.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.ExecContext(ctx, "LOCK TABLE layercache_entries_v1 IN ROW EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- store.migrateIntegrity(ctx) }()
	// Hold the publication open beyond the DDL timeout once PostgreSQL is
	// actually waiting on it. The index must remain valid after it commits.
	for {
		var waiting bool
		if err := store.database.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM pg_stat_progress_create_index
			WHERE relid='layercache_entries_v1'::regclass AND current_locker_pid=$1)`, pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("index build ended before waiting for writer: %v", err)
		case <-time.After(25 * time.Millisecond):
		}
	}
	select {
	case err := <-done:
		t.Fatalf("index build ended with publication in flight: %v", err)
	case <-time.After(2500 * time.Millisecond):
	}
	if err := writer.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
