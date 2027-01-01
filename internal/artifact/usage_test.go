package artifact

import (
	"fmt"
	"strings"
	"testing"
)

// The fixture contains metadata only. Each Put stages, hashes, syncs and
// commits a new small object. Limit the iteration count for fixed-size samples.
func BenchmarkQuotaPut(b *testing.B) {
	for _, entries := range []int{1000, 20000} {
		b.Run(fmt.Sprint(entries), func(b *testing.B) {
			store := integrationStatsSQLFixture(b, entries, false)
			ctx := b.Context()
			for i := 0; b.Loop(); i++ {
				name := fmt.Sprintf("quota-%d", i)
				if _, added, err := store.Put(ctx, recoveryTestKey(name), Metadata{}, strings.NewReader(name)); err != nil || !added {
					b.Fatalf("Put = %t, %v", added, err)
				}
			}
		})
	}
}

// Isolate both quota reads from staging, fsync, and SQLite writes.
func BenchmarkQuotaReads(b *testing.B) {
	for _, entries := range []int{1000, 20000} {
		b.Run(fmt.Sprint(entries), func(b *testing.B) {
			store := integrationStatsSQLFixture(b, entries, false)
			ctx := b.Context()
			for b.Loop() {
				if _, err := store.metadataUsage(ctx); err != nil {
					b.Fatal(err)
				}
				if _, err := store.Usage(ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
