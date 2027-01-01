# Local Cache quota accounting on January 1, 2027

## Why measure writes

During the [Relay Pro cold build](https://github.com/relayphone/relay/actions/runs/53174923105)
on LayerFleet 0.1.431 and LayerCache beta.19, the Mac reported 1,531
`deadlineExceeded(connectionError: nil)` warnings by 18:17 UTC. Of these,
780 came from Swift uploads, 510 from Clang uploads and 241 from key
queries. At 18:14 UTC the adapter had served over 4,000 object writes
and 1,990 action writes. It reported zero graph checks or free space
refusals. These are observations during the run, before this change.
The compiler service uses a local Unix socket.

On [49286de](https://github.com/layercompute/layercache/blob/49286de6f57ebe5363b774a1fee0c41640a99df0/internal/artifact/store.go#L306-L412)
every new key charged metadata by summing the lengths of columns in all
existing entries. Each distinct new digest also summed all artifact sizes.
Both queries ran inside the store's exclusive lock. Filling an empty
store with N distinct keys and blobs processed N × (N − 1) existing rows
just for those sums, before any eviction.

## Reproduction

Use Go 1.26.11 with GOMAXPROCS=2. Run the same [benchmarks](../../internal/artifact/usage_test.go)
on the baseline and with [transactional totals](../../internal/artifact/usage.go).
For the baseline include only the new benchmark file on 49286de. Give
the fixture a private temporary directory with enough free space for the
store's built-in reserve. The command for one sample is

```sh
go test ./internal/artifact -run '^$' -bench '^BenchmarkQuota(Put|Reads)$/^20000$' -benchtime=25x -count=1
```

The [fixture](../../internal/artifact/integration_stats_plan_test.go)
inserts 20,000 distinct synthetic metadata rows in each table before the
timer starts. Put stages 25 new small objects on disk, including the
space probes, hashing, sync, rename and SQLite commit. Reads measures
just the two quota queries on an independently initialized store. The
warm-open lock optimization was added after timing and operates entirely
before the timer. The samples ran on a shared Linux amd64 Ryzen 5 3600
with the same Btrfs volume and one benchmark binary per variant.

| Sample order | Implementation | Put (ms/op) | Two quota reads (ms/op) |
| --- | --- | ---: | ---: |
| 1 | Totals | 60.597 | 0.030743 |
| 2 | Scans | 167.195 | 100.927233 |
| 3 | Scans | 168.698 | 104.219784 |
| 4 | Totals | 55.596 | 0.082697 |
| 5 | Totals | 56.137 | 0.038415 |
| 6 | Scans | 324.064 | 100.388772 |

The median full write fell from 168.7 to 56.1 ms. Host load varied.
These samples isolate a growing cost in quota enforcement. They cannot
predict the duration of a Mac build or establish how many timeouts the
change prevents.

## Qualification

The [accounting tests](../../internal/artifact/quota_test.go) compare
the row with both original aggregates, including text and binary lengths.
They exercise rollback, ignored inserts, cross-handle mutations, shared
blob eviction, legacy store migration and opening during a live write.
The first migration installs the triggers and totals in one transaction.
Ordinary access-time updates leave both counters alone.

For a signed rollout, record adapter version, Mac, compiler, source,
storage placement and job count. Compare cold writes, compiler deadlines
by task, any fallback, job time, then a repeat with the same inputs.
Verify the product receipt, all 137 fresh tests and lease handback.
A product hit that skips Xcode does not exercise compiler caching.
