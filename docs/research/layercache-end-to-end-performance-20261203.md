# LayerCache end-to-end performance

## What we have measured

| Workload | Observed time | Measurement boundary |
| --- | ---: | --- |
| Relay, integrated compiler snapshot | 595.870 s cached worker, 453.330 s fresh worker | Same worker bundle, Xcode, Relay tree and pnpm outcome. Xcode saved 26.452 s. Setup took 158.461 s longer. The first receipt attempt rebuilt after source-bundle rotation. |
| Relay, fresh rented Mac, whole DerivedData | 803.0 s cached, 474.8 s with DerivedData disabled | Same source, Xcode 27.2 Release workload, dependency-cache outcomes and JS bundle digest. Other leases joined the cache-hit worker. |
| Relay, fresh rented Mac, compiler snapshot | 207.841 s restore plus Xcode, 251.344 s clean Xcode | The 1.047 GB snapshot took 31.406 s to download and extract and 6.451 s to verify. Xcode took 169.984 s with 4,218 of 4,504 action hits. The full pilot worker ran a second Xcode invocation and took 650.039 s against 494.268 s on the clean worker. |
| Relay, owned Mac | 1,139 s cold Xcode, 354 s fresh DerivedData with a local compiler store, 85 s intact DerivedData | One noisy sample per choice. Local paths and no hosted transfer or publication. |
| Phone, persistent Local Cache, native task stage | 807 ms for 28 task hits | Zero task executions. Setup and the rest of the job are outside the observation. |
| Gradle, isolated fixture, complete operation | 6.303 s cold, 4.485 s warm | Two verified matching native outputs over local HTTP, same session. |

[Integrated Relay benchmark](../evidence/layerfleet-compiler-snapshot-20261203.md) · [LayerFleet rented-worker measurements](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/docs/layercache-plan.md#L119-L213) · [Owned Mac measurements](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/docs/layercache-plan.md#L325-L352) · [Phone evidence](../phone-test-reuse.md) · [Gradle fixture](../operation-measurement.md#qualification)

The 6,261,055,330-byte Relay archive took 160.5 s to transfer and verify,
199.3 s to restore completely and 144.9 s to pack. Restore and pack occupied
344.2 s, 43% of the cache-enabled build. Even removing all 160.5 s of transfer
and verification leaves 642.5 s if the other observed spans stay fixed. That is
167.7 s above the observed disabled build. These are elapsed-time calculations
on one pair with different host contention. The pair lacks comparable Xcode-only
timings. The latest inspected Relay GitHub native gate runs build-for-testing
with `--no-derived-data-cache`, a different workload. A newer matched production
PostHog cohort was unavailable for this investigation.
[Archive qualification](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/docs/layercache-plan.md#L119-L137) · [Relay native gate](https://github.com/relayphone/relay/blob/8bba1a4014b26ff13e2d1ad9f51fa6fc5d884ccb/.github/workflows/native-ios-gate.yml#L156-L164)

LayerCache's general performance gate runs 11 paired cold and warm Turbo
samples per source and requires the warm median to be at most half the cold
median. Its CPU-heavy task saves a small artifact, and Team Cache runs on
loopback. Large hosted archive throughput needs its own gate. Phone's hosted
Gradle evidence is another reason to keep the job clock. An observed compile
job fell to 644 s from an earlier 864 s warm job, while the full workflow with
queueing took 1,409 s versus 1,377 s on different source and VMs.
[Turbo performance gate](../performance.md) · [Hosted Gradle evidence](../evidence/gradle-android-hosted-20261016.md)

## The current archive path

- **Reads.** LayerFleet uses four concurrent 64 MiB direct R2 Range GETs after
  receiving the first full range with a usable ETag. It resumes incomplete
  ranges and renews expired signed URLs. After all ranges land on disk, it reads
  the entire compressed file again to verify SHA-256. It then decompresses and
  extracts into a private sibling directory, applies tracked-source mtimes and
  installs the staged tree. The 512 MiB range probe improved from 10.7 s with
  one reader to 4.9 s with four. A 320 MiB isolated loopback probe through the
  pinned reader confirmed four in-flight ranges and that fan-out waits for
  the complete first response body.
  [Reader](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/worker/src/DerivedDataLayerCache.ts#L232-L364) · [Staging](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/worker/src/Caches.ts#L430-L493) · [R2 probe](https://github.com/layercompute/layerfleet/pull/71) · [Range controls](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/worker/test/DerivedDataLayerCache.test.ts#L124-L218)
- **Deadline.** Current worker source budgets 120 s for remote lookup, transfer
  and staging across LayerCache and the direct R2 fallback. With the earlier
  38.8 s outside transfer and verification held constant, the 6.26 GB archive
  needs about 77 MB/s effective download and verification throughput to meet
  that budget. The recorded transfer and verification averaged 39 MB/s. A
  1 Gbit/s link has a 50 s payload-only floor at this size. The worker's actual
  ceiling is unmeasured.
  [Remote restore budget](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/docs/layercache-plan.md#L3-L13)
- **Writes.** Packing holds the build lock through a tar and `gzip -1` pipeline.
  Publication runs in the background. The hosted/scoped 6.26 GB path sends
  one worker-to-gateway PUT. The pinned MinIO SDK stages unknown-size streams
  with serial multipart upload under LayerCache's staging budget. Commit then
  copies in parallel, four 128 MiB parts at a time for this object size. The
  current presigned single PUT is capped at 5 GiB minus 5 MiB. A gate between
  staging and committing protects the canonical blob and its SQL entry.
  [Worker pack and save](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/worker/src/Caches.ts#L682-L753) · [Writer](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/worker/src/DerivedDataLayerCache.ts#L384-L424) · [Gateway stages](../../internal/cloud/s3.go)

## What to build first

1. **Qualify a cache choice for one real command.** Run the ordinary Relay
   simulator command on fresh, comparable rented workers with both whole-archive
   flags off, with whole-archive restore enabled and saving off, and with an
   integrated compiler snapshot and fresh DerivedData. Add a read/write arm to
   measure the producer separately. Record the untouched and one-edit cases,
   product and coverage checks, and exact Xcode, SDK, paths, dependency state,
   runner class and competing leases. Owned-worker local reuse is a separate
   cohort. The integrated worker can prefetch a verified compiler receipt during
   setup and reuse it after an all-hit, zero-write replay. The integrated
   benchmark exercised one Xcode invocation and exposed source-bundle rotation
   and setup variation. Stabilize receipt replay and isolate setup contention
   before estimating publication payback. The previous pilot's 43.503 s path
   gain and 258.552 s producer save implied about six such reads before storage
   cost, with no integrated whole-job comparison at that point.
   Adding a plan seed suppressed compiler RPCs and ran slower in the local
   fixture, so measure its incremental effect after establishing the baseline.
   [Integrated prefetch](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/worker/src/Builds.ts#L438-L485) · [Receipt reuse](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/worker/src/CompilerPublication.ts) · [Compiler pilot](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/docs/layercache-plan.md#L163-L213)
2. **Measure and decide before moving bytes.** Reuse the LayerCache operation
   recorder for supported commands and LayerFleet's existing build-ID join for
   the Mac worker. Record queue, worker lease time, lookup, network, verification,
   unpack, active build, blocking pack and residual publication spans. For
   concurrent stages report both their durations and the wait they add to the
   critical path. Keep failures, misses, canceled work and clean retries. Start
   policy in shadow mode. Compare expected fresh execution with the observed
   distribution of lookup, cache-hit rate, blocking restore, warm work and clean
   fallback. Use object size, recent throughput and available storage to cap
   the wait on this worker. Save only when expected useful reads repay packing,
   publication and storage. Use opt-in equivalent bypass controls to refresh the
   comparison. An enforced rebuild skips both equivalent remote archives.
   LayerFleet already vendors a shadow policy. Its docs reference canonical
   policy and replay files absent from LayerCache main `015fa95`; reconcile the
   source pin before sharing the implementation.
   [Operation recorder](../operation-measurement.md) · [LayerFleet telemetry and policy](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/docs/layercache-plan.md#L56-L109)
3. **Tune transport on archives that still win.** On each target worker class,
   measure a large verified read into a scratch file and a network-only ceiling
   with the same object and endpoint. Sweep 16, 32, 64 and 128 MiB ranges and
   1, 2, 4, 8 and 16 concurrent workers within a shared byte and request budget.
   These are test points. On healthy large reads, target at least 85% of the
   measured ceiling of the slowest pipeline stage. Stop raising concurrency
   once throughput flattens. Back off on throttling, retry growth and disk or
   CPU contention. Try scheduling
   after the first validated 206 headers and ETag, and test the ordered reassembly
   window and cancellation. A compatible streaming experiment can hash the
   ordered bytes and extract in a bounded private stage concurrently, then admit
   the tree only after full digest, size and extraction checks. Compare with
   today's spool and hash pass. Measure pack and unpack separately before changing
   gzip levels or testing zstd. Retain the current format for existing objects.
   [R2 range and multipart contracts](cache-transfer-and-lazy-filesystem-sources.md#concurrent-r2-reads)
4. **Transfer smaller generations and publish by reference.** If the compiler
   path leaves a material gap, trace access to one compatible DerivedData profile.
   Start with eager metadata and hot groups, independently compressed chunks and
   shards of small files. Keep verified chunks locally and prefetch the remaining
   useful groups during independent setup. Start uploading missing bytes while
   the build runs for outputs the producer can seal or snapshot immutably. Keep
   writes and prefetch below a shared I/O budget when they compete with Xcode.
   After successful build and verification, commit a
   small immutable manifest of hashes, lengths, metadata and compatibility under
   the existing project authority. That metadata transaction makes the new
   generation visible. Bound staging, leases and garbage collection, reconcile
   unknown commits, and leave the previous generation readable through failures.
   For a large single blob that still earns its keep, consider a scoped direct
   multipart session after timing gateway upload and multipart copy separately.
   Authorize exact upload and part IDs, verify the full object, abort abandoned
   sessions and preserve quota and project isolation.
   [Snapshot grants](../snapshot-auth.md) · [Direct transfer](../direct-object-transfer.md) · [Retention](../retention.md)

## Local placement and lazy access

LayerCache already serves from enrolled SSDs and can admit new artifacts to SSD
only while attached, with bounded internal fallback on absence. LayerFleet can
also place an owned Mac's checkout, DerivedData, compiler store and staging on
an attested external APFS volume. At job admission, choose a stable native
workspace location and reserve space for compressed data, expanded data, build
temporaries and concurrent reservations on their respective volumes. The
enrolled SSD is eligible when internal headroom is low and the measured SSD can
serve the job. A clean internal build is the fallback within the internal floor.
Use the nearest existing verified copy when available. Rank admissible volumes
with measured read/write bandwidth, small-file latency and free-space floors.
Keep the stage on the destination volume when using rename. Bind the real
volume identity and Xcode-compatible paths for the job. If it disconnects,
cancel the affected I/O and reconsider placement at the next safe boundary.
[LayerCache placement](../personal-storage-design.md#placement-removable-ssd-and-remote-policy) · [LayerFleet SSD qualification](https://github.com/layercompute/layerfleet/pull/124) · [R2 disk preflight qualification](https://github.com/layercompute/layerfleet/pull/122)

First measure which read-only file groups are accessed before and during Xcode,
including access order, read bytes versus fetched bytes and blocked time. Keep
raw paths local. Compare trace-guided prefetch with a staged native tree. A Linux
FUSE prototype can expose a read-only immutable manifest, coalesce reads and
prioritize foreground page misses over capped prefetch and uploads. Use observed
access on equivalent builds to improve the next prefetch order. Keep writable
databases, locks, temporary files and build outputs on native storage. On an
owned Mac, require an approved filesystem runtime and qualify mmap, timestamps,
APFS metadata, rename and concurrent readers. Apple-managed Xcode Cloud custom
scripts cannot elevate with `sudo`. Measure p95 first-read stalls and whole-job
time against the same staged workload before adoption. Buildbarn models
access-guided prefetch. The Apache-2.0 eStargz reader offers a portable indexed
archive seam if the qualification needs one.
[Filesystem sources and platform support](cache-transfer-and-lazy-filesystem-sources.md#permissive-implementations-worth-studying)

## Acceptance

An initial credible cohort has successful matched fresh controls and cache
consumers across at least two workers per arm, plus observed failed and timed-out
attempts. Continue sampling until the p95 comparison is informative. Report the
median and p95 of the complete command and allocated worker spans per arm, peak
physical disk and aggregate throughput. Include producer pack, upload and delayed
publication, the one-edit hit rate and changed output verification, and unchanged
required runtime assertions and retained app/XCTest artifacts. Promote a restore
strategy after median whole-command time improves without regressing p95 on the
target runner class. Treat network saturation, interval overlap and publish
acknowledgement as diagnostics. End-to-end and lease time decide adoption.
[CI measurement procedure](../ci-optimization/measurement.md) · [Owning TODO](../../TODOs.md#p0-reliable-compute-and-storage-reuse)

## Exact receipts and ancestor candidates

When a caller asks for a repository hash, report the repository identity, the
authored Git revision, the Git tree and a source fingerprint. Include actual
submodule and LFS inputs in the fingerprint. Report the synthetic checkout
commit separately so a caller can explain a transport change. A compiler
snapshot fingerprint binds the build context, including compiler and SDK,
architecture, settings, dependencies, environment and checkout paths. The
archive SHA-256 verifies the transferred payload. A user-supplied fingerprint
can further restrict candidates after its declared inputs are defined. Project
authorization, verification and native cache keys still apply.

For exact replay, reconstruct the producer's synthetic checkout against its
original immutable source base. An equivalent worktree can replay the receipt
when the shared base pointer has rotated. If the required immutable base is
gone or the verified inputs changed, record the reason before choosing another
candidate. A Git tree alone cannot stand in for Git history visible to setup
and build scripts. Preserve the compiler snapshot's existing context checks.

An ancestor snapshot is a separate future opt-in. The reader always checks out
and builds the requested revision. Consider only authorized immutable compiler
stores with proven producer provenance and compatible toolchain, path and
settings. Walk the actual Git ancestry with a bounded search. Prefer a nearby
ancestor whose compatible store is cheap enough to fetch and likely to hit.
Check merges and shallow history explicitly. Xcode's native action keys decide
which compiler outputs replay on the new revision. Changed or missing native
inputs rebuild as usual. This experiment covers compiler stores. Whole
DerivedData, signed binaries and required retained handoffs need their own
qualification.

### Automatic admission by measured net time

Keep explicit qualification controls for fresh, prefetch-on and prefetch-off
builds. Automatic reads need a comparable cohort by workload, provider,
worker class, toolchain and cache source. Estimate the conservative gain after
lookup, blocking preparation, visible setup contention, misses and retries.
Count failed and incompatible reads in the cohort. Leave automatic reuse off
while evidence is weak or tail latency regresses. Learn from naturally occurring
fresh builds and selected controls with the same coverage.

Favor setup and compilation when they need CPU, disk or network. Give optional
prefetch a shared resource budget, cancel it when the budget is spent, and
bound how long the build can wait once setup finishes. Price producer pack,
upload, storage and lease time against observed useful reads. Report equal
outcomes with phase timings and the decision reason so that a later experiment
can isolate the limiting stage. Runtime and network variance make an absolute
per-build speed guarantee untestable. A bounded optional wait and measured
non-regression on equivalent workloads give the rollout an enforceable gate.
[Integrated Relay benchmark](../evidence/layerfleet-compiler-snapshot-20261203.md) · [Operation measurement](../operation-measurement.md)

## Verify the compiler benchmark in PostHog

Use the private build IDs from the three LayerFleet CLI receipts. Select all
terminal and compiler rows, including a failed worker and any repeated adapter
attempts. A missing compiler row for a fresh control is expected. On a reader,
check that the snapshot was restored and that Xcode hit compiler actions before
treating the run as a replay. Keep the no-hit or fallback rows in the reader
cohort. `compiler_cache_used` also describes a cold publisher with an adapter.

```sql
SELECT
    timestamp,
    properties.build_id AS build_id,
    properties.stage AS stage,
    properties.outcome AS outcome,
    properties.workload_key AS workload_key,
    properties.worker_key AS worker_key,
    properties.source_fingerprint AS source_fingerprint,
    properties.clean_start AS clean_start,
    properties.clean_retry AS clean_retry,
    properties.duration_ms AS worker_duration_ms,
    properties.queue_ms AS queue_ms,
    properties.cli_source_preparation_ms AS cli_source_preparation_ms,
    properties.initial_lease_placement_ms AS initial_lease_placement_ms,
    properties.setup_ms AS setup_ms,
    properties.setup_pnpm_bootstrap_ms AS pnpm_bootstrap_ms,
    properties.setup_pnpm_install_ms AS pnpm_install_ms,
    properties.setup_prebuild_inputs_ms AS setup_prebuild_inputs_ms,
    properties.setup_expo_prebuild_ms AS expo_prebuild_ms,
    properties.setup_native_inputs_ms AS setup_native_inputs_ms,
    properties.setup_podfile_preparation_ms AS setup_podfile_preparation_ms,
    properties.setup_pod_install_ms AS pod_install_ms,
    properties.setup_pod_retry_wait_ms AS setup_pod_retry_wait_ms,
    properties.setup_unattributed_ms AS setup_unattributed_ms,
    properties.xcode_ms AS xcode_with_adapter_ms,
    properties.xcode_invocations AS xcode_invocations,
    properties.compiler_outcome AS compiler_outcome,
    properties.compiler_snapshot_source_replay AS source_replay,
    properties.compiler_snapshot_read_requested AS read_requested,
    properties.compiler_snapshot_read_outcome AS read_outcome,
    properties.compiler_snapshot_publish_outcome AS publish_outcome,
    properties.compiler_snapshot_profile AS compiler_snapshot_profile,
    properties.compiler_action_hits AS action_hits,
    properties.compiler_action_misses AS action_misses,
    properties.compiler_cas_hits AS cas_hits,
    properties.compiler_cache_errors AS cache_errors,
    properties.compiler_snapshot_bytes AS snapshot_bytes,
    properties.compiler_snapshot_prefetch_ms AS prefetch_ms,
    properties.compiler_snapshot_prefetch_wait_ms AS prefetch_wait_ms,
    properties.compiler_snapshot_transfer_ms AS snapshot_transfer_ms,
    properties.compiler_snapshot_verify_ms AS snapshot_verify_ms,
    properties.compiler_snapshot_activation_ms AS snapshot_activation_ms,
    properties.compiler_snapshot_post_setup_ms AS post_setup_snapshot_ms,
    properties.compiler_snapshot_publish_ms AS snapshot_publication_ms,
    properties.compiler_snapshot_pack_ms AS snapshot_pack_ms,
    properties.compiler_snapshot_upload_ms AS snapshot_upload_ms,
    properties.compiler_upload_successful_parts AS upload_parts,
    properties.compiler_upload_successful_bytes AS upload_bytes,
    properties.compiler_upload_retries AS upload_retries,
    properties.compiler_upload_part_p50_ms AS upload_part_p50_ms,
    properties.compiler_upload_part_p95_ms AS upload_part_p95_ms,
    properties.compiler_upload_part_max_ms AS upload_part_max_ms,
    properties.compiler_upload_create_ms AS multipart_create_ms,
    properties.compiler_upload_parts_ms AS multipart_parts_ms,
    properties.compiler_upload_complete_ms AS multipart_complete_ms
FROM events
WHERE event = 'layerfleet_backend_operation'
    AND properties.environment = 'production'
    AND properties.provider = 'xcode-cloud'
    AND properties.stage IN ('worker_ios_build', 'layercache_compiler')
    AND properties.build_id IN ('CONTROL_BUILD_ID', 'PRODUCER_BUILD_ID', 'READER_BUILD_ID')
ORDER BY build_id, timestamp
```

Interpret worker duration on the `worker_ios_build` row. It includes the build
lock queue. Join controller wall time and complete lease acquisition from the
CLI receipt and benchmark. Initial lease placement may recur across several
builds in the same lease. Prefetch overlaps setup and can extend into the
post-setup wait. Keep those clocks separate. The terminal build event records
the new phases and outcomes once per build. The individual compiler event
still carries native action counters. During rollout older producers may leave
the new fields absent. Preserve that missingness in the cohort.

For a rollout cohort, first select a qualified workload and source fingerprint
from an exact build. Retain all requested reads in the comparison, including
incompatible or failed snapshots. Keep a publisher cohort so its cost cannot
disappear into the reader median.

```sql
SELECT
    multiIf(
        properties.compiler_snapshot_publish_requested = true, 'publish',
        properties.compiler_snapshot_read_requested = true AND properties.compiler_snapshot_prefetch_enabled = false, 'read_after_setup',
        properties.compiler_snapshot_read_requested = true, 'read_with_prefetch',
        'fresh'
    ) AS mode,
    count() AS builds,
    uniq(properties.worker_key) AS workers,
    countIf(properties.outcome = 'failure') AS failures,
    countIf(properties.compiler_snapshot_read_outcome = 'used') AS replays,
    quantile(0.50)(toFloat(properties.duration_ms)) AS worker_p50_ms,
    quantile(0.95)(toFloat(properties.duration_ms)) AS worker_p95_ms,
    quantile(0.50)(toFloat(properties.setup_ms)) AS setup_p50_ms,
    quantile(0.95)(toFloat(properties.setup_ms)) AS setup_p95_ms
FROM events
WHERE event = 'layerfleet_backend_operation'
    AND properties.environment = 'production'
    AND properties.provider = 'xcode-cloud'
    AND properties.stage = 'worker_ios_build'
    AND properties.workload_key = 'WORKLOAD_KEY'
    AND properties.source_fingerprint = 'SOURCE_FINGERPRINT'
    AND properties.derived_data_result = 'disabled'
    AND properties.clean_start = true
    AND timestamp >= now() - INTERVAL 30 DAY
GROUP BY mode
ORDER BY mode
```

This compares terminal worker time, including failed builds that got as far as
the clean-start check. Inspect pre-check failures and queue cancellations with
the build-ID query and include them in the complete operational report. Verify
worker class, dependency-cache warmth and coverage from the builds before using
these percentiles to enforce a cache decision.
