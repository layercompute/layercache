package artifact

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpgradeArtifactGraph(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(root, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	digest := strings.Repeat("a", 64)
	if _, err := db.Exec(`CREATE TABLE artifacts(digest TEXT PRIMARY KEY,size INTEGER NOT NULL,created_at INTEGER NOT NULL,last_accessed_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO artifacts VALUES(?,-1,0,0)", digest); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(ctx, root, 1024, 0); err == nil {
		s.Close()
		t.Fatal("negative legacy size accepted")
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 0 {
		t.Fatal("failed upgrade advanced version", err)
	}
	if _, err := db.Exec("UPDATE artifacts SET size=5"); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, root, 1024, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entry := `INSERT INTO cache_entries VALUES('turbo','app','linux','k','','',?,?,x'7b7d',0,0)`
	pin := `INSERT INTO cache_entry_pins VALUES('ns','owner','turbo','app','linux','k','','',?,?)`
	if _, err := store.db.Exec(entry, digest, 4); err == nil {
		t.Fatal("inconsistent entry accepted")
	}
	if _, err := store.db.Exec(entry, digest, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(pin, strings.Repeat("b", 64), 5); err == nil {
		t.Fatal("inconsistent pin accepted")
	}
	if _, err := store.db.Exec(pin, digest, 5); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"UPDATE artifacts SET size=2",
		"INSERT OR REPLACE INTO artifacts SELECT digest,2,0,0 FROM artifacts",
		"UPDATE cache_entries SET size=2",
		"UPDATE cache_entry_pins SET digest='other'",
		"INSERT INTO artifacts VALUES('bad',1,0,0)",
	} {
		if _, err := store.db.Exec(q); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
}
