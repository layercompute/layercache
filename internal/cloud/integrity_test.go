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
	run(`DELETE FROM layercache_actions_reservations_v1 WHERE reservation_id=7`)
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM layercache_actions_chunks_v1").Scan(&count); err != nil || count != 0 {
		t.Fatal("orphaned chunk", err)
	}
}
