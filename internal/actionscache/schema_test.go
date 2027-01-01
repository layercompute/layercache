package actionscache

import (
	"context"
	"testing"

	"github.com/layercache/layercache/internal/artifact"
)

func TestActionsIdentityAndChunkConstraints(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	blobs, err := artifact.Open(ctx, root, 1024, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer blobs.Close()
	storage, err := OpenPersistentStorage(ctx, root, blobs)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	db := storage.db
	for _, q := range []string{
		"INSERT INTO actions_reservations VALUES(1,'org/repo','linux','main','k','v',5,10,9223372036854775807)",
		"INSERT INTO actions_identities VALUES('org/repo','linux','main','k','v',1,0)",
		"INSERT INTO actions_chunks VALUES(1,0,2,'a')",
		"INSERT INTO actions_chunks VALUES(1,3,4,'b')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		"INSERT INTO actions_chunks VALUES(2,0,2,'missing')",
		"INSERT INTO actions_chunks VALUES(1,2,3,'overlap')",
		"INSERT INTO actions_chunks VALUES(1,5,6,'oversize')",
		"UPDATE actions_identities SET repository='other/repo'",
		"UPDATE actions_identities SET committed=1",
		"UPDATE actions_identities SET committed=2",
		"DELETE FROM actions_reservations",
	} {
		if _, err := db.Exec(q); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
}
