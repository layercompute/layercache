# Cache transfer and lazy filesystem sources

Checked 2026-12-03 against LayerCache `015fa95048ea`. The Relay workload in the
TODO is a 6,261,055,330-byte DerivedData archive. Use LayerFleet's existing
resumable parallel restore and a clean build as the controls for the integrated
compiler snapshot on fresh DerivedData. Test any plan seed or transfer change
independently. A versioned, selectively materialized snapshot earns its
complexity if the build needs substantially fewer bytes.
[End-to-end measurements](layercache-end-to-end-performance-20261203.md) · [Xcode adapter](../xcode-cache.md) · [LayerFleet reader][lf-reader]

## Concurrent R2 reads

- R2's S3 `GetObject` supports `Range`, `partNumber` and `If-Match`. Issue
  independent single-range GETs against one immutable object. AWS recommends
  concurrent byte ranges on the same S3 key to improve aggregate throughput and
  limit retry bytes. Cloudflare documents the R2 operation and headers. A
  throughput gain, ideal worker count and benefit from aligning reads to upload
  parts still need R2 measurements on the target worker.
  [R2 S3 compatibility][r2-api] · [AWS GetObject][aws-get] · [AWS range guidance][aws-range]
- LayerFleet's merged reader opens up to four disjoint 64 MiB ranges at once
  when the first response supplies a strong ETag. It retries the unwritten
  suffix of a range, shares grant renewal and verifies the assembled file.
  The PR reports 10.7 s serial and 4.9 s with four readers for eight ranges
  totaling 512 MiB of the Relay object. That probe timed transfer only.
  [LayerFleet reader and probe][lf-reader]
- Stage each range at its assigned offset. Require `206`, exact `Content-Range`
  including the total object size, and the expected body length. An ignored
  range can return `200`. At the initial request, route a full response through
  the whole-object path. Request an untransformed representation. Bind resume
  state to the authorized object and its size and digest, with a matching ETag
  condition where available. Verify the complete ordered bytes before installation.
  Concurrent extraction can use private scratch and keep the tree invisible to
  the build until verification succeeds.
  Selective restore needs an authenticated index with independently verifiable
  chunk digests because the archive SHA-256 only verifies the complete archive.
  [HTTP range semantics][http-range] · [Existing direct-read integrity][lc-direct] · [eStargz verification][sg-verify]
- Keep the existing project read admission, descriptor and lease. A presigned
  R2 URL is a bearer credential for one operation and object on the S3 API
  domain. Check the actual signer and headers when qualifying ranged requests.
  If a resumed request needs a new URL, require fresh gateway authorization
  and the same immutable identity. If resuming across a process restart,
  journal completed ranges and the object identity before final verification.
  Keep the URL out of the journal and preserve the proxied fallback.
  [R2 presigned URLs][r2-sign] · [SigV4 signed headers][sigv4] · [LayerCache read contract][lc-direct]
- Cloudflare describes a tiered internal read cache and latency that varies
  with bucket location, request origin and access pattern. The custom-domain
  edge-cache path is separate from signed S3 reads. Account bandwidth pressure
  can slow existing requests and return `429` for new requests. Each successful
  range GET is a Class B operation, including on Standard storage with free
  egress. Measure small-range overhead, retries and tail latency as well as
  throughput. [R2 architecture][r2-how] · [R2 limits][r2-limits] · [R2 pricing][r2-pricing]

## Multipart upload and copy

- R2 supports concurrent `UploadPart` and resuming unfinished multipart uploads.
  Track the upload ID and part numbers with their returned ETags. Complete with
  the ordered part list. R2 allows up to 10,000 parts, with equal-sized nonfinal
  parts of at least 5 MiB. Its limits page gives an effective per-request
  ceiling of 5 GiB minus 5 MiB, including part uploads and part copies. A
  failed replacement of a part can discard the previously uploaded part.
  Resume from confirmed parts and abort abandoned sessions. The default R2
  abort after seven days is a backstop for project cleanup.
  [R2 multipart limits and ETags][r2-upload] · [R2 limits][r2-limits] · [R2 S3 compatibility][r2-api]
- For an already staged large archive, `UploadPartCopy` takes a source key
  and byte range and avoids sending the source bytes back through the gateway.
  R2 supports source conditions on `CopyObject` and omits them on
  `UploadPartCopy`. LayerCache uses an upload-owned staging key, checks size
  and ETag before and after the copies, and completes only after all copies
  succeed. At 128 MiB per full part, the Relay fixture uses 47 copy requests,
  with up to four running at once. The loopback S3 fixture checks ranges,
  metadata, completion and abort. The current direct PUT path declines
  objects above the single-request ceiling, so staging this workload and
  promoting it are separate phases today.
  [R2 copy compatibility][r2-api] · [LayerCache S3 implementation](../../internal/cloud/s3.go) · [Multipart copy fixture](../../internal/cloud/s3_multipart_copy_test.go)
- R2 documents strong read-after-write consistency once the object commits.
  `If-None-Match: *` on `CompleteMultipartUpload` gives create-only semantics
  for that key. The same condition at initiation is an early check. A
  completion can keep running after disconnection. For conditional completion,
  Cloudflare documents retrying the same upload ID and part list and using
  upload-specific metadata to reconcile `NoSuchUpload`. One `HEAD 404` while
  the original request is in flight establishes absence only at that instant.
  Multipart ETags and composite SHA-256 have different definitions from the
  archive's full SHA-256. Preserve LayerCache's full digest, verified bytes and
  publication fence across retries.
  [R2 conditional completion and reconciliation][r2-cond] · [R2 consistency][r2-consistency] · [R2 checksum types][r2-checksums] · [LayerCache upload completion][lc-upload]
- Server-side copy still incurs one Class A request per part, plus initiate
  and complete. Measure both staging and promotion, including the slowest copy
  part, the completion response body and SQL acknowledgement. AWS explicitly
  documents a possible wait of minutes and an embedded error after `200 OK`
  headers on its own S3 completion API. Use the SDK's parsed result and measure
  R2's completion tail separately. Cloudflare's beta Local Uploads can improve
  cross-region `PutObject` and `UploadPart`, with possible cross-region read
  latency until replication finishes.
  [R2 pricing][r2-pricing] · [AWS completion wire behavior][aws-complete] · [R2 Local Uploads][r2-local]

Direct multipart upload would need a separate gateway-owned upload lifecycle.
Admit the declared size before issuing any part grants, and account for staging
and copy overlap. Bind each presigned part to its upload ID and part number,
keep completion at the gateway, and qualify the exact R2 signing and checksum
behavior. The existing signed single-object PUT proof covers that operation.
Treat full-byte integrity of the multipart result as its own gate.
[R2 presigned URLs][r2-sign] · [R2 multipart limits][r2-upload] · [LayerCache signed upload proof][lc-direct-write]

## Permissive implementations worth studying

| Upstream | Pattern | Platform and license |
| --- | --- | --- |
| BuildStream and REAPI | BuildStream maps an artifact to a root directory digest and stores file content in CAS. REAPI defines digest-addressed directory trees with symlinks and optional node metadata, `FindMissingBlobs`, batched small-blob I/O and ByteStream. This is a useful model for missing-only upload and a published graph. [BuildStream cache architecture][bs-cas] · [REAPI proto][re-proto] | Both Apache-2.0. REAPI is a protocol usable on either OS. BuildStream runs Linux CI and describes macOS use through a Linux VM or container as unsupported. [BuildStream license][bs-license] · [REAPI license][re-license] · [BuildStream platform support][bs-platform] |
| Buildbarn | Its worker fetches virtual directories and CAS file bytes on demand. It records file accesses from successful actions and uses the profile to prefetch for similar actions under a worker-wide download concurrency limit. Upstream calls out low read concurrency and poor performance for packaging or a high-latency CAS. [Worker prefetch configuration][bb-prefetch] · [CAS file reads][bb-read] | Apache-2.0. Linux FUSE and Darwin NFSv4 mount code are real implementation paths. The Darwin code calls `mount(2)`, so provider permission and Xcode filesystem behavior need their own proof. [License][bb-license] · [Linux FUSE][bb-fuse] · [Darwin NFSv4][bb-darwin] |
| Nydus v2.4.6 | RAFS supports chunk-addressed image data, access recording and prefetch. Its daemon configuration bounds prefetch threads, merged read size and bandwidth. [Nydus design][nydus-v2] · [Daemon configuration][nydus-conf] | Workspace license is Apache-2.0 OR BSD-3-Clause. Linux supports the kernel EROFS paths. The pinned Darwin guide covers only `nydusd` with macFUSE `fusedev`, tested on macOS 11/12, and excludes Linux passthrough. [Workspace license][nydus-license] · [Apache text][nydus-apache] · [BSD text][nydus-bsd] · [Darwin guide][nydus-mac] |
| eStargz | A footer locates a table of contents, which locates independently compressed gzip members. A verified manifest authenticates the table of contents and its chunk digests. Put commonly accessed entries together so prefetch can retrieve one contiguous range. The Go `estargz` reader takes an `io.SectionReader`. [Format and prefetch][sg-spec] · [Verification][sg-verify] · [Go reader][sg-reader] | Apache-2.0. The archive reader is the portable seam to evaluate. The containerd snapshotter uses FUSE and Linux OverlayFS. [License][sg-license] · [FUSE mount][sg-fuse] · [OverlayFS snapshotter][sg-snap] |
| JuiceFS Community Edition | The filesystem pairs a metadata engine with object storage. Its client distinguishes sequential readahead from speculative whole-block fetches on random reads. The prefetch queue bounds work, coalesces duplicate keys and drops hints when full. Its cache documentation names the read amplification and close-to-open exceptions. [Architecture][juice-arch] · [Cache behavior][juice-cache] · [Queue code][juice-prefetch] | Apache-2.0 for the inspected JuiceFS source. Linux and Darwin clients ship, with macFUSE required for a Darwin mount. The metadata engine and mount would add runtime dependencies for this workload. [License][juice-license] · [Platform installation][juice-install] |

## Xcode feasibility and bounded prefetch

Start with fresh, native APFS DerivedData and the existing LayerCache compiler
adapter. Xcode's native action keys stay authoritative. The current adapter
verifies and leases the reachable output graph before returning a hit. The
Xcode 27 Swift gate qualified replay at the same checkout path and recorded
misses after changing it. The xcslot fixture also distinguished a warm build
plan that skipped compilation from a fresh DerivedData build that replayed
compiler results. Measure a minimal same-source plan and metadata seed with
real Relay builds before depending on its validity or coverage.
[Xcode adapter][lc-xcode] · [Swift replay evidence][lc-swift] · [xcslot evidence][lc-xcslot]

Plan one verified metadata fetch followed by a bounded set of immutable
payloads. For a first indexed format, group small files by output group into
shards and make large content independently decodable. Give required inputs
priority over optional prefetch. Use observed accesses from a successful
compatible build to choose a hot set, keeping the hints advisory. Cap active
requests across restores, queued hints, buffered bytes, speculative bytes and
staged disk. Coalesce identical requests, merge nearby ranges within a bounded
size, cancel optional work under pressure and record bytes fetched but unused.
Keep writable build databases, scratch paths and products that undergo signing
or mutation on native APFS. [Buildbarn profiling][bb-prefetch] · [Nydus controls][nydus-conf] · [JuiceFS readahead][juice-cache] · [LayerCache materialization design][lc-storage]

A read-only mount for an explicitly selected immutable input group can be a
later experiment on an operator-controlled Mac. Apple documents that Xcode
Cloud custom scripts cannot obtain administrator privileges with `sudo`. FSKit
is a macOS userspace filesystem API starting in 15.4. macFUSE's FSKit backend
avoids a kernel extension, with upstream-documented mount-option and I/O
limits. Provider availability, installation and the needed semantics still
need a real worker test. Exercise case and Unicode names, symlinks, exact
mtimes, modes, relevant xattrs, mmap and rename across open handles. Keep live
SQLite state native. SQLite's normal WAL mode uses shared memory and requires
processes on the same host. Copying a live database without its WAL can lose
committed work.
[Apple custom scripts][apple-ci] · [Apple FSKit][apple-fskit] · [macFUSE backends][macfuse-backends] · [SQLite WAL][sqlite-wal]

## Atomic publish and qualification

Capture a closed producer tree. Stage missing immutable chunks in the existing
project and toolchain scope. Verify length and digest and protect staged and
already-present shared chunks against GC until publish finishes. Check complete
manifest closure and quota before a single PostgreSQL transaction commits the
generation and its references. R2 conditional completion is an atomic fence
for one object. LayerCache's transaction makes the whole generation visible.
Reconcile uncertain outcomes by upload and generation identity. Count active
staging, shared references and retired bytes held by read leases until cleanup.
Keep the existing project and toolchain authority. Grant access to exact
chunks through the authorized manifest. Required build and test handoffs use
retained artifacts.
[R2 conditional writes][r2-cond] · [Hosted capacity and lifecycle][lc-hosted] · [Snapshot auth][lc-snapshot] · [Retained artifacts][lc-retained]

On the worker, materialize the required set into a fresh staging directory.
Validate paths, metadata, chunk bounds and decoded sizes before publishing it
by same-filesystem rename to a new path. Test restart durability separately
from atomic visibility.
Use a private same-volume APFS clone for writable consumers only after
qualifying clone semantics, accounted copy fallback and later ENOSPC. Release
reader leases when consumers finish. A missing or corrupt optional generation
should reach the whole-archive or cold path before the native build starts.
[Apple rename][apple-rename] · [Apple clonefile][apple-clone] · [LayerCache materialization design][lc-storage]

Compare serial and current parallel resumable restore, the native CAS seed
and indexed materialization on otherwise matched fresh workers. Include
unchanged and one-edit builds at the same absolute path and toolchain. Record
setup, first-byte and body times, request counts and p50/p95 range latency,
verification, extraction, Xcode work, packing, copy/complete, SQL acknowledgement,
whole-job elapsed and peak allocated disk. Include an interrupted resume,
expired URL, missing or corrupt chunk, ambiguous completion, concurrent
publishers, process crash and quota or lease pressure. Check exact product and
filesystem metadata and run current runtime assertions. Use the existing whole
archive if measured build coverage or net time savings fail to justify the
extra format.
[LayerCache measurement contract][lc-measure] · [Xcode snapshot contract][lc-xcode]

[r2-api]: https://developers.cloudflare.com/r2/api/s3/api/#implemented-object-level-operations
[r2-checksums]: https://developers.cloudflare.com/r2/api/s3/api/#checksum-types
[r2-cond]: https://developers.cloudflare.com/r2/api/s3/conditional-operations/
[r2-consistency]: https://developers.cloudflare.com/r2/reference/consistency/
[r2-how]: https://developers.cloudflare.com/r2/how-r2-works/#performance
[r2-limits]: https://developers.cloudflare.com/r2/platform/limits/
[r2-local]: https://developers.cloudflare.com/r2/buckets/local-uploads/
[r2-pricing]: https://developers.cloudflare.com/r2/pricing/
[r2-sign]: https://developers.cloudflare.com/r2/api/s3/presigned-urls/
[r2-upload]: https://developers.cloudflare.com/r2/objects/upload-objects/#multipart-upload-details
[aws-complete]: https://docs.aws.amazon.com/AmazonS3/latest/API/API_CompleteMultipartUpload.html
[aws-get]: https://docs.aws.amazon.com/AmazonS3/latest/API/API_GetObject.html
[aws-range]: https://docs.aws.amazon.com/AmazonS3/latest/userguide/optimizing-performance-guidelines.html#optimizing-performance-guidelines-get-range
[sigv4]: https://docs.aws.amazon.com/AmazonS3/latest/API/sigv4-query-string-auth.html
[http-range]: https://www.rfc-editor.org/rfc/rfc9110.html#section-14
[bs-cas]: https://github.com/apache/buildstream/blob/87ba13523b5b97c906e5620ab4514c8db81f2f58/doc/source/arch_caches.rst
[bs-license]: https://github.com/apache/buildstream/blob/87ba13523b5b97c906e5620ab4514c8db81f2f58/LICENSE
[bs-platform]: https://github.com/apache/buildstream/blob/87ba13523b5b97c906e5620ab4514c8db81f2f58/README.rst#how-can-i-get-started
[re-license]: https://github.com/bazelbuild/remote-apis/blob/e0c0554bfc8a37abf336c3e78070684367738e1d/LICENSE
[re-proto]: https://github.com/bazelbuild/remote-apis/blob/e0c0554bfc8a37abf336c3e78070684367738e1d/build/bazel/remote/execution/v2/remote_execution.proto
[bb-license]: https://github.com/buildbarn/bb-remote-execution/blob/48fc8b75b8746904dc29113c6150f6e36bc7fd8f/LICENSE
[bb-prefetch]: https://github.com/buildbarn/bb-remote-execution/blob/48fc8b75b8746904dc29113c6150f6e36bc7fd8f/pkg/proto/configuration/bb_worker/bb_worker.proto#L84
[bb-read]: https://github.com/buildbarn/bb-remote-execution/blob/48fc8b75b8746904dc29113c6150f6e36bc7fd8f/pkg/filesystem/virtual/blob_access_cas_file_factory.go#L136
[bb-fuse]: https://github.com/buildbarn/bb-remote-execution/blob/48fc8b75b8746904dc29113c6150f6e36bc7fd8f/pkg/filesystem/virtual/configuration/fuse_mount_enabled.go
[bb-darwin]: https://github.com/buildbarn/bb-remote-execution/blob/48fc8b75b8746904dc29113c6150f6e36bc7fd8f/pkg/filesystem/virtual/configuration/nfsv4_mount_darwin.go#L185
[nydus-v2]: https://github.com/dragonflyoss/nydus/blob/da18cb4f464bacbfee7575981a19b65a2577dd07/README.md
[nydus-conf]: https://github.com/dragonflyoss/nydus/blob/da18cb4f464bacbfee7575981a19b65a2577dd07/docs/nydusd.md#L136
[nydus-license]: https://github.com/dragonflyoss/nydus/blob/da18cb4f464bacbfee7575981a19b65a2577dd07/Cargo.toml#L7
[nydus-apache]: https://github.com/dragonflyoss/nydus/blob/da18cb4f464bacbfee7575981a19b65a2577dd07/LICENSE-APACHE
[nydus-bsd]: https://github.com/dragonflyoss/nydus/blob/da18cb4f464bacbfee7575981a19b65a2577dd07/LICENSE-BSD-3-Clause
[nydus-mac]: https://github.com/dragonflyoss/nydus/blob/da18cb4f464bacbfee7575981a19b65a2577dd07/docs/nydus_with_macos.md
[sg-license]: https://github.com/containerd/stargz-snapshotter/blob/85ac741f2a664ad287c29221a7f854e03131c94c/LICENSE
[sg-spec]: https://github.com/containerd/stargz-snapshotter/blob/85ac741f2a664ad287c29221a7f854e03131c94c/docs/estargz.md
[sg-verify]: https://github.com/containerd/stargz-snapshotter/blob/85ac741f2a664ad287c29221a7f854e03131c94c/docs/estargz.md#content-verification-in-estargz
[sg-reader]: https://github.com/containerd/stargz-snapshotter/blob/85ac741f2a664ad287c29221a7f854e03131c94c/estargz/estargz.go#L111
[sg-fuse]: https://github.com/containerd/stargz-snapshotter/blob/85ac741f2a664ad287c29221a7f854e03131c94c/fs/fs.go#L343
[sg-snap]: https://github.com/containerd/stargz-snapshotter/blob/85ac741f2a664ad287c29221a7f854e03131c94c/snapshot/snapshot.go#L113
[juice-arch]: https://github.com/juicedata/juicefs/blob/b23e2af7b5eae151a2ed3437c6b928045ba96d9f/docs/en/introduction/architecture.md
[juice-cache]: https://github.com/juicedata/juicefs/blob/b23e2af7b5eae151a2ed3437c6b928045ba96d9f/docs/en/guide/cache.md
[juice-prefetch]: https://github.com/juicedata/juicefs/blob/b23e2af7b5eae151a2ed3437c6b928045ba96d9f/pkg/chunk/prefetch.go
[juice-license]: https://github.com/juicedata/juicefs/blob/b23e2af7b5eae151a2ed3437c6b928045ba96d9f/LICENSE
[juice-install]: https://github.com/juicedata/juicefs/blob/b23e2af7b5eae151a2ed3437c6b928045ba96d9f/docs/en/getting-started/installation.md#L234
[apple-ci]: https://developer.apple.com/documentation/xcode/writing-custom-build-scripts
[apple-fskit]: https://developer.apple.com/documentation/fskit
[apple-rename]: https://github.com/apple-oss-distributions/xnu/blob/main/bsd/man/man2/rename.2
[apple-clone]: https://github.com/apple-oss-distributions/xnu/blob/main/bsd/man/man2/clonefile.2
[macfuse-backends]: https://github.com/macfuse/macfuse/wiki/FUSE-Backends
[sqlite-wal]: https://sqlite.org/wal.html
[lf-reader]: https://github.com/layercompute/layerfleet/pull/71
[lc-direct]: ../direct-object-transfer.md#2-direct-reads
[lc-direct-write]: ../direct-object-transfer.md#3-direct-writes
[lc-upload]: ../retention.md#upload-completion
[lc-xcode]: ../xcode-cache.md
[lc-swift]: xcode26-compilation-cache-20261019.md
[lc-xcslot]: ../evidence/xcslot-layercache-20261125.md
[lc-storage]: ../personal-storage-design.md#sharing-expanded-data-across-worktrees
[lc-snapshot]: ../snapshot-auth.md
[lc-hosted]: ../hosted-storage.md#capacity-and-lifecycle
[lc-retained]: ../retained-artifacts.md
[lc-measure]: ../operation-measurement.md
