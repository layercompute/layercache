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

## Production setup measurements

LayerFleet #138 merged as `d3709ec693102f35c08ff3fa2bdce603518b5e6a`. The
publish job deployed the backend and verified the worker and CLI bundle bytes.
The immutable CLI digest was
`0505f58b34973479ed9e1ee6e34dac2b627a44da9f575a322dcc3c9f0c358d05`.
Relay #2439 adds timings for bootstrap, input hashing, Podfile preparation and
retry waits. Both PRs passed their checks and merged. The live health endpoint
later advertised `b74b680`, a descendant of the rollout commit.
[LayerFleet #138](https://github.com/layercompute/layerfleet/pull/138) · [Production publish](https://github.com/layercompute/layerfleet/actions/runs/47223412193/job/144671484189) · [Relay #2439](https://github.com/relayphone/relay/pull/2439)

The CocoaPods comparison used instrumented Relay source `8a93d0d`, separate
fresh Xcode Cloud workers on the exact released bundle, and one Xcode
invocation per arm. The source fingerprint, dependency-cache outcome and both
JavaScript digests matched. Both arms disabled compiler and DerivedData
snapshots. The second arm set `COCOAPODS_CDN_MAX_CONCURRENCY=8`. The two
terminal build events were retrieved from production PostHog by build ID.

| Elapsed time in seconds | Default | Concurrency 8 |
| --- | ---: | ---: |
| CLI build command | 459.123 | 458.855 |
| Worker, including build queue | 456.030 | 454.397 |
| Setup | 147.273 | 149.671 |
| pnpm install | 32 | 38 |
| CocoaPods install | 112 | 108 |
| Unattributed setup | 0.273 | 0 |

Each CocoaPods install succeeded on its first attempt. Setup markers use whole
seconds, so the unattributed remainder is approximate. Both builds showed
zero pnpm bootstrap seconds. This pair does not support lowering the default
concurrency. A broader 14-day sample of 28 Xcode Cloud terminal builds for
the same workload key had a 142 s setup median and 296 s p95 with one failure.
The historical sample mixes cache modes and source revisions. It shows the
setup tail and does not estimate savings from a specific cache policy.

The original slow pnpm install spent 28.8 s revalidating its lockfile policy
and fetched no packages. pnpm 12.21.0 keeps that verification cache outside the
package store, under the path from `pnpm cache path`. It has no native verdict
expiry. Qualify any cross-worker reuse through a separate trusted publisher,
read-only consumers, exact policy inputs and a freshness bound. Keep the
normal verification on misses. The existing project-writable dependency
archive provides package bytes and lacks this publication boundary.
[pnpm cache path](https://github.com/pnpm/pnpm/blob/v12.21.0/pnpm/docs/cli/cache-path.md) · [Verification cache implementation](https://github.com/pnpm/pnpm/blob/v12.21.0/pnpm/crates/lockfile-verification/src/cache.rs)

## Production replay and publication canary

A newly claimed Xcode Cloud worker on deployed CLI commit `b74b680` replayed
the original receipt `bmx7rxqcb44d044` and published a new snapshot on
build `bmx86ptmz4e13f5`. The authored revision, tree, source fingerprint,
synthetic checkout and both JavaScript digests matched. The new snapshot had
a distinct SHA-256. The CLI returned after 597.920 s and lease placement took
53.945 s before the build. The lease was released after the build logs were
collected.

| Production PostHog measure | Value |
| --- | ---: |
| Worker, including build queue | 593.770 s |
| Setup | 139.641 s |
| Compiler prefetch elapsed | 34.863 s |
| Compiler transfer | 29.704 s |
| Prefetch wait after setup | 0 s |
| Post-setup preparation and activation | 7.902 s |
| Xcode, one invocation | 173.634 s |
| Compiler action hits / misses / errors | 4,230 / 286 / 0 |
| Snapshot pack | 26.873 s |
| Snapshot upload | 146.014 s |
| Complete snapshot publication | 172.933 s |
| Successful multipart parts / bytes / retries | 32 / 1,049,806,518 / 0 |
| Successful part p50 / p95 | 18.515 s / 19.962 s |

The terminal event reported `pinned`, `used` and `published`. The separate
compiler event independently showed action counts and publication time.
PostHog scopes the source fingerprint to the project and repository. Use
the CLI receipt for the unscoped fingerprint and pin details. The pnpm
archive hit took 78.734 s, including 41.356 s to download 1,717,973,921
bytes at 332 Mbit/s. This observational canary qualifies the deployed
receipt, prefetch and multipart measurements. The earlier baseline had
different setup instrumentation, so use fresh controls on the same release
to estimate gain.
[Build-ID PostHog query](../research/layercache-end-to-end-performance-20261203.md#verify-the-compiler-benchmark-in-posthog)

## Production compiler read comparison

Three newly claimed, reserved Xcode Cloud workers used Xcode 27.2 (27B52),
the same deployed CLI (SHA-256 `99d37d4ca7b9b126b882e518e611209c7ad41075a98da8570e50df5e7cf024eb`)
and worker (SHA-256 `067f1c4d5541cf4ad4494a37594dc986e3217e29bc800ba4e54b1b585efec64d`).
All builds used Relay revision
`798768ade`, hit the pnpm archive and matched both JavaScript digests.
Both reads used the original pinned checkout and recorded action hits.
The clean control used the same source tree on the current bundle base.
Every arm disabled DerivedData restore and save. No arm published a
compiler snapshot.

| Elapsed time in seconds | Clean | Prefetch | Download after setup |
| --- | ---: | ---: | ---: |
| Timed build invocation | 499.94 | 496.71 | 444.31 |
| Timed lease acquisition | 56.66 | 55.18 | 56.83 |
| Lease acquisition plus build | 556.60 | 551.89 | 501.14 |
| CLI-reported build operation | 498.865 | 495.598 | 443.151 |
| Setup | 188.133 | 223.675 | 141.902 |
| CocoaPods install | 152 | 181 | 105 |
| Snapshot preparation after setup | 0 | 7.852 | 35.121 |
| Xcode | 207.970 | 161.233 | 166.032 |

Prefetch ran for 34.375 s with zero wait after setup. Each reader recorded
4,230 action hits and 286 misses. CocoaPods varied by 76 s between the two
reads, so the complete timings do not establish which mode wins across
builds. Build IDs are `bmx87bzy5d751cc`,
`bmx878zs6a44923`, and `bmx87b9lr64ab49` in column order. All three
leases were released.
[LayerFleet cache performance in PostHog](https://us.posthog.com/project/771702/dashboard/2453260)

## Production CocoaPods and dependency-archive comparison

On local Relay experiment commit `292382ca`, based on merged setup
instrumentation `a4e96dc2`, three fresh reserved Xcode Cloud workers ran
the same Release simulator build on the CLI and worker above. Each arm
disabled compiler snapshots and DerivedData restore and save. The parallel
arm merged `parallel_pod_downloads: true` and
`parallel_pod_download_thread_pool_size: 4` into the Podfile's existing
installation options after React Native setup. The cold pnpm arm passed an empty
dependency-cache list. The resolved list of 150 pod names and versions,
source fingerprint and both JavaScript digests matched in all three arms.
All CocoaPods installations succeeded on the first attempt.

| Elapsed time in seconds | Serial pods, pnpm archive | Parallel pods, pnpm archive | Serial pods, no pnpm archive |
| --- | ---: | ---: | ---: |
| Timed build invocation | 457.17 | 452.26 | 436.96 |
| Timed lease acquisition | 65.42 | 61.41 | 57.47 |
| Lease acquisition plus build | 522.59 | 513.67 | 494.43 |
| CLI-reported build operation | 456.072 | 451.133 | 435.776 |
| Worker, including build queue | 450.860 | 447.555 | 432.012 |
| Restore | 79.918 | 80.445 | 0 |
| Setup | 142.425 | 130.533 | 205.690 |
| pnpm bootstrap and install | 36 | 32 | 95 |
| CocoaPods install | 103 | 95 | 107 |

Four download threads saved 8 s in CocoaPods and 4.91 s in the timed
build. Skipping the pnpm archive saved 20.21 s in the timed build.
All arms ran the frozen install and verified lockfile policy. The cold arm
downloaded 1,339 packages, while the two archive arms downloaded zero.
Build IDs are `bmx86wf0r3f5d95`, `bmx86ygcp7c2650`, and
`bmx875j5g1687fe` in column order. The three terminal PostHog events matched
the recorded phases, and all leases were released.

A second fresh pair repeated the serial CocoaPods comparison on the same
source and worker bundle. Archive restore took 83.957 s. pnpm bootstrap
and install took 34 s with the archive and 99 s without it. Timed builds
took 460.64 s with the archive and 436.48 s without it, a 24.16 s saving.
Lease acquisition took 81.97 s and 56.43 s respectively. Both passed
lockfile verification, installed the same
pods and produced the same JavaScript digests. The warm and cold build IDs
are `bmx87hd23d5c75a` and `bmx87gptl5ce978`. PostHog matched the setup
and restore timings, and both leases were released.

A third fresh pair took 478.97 s with the archive and 442.18 s without
it. The archive took 78.909 s to restore. pnpm bootstrap and install took
32 s with the archive and 95 s without it. CocoaPods took 131 s and 109 s,
respectively, so the 36.79 s whole-build difference includes 22 s of
CocoaPods variation. The warm and cold build IDs are
`bmx87rxkpc6d222` and `bmx87ryr6402548`. Both installed the same pods,
verified lockfile policy and matched the JavaScript digests.
Across the three serial pairs, restore plus pnpm bootstrap and install was
15.9 s to 20.9 s faster without the archive.

The [LayerFleet release at `6c54d273`](https://github.com/layercompute/layerfleet/actions/runs/47233258664/job/144708174774)
deployed the explicit `--no-dependency-cache` switch. Build
`bmx88fzl1f1ead2` used that immutable CLI and the repository's normal
cache configuration on a fresh worker. The switch skipped restore and
save, and the build matched the earlier JavaScript digests. PostHog
reported zero restore time and 379.826 s of setup. The first CocoaPods
attempt failed during the trunk CDN update after 156 s. Setup waited 30 s
before the 88 s retry succeeded. pnpm install took 99 s. The command took
615.67 s and released its lease. This verifies the deployed switch and
exposes a separate CocoaPods tail.
[LayerFleet #146](https://github.com/layercompute/layerfleet/pull/146)

## Production multipart upload comparison

The [LayerFleet release at `be7f443`](https://github.com/layercompute/layerfleet/actions/runs/47232206082)
published the compiler multipart pilot and the managed DerivedData shadow
policy fix. Two fresh reserved Xcode Cloud workers on this release built the
same Relay source with matching checkout, compiler profile and JavaScript
digests. Each produced and published a new compiler snapshot. The parallel
arm passed `--compiler-cache-parallel-upload`. Both ran the default pnpm
archive restore and skipped DerivedData.

| Production measure | Four 32 MiB requests | Eight 16 MiB requests |
| --- | ---: | ---: |
| Timed build invocation | 803.38 s | 674.00 s |
| Timed lease acquisition | 67.46 s | 19.45 s |
| Setup | 289.509 s | 144.214 s |
| CocoaPods install | 254 s | 105 s |
| Compiler pack | 27.053 s | 27.236 s |
| Compiler upload | 149.287 s | 146.197 s |
| Complete snapshot publication | 176.393 s | 173.484 s |
| Successful parts | 32 | 63 |
| Published bytes | 1,047,273,315 | 1,047,310,045 |
| Upload retries | 0 | 0 |

Doubling concurrency and halving the part size saved 3.090 s on upload.
The approximately 2% gain on this pair supports keeping four 32 MiB
requests as the default. Most of the whole-command gap came from setup.
The standard arm spent 254 s in a single successful CocoaPods attempt.
Build IDs `bmx882xs6ca4cd8` and `bmx881xud5e5892` returned completed
receipts for distinct archive digests. Both leases were released, and
the terminal events matched the reported geometry and uploaded bytes.
[LayerFleet #145](https://github.com/layercompute/layerfleet/pull/145) · [Upload measurements in PostHog](https://us.posthog.com/project/771702/dashboard/2453260)

## CocoaPods metadata timeout

The failed CocoaPods attempt in `bmx88fzl1f1ead2` timed out on six
historical PostHog podspec versions. The retry selected PostHog 3.83.0.
CocoaPods Core eagerly fetches missing specs while enumerating versions.
An error during enumeration can abort setup before the resolver selects
a version.
[CocoaPods Core resolver](https://github.com/CocoaPods/Core/blob/1.17.0/lib/cocoapods-core/cdn_source.rb) · [Earlier released bypass canary](#production-cocoapods-and-dependency-archive-comparison)

The candidate defers those eager downloads for PostHog on the public
trunk. The resolver still fetches a spec when it reads that version. The
stock path applies when the installed resolver methods differ from the
qualified upstream implementations. The first canary used stock Core
because the initial guard covered 1.16.2. The revised guard qualified
the upstream methods in 1.15.2, 1.16.2 and 1.17.0. Injecting a timeout
for an unselected version failed stock enumeration. The candidate kept
the ordered version list, fetched the selected spec and propagated the
timeout when the failing version was explicitly read.

Fresh Xcode Cloud workers on the same release ran control build
`bmx9a601db8c628` and candidate `bmx9a72fhee4d0c` from Relay
`78205eb3532d`. The candidate logged `on-demand core=1.17.0`.
Both installed the same 150 pods and produced the same JavaScript
digests. The generated lockfiles matched after removing the Podfile
checksum, which records the addition of the candidate hook.

| Elapsed time in seconds | Stock | On demand |
| --- | ---: | ---: |
| CocoaPods install | 106 | 100 |
| Worker setup | 208.308 | 194.729 |
| Timed build invocation | 446.36 | 438.05 |
| Timed lease acquisition | 58.92 | 94.07 |
| Lease acquisition plus build | 505.28 | 532.12 |

Both installations succeeded on the first attempt and both leases
were released. The whole build phase saved 8.31 s. Independent placement
took longer for the candidate, so the complete lease-plus-build sample
was slower. This pair qualifies the resolver path and output identity
on the released worker. The live retry-rate comparison remains open.
[PostHog production measurements](https://us.posthog.com/project/771702/dashboard/2453260)

## Native gate queue and source checkout

The retained receipt for native gate build `bmx8922bo0c5dce` recorded
339.102 s in the worker queue, 124.291 s in source checkout and 268.179 s
in setup. PostHog recorded two builds ahead. The worker starts the queue
timer at admission and stops it when the per-repository semaphore grants
the build on that Mac. The two build IDs are unavailable in this trace.
Lease placement was already complete when the build command started.
[Relay native proof](https://github.com/relayphone/relay/actions/runs/47236939267/job/144718387354) · [Build queue implementation](https://github.com/layercompute/layerfleet/blob/ed594f12d15f822362429017e5ff5421f626c4a8/packages/worker/src/Builds.ts)

The December 4 PostHog sample covers the preceding 14 days of terminal
`worker_ios_build` events on Xcode Cloud. The table uses rows with a
reported count of jobs ahead.

| Builds ahead | Observations | Queue median | Queue p95 | Waited more than 60 s |
| --- | ---: | ---: | ---: | ---: |
| 0 | 193 | 0.001 s | 0.002 s | 0 |
| 1 | 87 | 228.541 s | 669.611 s | 71 |
| 2 | 25 | 427.433 s | 833.216 s | 24 |

Try an exclusive Xcode Cloud lease before the ordinary simulator boot.
The existing released CLI can reserve an idle Mac and then boot the
simulator on the same lease. The Relay candidate allows two minutes
each for reservation and shared placement, with confirmed release on a
reservation timeout. The loopback check exercised the released CLI's
reservation, same-lease simulator boot, timeout and release. Measure
complete gate time, placement timeouts and occupied Mac time in the live
gate. The cohort measures queue pressure under the existing policy.

The gate's source receipt names one full source bundle. Repacking its
source tree produced about 149 MB. The receipt includes Git import,
checkout, cleanup and any auxiliary fetches in the 124.291 s total.
Earlier fresh-worker source phases took about 8–17 s. The historical
trace has no attribution within source checkout. In a newer matched
pair, both workers downloaded a shared 148.3 MB base in 5.6–5.7 s
using parallel range reads. LayerFleet's candidate
adds transfer bytes, download, Git fetch, checkout and LFS timing to the
terminal event. It also keeps a valid shared source base when a shallow
CI checkout needs a full immutable bundle of its own. The regression
exercises exact checkout, a smaller incremental transfer on a deeper
checkout, pinned replay and expired-base replacement.

After queue and setup, use exact retained app and test products for
consumers that currently rebuild the same qualified inputs. Keep the
native test execution and result binding. Test compiler publication on
workloads with repeat consumers. In the prefetch sample, Xcode and
blocking preparation together were about 39 s faster than the clean
control, against about 173 s for one publication. That phase comparison
needs about five matching readers to repay a producer on the same
resource scale. Confirm the whole-command and tail results before using
that estimate for admission. Once repeated readers justify publication,
measure missing content-addressed compiler blobs and required restore
bytes before changing transfer concurrency again.

## Relay native gate setup and app compilation, December 6

LayerFleet #163 emits setup subphases for Relay iOS simulator test builds.
Build IDs in seven reserved Relay native-gate receipts joined to terminal
PostHog events. Setup ranged from 200.6 to 209.1 s. pnpm took 94–100 s,
CocoaPods took 92–100 s on the first attempt, and app compilation took
207.3–214.3 s. Unattributed setup stayed below 0.5 s. Worker build-lock
wait was 1 ms and source checkout took 7.6–8.5 s in these seven gates.
[LayerFleet #163](https://github.com/layercompute/layerfleet/pull/163) ·
[Production deployment](https://github.com/layercompute/layerfleet/actions/runs/47591686027) ·
[Latest terminal event](https://us.posthog.com/project/771702/events/bf238dea-daca-4e62-bdca-11508522fadb/2026-12-06T22%3A52%3A18.556000Z?event=layerfleet_backend_operation)

| Elapsed time in seconds | Latest main OTA gate | Preceding lease | Warm lease |
| --- | ---: | ---: | ---: |
| Complete GitHub job | 706 | 555 | 268 |
| Placement step, including simulator boot | 110 | 101 | 97 |
| Compile step, including test products | 492 | 360 | 92 |
| Setup within compile step | 204.067 | 64.239 | 2.029 |
| Release app compilation within compile step | 207.298 | 215.270 | 39.422 |
| Native test step | 55 | 59 | 57 |

The preceding and warm leases ran sequentially on one Mac using different
Relay source revisions. The warm reservation was already waiting 34 s before
the preceding lease released. CocoaPods reported local reuse. All 108 reported
tests passed, and the test proof verified the JavaScript digest. This is an
observed handoff across revisions. It measures the potential of keeping the
checkout and DerivedData warm while using the existing lease policy.
[Latest main gate](https://github.com/relayphone/relay/actions/runs/47711585929/job/146278457375) ·
[Preceding gate](https://github.com/relayphone/relay/actions/runs/47677356153/job/146170316097) ·
[Warm gate](https://github.com/relayphone/relay/actions/runs/47678231658/job/146173047235) ·
[Warm terminal event](https://us.posthog.com/project/771702/events/d04d8f24-dc76-4164-b75d-c31d98c28e10/2026-12-06T17%3A21%3A30.053000Z?event=layerfleet_backend_operation)

### Scoped pnpm install on fresh workers

Both reservations ran Relay `4d11a0da12f9a304913201f5d375b69ac6a3b7d9`
on newly claimed 12-core, 64 GB Xcode Cloud Macs with Xcode 27.2 (27B52)
and the same published LayerFleet CLI and worker. Both disabled dependency
and DerivedData archives and built the Release app and native test products.
The candidate changed only the frozen pnpm install in the setup command,
adding `--filter phone-app --filter '@phone-app/mobile...' --fail-if-no-match`.

| Elapsed time in seconds | Full workspace | Root and mobile dependency graph |
| --- | ---: | ---: |
| Timed reservation command | 295.97 | 65.04 |
| Timed build command | 481.63 | 445.40 |
| Worker, including build queue | 476.670 | 439.914 |
| Source checkout | 8.256 | 8.277 |
| Setup | 200.305 | 161.072 |
| Frozen pnpm install | 90 | 53 |
| CocoaPods install | 103 | 100 |
| Release app compilation | 208.055 | 209.977 |
| Test product preparation | 47.350 | 47.689 |
| pnpm packages downloaded | 1,350 | 931 |
| pnpm packages added | 1,354 | 931 |

The scoped install saved 37 s in pnpm and 36.23 s in the build command.
Placement differed by 231 s independently of the setup change, including
provider claim timeouts in earlier reservation attempts. Both successful
builds reported 1 ms of worker build-lock wait. PostHog matched the build
IDs, scoped source fingerprint, stage times, and one CocoaPods attempt each.
[Full workspace event](https://us.posthog.com/project/771702/events/bdf6a5e1-2625-4f34-9929-4ce768e11ed6/2026-12-06T23%3A22%3A09.911000Z?event=layerfleet_backend_operation) ·
[Scoped install event](https://us.posthog.com/project/771702/events/cf09c10a-e4cd-47e0-8713-a767728433de/2026-12-06T23%3A22%3A06.941000Z?event=layerfleet_backend_operation)

Both builds produced the same source identity, 150-pod list, normalized
Podfile.lock hash, and both JavaScript digests. Both returned retained app
and test product receipts. The ZIP digests differ. This is one build-only
pair and XCTest remains to be run for the scoped install. Before changing the
gate, qualify the full suite on an exact PR head, compare whole-job tails,
and include install scope in the warm setup fingerprint.

### Warm build of the same revision after a bundle base change

The full-workspace control repeated the build on its existing lease.
LayerFleet changed the source bundle base from `4d11a0da` to `e9c83b02`
and the synthetic checkout commit from `ebc87b3c` to `8b5110ee`.
The authored revision, source tree, both CLI and PostHog source fingerprints,
normalized pod graph and JavaScript digests matched. CocoaPods reported
local reuse, and both dependency and DerivedData archives stayed disabled.

| Elapsed time in seconds | Fresh control | Same lease, warm repeat |
| --- | ---: | ---: |
| Timed build command | 481.63 | 85.71 |
| Worker, including build queue | 476.670 | 80.972 |
| Source checkout | 8.256 | 8.520 |
| Setup | 200.305 | 2.035 |
| Release app compilation | 208.055 | 39.666 |
| Test product preparation | 47.350 | 17.990 |

The same-lease repeat saved 395.92 s in the build command and preserved
local incremental reuse across the observed bundle base change. The trial
produced retained app and test products with compiler snapshot restore
disabled. All benchmark reservations were released.
[Warm repeat event](https://us.posthog.com/project/771702/events/64de7d79-72b9-49c8-9ef0-85bc2a0dbded/2026-12-06T23%3A23%3A42.500000Z?event=layerfleet_backend_operation)

### CocoaPods and Xcode attribution

The fresh control's 103 s CocoaPods attempt streamed its progress to the
build log. At about four seconds per poll, dependency analysis took about
16 s and the dependency download and installation phase took about 76 s.
Project generation and integration appeared in the same poll. The phase
timings include local installation work and output buffering. The explicit
Git and vendor archive transfer messages appeared before the dependency
installation interval. Time transfers and installation before choosing which
inputs to seed. Keep the resolver, code generation, and install hooks in any
seed trial.

For cold app compilation, collect Xcode's `-showBuildTimingSummary` from
the Release app invocation. LayerFleet currently exposes the elapsed app build
and raw log. The retained xcresult comes from `test-without-building`. Xcode's
timing summary aggregates task durations with parallel overlap. Compare its
categories with elapsed app time and use an activity log for critical-path
analysis. The Debug test build is a separate target and remains part of the gate.
[Apple's Xcode build timing guidance](https://developer.apple.com/documentation/xcode/improving-the-speed-of-incremental-builds)

## Relay scoped install rollout, December 8

Relay #2811 opts the native gate into the scoped frozen pnpm install. The
effective install scope participates in prebuild invalidation. The setup
fixture verifies the exact pnpm arguments, warm reuse, and rollback after
an interrupted prebuild. The native proof retains the scope and install time.
[Relay #2811](https://github.com/relayphone/relay/pull/2811)

The exact PR head `966c8319` passed Relay's required Check. Its separate
GitHub native job stopped at placement because the Xcode Cloud budget was
exhausted. The manual qualification used the workflow's pinned CLI and
Release build arguments, an owned-only lease, and Relay's native test helper. The
helper bound the source tree, lease, Mac, simulator, test products, and
JavaScript digest. It ran all 109 tests and retained a valid xcresult. The
lease was released. The squash merge `36cbcc7b` has the same source tree.
[Required Check](https://github.com/relayphone/relay/actions/runs/48034535795/job/147373427803) ·
[Xcode Cloud PR job](https://github.com/relayphone/relay/actions/runs/48034535748/job/147367804673) ·
[Owned PR build in PostHog](https://us.posthog.com/project/771702/events/1467bc57-0846-407a-88f0-a722fe262bcd/2026-12-08T10%3A20%3A18.219000Z?event=layerfleet_backend_operation)

The scoped install spent 5 s in pnpm and 70 s in CocoaPods on the already used
worker. The build took 301 s and XCTest took 84 s. It matched the preceding
full-workspace owned gate's 109 test IDs, both JavaScript digests, and
150-pod lock graph. Successive runs share local state. Their elapsed times
cannot isolate the filter's effect. Use the December 6 fresh-worker pair
above to estimate the savings on a cold install.
[Full workspace owned proof](https://github.com/relayphone/relay/actions/runs/48035317431/artifacts/16157665441)

The checked-main workflow built the merge revision `36cbcc7b` as
`bmxekepok09cdaa`. The native job took 430 s, with 3 s for owned placement,
293 s for the build step, and 104 s for the test step. The worker spent
49.153 s in setup, including 2 s in pnpm and 42 s in one CocoaPods attempt.
Release app compilation took 145.550 s and test product preparation took
33.485 s. PostHog matched the build, pnpm, CocoaPods, and app timings.

The retained proof records `mobile-and-root`, the same source tree, both
JavaScript digests, the 150-pod lock graph, and all 109 test IDs as in the
pre-merge qualification. The workflow recorded a passing check on the
tested SHA, retained the original xcresult, and released the lease. It ran
on a different Mac from the manual qualification. pnpm store warmth was
unmeasured on the main run.
[Main gate](https://github.com/relayphone/relay/actions/runs/48041386981/job/147391624962) ·
[Main native proof](https://github.com/relayphone/relay/actions/runs/48041386981/artifacts/16159452993) ·
[Main build in PostHog](https://us.posthog.com/project/771702/events/b81b3965-943a-4131-9b3b-b096224fc10f/2026-12-08T10%3A41%3A55.878000Z?event=layerfleet_backend_operation)

## Relay Release compilation and CocoaPods, December 19

The control uses [Relay main at d732498c06](https://github.com/relayphone/relay/commit/d732498c06ce6eaa106698b6a76258e146d177d8).
[Relay #4281](https://github.com/relayphone/relay/pull/4281) changes setup,
the simulator test Podfile helper and its regression tests. The app code,
lockfile and test selection are identical. The candidate hashes all prebuild
files in one Node process. For the test Podfile it keeps React Native's
installation options, requests four CocoaPods download threads on attempt
one and leaves retries serial. The [candidate](https://github.com/relayphone/relay/commit/3a0fb3ba536b837ca529d114a1b69ff5c892b2ce)
enables Xcode compilation caching and diagnostic remarks in Release
simulator Pods. The baseline compiler commands sampled during compilation
showed no index writes, so the candidate leaves indexing unchanged.

The local Linux comparison replayed both input collectors over the same
candidate files. They emitted identical records for 173 files and five
settings. The old collector took 7.093 s and the new collector took 0.146 s
in one run. The setup script itself is an input, so switching revisions
still causes one clean Expo prebuild. The Relay fixture checks the old
record format and a binary asset edit.

The manual comparison uses the [native gate](https://github.com/relayphone/relay/blob/d732498c06ce6eaa106698b6a76258e146d177d8/.github/workflows/native-ios-gate.yml)
CLI with SHA-256 `752a9c1e257fdf1bb45023433efe7c428edc8ac35c51a1fe5f065e63f39c9916`.
Measure from the owned lease request through release, including source
transfer, Release build, test product preparation, evidence capture and
the full native test helper. The Linux checkout and CLI installation,
Actions runner queue and release callbacks are outside this interval.
The gate disables remote dependency and DerivedData archives. Local pnpm,
CocoaPods and Xcode state can survive between leases.

The [merged change](https://github.com/relayphone/relay/commit/97a4d395696c0f20bee6eadb8c27dcac108a2670)
matches all three candidate files. The 15 focused gate and setup tests
passed, including a failed pod attempt followed by serial retry. All
50 PR checks passed. The manual qualification uses the PR revision to
keep unrelated changes on main out of the comparison.

The control, build `bmxuy81ijffbd0c`, ran on a 12-core owned worker
(`fed8fd98`) with Xcode 27.3 build `27C47` and an external SSD build
root. The CLI reported two connection interruptions. The build continued
on the same worker. Wall time includes both interruptions. A second build
queued behind this one. This build waited 5 ms for the worker lock.

| Elapsed time in seconds | Control |
| --- | ---: |
| Lease request through release | 2,891 |
| Lease acquisition | 4 |
| CLI build command | 2,741 |
| Setup evidence capture | 5 |
| Full XCTest helper | 140 |
| Release lease and confirm cleanup | 1 |

| Within the build command, seconds | Control |
| --- | ---: |
| Worker source fetch | 35.708 |
| Worker setup | 611.874 |
| pnpm within setup | 64 |
| Prebuild fingerprint within setup | 12 |
| Expo prebuild within setup | 66 |
| CocoaPods within setup | 468 |
| Release app build | 1,926.436 |
| Test product preparation | 127.414 |

The control downloaded one pnpm package and regenerated the iOS project.
CocoaPods installed 154 pods in one attempt. The React Native timer
reported 422 s before integration finished. Expo's module scanner reached
its five-second timeout. The Release log included framework replacement
for Hermes, React Native Dependencies and React Native Core, 918
`CompileC` entries, 121 `SwiftCompile` entries and JavaScript bundling.
These counts do not measure critical-path duration. No compiler cache
hit remarks appeared. The control cannot isolate the effect of storage
speed, host contention or connection interruptions.

All 115 tests passed, including both PhoneLink tests. The helper checked
the source tree, owned lease and simulator, retained product hashes and
JavaScript binding. The original xcresult ZIP passed integrity checks.
The CLI confirmed release at 22:36:17 UTC and a follow-up check found no
lease. Xcode Cloud declined an independent placement at its monthly
budget. The PostHog login had expired, so the timings here come from
the CLI, worker receipt and setup log.

Use the following SHA-256 values to check the next run. The pod graph
omits the Podfile checksum. The test inventory hashes the sorted list
of test IDs encoded with Python's default `json.dumps` and UTF-8.

| Control input or output | SHA-256 |
| --- | --- |
| Normalized Podfile.lock | `68d993c433de6f21efd7b8a424a7bad6e8b9d98d0d49f89e093cfabc68091c0e` |
| App JavaScript source | `ca18ceb29c9a8951d2959c557d3828ff05674df307e4dde0c618b8390aa53529` |
| App JavaScript bundle | `4bdafc5564c561b5cf1e546b53adbdb5e3ff4593b0727207480ab5f524a03fa3` |
| XCTest inventory | `9c19f849d1764c0f75b57bedd021c9b49bde0ab677d7021d4a178fda870d355d` |

## Relay candidate Release compilation and CocoaPods, December 20

Build `bmxv0kcf133399e` used [Relay PR #4281](https://github.com/relayphone/relay/pull/4281)
head `3a0fb3ba536b837ca529d114a1b69ff5c892b2ce`. Only the three PR
files differ from the control. They match the squash merge, whose full
tree also includes unrelated changes. Both runs used the pinned CLI,
Release and PhoneCalls commands, 12 CPUs, Xcode 27.3 build `27C47` and
the external SSD build root. The worker registration changed during an
update from bundle `fed8fd98` to `e98fec9d`. At placement the new
registration reported 24 GB free and no other build. These times come
from CLI logs and worker receipts. The PostHog session had expired.

| Elapsed time in seconds | Control | Candidate | Difference |
| --- | ---: | ---: | ---: |
| Lease through release | 2,891 | 951 | -1,940 (-67%) |
| Lease acquisition | 4 | 125 | +121 |
| Build operation | 2,741 | 739 | -2,002 (-73%) |
| Setup evidence capture | 5 | 4 | -1 |
| Full XCTest helper | 140 | 83 | -57 |
| Lease release and confirmation | 1 | 0 | -1 |

| Worker stage in seconds | Control | Candidate | Difference |
| --- | ---: | ---: | ---: |
| Build queue wait | 0.005 | 0.001 | -0.004 |
| Source fetch | 35.708 | 10.490 | -25.218 |
| Setup | 611.874 | 191.408 | -420.466 |
| pnpm install | 64 | 6 | -58 |
| Prebuild fingerprint | 12 | 0 | -12 |
| Expo prebuild | 66 | 5 | -61 |
| CocoaPods install | 468 | 180 | -288 (-62%) |
| Release app compilation | 1,926.436 | 312.348 | -1,614.088 (-84%) |
| Test-product preparation | 127.414 | 190.785 | +63.371 |

Both runs resolved the same 154 pod versions and lock graph, and both
produced the same app JavaScript source and bundle digests. Both retained
the same 115-test inventory, passed every XCTest, retained the original
xcresult and released the lease with an empty post-release lease view.
The candidate archive passed ZIP and SHA-256 verification.

Both runs installed all 154 pods in one attempt. The candidate allowed
four concurrent downloads. React Native's inner installation timer fell
from 422 to 170 seconds. Neither run skipped installation. The setup
rows for pnpm, fingerprinting, prebuild and CocoaPods are included in
setup. A zero in a whole-second timer can represent subsecond work.

### Where the compiler cache helped and where it stalled

The control lacked plugin flags and replay messages. The candidate
enabled the LayerCache plugin for both Xcode invocations. Xcode reported
1,117 hits across 1,144 cacheable Release tasks (98%). The log included
936 `replayed cache hit` messages. These overlap with the task counts.
The log cannot separate all local Xcode hits from adapter hits.

Test preparation grew by 63.371 s. Xcode reported only six hits across
593 cacheable tasks (1%). Splitting the log at `** BUILD SUCCEEDED **`
and grouping subsequent output by blank lines placed all 96
`CAS error: deadlineExceeded(connectionError: nil)` warnings in
`SwiftCachingUpload` blocks. Of 747 upload blocks, 88 with object output
and eight with precompiled modules warned. The Release build had 180
upload blocks and zero deadlines. Both test builds logged 511
`SwiftCompile`, 209 `PrecompileModule` and 15 `CompileC` entries.

The [worker timer](https://github.com/layercompute/layerfleet/blob/bf7d0d5c51192dc4067c328c0ff65c91e7d4ec17/packages/worker/src/Builds.ts#L913-L954)
also includes project generation, packaging, hashing and uploading the
required test archive. Individual cache calls lack timestamps. The
warnings locate a problem on the cache write path, but their contribution
to elapsed time is unknown. Measure these intervals separately and
alternate test builds with and without the plugin on the same worker,
keeping Release caching, source, toolchain and test selection fixed.
Include the first write and subsequent warm reads in the comparison.

The candidate requested its successful lease at 22:51:39 UTC and
released it at 23:07:30 UTC on December 19. Acquisition included
simulator boot. An earlier request to the old registration at 22:50:47
failed before compilation and released cleanly. Including that request
and the gap before retry gives 1,003 s through cleanup. The candidate
resumed after one connection interruption and the control after two.

The observed reduction was 32 min 20 s for the two successful gates.
Local cache warmth, worker changes, compiler reuse, batched hashing and
CocoaPods concurrency varied together. A single pair cannot establish
the savings from any one change or predict a fresh worker's performance.

## PostHog cross-check and R2 fallback, December 26

The [control](https://us.posthog.com/project/771702/events/a2703074-2393-4990-a4f1-7f9639811845/2026-12-19T22%3A33%3A49.697000Z?event=layerfleet_backend_operation) and
[candidate](https://us.posthog.com/project/771702/events/8fe6284f-a4ff-4bb3-9de3-7c7836c3ea66/2026-12-19T23%3A06%3A02.909000Z?event=layerfleet_backend_operation) worker
events confirm the setup, CocoaPods, Release and fetch timings above.
Their worker durations were 2,734.710 s and 734.685 s. Keep the CLI
and lease timings for work outside the worker. Join by `properties.build_id`
and filter `event = 'layerfleet_backend_operation'`. Use `worker_ios_build`
once per build and inspect the two `layercache_compiler` events separately.

Both control adapters reported a storage failure after 5,003 ms of startup.
Both candidate adapters reported `used`. They reported zero action hits
and zero CAS hits, with 27 and 587 action misses and 180 and 875 action
writes. The 1,117 Release hits counted by Xcode cannot be attributed to
LayerCache. The worker [reports adapter counters](https://github.com/layercompute/layerfleet/blob/2242ba464babdde855158e851819e91195c1920a/packages/worker/src/Builds.ts#L1125-L1133)
without an invocation label. [Fleet #307](https://github.com/layercompute/layerfleet/pull/307)
adds the action, SDK and numeric rejection counters from the pinned
[adapter](https://github.com/layercompute/layercache/blob/v0.1.0-beta.13/internal/xcodecache/stats.go).
The [owned store](https://github.com/layercompute/layerfleet/blob/2242ba464babdde855158e851819e91195c1920a/packages/worker/src/LayerCache.ts#L228-L255)
is local to the Mac. The candidate had no remote snapshot. Xcode can
satisfy an action before consulting this adapter. Both runs disabled DerivedData
archives. The [Relay gate](https://github.com/relayphone/relay/blob/6018b8eb0916e405946a95dde2516276e9a87a61/.github/workflows/native-ios-gate.yml#L206)
also explicitly disables dependency archives.

From December 12 through December 26 at 19:50 UTC, 27 owned Mac
`layercache_compiler` events reported `compiler_outcome = 'used'`.
Ten reported no action requests. The other 17 had 7,639 misses in total
and no hits. The old payload cannot distinguish absent keys from invalid
results or graph rejections. These are invocation counts across projects.
In the full 30-day window, six Xcode Cloud invocations reported 25,368
adapter hits in total.

Across Fleet, 11 distinct builds spent 1,323.1 s in restore operations
that timed out at `r2_prepare`. Eight used NoMac, two Xcode Cloud and
one an owned Mac. This includes earlier worker versions. The event
population covers reported restores only. Reproduce in PostHog with UTC
bounds and one event type to avoid double counting worker summaries.

```sql
SELECT properties.provider, count(), count(DISTINCT properties.build_id),
       round(sum(properties.duration_ms) / 1000, 1)
FROM events
WHERE event = 'layerfleet_backend_operation'
  AND properties.stage = 'layercache_derived_data_restore'
  AND properties.restore_timed_out_at = 'r2_prepare'
  AND timestamp >= toDateTime('2026-11-26 19:50:00')
  AND timestamp < toDateTime('2026-12-26 19:50:00')
GROUP BY 1
```

The [latest timeout](https://us.posthog.com/project/771702/events/4880f069-2024-4a6a-9d60-250fffdeaf9b/2026-12-26T17%3A13%3A12.184000Z?event=layerfleet_backend_operation)
belonged to [a 568.320 s Xcode Cloud build](https://us.posthog.com/project/771702/events/8c220598-cc3c-4f0c-8837-187f370679d7/2026-12-26T17%3A20%3A09.586000Z?event=layerfleet_backend_operation).
Its project is unconfirmed. LayerCache missed in 861 ms. R2 spent
118,714 ms attempting an archive listed at 4,343,479,214 bytes. The
restore decision took 121,831 ms and the worker's entire restore stage
took 122,616 ms before a clean build. The policy reported insufficient
evidence. The [preparation timer](https://github.com/layercompute/layerfleet/blob/2242ba464babdde855158e851819e91195c1920a/packages/worker/src/Caches.ts#L667-L702)
covers fetching, extraction and manifest preparation. Archive size alone
cannot establish transferred bytes or throughput. Record progress bytes
and elapsed time by stage even when cancelled. Compare against a clean
build on the same worker class and source before changing restore policy.
