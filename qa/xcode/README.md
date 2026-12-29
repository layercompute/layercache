# Native compiler cache qualification

## Relay simulator products

Run `python3 qa/xcode/relay_products.py` with GitHub CLI read access to
Relay Actions. It reads the ten newest main dispatches of the native iOS
gate, newest first. It accepts both `Native iOS OTA <sha>` and the read-only
`Native iOS replay <sha>` for the exact tested source. Both require fresh
test evidence and include reporting time. Counting a replay here cannot
grant release acceptance. The report never dispatches builds or changes release settings.
Exit status zero means all ten qualified. A pending, unsuccessful or
unverifiable gate stops the count. If an artifact request fails, the
report keeps the newer results it already verified. A retry can count
once and stops the scan at the earlier attempt. For retries the report
measures from the earlier of the matching GitHub attempt's creation and
start times through completion, including queueing and reporting.
Missing attempt timing stops the count.

Each gate must restore the Release app and XCTest products in under 30 s,
finish both JS preparation and app refresh in under 60 s each, and complete
in under 240 s from workflow creation through reporting. Preparation and
refresh overlap. The report uses the longer duration. The check verifies
the GitHub artifact digest, source, owned lease and product bindings, and
requires distinct leases, test runs and xcresult roots. It trusts the
gate's test verdict and pins the 137 test IDs in
[the December 29 seed](https://github.com/relayphone/relay/actions/runs/52505439272).
Review the suite before changing that digest. The report cannot infer how
Fleet retained an archive from timing alone.

Run `python3 qa/xcode/relay-products.test.py` for offline controls.

## Compiler adapter

`probe.sh` builds a small Objective-C and Swift program with real Xcode. Each
consumer starts with fresh DerivedData and native CAS. The closed Layer Cache
store is the only retained compiler cache. The cold and warm phases require
actual compiler action and CAS hits, successful builds, and the executable's
expected output.

An optional third argument enables the pressure qualification:

```sh
bash qa/xcode/probe.sh /path/to/layercache /private/evidence /path/to/xcode-pressure-proxy
```

The QA proxy forwards all compiler RPCs to the private adapter socket. It holds
the first eligible successful action response containing CAS roots, writes unique
unrelated CAS blobs totaling more than the configured artifact quota, then
returns that response. Before and after pressure, it uses read-only SQLite and
blob inspection to verify the complete promised graph, exact sizes and content
hashes. This includes native Xcode's inline `value` node and encoded external
nodes, LLVM's `CASID` root and Clang's output-name-to-ID map. The helper sends no
CAS read RPCs, so inspection cannot inflate compiler replay counters.

The Mac probe passes `--min-native-roots 2` and requires at least two distinct
external roots in the selected native action. Earlier single-root action hits
continue normally without consuming the pressure attempt. Duplicate descriptors
for one CAS ID do not meet that threshold. If the compiler produces no eligible
action, the run fails with no pressure evidence. The helper defaults to one root
for its synthetic protocol tests, including a single-root LLVM transitive graph.

Qualification requires the compiler to read at least one promised CAS object
after pressure, with no failed promised reads. A native inline root's external
outputs can be consumed using `Load`; a Get of an external manifest is optional.
Every consumed promised read must fall within the fixed two-minute window.
Optional outputs may remain unfetched, but every promised object must still
exist with the exact verified bytes after eviction. JSON distinguishes
`availablePromisedObjects` from `fetchedPromisedObjects` and reports unfetched
IDs. Repeated root reads cannot hide an evicted descendant. Get adjacency is
retained even when a child response precedes its parent. Observation and closure
are bounded to 100,000 objects and 262,144 references, individual blobs to the
protocol message limit and inspected bytes to the artifact quota.

The quota is cold usage plus the largest cold CAS object and bounded slack.
Read-only SQL observations must show eviction and committed usage within that
quota. Evidence also records the query-to-first/last-promised-read intervals and pressure
duration. This controlled fixture must fetch within the fixed two-minute read
lease. It does not qualify Phone's larger graph or detached-query timing.

`go test -race ./qa/xcode/pressure-proxy` exercises the same interleaving through
real gRPC with synthetic LLVM and native inline graphs on Linux. The native
pressure regression fails against the adapter which recognizes only `CASID`.
An independently pinned root with an unleased, unconsumed leaf proves quota
eviction of that leaf fails the second inspection. A healthy graph can pass
with an unused first output and a real read from another promised object.
Only the macOS workflow can qualify the actual Apple compiler.

## Standalone Xcode 27 snapshot gate

`standalone-snapshot-probe.py` qualifies direct `xcodebuild` use with the
standalone lifecycle and the existing native archive client. The normal
`Xcode compiler cache` workflow adds one bounded `xcode-27` job alongside the
unchanged Xcode 26 pressure fixture. The selected release is checked against
actual Xcode 27.0 build `27A266a` and iPhoneSimulator 27.0 SDK build `24A430`.
Reviewed hosts are macOS 27.0.1 build `26A434` and macOS 27.2 build `26B123`;
each host build must match its exact version. The job records compiler version
and executable SHA256, host and target facts, minimum iOS 16.4 and Release `-O2`.
A runner label alone cannot pass it.
The [published runner image](https://github.com/actions/runner-images/releases/tag/xcode-27-arm64%2F20261112.0361)
was reviewed on 16 Nov 2026 for image version `20261112.0361.1`, updated on
12 Nov 2026; image changes require reviewing the expected profile.

```sh
python3 qa/xcode/standalone-snapshot-probe.py \
  /absolute/path/to/layercache /absolute/path/to/native/dist/cli.js \
  /new/private/evidence-directory
```

The small Objective-C simulator library uses a precompiled header. It needs no
simulator boot, Apple signing or Swift code. `xcodebuild` is invoked directly
with the plugin settings and the ready standalone socket. Only after stop
acknowledges that exact instance's closed store, removes its socket and the
process exits can the scoped writer archive it. The fixture publishes one
immutable generation through a real isolated Team server, using generated,
short-lived fixture grants. It moves the closed producer to a private diagnostic
path, restores through a fresh reader archive cache into a new destination,
then starts another adapter
and builds with fresh DerivedData and native CAS.

Passing requires Clang compilation and PCH hit diagnostics, adapter action/CAS
hits and verified graph reads. An actual relevant source edit must produce a
Clang miss and a newly compiled arm64 function returning 43 instead of 42.
Object markers and disassembly verify the outputs; generic protocol counters
alone cannot pass. The read-only consumer must issue zero archive PUTs. Total
save and restore command times include authentication, packing or verification,
transfer and extraction. The proxy hashes streamed archive bytes in memory and
reports only complete-body, digest-header and published-PUT match booleans.
Failures expose only the native CLI's fixed allowlisted error classification.
The separate request timings are not a network
bandwidth measurement or a whole-application speedup.

Server configuration, grants, credentials, source and caches stay under the
private `.private` directory. The workflow uploads an explicit allowlist of
compiler logs, sanitized closure/statistics/transfer results and toolchain
facts. It never uploads the private subtree or command transcripts containing
credentials. Failure preserves the available compiler evidence and fails the
job. Linux evidence-parser controls run in the existing build job and establish
no compiler acceptance themselves.

This gate does not qualify external Swift replay, signed device builds or the
Apple-owned Xcode Cloud lifecycle. Application adoption still needs its exact
compiler fingerprint, supported workflow settings, scoped trusted publication
and fresh producer/consumer acceptance. Apple's own compilation cache stays
separate and enabled under its owning workflow policy.

On failure only, the optional `--shape-helper` executable inspects that preserved
closed producer store, before any consumer writes could affect its data. No
adapter reopens the diagnostic store. The helper opens SQLite in read-only
immutable mode, selects only the fixture's exact project/profile and uses the
production native-node and action-reference parsers. It reports acceptance,
reference counts, blob sizes, descriptor flag classes and at most 16 field
number/wire-type/length entries per node. Numeric row ordinals link accepted
references to declared native nodes, keeping ordinary raw output rejection
separate. Nested chunk shapes include only field/wire/length and a
`isSingleByteOne` boolean. Truncated lists are explicit. It reads at most 256 matching rows and
64 MiB, and emits at most 256 KiB. Raw SDK bytes, paths, cache IDs and digests
never enter this shape report. The failed compiler verdict stays red. These
shapes help diagnose format coverage; the older aggregate-hit fixture does not
establish that every compiler or PCH format previously replayed successfully.


The QA-only `plugin-semantics.py` probe runs immediately after confirmed producer
stop and before the first consumer deletes the producer's native CAS. A private
0600 manifest binds numeric fixture ordinals to the exact declared native
digests and bounded wire-reference counts. It remains under `.private` and is
excluded from uploads. `native-cas-locations.json` reports only fixed candidate
existence/ownership flags and whether the producer log selected the existing
plugin store. Missing or ambiguous locations remain unavailable; the probe does
not create an empty store and call that a restored object.

Go inspection of the closed LayerCache store stays immutable and read-only.
Apple's `llcas_cas_create` may update metadata in this fixture's separate producer
native CAS. No SDK files or native CAS directories are copied or published as
QA artifacts. The consumer still removes that native CAS and starts fresh.
`plugin-semantics.json` contains only fixed reason labels, ordinals, counts and
comparison booleans. An available API does not establish that every object was
found; each object has its own availability result. Missing symbols, an unknown
ABI, missing objects or a timeout establish no semantic success. The parent
requires `workerStopped:true` before any consumer cleanup or build. An
unconfirmed native worker preserves its producer CAS and fails qualification.
The production
wire parser and strict Clang/PCH replay requirements remain unchanged.

The independently expressed ABI declarations follow LLVM's experimental
[plugin types](https://github.com/swiftlang/llvm-project/blob/33957bbc59f4eed39bfee4627ef05e47ef31d801/llvm/include/llvm-c/CAS/PluginAPI_types.h)
and [functions](https://github.com/swiftlang/llvm-project/blob/33957bbc59f4eed39bfee4627ef05e47ef31d801/llvm/include/llvm-c/CAS/PluginAPI_functions.h),
licensed under [Apache 2.0 with LLVM exceptions](https://github.com/swiftlang/llvm-project/blob/33957bbc59f4eed39bfee4627ef05e47ef31d801/LICENSE.TXT).
[Tuist's upstream loader](https://github.com/tuist/tuist/blob/a4c4bfec2eede5d2ac343aa1134460111eefce56/cas-plugin/src/upstream.rs)
provides an OSS example of using that interface under its
[MIT license](https://github.com/tuist/tuist/blob/a4c4bfec2eede5d2ac343aa1134460111eefce56/LICENSE).
The probe reads semantic sizes and reference counts rather than guessing an
encoding from opaque SDK bytes. Its fake-C ABI, privacy and timeout controls run
in the existing Linux build job; only the Mac job can qualify Apple's library.

A further bounded semantic comparison can load each declared native object's
children and privately compare its data size and SHA256 with the corresponding
inline literal chunk. The private manifest contains those hashes in wire order;
public output contains only counts and match/leaf booleans. A missing child,
non-leaf child, count mismatch or incomplete manifest is explicit. The comparison
is limited to 256 children per target, 1,024 overall, 64 KiB per child and a shared
64 MiB byte budget. Canonical one-based index-sequence predicates are separate
from the parser verdict. Equal vector byte lengths alone do not establish an
index format or semantic mapping.

The older `wireReferenceCountMatches` compares outer wire references with the
compiler API's semantic child count. A difference can reflect inline children;
it does not establish that a remote object is missing. Inspect the separate
complete inline mapping and leaf results before interpreting graph coverage.
Both one-based and zero-based permutation predicates are recorded without
publishing their indices. The protected manifest can retain an exact canonical
permutation for an indexed comparison using those same native child reads. The
standalone gate requires every declared native target to have a complete
one-based permutation, matching decoded/literal counts, complete indexed content
matches and terminal native children before archive publication or a consumer
starts. Zero-based or incomplete evidence cannot qualify the candidate parser.
Fresh Clang/PCH replay and the changed-source compile remain separate required
checks after this prerequisite.

An archive subprocess failure records only its fixed exit/signal outcome, log
size and bounded fixed-contract/fatal-origin markers. The QA-only Node monitor
does not inspect the error object or replace Node's fatal behavior. The helper
scans at most 64 KiB of complete prefix/tail lines; raw archive logs remain in
the private fixture directory and are excluded from uploaded evidence.

## Xcode 27 Swift compilation replay gate

`swift-replay-probe.py` controls a question the existing fixtures above leave
open: whether Xcode 27 actually replays Swift compilation through the adapter,
rather than through Apple's own local CAS, and whether a replayed build is
identical and keyed correctly. It never claims C-family/PCH replay, which
`standalone-snapshot-probe.py` already covers.

The fixture is a small Swift-first project generated with the pinned
`xcodeproj` gem: a `SwiftReplayApp` command-line executable with three Swift
source files (`main.swift`, `Feature1.swift`, `Feature2.swift`), a
`SwiftReplayLib` static library target it imports so `SwiftEmitModule` runs
for a second module, and a `SwiftReplayControl` static library with one
Objective-C file as a C-family control. Batch mode is disabled
(`-disable-batch-mode`) so each Swift file gets its own `SwiftCompile` task;
without that, a single-file edit could not be isolated to a single miss.
`CODE_SIGNING_ALLOWED=NO` throughout.

The probe runs one `layercache` binary through `xcode serve`, with the build
settings documented in [the adapter guide](../../docs/xcode-cache.md#standalone-lifecycle-for-managed-builds),
across five phases, each against its own copy of the producer's closed store:

- **Producer**: a cold build into an empty store, stopped with a confirmed
  `xcode stop`.
- **Same-path consumer**: every native local CAS location the toolchain uses
  (the configured `COMPILATION_CACHE_CAS_PATH` root, its `plugin` and
  `builtin` subdirectories, and the DerivedData-relative
  `CompilationCache.noindex` fallback) is discovered and deleted, and a fresh,
  empty directory is pointed at through `COMPILATION_CACHE_CAS_PATH`. DerivedData
  is also deleted. The rebuild at the same checkout path must then report every
  `SwiftCompile` and `SwiftEmitModule` task as a cache hit, with the adapter's
  own `actionHits` covering those hits (so they are attributable to the
  adapter, not native local reuse), byte-identical executable/`.swiftmodule`/object
  files against the producer, and the expected printed value.
- **Changed-source consumer**: from a fresh copy of the producer's store, one
  line in `Feature1.swift` changes so the printed value changes. That file's
  compile must miss; `Feature2.swift` and `main.swift` must still hit; the new
  output must be correct.
- **Moved-path consumer**: the fixture is copied to a different absolute path
  with fresh DerivedData and native CAS, and rebuilt from a fresh copy of the
  producer's store. Swift hit/miss counts and the byte comparison are
  recorded, but misses here do not fail the gate — this phase measures path
  portability, it does not qualify it.
- **Toolchain identity consumer**: a consumer started with a different
  `--compatibility` value against a fresh copy of the producer's store must
  miss every Swift task.

`result.json` holds the toolchain facts, per-phase task counts/hits/misses by
kind, the adapter counters (including `graphReferenceRejects`), the comparison
booleans, and which native CAS locations were cleared. It contains no source
paths outside the fixture, no digests and no host names.

Run it by hand on any Mac with Xcode 27.x:

```sh
gem install --user-install xcodeproj --version 1.27.0 --no-document
python3 qa/xcode/swift-replay-probe.py /absolute/path/to/layercache /new/evidence/directory
```
