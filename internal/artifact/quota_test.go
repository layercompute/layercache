package artifact

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/layercache/layercache/internal/retention"
	"github.com/layercache/layercache/internal/sqlitemigrate"
)

// Keep the original aggregate queries independent of the trigger expressions.
// SQLite length counts characters for key text and bytes for the metadata BLOB.
func checkQuotaAgainstScans(t *testing.T, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) {
	t.Helper()
	var blobs, metadata, wantBlobs, wantMetadata int64
	err := db.QueryRowContext(t.Context(), `SELECT blob_bytes, metadata_bytes,
		(SELECT COALESCE(SUM(size), 0) FROM artifacts),
		(SELECT COALESCE(SUM(
			length(integration) + length(project) + length(compatibility) + length(native_key) +
			length(version) + length(ref_scope) + length(digest) + length(metadata_json) + 160
		), 0) FROM cache_entries)
		FROM artifact_usage`).Scan(&blobs, &metadata, &wantBlobs, &wantMetadata)
	if err != nil {
		t.Fatal(err)
	}
	if blobs != wantBlobs || metadata != wantMetadata {
		t.Fatalf("quota counters = (%d, %d), full scans = (%d, %d)", blobs, metadata, wantBlobs, wantMetadata)
	}
}

func openQuotaTestStore(t *testing.T, root string) *Store {
	t.Helper()
	store, err := Open(t.Context(), root, 1<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	SetFilesystemSpaceForTest(store, 10<<30, 20<<30, 1)
	return store
}

func TestQuotaCountersAcrossStoreHandles(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	first := openQuotaTestStore(t, root)
	second := openQuotaTestStore(t, root)
	checkQuotaAgainstScans(t, first.db)

	key := Key{Integration: "xcode", Project: "téléphone", Compatibility: "arm64", Native: "索引", Version: "1", Ref: "réf"}
	for _, wantCreated := range []bool{true, false} {
		_, created, err := first.Put(ctx, key, Metadata{Tag: "部分"}, strings.NewReader("shared"))
		if err != nil || created != wantCreated {
			t.Fatalf("Put created = %t, %v, want %t", created, err, wantCreated)
		}
		checkQuotaAgainstScans(t, second.db)
	}
	alias := putRetentionEntry(t, second, "alias", "shared", 42)
	checkQuotaAgainstScans(t, first.db)
	if err := first.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	checkQuotaAgainstScans(t, second.db)
	if err := second.Delete(ctx, alias.Key); err != nil {
		t.Fatal(err)
	}
	checkQuotaAgainstScans(t, first.db)
}

func TestQuotaCountersRollBackWithPut(t *testing.T) {
	store := openQuotaTestStore(t, t.TempDir())
	putRetentionEntry(t, store, "existing", "retained", 0)
	failure := errors.New("forced commit failure")
	store.commitTx = func(tx *sql.Tx) error {
		checkQuotaAgainstScans(t, tx)
		return failure
	}
	_, _, err := store.Put(t.Context(), retentionKey("failed"), Metadata{}, strings.NewReader("new"))
	if !errors.Is(err, failure) {
		t.Fatalf("Put error = %v, want forced commit failure", err)
	}
	checkQuotaAgainstScans(t, store.db)
}

func TestQuotaCountersAfterAliasEviction(t *testing.T) {
	for _, policy := range []retention.Policy{retention.LRU, retention.Impact} {
		t.Run(string(policy), func(t *testing.T) {
			store := openQuotaTestStore(t, t.TempDir())
			if err := store.SetEvictionPolicy(policy); err != nil {
				t.Fatal(err)
			}
			putRetentionEntry(t, store, "one", "shared", 0)
			putRetentionEntry(t, store, "two", "shared", 1)
			if err := store.GC(t.Context(), 0); err != nil {
				t.Fatal(err)
			}
			checkQuotaAgainstScans(t, store.db)
		})
	}
}

func TestQuotaMigratesPopulatedStore(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store := openQuotaTestStore(t, root)
	putRetentionEntry(t, store, "one", "shared", 0)
	putRetentionEntry(t, store, "two", "shared", 1)
	before, err := store.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Leave the two previously shipped tables populated with a shared blob.
	if _, err := store.db.ExecContext(ctx, `
		DROP TRIGGER artifact_usage_insert;
		DROP TRIGGER artifact_usage_delete;
		DROP TRIGGER artifact_usage_size;
		DROP TRIGGER entry_usage_insert;
		DROP TRIGGER entry_usage_delete;
		DROP TRIGGER entry_usage_update;
		DROP TABLE artifact_usage;`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	migrated := openQuotaTestStore(t, root)
	checkQuotaAgainstScans(t, migrated.db)
	got, err := migrated.Stats(ctx)
	if err != nil || got.MetadataBytes != before.MetadataBytes || got.UsageBytes != before.UsageBytes {
		t.Fatalf("migrated stats = %+v, %v, want %+v", got, err, before)
	}
	// At the metadata limit, even another alias must displace an old key.
	migrated.maxMetadataBytes = before.MetadataBytes
	putRetentionEntry(t, migrated, "tri", "shared", 0)
	checkQuotaAgainstScans(t, migrated.db)
	stats, err := migrated.Stats(ctx)
	if err != nil || stats.Entries != 2 || stats.MetadataBytes > before.MetadataBytes {
		t.Fatalf("metadata quota after migration = %+v, %v", stats, err)
	}
	// A full blob quota must evict every old alias before accepting new bytes.
	migrated.maxBytes = before.UsageBytes
	putRetentionEntry(t, migrated, "new", "second", 0)
	checkQuotaAgainstScans(t, migrated.db)
	if usage, err := migrated.Usage(ctx); err != nil || usage != before.UsageBytes {
		t.Fatalf("blob quota after migration = %d, %v", usage, err)
	}
	if err := migrated.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openQuotaTestStore(t, root)
	checkQuotaAgainstScans(t, reopened.db)
}

func TestQuotaTracksOnlyChargedChanges(t *testing.T) {
	ctx := t.Context()
	store := openQuotaTestStore(t, t.TempDir())
	putRetentionEntry(t, store, "key", "data", 0)
	for _, statement := range []string{
		"INSERT OR IGNORE INTO artifacts SELECT * FROM artifacts",
		"INSERT OR IGNORE INTO cache_entries SELECT * FROM cache_entries",
		"UPDATE cache_entries SET last_accessed_at = 0",
		"UPDATE artifacts SET last_accessed_at = 0",
		"UPDATE cache_entries SET native_key = 'bigger', metadata_json = x'7b7d'",
	} {
		if _, err := store.db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
		checkQuotaAgainstScans(t, store.db)
	}
	// A size change would invalidate every alias for this digest.
	if _, err := store.db.ExecContext(ctx, "UPDATE artifacts SET size = 5"); err == nil {
		t.Fatal("changed the size of an immutable artifact")
	}
	checkQuotaAgainstScans(t, store.db)
}

func TestQuotaReopenDoesNotCompeteWithWriter(t *testing.T) {
	root := t.TempDir()
	writer := openQuotaTestStore(t, root)
	reader := openQuotaTestStore(t, root)
	ctx := t.Context()
	reader.db.SetMaxOpenConns(1)
	if _, err := reader.db.ExecContext(ctx, "PRAGMA busy_timeout = 1"); err != nil {
		t.Fatal(err)
	}
	tx, err := writer.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE artifacts SET last_accessed_at = 0"); err != nil {
		t.Fatal(err)
	}
	if err := sqlitemigrate.Apply(ctx, reader.db, artifactIdentityV1); err != nil {
		t.Fatalf("checking the current schema required a writer lock: %v", err)
	}
	if err := initializeUsage(ctx, reader.db); err != nil {
		t.Fatalf("opening an initialized store required a writer lock: %v", err)
	}
}
