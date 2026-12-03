# Integrated compiler snapshots on Relay, December 3, 2026

## Workload

The December 3 experiment ran Relay `798768ade02d68bdaa78c0482939cb3aabe252b5`
as an ordinary Release iOS simulator app build. Each arm used a separate
reserved, newly registered Xcode Cloud VM with 12 logical CPUs, 64 GB RAM and
Xcode 27.2 build `27B52`. The project configured the same setup commands and
pnpm cache. Every arm hit that dependency cache. Both DerivedData restore and
save were disabled. Each build published an app receipt. No simulator was
provisioned, installed to or launched for the experiment.

The CLI was the deployed `eb137ee54491` bundle verified against SHA-256
`b59d248f43ff417061e39c4167c8bd133b01aaa6d1f7731ef2f47949b71403eb`.
LayerFleet rolled out `fd8e26a` between worker reservations. The initial
producer and clean control used worker bundle `70d4328f`. Later reservations
used worker bundle `6b1e3c5e`. Use the later clean control to compare the same
worker bundle. Worker duration includes the build lock wait. CLI build duration
also includes credential lookup, client submission, source transfer and result
polling. Lease acquisition is a separately timed command. The experiment
records elapsed time. It did not inspect provider invoices.
[Initial LayerFleet release](https://github.com/layercompute/layerfleet/actions/runs/47124431379) · [Worker rollout](https://github.com/layercompute/layerfleet/actions/runs/47152441201)

## End-to-end result

| Elapsed time in seconds | Fresh control | Pinned compiler snapshot | Difference |
| --- | ---: | ---: | ---: |
| Build command | 460.420 | 603.580 | +143.160 |
| Lease and build commands | 534.720 | 686.770 | +152.050 |
| Worker, including build queue | 453.330 | 595.870 | +142.540 |
| Dependency restore | 80.941 | 82.005 | +1.064 |
| Setup | 147.106 | 305.567 | +158.461 |
| Blocking compiler snapshot preparation | 0 | 8.713 | +8.713 |
| Xcode, including any adapter work | 200.267 | 173.815 | −26.452 |

The verified 1.047 GB snapshot took 39.743 s to download and hash. LayerFleet
fetched it in parallel ranges and finished prefetch during setup. The reader
then spent 8.713 s preparing the compiler store after setup. Xcode used the
adapter in one build invocation. It recorded 4,230 action hits out of 4,516
lookups, 5,788 CAS hits and zero cache errors. All five builds produced an app
receipt and matching compiled and Metro-source JavaScript hashes.

The successful replay saved 17.740 s on post-setup snapshot preparation plus
Xcode. The complete worker took 142.540 s longer. Setup took 158.461 s longer,
and the available timings cannot distinguish prefetch contention from variation
in setup. The first fallback also finished in 447.510 s on the same worker
bundle. The clean control and fallback used a different synthetic commit from
the replay, with an identical Git tree and environment fingerprint. The
original clean control used the same synthetic commit as the replay and the
earlier worker bundle. It took 469.211 s. These are individual observations.

The worker rejected the incompatible snapshot before downloading it. The benchmark
initially compared the first reader's producer receipt with the authored Git
SHA. LayerFleet returns its synthetic checkout SHA, so the benchmark corrected
the check while the lease was held. Any deliberate wait for the producer or
the receipt check is outside the paired lease-plus-build command sums.
All five experimental leases were released.

## Compiler snapshot publication

The publisher performed 4,516 action writes and 6,846 CAS writes, closed its
store and published a 1,047,286,506-byte receipt. Xcode and adapter activity
took 244.067 s. Packing and hashing took 27.629 s, then upload took 148.077 s.
Publication took 175.732 s altogether. The publisher worker elapsed time was
675.630 s and its build command took 697.51 s. Its same-bundle clean control
took 469.211 s on the worker and 479.35 s at the CLI. This is one producer
observation with a matched source and pnpm outcome.

The compiler publisher uses LayerFleet's R2 blob route. The client already
uploads archives over 90 MiB in 32 MiB parts with up to four concurrent
requests. This archive used 32 parts and averaged 7.07 MB/s over publication's
upload interval. Upload accounted for 84% of publication. Successful part
transfer times and retry counts are absent from this receipt. Measure those
before changing concurrency or adding a separate upload protocol.
[Compiler snapshot writer](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/worker/src/CompilerSnapshot.ts#L227-L248) · [Worker multipart route](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/worker/src/Backend.ts#L339-L401)

## Same-source fallback

The first reader requested the producer receipt and completed successfully in
447.510 s on its worker. LayerFleet logged `compiler_snapshot_incompatible`
and skipped the adapter. `compilerCacheRestore` took 0.527 s and the worker
ran an ordinary build. Count this as a cache-requested fallback when estimating
real benefit.

LayerFleet's CLI keeps a mutable source base pointer for a project and
repository. It creates a synthetic Git commit for an incremental bundle using
that base as parent. The pointer changed between the two CLI calls. Both
bundles resolved to the same Relay tree `d556d041df4c`. The producer synthetic
commit `d761fae3ba1b` and the fallback reader synthetic commit `fded9082533c`
had different parents. The worker's snapshot profile includes the synthetic
commit, so the profile changed. A retry pinned the producer's existing base
in the benchmark client and left the shared source pointer alone. The regular
worker still authenticated, verified and handled the build.
[Bundle source selection](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/cli/src/Sources.ts#L184-L262) · [Snapshot profile check](https://github.com/layercompute/layerfleet/blob/fd8e26aa0de0b66e49c12b5b0e320f2307533847/packages/worker/src/Builds.ts#L422-L466)

## Next qualification

1. Make receipt replay reproducible when the shared source-bundle base rotates.
   Preserve the exact build input, including Git checkout identity, submodules
   and LFS objects. Reuse the producer's verified source descriptor for an
   equivalent reader and test the missing-bundle and edited-source paths.
2. Record requested snapshot mode and actual disposition for every worker
   build. Split payload transfer, verification, wait after setup and activation.
   Time the pnpm, Expo and CocoaPods setup stages separately. Alternate fresh
   controls with overlap-enabled and overlap-disabled readers to test if network
   or disk contention adds setup time. Count incompatible receipts and failed
   restores in the reader cohort.
3. Measure successful R2 multipart part timings, retries and final completion.
   On the same worker class and fixed bytes, test the current four 32 MiB
   workers against four 64 MiB, eight 16 MiB and eight 32 MiB. Check the useful
   reader count and whole-job time before promoting publication. The observed
   pair establishes no publication payback.

The measurements above come from LayerFleet build receipts, monotonic CLI
timings and private worker logs. The
[build-ID PostHog query](../research/layercache-end-to-end-performance-20261203.md#verify-the-compiler-benchmark-in-posthog)
includes fields from the candidate instrumentation. The benchmark did not
obtain query access to verify events live.

## Rotation fix qualification

LayerFleet source `5d70631f880cc42022463efd3229d423d20ad859` adds the source
identity to the build JSON and reconstructs the original immutable bundles on
an exact receipt read. The CLI test uses real Git and rotates the shared base
between builds. The reader sends the original checkout and succeeds without
reading or writing that pointer. Additional controls cover legacy receipts,
changed source, submodule and LFS identity, and an expired bundle. Typechecking,
linting and the bundled builds passed. The test suite recorded 840 passing
tests and 12 skips.

A build from the candidate CLI also replayed the original Relay snapshot on
a new Xcode Cloud lease. For this test, the benchmark annotated the original
producer JSON with its Git-verified source identity. The normal receipt path
selected synthetic checkout `d761fae3ba1b` and fetched and verified
1,047,286,506 bytes in 34.876 s. Xcode used the snapshot once, hit 4,230 of
4,516 actions and 5,788 CAS objects, closed the store successfully, and
reported zero cache errors. Both JavaScript digests matched the producer.
The worker's app receipt and lease release were confirmed.

The new CLI recorded 575.199 s for its build operation, 0.933 s for source
preparation and 113.042 s for initial lease placement. The measured build
process took 576.430 s and the worker took 570.157 s, including 290.394 s
in setup and 169.841 s in Xcode. Relay's setup emitted 41 s for pnpm, 2 s
for Expo prebuild and 129 s for the first CocoaPods attempt. pnpm downloaded
zero packages and spent 28.8 s verifying lockfile entries against its supply
chain policy. CocoaPods hit an HTTP/2 framing failure fetching the PostHog pod's
spec from its CDN, then the script waited 30 s before retrying. The log capture
ended during the second attempt. The remaining 88 s includes that attempt
and any unmarked bootstrap and input hashing. Snapshot verification finished
before CocoaPods could have started in this run.
This lease ran a later deployed worker bundle and had no matched fresh
control. The run qualifies the fix against the hosted build path and does
not establish whole-command savings or live capture of the new PostHog fields.
[LayerFleet rollout PR](https://github.com/layercompute/layerfleet/pull/138)
