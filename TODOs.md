# LayerCache TODOs

Last strategic review: 2026-10-29. This file owns outstanding work. Checkboxes
mean that every acceptance target is satisfied, not that a prototype exists.
[Launch status](docs/launch-plan.md) records delivered/deployed qualification;
[roadmap review](docs/roadmap-review.md) explains how to reprioritize.

The next milestone is hosted private cache sharing with R2-backed persistent
storage, alongside reliable Phone handoffs and fewer repeated executions or
copies across local machines and CI. Build a general compute and storage product
through established build/test/model clients. Prioritize expensive immutable
outputs, bounded native stores and run-owned generated data. Measure net benefit
before adding another integration. Transparent sharing of arbitrary mutable
workspaces and filesystem migration are outside the current product scope.
The October 23 storage review keeps manually configured internal, removable SSD
and self-hosted remote storage in free, account-free OSS. Prioritize one bounded
local owner and optional SSD reuse before a personal mesh or filesystem engine;
qualify native CoW and owned immutable materializations before writable sharing.
Existing correctness, required handoff and operation-measurement work stays ahead
of broader adoption. The [personal storage design](docs/personal-storage-design.md)
records the proposal; implementation and actual-device savings remain open.

## P0: reliable compute and storage reuse

- [x] **Keep cache ownership and artifact identity intact across upgrades.**
  January 1, 2027, LayerCache storage and portal owners. Source
  `2d4ce35b06d62b7361e43432115d0207d52b478e` adds [versioned migrations](docs/data-model.md).
  The [artifact](internal/artifact/schema_test.go), [Actions](internal/actionscache/schema_test.go)
  and [portal](internal/portal/store_test.go) suites passed on SQLite.
  The cloud suite and portal store tests passed against isolated PostgreSQL
  16.14. [Cloud migration fixes](https://github.com/layercompute/layercache/commit/d82a410164c067653f444769efd845651c2be64e)
  passed the cloud suite and vet again. [Upgrade tests](internal/cloud/integrity_test.go)
  cover concurrent writers, invalid legacy rows and cross-project writes.
  [Column recovery](internal/cloud/direct_integration_test.go) restores both
  transfer checks. Sixteen simultaneous migrators passed after the fixes.
  Source qualification only. No live database was inspected or migrated.

- [ ] **Keep quota checks fast while filling a compiler cache.** January 1,
  2027, LayerCache Local Cache owner. The [Relay Pro build](https://github.com/relayphone/relay/actions/runs/53174923105)
  logged CAS timeouts during a cold fill. The [beta.19 writer](https://github.com/layercompute/layercache/blob/49286de6f57ebe5363b774a1fee0c41640a99df0/internal/artifact/store.go#L306-L412)
  scans every entry and blob under its write lock for each new blob.
  [Transactional totals](internal/artifact/usage.go) now charge each blob
  once and each alias separately. [Tests](internal/artifact/quota_test.go)
  compare against both scans across migration, two handles, rollback and
  eviction. The [Linux fixture](internal/artifact/usage_test.go) measured
  median writes of 168.7 ms before and 56.1 ms after at 20,000 entries.
  [Method and samples](docs/evidence/local-quota-20270101.md). Qualify a
  signed worker on the same Mac before attributing any change in timeouts
  to quota accounting.

- [x] **Admit large bursts of Xcode action hits without evicting live graphs.**
  January 1, 2027, LayerCache Local Cache owner. The [Relay M1 replay](https://github.com/relayphone/relay/actions/runs/53141858483)
  on Xcode 27.3 (27C47), LayerFleet 0.1.425 and LayerCache beta.18 returned
  4,342 of 4,608 app action lookups and all 1,043 test action lookups. The
  app recorded 266 graph admission refusals for quota. The [boundary test](internal/artifact/read_leases_test.go)
  failed at 8,192 owners on `9a514c4` and passed with the higher
  [owner bound](internal/artifact/read_leases.go). Both artifact and Xcode
  package suites, focused race checks and vet passed on Linux.
  [LayerCache beta.19](https://github.com/layercompute/layercache/commit/49286de6f57ebe5363b774a1fee0c41640a99df0)
  kept digest and expiry checks in place. The [signed 0.1.429 M1 replay](https://github.com/relayphone/relay/actions/runs/53164071821)
  on the same tree and Xcode returned all 5,651 actions and 8,227 objects
  with no misses or writes. All 137 tests passed. The native job took
  695 s versus 411 s on 0.1.425. The hit target passed, but elapsed time
  regressed in this pair. The [retained product replay](https://github.com/relayphone/relay/actions/runs/53165661817)
  ran all 137 tests in a 254 s job with zero Xcode build invocations.

- [x] **Native dependency caches for mise and LayerFleet on shared Macs.**
  LayerCache CLI owner, 2026-12-31. Local source
  `f62982e9f59243f4d77852446a65a6671b3b3ed4` adds [mise setup](internal/cli/integration_mise.go)
  and [storage attribution](internal/storageinspect/inspect.go).
  [Lifecycle tests](internal/cli/integration_mise_test.go) and
  [storage tests](internal/storageinspect/inspect_test.go) passed along with
  `go test -count=1` and `go vet` for the CLI, storageinspect and nativestores.
  Local arm64 build SHA-256 `c5029f3a115a36e8b133609f59840b80c80bb8ace5a3b6d339c01231b21aa11c`
  installed on the M1 via mise 2026.12.22. A second apply reported no change.
  Clean offline installs of is-number 7.0.0 passed with pnpm 10.34.5 and
  10.34.10 on Node 24.13.0, pnpm 11.29.2 and 12.31.0 on Node 26.15.1,
  npm 11.21.3 and Yarn 1.22.22. The worker PATH resolved the pnpm shim
  and respected explicit job stores. With the optional Yarn 4 cache link,
  Yarn 4.19.0 ran an immutable offline PnP install in a second workspace
  using only the manifest and lockfile. uv restored idna 3.10 offline,
  pip reused the wheel, Go 1.26.11 rebuilt identical output with no compile
  invocation, and CocoaPods 1.17.0 restored a pod after source removal.
  Inspection returned all seven categories with zero issues. Separately,
  the worker's pinned beta.13 Xcode adapter replayed 64/64 action lookups
  and 70/70 object reads for a same-path SwiftUI release fixture on Xcode
  27.3 with fresh DerivedData and native CAS. These results cover local
  reuse only. Native retention stays client-managed. No hosted deployment.

  January 1, [#187](https://github.com/layercompute/layercache/pull/187).
  The M1 daemon PATH restored is-number 7.0.0 offline via pnpm 10.34.10
  and `mise exec -- npm`. The pinned npm alone uses its own default.
  In a separate reproduction of the native Actions environment with
  Node 24.11.1, two clean homes and workspaces shared only the repository
  stores. Offline npm ci restored pnpm 10.34.5, then a frozen offline
  pnpm install produced the same package digest. All seven native stores
  reported zero inspection issues. A scheduled Actions replay after the
  signed worker rollout remains a separate LayerFleet qualification.

- [ ] **Start the Xcode adapter promptly on a warm SSD.** December 31,
  LayerCache Local Cache owner. LayerFleet hit the five-second startup
  deadline on 24 of 87 simulator builds on one Mac. Measure reopening a
  populated store, avoid redundant file inspection, and retain safe
  orphan recovery. Verify adapter readiness and compiler hits separately
  on the original Mac after a signed client rollout.

  [Recovery](internal/artifact/store.go) lists shard names first. On Go
  1.26.11, Linux `os.Root` directory entries had already loaded metadata
  by the time the loop checked references. The [reopen benchmark](internal/artifact/store_recovery_test.go)
  with 8,192 live blobs removed 8,192 stat calls per open. Five alternating
  samples of ten opens on a shared Linux host gave medians of 94.8 ms
  before and 57.3 ms after. Timing varied under load. The artifact and
  Xcode cache tests passed. The original Mac still needs qualification.

- [x] **Recover missed Turbo publications after transient host pressure.**
  December 30, LayerCache Turbo action owner. [Relay Check](https://github.com/relayphone/relay/actions/runs/52793006038/job/163412712656)
  lost three successful mobile uploads to HTTP 507. Preserve host and pool
  reserves. Qualify an opt-in, bounded retry for trusted main pushes using
  the original local archives. Prove a normal remote-only restore with
  identical outputs and no extra executions. Confirm adoption separately
  with the Relay CI owner.

  December 30 [action candidate](https://github.com/layercompute/layercache/commit/6ec2ad97941ffed747ee6c1223f5fed51f836734).
  After the [root task fix](https://github.com/layercompute/layercache/pull/180#discussion_r5101136958),
  strict typechecking and all 26 action tests passed, including the
  [retry controls](action/turbo/retry.test.ts). A Turbo 2.10.12 dry run
  emitted both `//#lint` and `widget#lint`. Each can opt in independently.
  At 17:25 UTC a normal Turbo 2.10.12 writer and remote-only reader on
  Relay's Team profile restored two of two outputs with matching digests.
  At 17:27 UTC a new pair hit HTTP 507 under the 8 GiB host reserve.
  An isolated LayerCache server accepted both original archives
  (`eb4726a09065a1bd`, `91107740fb9e20b2`). After deleting the outputs,
  Turbo restored both remotely with identical SHA-256 digests and the
  execution counter stayed at two.

  December 30 at 21:10 UTC the [merged retry](https://github.com/layercompute/layercache/commit/9d1987a020c1a0abe818d50ecdc4e2def7d20dbc)
  recovered the same two missing archives on the live Team profile. Both
  HEADs returned 404 and both PUTs returned 200. Native Turbo restored
  both outputs remotely with matching SHA-256 digests and no new executions.
  Relay adopted the pin in [#5662](https://github.com/relayphone/relay/pull/5662)
  and extended it in [#5712](https://github.com/relayphone/relay/pull/5712).
  The [trusted main run](https://github.com/relayphone/relay/actions/runs/52879297688/job/163705558144)
  passed after adoption. A later [clean reader](https://github.com/relayphone/relay/actions/runs/53032192387/job/164211499566)
  restored all five workflow groups. Those hits alone cannot show whether
  an upload needed a retry. The native evidence producer remains excluded
  from retries. Preserve retained handoffs for its required outputs.
  [Limits and opt-in](action/turbo/README.md#retry-missing-uploads-on-trusted-main-pushes).

- [ ] **Make verified, paired projects ready for LayerFleet automatically.**
  December 26, LayerCache portal owner. Both control planes paired Relay.
  The original rollout returned 401 for missing credentials and 403 for
  both disabled caches. Retire the separate switches. Verify existing and
  new connections, scoped grants, disconnect and fresh fallback. Coordinate
  deployment with the [observation window](docs/ci-optimization/check-attestations.md).
  [#153](https://github.com/layercompute/layercache/pull/153) shipped at
  21:28 UTC. The existing connection passed the paired projection and
  cross-repository denial tests on the deployed source. Both builds on
  Relay commit `74f1930` succeeded. The [Android worker](https://us.posthog.com/project/771702/events/8e85fbd5-8b91-4fa2-a1b9-d6a64307577d/2026-12-26T22%3A05%3A27.925000Z?event=layerfleet_backend_operation)
  took 949.454 s. The [iOS worker](https://us.posthog.com/project/771702/events/ca9d98c1-52ef-4195-9b8f-2031e341abad/2026-12-26T22%3A07%3A21.815000Z?event=layerfleet_backend_operation)
  took 539.753 s and reported LayerCache unavailable. Only packing was
  confirmed. No Fleet publications were confirmed in that window.
  LayerCache owns [grant diagnostics](internal/portal/fleet_log.go).
  [Grant tests](internal/portal/integrations_test.go) cover both installation
  selections, rejection categories and a full queue.
  [#155](https://github.com/layercompute/layercache/commit/44f74c26690f81fe7c3fdb59912e2cd8393d0b74)
  went live at 22:48 UTC. The anonymous grant probe produced the expected
  401 diagnostic and all four stored receipts survived the restart.
  After [Fleet #318](https://github.com/layercompute/layerfleet/pull/318),
  the fresh Android worker read 698 of 701 artifacts and finished 27 s sooner.
  [#157](https://github.com/layercompute/layercache/pull/157) published the iOS
  archive. The [fresh worker](https://us.posthog.com/project/771702/events/62f605fe-6d68-460c-bfe8-3b71affed1d0/2026-12-27T02%3A32%3A37.121000Z?event=layerfleet_backend_operation)
  received 1.44 of 1.84 GB in 120 s. After [shared range reads](internal/server/fleet_ranges_test.go)
  shipped, [Relay attempt 6](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/6)
  timed out at 662 MB. Attempts 7 and 8 restored 1.85 GB in 237 and 232 s.
  [#159](https://github.com/layercompute/layercache/pull/159) and
  [Fleet #331](https://github.com/layercompute/layerfleet/pull/331) shipped.
  Relay [attempt 9](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/9)
  and [10](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/10)
  took 581 and 608 s end to end. With [LayerCache #161](https://github.com/layercompute/layercache/commit/aba570e16585f598f241a8fbed7f22c7665f21db)
  and [Fleet #335](https://github.com/layercompute/layerfleet/commit/c29b14133104daf2a55c318b1d9dfcf76766d2ab)
  live, [18](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/18),
  [19](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/19)
  and [20](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/20)
  restored 948 MB remotely in 118, 129 and 136 s including lookup. All three
  passed the same 115 tests in 516, 512 and 506 s. Network speed varied.
  With [Fleet #337](https://github.com/layercompute/layerfleet/commit/aa14650497a89c9669fc70f290b7c73d6d4d27f0),
  [attempt 21](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/21)
  passed all 115 tests but took 1,961 s to seed a larger 1,092 MB archive.
  The [worker](https://us.posthog.com/project/771702/events/5d47ddc1-8dce-4e1d-a7ba-9d0b1123dc76/2026-12-28T09%3A26%3A03.182Z?event=layerfleet_backend_operation)
  spent 880 s building the app and 585 s saving the archive.
  On December 28, [Fleet #338](https://github.com/layercompute/layerfleet/commit/ab9d905bf96a6873e1f9f279408ad37d0637d82e)
  and [LayerCache #163](https://github.com/layercompute/layercache/commit/586f519542819c39a74812e768f000ba25236162)
  went live. [Attempt 22](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/22)
  seeded 417,667,676 bytes in a 1,038 s workflow, below the 650 MB size target.
  [23](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/23),
  [24](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/24),
  [25](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/25)
  and [26](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/26)
  restored in 85.5, 96.5, 99.7 and 96.0 s including lookup. Workflows took
  673, 616, 545 and 620 s. All four skipped C and Swift app compilation,
  rebuilt the tests and passed the same 115 cases. [Extraction](https://us.posthog.com/project/771702/events/83246e4f-4fc2-4883-b570-688735b08134/2026-12-28T10%3A48%3A17.617Z?event=layerfleet_backend_operation)
  took 23–37 s. [Attempt 27](https://github.com/relayphone/relay/actions/runs/52120908403/attempts/27)
  resumed 16 partial ranges but fell back to a clean build after receiving
  42 MB in 65 s. The worker lost its backend connection during compilation.
  Fleet moved the lease and the job failed before testing. A trial repack
  without the linked executable and its debug symbols measured 367 MB.
  LayerCache and Fleet still need five consecutive
  fresh remote hits in PostHog. Each must restore in under 90 s including
  lookup, avoid app recompilation and finish the workflow in under eight
  minutes with all 115 tests passing.
  December 28 extension for [Fleet](https://github.com/layercompute/layerfleet/pull/341)
  and [Relay CI](https://github.com/relayphone/relay/pull/5226) owners.
  Reuse Release simulator binaries and independently keyed XCTest products on JS-only
  changes. Overlap downloads with setup, regenerate current JS and assets,
  run every test and retain fresh proof. Qualify ten consecutive remote
  hits with restore under 30 s, native preparation under 60 s and the
  complete gate under four minutes. Count failures and fallbacks.
  The [first seed](https://github.com/relayphone/relay/actions/runs/52357674760)
  qualified only XCTest. The [incremental run](https://github.com/relayphone/relay/actions/runs/52408743977)
  used [Relay’s pinned CLI](https://github.com/relayphone/relay/commit/f2ce00bc8cff85282085da0bd8c51c12b56cf158)
  and [Fleet’s cold preparation window](https://github.com/layercompute/layerfleet/pull/353).
  The Mac downloaded 2.09 MB in 6.4 s and imported it in 0.74 s.
  Hermes embedded distinct input paths, so the app could not qualify.
  With [stable Hermes inputs](https://github.com/relayphone/relay/commit/d77dd9fc759b0c51fd6ae78cf83be24e0320580e)
  and [scoped Pods setup](https://github.com/relayphone/relay/commit/380709c0d935eb0bc5a0a9bdcccb83d77b8f98be),
  the [December 29 seed](https://github.com/relayphone/relay/actions/runs/52419163291)
  qualified both products. Xcode and standalone Hermes produced identical
  bundles. Artifact 18100764685 verified the xcresult, JS digests and 137
  fresh passes including the original 115. PostHog recorded two misses
  and two Xcode invocations. Another lease overlapped the 11m 43s gate.
  Two runs on the same source reused both products with no Xcode builds.
  The [first](https://github.com/relayphone/relay/actions/runs/52421079813)
  took 5m 26s with another lease present and a 110.9 s device download.
  The [isolated run](https://github.com/relayphone/relay/actions/runs/52421903719)
  took 4m 05s. PostHog measured 16.3 s for product downloads and 18.3 s
  for LFS verification. Both retained the same 137 fresh test passes,
  JS digests and xcresult evidence in artifacts 18102856805 and 18104060591.
  On December 29 the [seed](https://github.com/relayphone/relay/actions/runs/52437764079)
  and [changed JS run](https://github.com/relayphone/relay/actions/runs/52439923139)
  used the same XCTest archive across [two revisions](https://github.com/relayphone/relay/compare/cc5ca9b05cfd5ab2cfd355c6d158d39ef6b3b80c...56efa80f19ae1427050c3c1daae54ed434c52abb).
  Artifacts 18108894115 and 18109653739 retained distinct JS digests,
  separate xcresults and 137 fresh passes each. The [worker](https://us.posthog.com/project/771702/events/3f660dc6-6f7e-480d-a070-2d18e62498d8/2026-12-29T03%3A21%3A21.577Z?event=layerfleet_backend_operation)
  reused both products and downloaded them in 23.0 s. The gate took 274 s.
  With [Fleet's verified lease-local test inputs](https://github.com/layercompute/layerfleet/commit/735b7df34649698a5bf8aea1b8f1c10b70ff4820)
  and [Relay's sparse checkout](https://github.com/relayphone/relay/commit/fa007c6dbf6d2e1cb255e16effe087369769d373),
  the [warm gate](https://github.com/relayphone/relay/actions/runs/52464554067)
  on [8f91c3c](https://github.com/relayphone/relay/commit/8f91c3ca269f6e74d2c0748b7e52c45c858d98ab)
  passed all 137 tests in 257 s with another lease present. The [worker](https://us.posthog.com/project/771702/events/d7e582c0-dbbf-4710-adeb-f60a05b48c44/2026-12-29T06%3A30%3A39.179Z?event=layerfleet_backend_operation)
  downloaded both products in 25.4 s, spent 66.5 s preparing JS and
  37.9 s uploading the refreshed app.
  The [next JS change](https://github.com/relayphone/relay/commit/afa7b08d55aeb657a08957a2d427be9fea2c923a)
  [passed in 203 s](https://github.com/relayphone/relay/actions/runs/52467249721)
  including queue and reporting. On Xcode 27.3 (27C47), both products
  hit remotely in 8.7 s. JS preparation took 54.1 s and overlapped the
  55.4 s app refresh. Upload took 9.1 s. Artifacts 18120203451 and
  18122560996 confirm the same XCTest archive, different JS digests
  and 137 fresh passes each.
  With [Relay #5349](https://github.com/relayphone/relay/commit/8fcb265a14d70c15b48f5111292297ab83635363),
  the [seed](https://github.com/relayphone/relay/actions/runs/52471775382)
  and [replay](https://github.com/relayphone/relay/actions/runs/52473800258)
  retained 137 fresh passes each in artifacts 18124527694 and 18123998268.
  The [worker](https://us.posthog.com/project/771702/events/4f6e4346-06a2-4399-aa80-321f541d5eaa/2026-12-29T07%3A35%3A51.586Z?event=layerfleet_backend_operation)
  restored both products in 7.9 s. The gate took 222 s, but the 63.2 s
  refresh included 61.3 s of JS preparation and reset the streak.
  [Relay #5357](https://github.com/relayphone/relay/commit/a1a452b6f24913b813a4cc24d0293310a4c3d037)
  now generates the asset manifest from the same Metro graph as the JS bundle.
  The owned Mac lost network access during setup on the [first attempt](https://github.com/relayphone/relay/actions/runs/52490760467)
  at [dbdcda0](https://github.com/relayphone/relay/commit/dbdcda056bec33b0c314fa3ec4eec0897ecb6b42).
  Fleet released the lease before tests ran. The [retry](https://github.com/relayphone/relay/actions/runs/52494482089)
  qualified both products on Xcode 27.3 (27C47) in 23m 34s. The
  [worker](https://us.posthog.com/project/771702/events/6090c2b8-8cea-4795-b9f8-3fc8eed65694/2026-12-29T10%3A09%3A10.104Z?event=layerfleet_backend_operation)
  compiled both products on battery with a metered connection. A second
  lease overlapped part of the build. Artifact 18134992656 retained
  all 137 passes, matching JS digests and the xcresult.
  The [warm replay](https://github.com/relayphone/relay/actions/runs/52498420330)
  matched the same test archive and JS digest with 137 fresh passes
  and a distinct xcresult in artifact 18135692281. The [worker](https://us.posthog.com/project/771702/events/cba14e08-8375-45dd-bdc6-54d90555fad8/2026-12-29T10%3A17%3A07.598Z?event=layerfleet_backend_operation)
  restored both products in 14.2 s and skipped native compilation.
  The gate took 439 s on the metered connection. Setup included 56 s
  for an up-to-date pnpm install. Refresh took 74.7 s including 73.2 s
  preparing JS. Retaining the identical XCTest archive added 30.7 s
  after refresh, followed by 82.4 s uploading the app.
  [Fleet #360](https://github.com/layercompute/layerfleet/commit/2f75acdab4b52296899bb994ac3aaa830641c0b5)
  [deployed](https://github.com/layercompute/layerfleet/actions/runs/52502454535)
  checksum-verified R2 copies for matching XCTest archives. The
  [first run](https://github.com/relayphone/relay/actions/runs/52505439272)
  on [f798167](https://github.com/relayphone/relay/commit/f7981673e061f2af63a7de385b698762703b5e05)
  passed 137 tests in 974 s and retained artifact 18139161527. The
  [worker](https://us.posthog.com/project/771702/events/06c45b4a-d456-4c4f-84d3-f779bcdfb167/2026-12-29T11%3A09%3A29.434Z?event=layerfleet_backend_operation)
  fetched both candidates in 13.4 s, but both keys missed. Server
  TypeScript and Go worker test edits invalidated both products and
  cost 611.5 s in Xcode. [Relay #5382](https://github.com/relayphone/relay/commit/87b4f4b52b3122e0eb0c6d44ec1582b99931ff59)
  excludes those inputs. The [same-source replay](https://github.com/relayphone/relay/actions/runs/52508404987)
  took 232 s including queue and reporting. Artifact 18139291643
  matched the seed's JS and XCTest digests and all 137 test IDs, with a
  new lease, archive destination, test run and xcresult. The [worker](https://us.posthog.com/project/771702/events/05d89227-f19a-4eed-a59a-4bddf2ebd68d/2026-12-29T11%3A15%3A31.391Z?event=layerfleet_backend_operation)
  restored both products in 17.8 s, prepared JS in 39.8 s and skipped
  native compilation. The Mac [confirmed](https://github.com/layercompute/layercache/pull/169)
  that R2 retained the 52,614,043-byte XCTest archive in 6.9 s during
  app refresh. Uploading the refreshed app took 38.7 s. This was the
  first qualifying hit since the miss. LayerCache QA owns the
  [streak check](qa/xcode/README.md#relay-simulator-products).
  [Relay #5398](https://github.com/relayphone/relay/commit/77d13c135590f53ae114cb25c230849e638552e3)
  [passed on main](https://github.com/relayphone/relay/actions/runs/52527612422).
  In a [replay of 29 first-parent changes](https://github.com/relayphone/relay/compare/f73f510fdfd28f8515c82ff5770777aab69a05cf...d6ed556612ee2005bbb27abf0bda9d1352a83534),
  both source keys stayed stable on 25 changes, up from 15. Worker setup,
  toolchain and archive verification still determine actual hits.
  [Fleet #361](https://github.com/layercompute/layerfleet/commit/ceb8fd17a21d76630b210a8e0276a4a968bfa945)
  [deployed](https://github.com/layercompute/layerfleet/actions/runs/52532272796)
  support for sending only changed bytes after refreshing the app. A synthetic
  81,909,538-byte ZIP needed 10,560,017 bytes and seven copy ranges.
  The reconstructed SHA-256 matched.
  The [seed on 77d13c1](https://github.com/relayphone/relay/actions/runs/52535101838)
  verified worker `49981ad2` on the owned Mac. Artifact 18149924264
  retained 137 fresh passes, matching JS digests and the xcresult.
  Both products missed, resetting the streak to zero. The [worker](https://us.posthog.com/project/771702/events/b5d40715-2860-4977-922a-5d336611bf9e/2026-12-29T14%3A07%3A04.077Z?event=layerfleet_backend_operation)
  uploaded the full 51,203,784-byte app in 9.9 s. The gate took 940 s.
  [Relay #5415](https://github.com/relayphone/relay/commit/1853724d224393029c533c0eacfab3928ccb9f03)
  enabled read-only replays of the current accepted OTA. On 77d13c1,
  all three replays skipped release writes and reused both products.
  Artifacts 18154962471, 18154697887 and 18154288808 verified matching
  JS and XCTest digests, distinct app ZIPs, leases and xcresults, and
  137 fresh passes each. The [first replay](https://github.com/relayphone/relay/actions/runs/52544881639)
  [uploaded the full app](https://us.posthog.com/project/771702/events/fc92efbb-895c-4c81-ac98-b109006c8538/2026-12-29T14%3A49%3A49.097Z?event=layerfleet_backend_operation)
  in 13.1 s and took 271 s overall. The [second](https://github.com/relayphone/relay/actions/runs/52545848091)
  [sent 2,121,621 of 50,947,023 bytes](https://us.posthog.com/project/771702/events/f23e3ea3-ee6e-4f8e-bdd5-5732ab6a9dd1/2026-12-29T14%3A54%3A33.582Z?event=layerfleet_backend_operation)
  in 6.8 s, restored in 8.9 s and refreshed in 47.9 s. It qualified at 229 s.
  The [third](https://github.com/relayphone/relay/actions/runs/52546609375)
  [sent 2,121,623 bytes](https://us.posthog.com/project/771702/events/655cbeb4-995c-4369-ac03-120524ea14ea/2026-12-29T14%3A58%3A53.926Z?event=layerfleet_backend_operation)
  in 8.1 s. Restore took 11.9 s and refresh took 54.4 s. The complete
  gate took 245 s, resetting the streak.
  [Fleet #362](https://github.com/layercompute/layerfleet/commit/be5e22d8f5156ae08313df260673c502f95b2e57)
  [deployed](https://github.com/layercompute/layerfleet/actions/runs/52552163822)
  parallel extraction and separate SSD and R2 timings. The
  [fourth replay](https://github.com/relayphone/relay/actions/runs/52556246269)
  verified worker `0010268b` and 137 fresh passes in artifact 18161181667.
  The [worker](https://us.posthog.com/project/771702/events/ec009816-3d7b-4476-9393-4a10870fef52/2026-12-29T16%3A09%3A30.844Z?event=layerfleet_backend_operation)
  downloaded the pair in 7.8 s and reused XCTest. JS preparation timed
  out at 120 s, triggering 994 s of app compilation. Both test inputs
  missed locally. The app lookup took 3.0 s, R2 transfer took 6.5 s
  and extraction took 11.8 s. The gate took 1,471 s.
  [Relay #5433](https://github.com/relayphone/relay/commit/266dd5335ed61b7e00a1a52f7f9d5acfe3b67e7c)
  recovered the third replay's pair on the [next live gate](https://github.com/relayphone/relay/actions/runs/52565364375).
  The [worker](https://us.posthog.com/project/771702/events/86d75bc7-c1f3-4e0a-8b4c-187c752ef637/2026-12-29T16%3A38%3A19.631Z?event=layerfleet_backend_operation)
  sent 2,121,628 of 50,947,030 app bytes. The gate took 224 s.
  The next four gates took
  [216 s](https://github.com/relayphone/relay/actions/runs/52566146900),
  [210 s](https://github.com/relayphone/relay/actions/runs/52566968814),
  [199 s](https://github.com/relayphone/relay/actions/runs/52567679230)
  and [198 s](https://github.com/relayphone/relay/actions/runs/52568435971).
  All five restored in under 14 s,
  refreshed in under 44 s and passed 137 fresh tests on distinct leases.
  The [sixth run](https://github.com/relayphone/relay/actions/runs/52569143463)
  restored in 9.6 s and refreshed in 41.1 s. Artifact 18165841782
  verified 137 passes, but the OTA advanced during testing and the
  reporter rejected the old source. The 242 s gate reset the streak
  to zero. The [first pinned benchmark](https://github.com/relayphone/relay/actions/runs/52596893164)
  after [Relay #5451](https://github.com/relayphone/relay/commit/18958cac204051ceff21b69b1d5e0bcb8e166381)
  selected the pair from 52568435971. The final source recheck passed
  and publishing stayed off. Artifact 18178974066 verified both archives,
  JS digests, the xcresult and 137 fresh passes. The [worker](https://us.posthog.com/project/771702/events/7be51e0b-2f43-4213-8c0f-84025a4b682a/2026-12-29T20%3A13%3A11.934Z?event=layerfleet_backend_operation)
  timed out verifying Git LFS after 40.1 s and rebuilt both products.
  The gate took 2,824 s and scored zero of ten.
  [Fleet #363](https://github.com/layercompute/layerfleet/commit/b8fb32c1ca1a1118fa52443490f873ee7b12c9fa)
  gave the cold inventory 30 s. The [release job](https://github.com/layercompute/layerfleet/actions/runs/52608001714/job/162790633527)
  verified the published worker `e68313a0`. The owned Mac adopted it at
  20:50 UTC. The [next pinned benchmark](https://github.com/relayphone/relay/actions/runs/52611644896)
  compiled both products from scratch. Both Xcode builds succeeded but
  the worker timed out before it could return the test archive. Artifact
  18186109460 contains no test result. The lease was cleaned up. The
  fetch took 79.8 s but no LFS outcome survived, so the cause of the
  second miss is unknown. The streak remains zero.
  [Relay #5475](https://github.com/relayphone/relay/commit/3dfd4c99becc34019c2988f263b686b4ccfb5b7f)
  kept the admitted 52568435971 pair selectable after both rebuilds.
  [Qualification](qa/xcode/relay_products.py) checks the exact attempt's
  lease, fresh test step, retained proof, final recheck and skipped
  publishing job on replays. All ten [offline controls](qa/xcode/relay-products.test.py)
  passed. The job checks also passed on 52568435971 and 52596893164.
  December 30, LayerCache qualification owner. The [overnight evidence](docs/evidence/relay-simulator-20261230.md)
  confirms [Fleet #369](https://github.com/layercompute/layerfleet/pull/369)
  reconstructed the app from verified SSD data and changed R2 ranges.
  [Replay 27](https://github.com/relayphone/relay/actions/runs/52667984891)
  fetched 2,121,616 of 50,947,018 app bytes, refreshed JS and signing,
  retained XCTest and passed all 137 fresh tests. Both test inputs were
  local. Restore took 29.077 s, preparation 52.303 s and the gate 231 s.
  [Replay 28](https://github.com/relayphone/relay/actions/runs/52668653990)
  reset the streak at 257 s. [Replay 30](https://github.com/relayphone/relay/actions/runs/52672809456)
  hit the 120 s JS cutoff and rebuilt the app. [Fleet #401](https://github.com/layercompute/layerfleet/pull/401)
  allows one extra minute only after a compatible app is extracted.
  [Replay 32](https://github.com/relayphone/relay/actions/runs/52678345663)
  used that extension at 147.346 s with no native compile or link.
  The gate took 390 s and passed 137 fresh tests. [Replay 33](https://github.com/relayphone/relay/actions/runs/52679249274)
  also reused the app after 142.847 s of JS preparation and passed all
  137 tests in a 457 s gate. Through 04:36:47 UTC, 17 of 22 attempts
  reused both products. One met all three targets.
  The current streak was zero. December 30 follow-up, Fleet and LayerCache
  qualification owners. Replays 31–33 fetched the same 52,614,019-byte XCTest
  archive again during testing. [Fleet #403](https://github.com/layercompute/layerfleet/commit/003948912ea3878646e0b9a91ec2819a8f273fc4)
  overlapped the verified SSD fill with app work. [Replay 34](https://github.com/relayphone/relay/actions/runs/52693575897)
  met all three targets in 209 s with 137 passes. [Replay 35](https://github.com/relayphone/relay/actions/runs/52694270004)
  confirmed cross-run reads and a successful 4.886 s XCTest write, then
  lost the worker during tests. The streak reset to zero. The [Linux
  Hermes check](docs/evidence/relay-simulator-20261230.md#exact-hermes-bytecode-on-linux)
  verified byte-identical output on [Relay #5569](https://github.com/relayphone/relay/pull/5569).
  December 30, LayerCache QA and Relay CI. [Mac evidence](docs/evidence/relay-simulator-20261230.md#metro-and-hermes-on-the-owned-mac)
  on [ceaa00180a](https://github.com/relayphone/relay/commit/ceaa00180acfda19262dffcbf609595bffecb792)
  qualified [ten consecutive gates](docs/evidence/relay-simulator-20261230.md#warm-qualification-on-ceaa00180a)
  with 137 fresh passes each. The slowest restore took 27.211 s, the
  longest preparation 17.115 s and the longest gate 180 s. Enabled
  `RELAY_IOS_SIMULATOR_PRODUCTS=1` and verified the setting on GitHub.
  Verify automatic selection and a changed JS digest on a live OTA gate.
  Fleet owns [overlapping range reads](https://github.com/layercompute/layerfleet/pull/405)
  and measuring bytes transferred across a JS change.

- [ ] **Show 30 days of project usage by default.** December 26, dashboard
  owner. Use retained reports and execution inventory over the same period.
  Preserve explicit day and week links and incomplete-history notices.
  [Period tests](internal/portal/executions_test.go) passed for the default,
  explicit periods and rejection beyond 30 days. Chromium, Firefox and WebKit
  each passed all 35 project UI checks. Both production assets matched
  [the deployed client](https://github.com/layercompute/layercache/commit/c9a521da3eab13ff1cdd452f8a1df9f4e84cccab).
  Qualify the signed-in dashboard.

- [ ] **Allow existing GitHub installations covering all repositories.**
  December 26, LayerCache portal owner. [Verify the grant](internal/githubapp/app.go)
  for exactly one read-only repository on every use. Require administrator
  verification and explicit per-project connection for both installation
  choices. [Regression coverage](internal/portal/integrations_test.go) checks
  both choices, scoped reads, rejected broad tokens and disconnect. Portal,
  CLI, attestation and focused race tests passed. Each of Chromium, Firefox
  and WebKit passed the 35 project UI checks. Complete after deployment and a live scoped read with an existing all-repository
  installation. Leave Relay's selected installation unchanged.

- [x] **Connect the selected Relay repository with the registered App.**
  December 26, LayerCache portal owner. The [deployed client](https://github.com/layercompute/layercache/blob/bde8d3d569fca6906033c8dbc6742ae2155629e7/internal/githubapp/app.go)
  rejected the installation's all-repositories selection before checking
  the administrator. After the operator selected Relay, GitHub returned
  200 for the installation, 201 for one read-only repository and 200 for
  administrator verification. LayerCache saved the connection. The
  [check reader](internal/portal/integrations.go) read an Actions run for
  the pinned repository and confirmed the binding still matched. This
  verifies read access only. Signed check reuse remains unqualified.

- [x] **Use the registered GitHub App for operator dashboard sign-in.**
  December 26, LayerCache portal owner. [PR #150](https://github.com/layercompute/layercache/pull/150)
  shipped as `c50bedf` with registration pending. [PR #151](https://github.com/layercompute/layercache/pull/151)
  adds [passwordless first setup](internal/portal/bootstrap.go) with the
  original GitHub identity, current team admin verification and optional
  password fallback. CLI login and CI observation remain unchanged.
  The [operator sign-in test](internal/portal/registration_test.go) covers
  separate browser attempts, cancellation and retry, expired credentials,
  renamed GitHub accounts, stale shared profiles,
  [encrypted registration](internal/portal/registration.go), PKCE, project
  scope and [rollback](docs/github-app.md#operator-dashboard-sign-in).
  Local portal, CLI, identity, attestation and focused race tests passed.
  Chromium passed 35 browser and eight lifecycle checks. Chromium, Firefox
  and WebKit each passed 35 project UI checks. Deployed [the reviewed merge](https://github.com/layercompute/layercache/commit/bde8d3d569fca6906033c8dbc6742ae2155629e7).
  The operator registered the App and reached team settings. The live
  portal reported GitHub sign-in enabled and one saved registration.

- [ ] **Qualify shared Metro transforms under concurrent mobile development.**
  Owner: LayerCache with the Mirae and Relay app owners. Let Linux worktrees
  reuse safe transforms without delaying Metro or mixing session-specific
  configuration. The December 6 beta.15 remote-host trial preserved bundle
  bytes and renewed a route during a live read. The tested SSH path recorded
  821 failed reads and 5,368 denied writes from a read-only reader. The next
  candidate exposes the read-only grant to adapters that skip publication and
  bound outstanding requests. In a direct Hetzner-to-Boat test with matching
  configuration, Mirae clinician produced identical Boat bundles in 22.03s
  bypassing the cache and 20.63s with a warm remote cache. Concurrent readers
  accepted 2,438 transforms and performed zero PUTs while retaining their
  respective bundle digests. Network failures still fell back to local work.
  Repeat with distinct service origins and additional matched samples before
  enabling routine use.

- [ ] **Qualify test-result reuse before runner allocation.**
  December 31 handoff, LayerCache and Relay CI owners. Qualify all five
  mobile groups with exact inventories. Prove concurrent callers share one execution,
  measure Team verification including authorization, and verify changed
  inputs run fresh. Publish repeatable setup and rollback instructions.
  Track independent check comparisons before enabling CI enforcement.

  January 1, LayerCache CLI owner. The [operator observation](docs/ci-optimization/receipt-lookup.md#observe-individual-tasks)
  reports per-task status and verified age in one authorized call.
  [Live results](docs/ci-optimization/relay-reuse-trial.md#signed-readback-on-january-1)
  covered mixed mobile reads and complete five-key QA reads. Strict
  lookup still requires every key. Some reads exceeded one second.
  [#190](https://github.com/layercompute/layercache/pull/190) also
  reproduced a degraded gateway 404 appearing as an ordinary miss.
  The [regression tests](internal/cli/receipt_lookup_test.go) cover
  observation and the single-key check under a task lease. Neither
  reports a degraded read as confirmed absence. Strict lookup can
  still verify an older receipt, and batch exit codes are unchanged.
  A live expired receipt and four misses produced no strict verdict.

  The [Team smoke test](https://github.com/layercompute/layercache/commit/33aaf2bddc4e3936abd480aeaea8d05ecbfa49cc)
  restored both Turbo tasks with identical bytes on a clean reader and
  ran both fresh on changed inputs. The [observation supervisor](https://github.com/layercompute/layercache/commit/8e4e2e3eb7802305d19422c607dc88adc9c31dd4)
  let four isolated callers share one execution of a separate Relay test
  through the Team service on one machine. Verify separate hosts before
  claiming cross-host savings. See [live evidence](docs/ci-optimization/relay-reuse-trial.md).

  [Hosted receipt lookup](https://github.com/layercompute/layercache/commit/8d96c2704ca2bd6647d3283e175b79488464da4f)
  passed 15 checks. On December 31, four live misses with fresh
  authorization took 831, 821, 752
  and 818 ms. The previous binary took 1289, 976, 1014 and 1201 ms.
  All eight returned a confirmed miss without a verdict. The separate
  Node observer took 3341 ms to return five misses through the wrapper.
  The [batch lookup](https://github.com/layercompute/layercache/commit/3a5ec6f1b2254949b8f36b9b14407d9105c5bcd2)
  passed all 13 required checks. After installation on the advisory
  coordinator, five live all-miss batches took 542–665 ms including
  authorization. Each batch covered all five groups.

  The [independent main job](https://github.com/relayphone/relay/actions/runs/53022603860/job/164182362858)
  ran 28 invocations fresh on the same mobile tree. All 113 file runs,
  15,083 passes and 4,255 skips agreed with the [baseline job](https://github.com/relayphone/relay/actions/runs/53036852016/job/164226816766),
  which ran eight invocations fresh. These establish expected counts only.
  The full repository trees differ and have separate receipt keys.

  On the [original baseline](https://github.com/relayphone/relay/commit/a26dab0d5c8a8fb5c32ebe2dc486be0a366afed1),
  two fresh shared runs failed. The synthetic recorder needed to execute
  from a temporary directory mounted with `noexec` in the sandbox.
  The [checked-in helper](https://github.com/relayphone/relay/commit/9b80070b0a28189fb109562a76d80fc49626579f)
  fixed the failure with the sandbox unchanged. All five groups matched
  the independent inventory. The [mobile observer](docs/ci-optimization/relay-reuse-trial.md#qualify-the-mobile-observer)
  was enabled on January 1 at 06:21 UTC. All five fresh signed results
  verified individually. The last arrived 38 minutes 37 seconds after
  the first. Four had expired, so the planner retained all three shards.
  Requalify current main and demonstrate a complete fresh selection
  before crediting any avoided work.

  [PR-to-main comparison](docs/ci-optimization/check-attestations.md) through
  December 31 at 21:12 UTC found four agreements each for unit, tooling,
  Fallow and desktop. No disagreement surfaced. No audio pair qualified.
  [The first audio job](https://github.com/relayphone/relay/actions/runs/52990655138/job/164081051099)
  changed runner classes. [Later jobs](https://github.com/relayphone/relay/actions/runs/53033800997/job/164221235980)
  used Agent37 outside the approved signer policy. LayerCache and Relay CI
  owners must align runner qualification, verify the mismatch control
  and collect ten current pairs per check before enabling that check.

  The [runner audit](https://github.com/layercompute/layercache/commit/e37757db342083503a7277dcfcd9f5e2c9c8a6c2)
  now checks both audio runners before counting an agreement. From
  December 31 at 21:12:39 through January 1 at 07:35:10 UTC it inspected
  18 more main runs, with 83 cancellations and two pending. [One new pair](https://github.com/relayphone/relay/actions/runs/53080763828/job/164374564865)
  brought unit, tooling, Fallow and desktop to five agreements each.
  Audio still had zero. The PR used Agent37 and main used Celesto.
  The signer policy and required CI jobs remain unchanged.

  December 30, LayerCache and Relay CI owners. Avoid redispatching a
  freshly completed mobile workflow task. Require an independently pinned
  managed executor and exact inputs, dependency closure, argv, toolchain,
  platform and policy. Missing or invalid evidence must run fresh. Require
  ten live comparisons per eligible check without disagreements plus
  negative controls before enforcing. Relay CI owns narrower shard 0 and
  Chromium inputs and fresh-run comparisons.
  The [offline CLI](internal/cli/receipt.go) and [verifier](internal/attest/receipt.go)
  passed [negative controls](internal/attest/receipt_test.go). The
  [Node fixture](qa/local-ci-reuse/receipt.mjs) ran 15 tests, verified one
  result and rejected all five invalid CLI cases with Go 1.26.11 and
  Node 24.13.0 on Linux amd64. Relay CI independently matched the key
  and verified a synthetic mobile receipt for [cf60676](https://github.com/relayphone/relay/commit/cf60676db84c43c61e603a73030147c11a98f81d)
  against CLI source `9bcd5d2` with a dummy image digest. Ten negative
  controls failed closed.

  December 30 [Linux observation](docs/ci-optimization/managed-task-receipts.md#live-relay-observation-on-december-30-2026).
  The [Team CLI and local lock](https://github.com/layercompute/layercache/commit/7b68d1579abb8249bbda7cd796ac38fa99ea9bf1)
  shared one real suite between two same-host requests. Relay verified
  the remotely published result independently. The [publication retry](https://github.com/layercompute/layercache/commit/d165679ba7ff483d3fe24c504a9d5220a1aa04ae)
  preserves completion time. [Lazy Team authorization](https://github.com/layercompute/layercache/commit/9ddb4fada5cd54a8112cef4de2e8af771d6d1aed)
  delivered three local hits under 225 ms. Continue with a protected signer,
  cross-host concurrent requests, stable write headroom, subsecond Team
  lookups including authorization and [Relay planner qualification](https://github.com/relayphone/relay/pull/5628).
  Required checks still execute. No main CI savings attributed yet.

  December 30 [review fixes](https://github.com/layercompute/layercache/commit/cb687949b7568752903aa7aaebcef624775def2e).
  Reproduced a delayed PUT consuming a later slot and an older lookup
  suppressing retry. The [Team test](internal/cli/receipt_store_test.go)
  and [supervisor tests](qa/local-ci-reuse/relay-executor.test.mjs)
  cover both cases and the Linux amd64 image check. The installed candidate
  passed the platform probe. The host then returned below the 8 GiB reserve.
  The operator archived the trial image and verified a live Team write and
  identical readback. Missing images yield no verdict. Restore the exact
  image on a host with capacity before the next cold run.

  [Receipt integration](https://github.com/layercompute/layercache/pull/179)
  landed as `effba0f` after 13 required checks. A test-only receipt published
  to Team Cache and verified in 259, 239 and 221 ms. Stale evidence was
  rejected. Required CI remains unchanged.

  December 26, LayerCache portal and LayerFleet control plane. Let team
  administrators connect individual existing projects through a selected
  GitHub App installation. Verify the numeric identities and obtain one
  repository's read permissions on demand. Preserve Relay's existing
  project, signer and observation mode. [The immutable subject fix](https://github.com/layercompute/layercache/pull/149)
  shipped as `905619c` and the first full PR observation succeeded.
  Require a matching live App-backed receipt before reuse. Qualify Xcode
  and Gradle on paired Fleet projects by verifying
  source, scoped access, immediate local disconnect and fresh fallback.

  December 26 local qualification. [Operator registration](internal/portal/registration.go)
  and [selected installation reads](internal/githubapp/app.go) passed the
  [imported password and encrypted reload tests](internal/portal/registration_test.go).
  [Fleet grants](internal/portal/fleet.go) passed [native round trips and
  disconnect](internal/portal/integrations_test.go). The [settings fixture](qa/cloud/project-ux.ts)
  passed 34 checks in each of Chromium, Firefox and WebKit. The full Go suite
  passed. Follow the [rollout guide](docs/github-app.md) for the operator
  step. Live registration and Relay connection succeeded. A signed
  observation-only lookup and paired build timing remain outstanding.
  Apply the paired project policy above independently of check reuse.

  [PR #150 review](https://github.com/layercompute/layercache/pull/150)
  reproduced a second team's connection conflict and two direct download
  paths that could outlive a Fleet disconnect. [Independent project
  connections](internal/portal/integrations_test.go) now pass on SQLite.
  [Proxied Xcode reads](internal/server/direct_transfer_test.go) passed
  against disposable PostgreSQL and MinIO with both direct modes enabled.
  Ordinary clients retained direct descriptors and Turbo redirects.

  Owner: LayerCache CI integrations with adopting CI owners. A hosted pilot
  verified an exact remote result before scheduling Chromium and ran the same
  case inventory when the cache was unavailable. The
  [workflow recipe](docs/ci-optimization/workflow-structure.md#verify-test-reuse-before-allocating-a-runner)
  defines the producer, receipt, and fallback checks. Measure cross-commit hit
  rate and total runner minutes with real traffic before changing required gates.

  December 25, LayerCache with Relay CI. Let main reuse each successful
  full PR check after a squash when the base, tested merge tree, scope,
  workflow, toolchain, policy and current run attempt match. Require fresh
  signed evidence from a trusted publisher. Treat missing, stale or
  unverifiable evidence as a request to run the check. The isolated
  [resolver](internal/attest/registry.go), [HTTP handler](internal/attest/http.go)
  and [CLI verifier](internal/cli/attest.go) passed the
  [offline fixture](docs/ci-optimization/check-attestations.md#verify-a-fresh-synthetic-example)
  with synthetic GitHub evidence, an ephemeral OIDC issuer and a local
  store. Race tests cover stale attempts, skipped Fallow steps, changed
  inputs and substituted receipts. The server independently checks
  [toolchain identity](docs/ci-optimization/check-attestations.md#toolchain-identity)
  against GitHub trees and approved job labels. The PR #4801 fixture
  matches Relay's digest and rejects the missing full-run marker.
  The offline [PR observation](internal/attest/observation.go) now binds
  the full check job to its GitHub merge SHA, PR number and main target.
  [Registry tests](internal/attest/registry_test.go) reject another PR on
  the same head, missing job identity and expired bindings on stored hits.
  Rerun controls cover earlier run IDs with later attempts or updates,
  pending peers and a different head branch.
  LayerCache owns the [optional portal routes](internal/cli/cloud_attestations.go)
  and deployment. Relay CI owns planner adoption. The
  [multi-check test](internal/attest/http_test.go) uses one PR observation
  for two jobs and rejects an independently invalidated job on lookup.
  The [five-check fixture](internal/attest/batch_test.go) uses ten GitHub
  reads per simultaneous batch. Separate planners fetch separate evidence.
  A skipped step, wrong job ID or wrong toolchain rejects only that check.
  [Operator tests](internal/cli/cloud_attestations_test.go) cover project
  isolation, credential rotation and host restrictions. Follow the
  [observation rollout](docs/ci-optimization/check-attestations.md#enable-one-operator-project).
  [LayerCache #148](https://github.com/layercompute/layercache/pull/148)
  shipped [2fc7596](https://github.com/layercompute/layercache/commit/2fc75960ddb02acf28f9287a5d5a11d03136f45a)
  to the existing portal on December 25. All 19 checks passed. The first
  live full PR observation returned 403. LayerCache required the legacy
  subject for both PR and main while GitHub uses immutable subjects for
  transferred repositories. The [signed fixture](internal/attest/identity_test.go)
  reproduced 403 and now returns 204 with the signed owner and repository
  IDs. Confirm 204 on the next live full PR after deploying the fix.
  Require a matching live full PR and main run, a negative control and
  measured fresh outcomes per check before enabling reuse or claiming savings.
  On December 29 the LayerCache qualification owner added a
  [per-job report](https://github.com/layercompute/layercache/pull/172).
  Ten [tests](https://github.com/layercompute/layercache/blob/761a026d7531cdf52aeb6a94f77987bba0160029/qa/relay-attestations.test.mjs)
  cover retries, evidence gaps and stale toolchains. Across 271 main
  pushes through 21:00 UTC, the four matching runs predated toolchain
  changes. Keep observation enabled until each selected job has ten
  current fresh agreements, zero disagreements and a verified negative control.

- [ ] **Explain opaque misses without changing fresh CI fallback.**
  December 26, LayerCache attestation owner. Relay [run 52000858690](https://github.com/relayphone/relay/actions/runs/52000858690)
  had two matches and two unexplained misses. Deployment labels, step
  counts and policy digest match Relay. [Operator logs](internal/attest/diagnostics.go)
  sample outcomes and phase durations in [#154](https://github.com/layercompute/layercache/pull/154).
  [Concurrent and staggered tests](internal/attest/batch_test.go) and
  [blocked writer coverage](internal/attest/http_test.go) passed with the
  race detector. [The deployed image](https://github.com/layercompute/layercache/commit/8c6a130bfd0de584b237105fde373ef1d9439fad)
  passed the offline fixture and went live at 22:17 UTC with both retained
  receipts intact. No request timing survived for the original two
  misses. On December 29 the [per-job report](qa/relay-attestations.mjs)
  classified the first attempt without printing untrusted log text.
  Fifteen [tests](qa/relay-attestations.test.mjs) passed. From 16:30
  through 22:08 UTC, 12 of 13 inspected main runs lacked a passing
  [base and tree match](https://github.com/relayphone/relay/actions/runs/52613414819).
  [One changed the Check workflow](https://github.com/relayphone/relay/actions/runs/52618546081).
  All five jobs had the same split. Another 28 runs were cancelled and
  two were pending. None of these misses reached the registry.
  At 22:30 UTC the portal and report followed [Relay #5486](https://github.com/relayphone/relay/commit/bce35536a7543efa413670a7571e1eae777407c4)
  to `celesto-xl` for unit-audio. The policy digest and steps matched.
  A portal restart returned transient 502s, then passed health and rejected
  anonymous resolution with 401. All 92 stored blobs remained. Confirm a
  fresh signed agreement on the new runner before counting it.
  From December 29 at 20:45:47 UTC to December 30 at 04:30:00 UTC the
  [report](qa/relay-attestations.mjs) covered 73 main pushes. Of 21
  completed observations, 20 lacked a passing base and tree match and
  one changed the workflow. Another 51 runs were cancelled and one was
  pending. The corresponding PRs had eight unsuccessful Checks, four
  light Checks and nine successful full Checks. Eight of the nine tested
  a different tree, as in [PR Check 52662047681](https://github.com/relayphone/relay/actions/runs/52662047681)
  and [push 52664745496](https://github.com/relayphone/relay/actions/runs/52664745496).
  The remaining [test merge](https://github.com/relayphone/relay/commit/efc4ff0b4a44aec6c946d9f4dec2f6f7c223e907)
  matched the final tree, but Check changed relative to the tested base.
  The [aggregate](https://github.com/relayphone/relay/actions/runs/52618546081/job/162834497792)
  correctly ran fresh jobs. No job gained an agreement.
  [Relay's audio routing](https://github.com/relayphone/relay/commit/3d00a2fcf144b3321a927510558f3ee57c97fd23)
  now permits Agent37 on the first attempt. Only the exact Celesto XL
  label qualifies under the current audio policy. Keep Agent37 results
  separate and require independent qualification. From 04:43:33 to
  06:36:26 UTC on December 30 the same report found 19 pushes through
  [100636b](https://github.com/relayphone/relay/commit/100636b6cdaf6a2d588d0324591e2a5bbf90418f).
  Thirteen were cancelled and two pending. All four completed observations
  lacked a base and tree match. No new agreements qualified. Correlate
  the next eligible registry miss with operator logs. Keep public responses
  empty and fresh execution intact.

- [ ] **Return verified receipts within Relay’s five-second client deadline.**
  December 26, LayerCache attestation owner. On [Relay #4891](https://github.com/relayphone/relay/pull/4891)
  the shared evidence took 2720–2726 ms and storage took 228–281 ms.
  Two of three sampled resolutions exceeded three seconds. Shorten the
  shared reads and independent flushes. Bound server wait even on blocked
  I/O. Preserve fresh attempt, observation, signature and expiry checks.
  [Local HTTP timings](docs/ci-optimization/check-attestations.md#december-26-timing-evidence)
  with injected delays improved from 3025 to 2328 ms median for three
  siblings after [#156](https://github.com/layercompute/layercache/pull/156)
  isolated the [shared evidence deadline](internal/attest/batch.go).
  A caller with only two seconds left no longer cuts off its sibling.
  The [stalled provider regression](internal/attest/batch_test.go) checks
  that an expired batch keeps only one of eight slots until cleanup.
  [Resolver](internal/attest/batch_test.go) and [storage](internal/artifact/store_space_test.go)
  tests passed three times under the race detector. Verify deployment and
  the next eligible live planner before claiming production savings.

- [ ] **Repair native cache preparation and measure complete operations.**
  Owner: LayerCache measurement/native integrations, coordinated with the
  application CI owners. October 21 user outcome: prepare the cache, run the
  intended build or tests once, then close and update the cache. Record the
  complete monotonic elapsed interval and disjoint setup, restore, work, close
  and publication phases. Compare an explicitly selected equivalent bypass or
  cold observation with a cache-enabled observation, retaining negative results
  and unmatched-context reasons. Keep task/compiler counts separate and do not
  infer CPU consumption or billed savings from elapsed time. Never trigger an
  extra native run automatically to fill a measurement gap.
  Repair the reproducible macOS canonical-path reader bug and preserve bounded
  preparation failures through later hooks. Qualify the archive failure itself
  separately from that path bug. Acceptance: protected local receipt lifecycle,
  strict immutable hosted reporting, restart/quota/concurrency controls,
  standalone/hosted comparison UI, failure/privacy checks, independent reviews,
  normal green main CI and coordinated application adoption. Existing native
  compatibility, publication authority and required artifact handoffs stay
  unchanged. [Workflow and measurement limits](docs/operation-measurement.md)
  track source qualification separately from live application acceptance.
  Reviewed [PR #87](https://github.com/ziahamza/layercache/pull/87) merged as
  `cb254e9af694f6fe25f5a0ad416456174bda3e44`; all thirteen PR gates and exact-main
  normal workflows passed, including sixteen source and sixteen packaged macOS
  recorder controls and real PostgreSQL normal/race qualification. That source is
  deployed, authenticated feature checks and thirteen actual-account dashboard
  checks passed, and the source-pinned local native CLI passed its offline
  lifecycle smoke. A final packaged Gradle fixture pair observed 6,303 ms cold
  versus 4,485 ms warm, with two matching native-key restores, zero warm executions
  or PUTs and equal output/assertion digests. Separate transfer overhead, application,
  causal, CPU and cost savings remain unqualified. The application reader code
  repair is merged with green normal main Check and seventy-two hook controls;
  hosted replay remains coordinated behind its owner's reserved provider slot.
  Application timer adoption and actual operation reports remain open. Immutable
  [beta.9](https://github.com/ziahamza/layercache/releases/tag/v0.1.0-beta.9)
  is published after all three native package/provenance checks passed; the
  verified Linux amd64 Go CLI is installed separately from the source-pinned
  recorder. Normal three-platform installed-release checks are pinned to that
  release. No optional native jobs are started to populate charts.

- [x] **Make the hosted dashboard useful for an active project.**
  Owner: LayerCache dashboard. October 20 user outcome: open Phone App directly,
  see stored artifacts, effective hit rate and cache types first, then navigate
  focused Activity, Infrastructure, Storage and Settings pages with shareable
  URLs. Period changes update only the selected project without replacing its
  navigation, losing focus or collapsing scroll. Roll GitHub Actions job
  attempts up by authenticated run identity; keep persistent clients separate
  from disposable CI jobs. Default client rows require repeated distinct
  executions and a fresh sample; one-off and unqualified clients stay collapsed.
  Show common artifact hits without uploading task
  paths or commands. Expose timing-backed task/critical-path estimates and their
  coverage, leaving CPU-hours and money unknown without matched resource/rate
  evidence. Support explicit capacity adjustments within assigned entitlements,
  reject decreases below protected/committed usage, and keep pruning separate.
  Acceptance: route/history/reload, stale-response and scroll/focus browser
  checks; permission, quota concurrency and restart controls; independent
  reviews, required CI, and authenticated deployed Phone App QA.
  [Qualification](docs/evidence/project-dashboard-ux-20261020.md) records
  201 hosted browser checks, 273 shared/local browser checks and real
  PostgreSQL concurrency/restart controls. [PR #79](https://github.com/ziahamza/layercache/pull/79)
  merged after all eighteen PR checks passed. Its merged source
  [`c6d120d`](https://github.com/ziahamza/layercache/commit/c6d120db672fc81b5d5a81faa6cb6c539c075962)
  is deployed. All 39 authenticated live checks passed across Chromium,
  Firefox and WebKit, including the active project's direct links, in-place
  period changes, UI/API agreement, infrastructure rollups and mobile layout.
  Existing permissions, sessions, grants and other containers were preserved.
  Native coverage and matched resource/cost measurement remain open below.

- [ ] **Match native reuse to original execution resources and cost.**
  Owner: LayerCache measurement/native integrations. Extend native Gradle,
  Xcode and other clients through their existing reporting seams. Pair eligible
  reused work with the original compatible producer timing and allocation,
  rather than multiplying hits by current runner size. Distinguish task elapsed
  estimates, allocated vCPU-seconds, measured CPU usage and provider charges.
  Cover missing/mixed resources, partial native groups, concurrent tasks, cache
  overhead and prices before reporting compute or financial savings. Add explicit
  snapshot purpose metadata to distinguish Xcode/Expo from their shared Turbo
  archive transport. Native keys and compatibility must remain unchanged.
  October 20 acceptance: report Phone's completed Gradle task outcomes through
  the public native listener, qualify native eligibility separately from exact
  native-key/source correlation, and reconcile immutable reports per job and
  invocation. Match producer duration only to the first committed publication,
  its digest and an unambiguous executed-task window. Preserve unknowns for
  missing or ambiguous evidence. Separate Xcode's protocol counters from
  compiler-confirmed reuse and import bounded Cloud evidence under workload or
  member authority; snapshot grants remain archive-only. Explain every dashboard
  integration's reporting support, units, missing evidence and working adoption
  path. Include local/hosted SQLite/PostgreSQL, matrix jobs, retries, partial
  reports and real native-client controls, independent reviews, green main CI,
  deployed dashboard QA and application-owner adoption in the delivery receipt.
  [Source qualification](docs/evidence/native-metering-20261020.md) now covers
  the bounded native endpoint, Gradle listener/action, offline native exporters,
  original publication/resource matching and local/hosted dashboard coverage.
  [The coverage audit](docs/native-metering.md#coverage-audit) names the remaining
  reporters and distinguishes missing evidence from zero usage. Reviewed
  [PR #81](https://github.com/ziahamza/layercache/pull/81) merged as
  `9c071a6e94aa7a173a810165020c6f3eaedda01e`; all main workflows passed and
  [beta.8](https://github.com/ziahamza/layercache/releases/tag/v0.1.0-beta.8)
  is immutable. The guarded cloud rollout passed 63 authenticated browser checks
  across three engines. Application native reports were absent during that initial
  pass; adoption pins and normal-run receipt requests were delivered to the owners.
  A later accepted application report now records 862 native outcomes and 331
  restores. Another 63 live browser checks across three engines verified its
  actual projection. Its 30 unknown executed eligibilities are no-actions
  lifecycle tasks; the version-qualified client correction at
  [`48e4208`](https://github.com/ziahamza/layercache/commit/48e420868b4250c9176ae5aa48127f1456e97208)
  is now source-qualified
  for future reports, without rewriting the accepted report. The 147 ambiguous
  source joins have multiple matching deliveries, rather than missing transport
  or proven local reuse. [Native log coverage](docs/evidence/native-log-coverage-20261020.md)
  records this diagnosis and retained Xcode compiler-log qualification. Both
  retained Xcode observations are now imported and independently verified.
  Another 63 live checks passed against the combined Gradle/Xcode dashboard.
  Their mixed, partial compiler coverage and the reader's absent RPC statistics
  remain explicit. A normal application PR job on the corrected action now
  has an independently verified 331/337 eligible task hit rate, with zero
  unknown executed-task eligibilities. Corrected application adoption is landed
  after normal Check, APK/Kotlin and fresh-device gates passed. Old immutable
  reports keep their original coverage.
  A private operator ledger now shows partial
  provider-reported GitHub charges with an explicit UTC watermark, excluding
  other providers. Automatic job-allocation/billing ingestion, complete native
  application coverage, attributable savings and shared snapshot-purpose work keep this
  parent task open. Do not infer zero cost from a provider's absent timing data.
  October 20 UTC [Gradle 9.4.1 source qualification](docs/evidence/gradle-941-metering-20261020.md)
  now covers exact info-log key correlation and completed-task timing while
  preserving the pinned 9.3.1 protocol controls. Owner: LayerCache native
  integrations. Actual seven-stage controls passed on both versions, including
  root/multi/composite/buildSrc and parallel tasks, configuration-cache reuse,
  restores and disabled/failed/shared-key behavior. Strict malformed and
  unsupported-version refusal and packaged offline export also pass.
  Action adoption, exact main qualification and receipt acceptance remain
  distinct. [Unknown-value guidance](docs/native-metering.md#why-values-stay-unknown)
  names the evidence needed for each remaining dashboard value.
  Historical timing is unavailable through the current observed producer join,
  rather than inherently unrecoverable. Qualify Gradle's archive-declared
  `METADATA.executionTime` as a separate work-plus-output-snapshot estimate.
  Reuse verified normal transfer bytes and exact native keys, with bounded
  stream/property parsing and duplicate-metadata refusal. Do not substitute a
  prefix, latest duplicate PUT or internal Gradle API for original evidence,
  and keep this estimate separate from task-event elapsed time and CPU/cost.
  Also add bounded failed-transfer phase receipts for exchange, lock, headers,
  body, verification, inspection and extraction. Use fixed phase/error labels,
  timings and byte counts without raw URLs, headers or credentials. Qualify
  failure and timeout coverage before attributing a generic restore error to
  transfer speed or a particular deadline. These are follow-ups, not shipped
  archive timing or phase attribution.

- [ ] **Show where LayerCache runs and the resources available there.**
  Owner: LayerCache observability. October 20 user outcome: recognize the same
  persistent client installation across projects and worktrees, distinguish
  GitHub Actions jobs and declared providers such as Ubicloud, and inspect
  effective CPU, memory and filesystem capacity, used, available and reserved
  space. Keep verified execution authority separate from client-reported
  hardware facts. A client installation is not proof of a unique physical host;
  CI jobs must not be collapsed using runner names or network addresses.
  Add optional bounded observations through existing authenticated clients,
  with backward-compatible feature discovery, live project authorization,
  restart-safe bounded inventory and a shared local/hosted dashboard view.
  Never upload hostnames, hardware identifiers, raw paths or environment maps.
  Validate cross-project deduplication, independent CI jobs, unknown limits,
  provider evidence, stale samples, membership removal and collection failure
  without changing artifact keys or failing the underlying build. Record source
  qualification separately from installed clients and deployed inventory.
  The first [source qualification](docs/evidence/execution-observability-20261020.md)
  now covers authenticated inventory, shared presentation, bounded collection,
  persistence and standalone operation. [PR #73](https://github.com/ziahamza/layercache/pull/73)
  and the runtime corrections in
  [PR #74](https://github.com/ziahamza/layercache/pull/74) are merged. The final
  reviewed source is deployed and installed; five authenticated no-op clients
  produce one shared installation in the hosted dashboard. All 132 live browser
  checks pass. The
  [rollout receipt](docs/evidence/execution-rollout-20261020.md) separates that
  location/resource evidence from cache reuse. Normal application CI observation
  adoption remains pending for older immutable action pins; no extra native jobs
  were dispatched to populate inventory.

- [ ] **Share one bounded local artifact cache across worktrees and projects.**
  Owner: LayerCache storage/native clients. October 23 user outcome: keep the
  laptop's internal working set small, reuse optional artifacts directly from a
  removable SSD, and share compatible results with one manually configured
  self-hosted cache host and a local VM without a LayerCache account or
  subscription.
  [Design and milestone acceptance](docs/personal-storage-design.md#milestones-and-acceptance)
  extend this existing item rather than create a second backlog. Source research
  is recorded in the [OSS/storage audit](docs/research/personal-storage-oss-20261023.md).
  M0 records the LayerCache baseline, upstream revisions/licenses and proposed
  acceptance targets; it does not certify review or runtime qualification.
  November 17 user outcome: refresh the design against main
  [`f7a0674`](https://github.com/layercompute/layercache/commit/f7a067447cae955c0a0ff1e0d3aacb945a83b190)
  and define the [Go/Turbo design](https://github.com/layercompute/layercache/pull/99)
  around the existing verified-install seam and failure behavior. Explicit
  legacy migration with origin isolation and signature preservation remains open.
  November 25 RelayPhone outcome: opt into one internal artifact budget of
  5 GB and one removable SSD budget of up to 100 GB, with live fallback on
  removal and an option to bypass internal artifact storage while attached.
  LayerCache storage/native clients own the source and qualification.
  Against baseline [`94888b3`](https://github.com/layercompute/layercache/commit/94888b32ebcdfe27c45f07eef9159060c9ea8c74),
  the [SSD pool](internal/artifact/pools_unix.go) routes Turbo, Gradle, Metro
  and the shared Xcode compiler store. RelayPhone has explicit, local opt-ins
  in its Metro config and Xcode wrapper. [Setup and limits](docs/personal-storage-design.md#local-setup)
  document the configured caps and covered artifacts. [Local qualification](docs/personal-storage-design.md#local-qualification)
  records mounted APFS, native client and restart evidence. The Mac's running
  Local Cache and installed XCR worker are enabled. Force-unmounting the real
  USB SSD's APFS volume during a restore caused the cache stream to fail. XCR
  recovered a verified 32 MiB ZIP from production R2 in one GET and served the
  next restore from the internal cache.
  November 25 follow-up: keep existing Mac cache hits readable and require
  new artifact writes to use the enrolled SSD while attached. Restore the 5 GB
  internal write budget when the SSD is absent. Acceptance: hot attach, quota
  refusal without internal spill, interruption and reconnect on the same
  daemon, and enable the policy on the RelayPhone Mac. The
  [APFS regression](internal/artifact/pools_darwin_test.go) passed repeated
  race-enabled runs and the [live check](docs/personal-storage-design.md#local-qualification)
  verified a retained Mac hit and an SSD-only new write at the configured
  quotas. Source review and CI are tracked in [PR #117](https://github.com/layercompute/layercache/pull/117).
  The merged macOS run at `9c164fd` reported a busy image during the forced
  unmount. The test now unmounts the APFS volume while I/O is active and ejects
  the disposable image during cleanup after releasing the handles.
  November 26 RelayPhone sizing: keep the 5 GB internal and 100 GB SSD caps
  for current workloads. The live status measured about 1% and 2% occupancy,
  respectively, while XCR logged crossings of its internal free-space floor.
  Compare representative attached and detached build times if either cap
  starts causing repeat restores or rebuilds. Increase the internal budget only
  with sustained headroom above the worker floor through peak build and restore
  usage. See [storage measurement guidance](docs/ci-optimization/cache-storage.md).
  November 28, Local Cache owns artifact lookup counts for the internal and
  enrolled SSD locations. Verify mixed hits and misses using the disposable
  APFS fixture. Report compiler RPC and hosted restores separately so a LayerFleet
  dashboard can measure each unit with its own denominator.
  LayerCache release installation and full RelayPhone workload acceptance
  remain open, along with
  TypeScript NativeCache unification, relocation and legacy import.
  Establish incremental workload benefit after existing native sharing before offload.
  M1-M5 runtime acceptance stays open. M1's new work brings TypeScript
  NativeCache under the same owner and budget; the Go daemon already shares
  artifacts across worktrees of one project. M2-M5 are direction, not gates;
  design each after the preceding slice has shipped and been used.
  M2: one optional enrolled SSD pool with verified offload, direct reads,
  per-filesystem accounting, missing-volume refusal and interruption recovery.
  M3: one explicitly configured account-free self-hosted endpoint, with laptop/VM
  producer-consumer qualification, scoped credentials and bounded outage fallback.
  December 2: the opt-in [Metro VM route](internal/cli/vm_route.go) issues
  project- and compatibility-scoped credentials for an existing Local Cache
  over an explicit SSH forward. The
  [route and renewal checks](docs/personal-storage-design.md#free-oss-ssh-peer-and-vm-access)
  cover expiry and recovery with a live client. Full Expo reuse across two
  Linux hosts remains open. Qualify request time and fallback under an
  interrupted tunnel while two independent worktrees build concurrently.
  Completion requires authorized cross-worktree reuse, scope isolation, concurrent
  single-fetch behavior, corruption/quota/restart/active-reader controls and
  sustained measured internal allocation reduction on a representative workload.
  Record full command time, temporary peaks and offline tradeoffs. Source gates,
  installed binaries and actual SSD/SSH/VM adoption are separate receipts.
  Reuse local hot bytes
  alongside hosted R2 storage: fetch a compatible immutable artifact once,
  reuse it across workspaces, and avoid multiplying independent disk budgets.
  Reuse the existing content-addressed store, verified read-through, LRU and
  reader protection. Start with the complete native Turbo path, then connect
  Gradle through the same owner and budget. Preserve origin, project, profile,
  integration and visibility authority before resolving a reference. Cloud-only
  operation remains selectable. Qualify concurrent single-fetch reuse, equal
  payload deduplication, corruption, cancellation, restart and quota pressure.
  Account for committed blobs, metadata, staging and bytes held by readers;
  the current committed-blob cap is not a ceiling on total disk allocation.
  Track caller-owned extracted outputs separately. Prefer a leased immutable
  path for read-only consumers; use isolated copies or verified native CoW
  for writable consumers. Never hardlink arbitrary writable outputs. Measure
  complete command time and total allocated bytes before rollout, preserving
  existing package-manager deduplication and the machine's free-space reserve.

- [ ] **Qualify portable reuse without weakening native compatibility.**
  Owner: LayerCache native integrations. Architecture, target ABI, OS and SDK
  belong in the logical identity when they can affect an output. Apply this to
  every proposed key dimension: qualify invalidation for relevant changes and
  unchanged identity for irrelevant changes. Machine identity, runner size and
  observed free space must not fragment compatible task caches. Execution-host
  architecture and compilation target are different facts. Keep native systems'
  complete declared inputs; never strip architecture from an opaque key or
  infer portability from a file extension. Current measured runtime profiles
  deliberately separate platforms. Introduce narrower sharing only for an
  explicitly declared and qualified task/output contract, including its
  dependency closure. Prove equivalent outputs across supported architectures
  and misses for changed target, ABI, SDK, toolchain and relevant inputs.
  Keep logical compatibility independent of content-addressed byte identity:
  different authorized references with identical payloads should share one blob
  within the supported storage scope. Record project isolation and current
  cross-project deduplication limits rather than claiming a global blob pool.
  November 26 user outcome: reuse Xcode build data for ordinary projects on the
  internal Mac drive, optional removable SSD, and R2-backed Team Cache. LayerCache
  native integrations own storage and standalone use. XCR owns worker placement,
  the DerivedData compatibility decision and the order of build and test steps.
  [Standalone proof](docs/personal-storage-design.md#standalone-xcode-archive-qualification)
  verifies compiler replay and an opaque archive round trip on main source
  `8c2610750a7b730a23644d83fd530190aca5f6dc`.
  [Hosted qualification](docs/personal-storage-design.md#hosted-xcode-archive-qualification)
  verified a scoped R2 writer on main source `1b1fe33fb3def7820456d73dddb63c20a707379b`
  and a fresh read-only runner with the exact same DerivedData archive. The
  fixture retained output identity, skipped compilation and recompiled after an
  edit. LayerFleet adoption and representative application measurements of complete
  time and peak allocated bytes remain open. Keep compiler-store snapshots
  distinct from DerivedData archives.

- [ ] **Explain conflicting immutable Turbo publications before claiming full adoption.**
  Owner: LayerCache native integrations with the producing application's owner.
  Normal hosted browser work recorded two HTTP 409 publications under one
  source/profile. The server correctly preserves the existing immutable bytes.
  Task identities and semantic output equivalence are not yet established.
  Native Turbo already normalizes archive ownership and timestamps; do not
  attribute these conflicts to timestamps without source evidence. Identify
  the producing tasks and differing output/log bytes from existing evidence,
  then qualify deterministic output or a justified native-client contract.
  Do not replace the winner, weaken integrity checks or add duplicate builds
  merely to hide warnings. Cache failures remain distinct from task failures.

- [x] **Qualify the live customer dashboard and fix verified reporting gaps.**
  Owner: LayerCache dashboard/integrations. The actual operator account completed
  its normal initial password change, with the current credential kept outside
  Git. [PR #70](https://github.com/ziahamza/layercache/pull/70) merged as
  `7b221c181b89100fa26b731e8eb32eeead289d21` after all eighteen PR checks passed.
  Its reviewed source `4ddb1387e16897767645fd2458133323d4bc7494` is deployed and
  installed as the CLI; the merged tree is identical. All main checks pass.
  The fixes separate raw/projected Turbo summary bounds, accept omitted transit
  tasks without invented critical-path savings, preserve actual reporting
  periods, correct future Team Actions source attribution and remove unsupported
  per-source upload zeros. Post-deployment Chromium, Firefox and WebKit each
  passed 44 live scenarios, including 45 UI/API metric projections in total.
  Forty-five existing native artifact reads and three signed Actions archive
  reads passed across current and compatibility origins. All five installed
  clients passed doctor and scoped authenticated-read controls without creating
  Local artifact stores. Password/session/project files and other containers
  were preserved; no live pruning or membership change occurred. The
  [bounded audit receipt](docs/evidence/dashboard-integration-audit-20261020.md)
  keeps source, live qualification and application adoption distinct.

- [ ] **Finish local and CI client adoption across the operator cohort.**
  Owner: LayerCache integrations with application CI owners. An explicit host
  launcher now validates installed pinned tools, derives runtime profiles through
  the same algorithm as the prepared CI clients and uses temporary protected
  configuration overlays without changing saved configurations. Five plans and
  doctors pass; that does not establish task reuse. Four application adoption
  PRs are merged with immutable action pins, canonical endpoints and eligible
  read-only PR consumers. Three clients recorded normal Team restores. The
  fourth passed its cold read-only PR with zero eligible Team hits, then its
  normal trusted main workflow recorded 4 Team hits among 47 eligible task
  outcomes. Those hits can come from other jobs in that same workflow; a later
  independent reader remains unqualified. An existing consumer following main
  already submitted a
  correct normal OIDC export report after the source update, without dispatch.
  The hosted CLI report projection from
  [PR #72](https://github.com/ziahamza/layercache/pull/72) is now deployed and
  installed in the final PR #74 rollout. Unused input details, environment
  metadata and commands stay on the machine. Raw/wire bounds, malformed-input
  refusal before HTTP and unchanged original summaries for native publication
  passed source controls.
  The Expo provider needs a native credential/cloud-only storage bridge; Go
  `remoteOnly` does not control that client's local archives or extractions.
  Existing compiler/provider snapshots remain separate. Native metering and
  invoice reconciliation remain open below. A configured endpoint alone
  establishes neither cache reuse nor cost savings.

- [x] **Move the existing operator cohort to hosted R2 and the cloud dashboard.**
  Owner: LayerCache cloud/operator. The October 20 user outcome is one hosted
  customer dashboard for every currently configured project, remote artifact
  storage, and ordinary local commands that work without a Local daemon.
  Preserve native keys, project/signing identities, current membership and CI
  repository/ref authority. Add a bounded operator adoption interface rather
  than inserting portal records manually. Support the user's selected
  operator-provisioned email/password sign-in for the private rollout, bound
  to a verified existing project owner. Reuse portal sessions and standard
  password hashing; keep native repository/CI authentication on GitHub.
  OAuth and self-serve enrollment remain separate options and gates.
  Provide opt-in cloud-only CLI operation that obtains scoped credentials from
  the configured backend and never constructs a Local artifact store. Preserve
  standalone defaults. Qualify actual remote restores and changed-input misses,
  authentication/revocation, expiry and exact repository scope, reporting limits
  and failure fallback. Migrate SQL metadata with verified complete R2 objects;
  freeze writes and recheck retained obligations before cutover. Keep compatible
  existing endpoints while clients move.
  [PR #68](https://github.com/ziahamza/layercache/pull/68) merged with all
  seventeen checks green. The exact
  [deployed backend](https://github.com/ziahamza/layercache/commit/95c418b92e2f41076d97c975972b71bc706cc206)
  and [installed CLI](https://github.com/ziahamza/layercache/commit/3da910fc6d9486517230b63bd96e63db81dec2dc)
  are recorded with the [sanitized rollout results](docs/evidence/operator-cloud-migration-20261020.md).
  The October 20 operator rollout now provides
  authenticated hosted project views, R2-backed artifacts and cloud-only
  clients while preserving existing project identities and native authority.
  All five cohort projects authenticated through real GitHub CLI credentials;
  ten legacy artifact reads passed in total, followed by restart checks.
  A synthetic publication and an operator-signed read-only fixture in a new
  HTTP session passed reader and scope-denial controls. These live checks do
  not establish a second user identity, application OIDC adoption or a live
  membership-revocation mutation. Separate PostgreSQL source tests cover
  revocation across adoption and restart. The physical recovery copy uses
  the matching PostgreSQL major version. TCP password authentication passed
  and the server rejected incorrect credentials. The
  [migration guide](docs/cloud-migration.md) records the reusable checks.
  This completes the bounded operator cohort, not public signup or paid plans.

- [ ] **Finish the LayerCache move to `layercompute/layercache`.**
  Owner: LayerCache source, release and cloud/operator, coordinated with the
  application CI owners. October 29 user outcome: make the transferred repository
  the source of current Actions, installation, documentation and dashboard links,
  while existing cache identities and historical signed releases stay verifiable.
  Reviewed [PR #89](https://github.com/layercompute/layercache/pull/89) merged as
  `9e29b2695e6816d95504f2f7bb0b91014e50d5dc` after all seventeen PR checks,
  including thirteen protected contexts. Exact-main normal CI, PostgreSQL and
  local-to-CI reuse passed. Immutable beta.10 is published; fresh installer checks
  passed on Linux x64, Linux arm64 and macOS arm64, and the verified Linux CLI is
  installed. The source is separately deployed for the managed cohort, with
  authenticated project listing and repository-scope checks passing. Existing
  signing, membership, quota and storage configuration remain intact.
  A new-organization native producer and independent read-only consumer also
  passed across a gateway restart. The consumer restored two matching tasks with
  zero local hits, task executions or artifact uploads; reader writes were denied.
  [Qualification](docs/evidence/repository-transfer-20261029.md) records the public
  source, release and hosted controls. The corrected packaged Native action has
  an actual CJS regression that rejects the historical audience.
  Remaining acceptance: qualify and land the two open consumer migrations when
  their hosted checks pass, and upgrade the offline development client when its
  owner restores access. Keep these rollout states separate from source,
  publication and service qualification. Required handoff reliability and
  measured net benefit remain ahead of new cache engines in the roadmap.

- [x] **Keep existing cache projects usable after a GitHub repository transfer.**
  Owner: LayerCache CLI with the cloud/operator and application CI owners.
  October 28 user outcome: keep a project's original cache identity while its
  explicit repository binding follows the transferred repository. CLI
  [discovery](internal/cli/repository_scope.go),
  [connection metadata](internal/cli/cloud_connect.go) and
  [VM routing](internal/cli/vm_route.go) now match that binding independently of a
  GitHub-shaped project ID. Unrelated repositories, missing bindings, local
  projects and untrusted origins remain refused. Focused CLI tests passed
  normally and with the race detector.
  GitHub clients request the project-bound HTTPS audience
  `https://layercache.dev/oidc/projects/<sha256-of-project-utf8>`.
  The verifier accepts only that project's canonical or exact legacy audience,
  retaining signature, issuer, expiry and repository guards. A hosted isolation
  check rejected the legacy opaque audience and accepted the canonical audience
  on both GitHub and Ubicloud runners. Source and packaged-action regressions
  cover the canonical audience and cross-project/default-audience denials.
  [PR #89](https://github.com/layercompute/layercache/pull/89), green exact-main
  workflows and the [immutable beta.10 release](https://github.com/layercompute/layercache/releases/tag/v0.1.0-beta.10)
  complete the supported source/release acceptance. Published installer
  qualification passed all three supported platforms; the Linux client is
  installed and the managed backend is deployed separately. Historical beta.9
  retains its original signer and exact source through preserved public signed
  bundles; future releases require their publishing repository's attestations.
  The [hosted pair](docs/evidence/repository-transfer-20261029.md#hosted-remote-reuse)
  restores two matching native keys and full output digests after restart, with
  read-only write denial. Changed source, environment and compatibility miss;
  failed tasks execute twice without publication. These establish bounded cache
  correctness and persistence. Required-artifact retention, application
  performance and financial savings need their own acceptance. Remaining
  consumer/client rollout is tracked above.

- [x] **Retire verified legacy cache storage after recovery and dependency checks.**
  Owner: LayerCache cloud/operator. October 20 retirement followed a full R2
  recovery download, authenticated decryption and complete archive/hash
  verification. The operator removed obsolete containers, normally unmounted
  the exact old filesystem and detached its backing device. Every active
  mount namespace was clear before the exact sparse backing file was removed.
  Source, credentials, shared stores and evidence remain protected. Physical
  allocation was recorded separately from logical/sparse capacity. The
  [migration guide](docs/cloud-migration.md) keeps these retirement gates
  explicit for future moves. The
  [deployed source](https://github.com/ziahamza/layercache/commit/95c418b92e2f41076d97c975972b71bc706cc206)
  and [retirement results](docs/evidence/operator-cloud-migration-20261020.md#recovery-and-retirement)
  record the completed scope and its recovery limits.

- [ ] **Move API and SQL hosting off this machine and qualify ongoing recovery.**
  Owner: LayerCache cloud/operator. R2 stores artifact bytes; API, PostgreSQL
  and bounded verification staging still run on the current operator host.
  Provisioning remote compute, independently recoverable encryption keys and
  current off-host SQL backups remain separate work. Qualify restoration and
  authorization on the replacement host before retiring its local counterpart.
  The verified legacy archive does not back up later writes to the new service.

- [x] **Deliver the first customer dashboard locally and on the web.**
  Owner: LayerCache dashboard. User outcome: inspect effective cache reuse,
  source attribution, transfers, storage, maintenance and account costs through
  the CLI without a cloud account, or through the authenticated hosted portal.
  Reuse the existing dashboard, measurement repositories and administrative GC.
  Separate Local placement from Personal/Team/Public access, and preserve
  trusted Public publication. Share rendering between the two authentication
  modes. Support an optional CLI-owned backend and an explicitly configured
  remote backend. Require confirmed administrative pruning, current membership,
  retained/read-lease protection and refreshed state after uncertain mutations.
  Costs must distinguish recorded operator input, estimates, incomplete coverage
  and unavailable invoices. Do not infer total spend from current stored bytes.
  Acceptance and outstanding native metering/billing limits are recorded in the
  [dashboard specification](docs/customer-dashboard-spec.md).
  [Reviewed implementation](https://github.com/ziahamza/layercache/commit/3e13358f72845d4b9d9cce3038ed71371b3c8a59)
  passes affected Go suites and race checks, type checking, builds, vet, lint
  and 222 isolated browser checks across Chromium, Firefox and WebKit.
  [Qualification](docs/evidence/customer-dashboard-20261020.md) records actual
  pruning, read-only denial, lifecycle and exact-currency controls. These are
  the original source checks. The October 20 operator cohort now also uses
  the hosted portal. An immutable CLI release, full native usage and provider
  billing remain open below.
  [PR #67](https://github.com/ziahamza/layercache/pull/67) tracks hosted source
  checks. Initial remote authentication now precedes owned-backend construction,
  with restored and published native bytes tested from an empty capability.

- [ ] **Move hosted cache bytes off the gateway with direct R2 transfer.**
  Owner: LayerCache cloud/storage. November 7 user outcome: authorized clients
  move artifact bytes directly with R2 while the gateway keeps authority, leases
  and accounting, so the gateway host stops carrying every hit. One slice behind
  a per-pool switch with automatic proxied fallback: metadata-only probes and a
  staged Actions download, presigned reads for LayerCache's verifying clients and
  the local read-through store, and presigned writes. R2 enforcement of the
  signed SHA-256 checksum on presigned uploads is qualified. Design, tests and
  rollout are in [direct object transfer](docs/direct-object-transfer.md).
  Direct reads and writes are implemented, off by default, in the gateway, the
  Go clients (`internal/cloud/direct.go`, `internal/server/direct_transfer.go`,
  `internal/remote/turbo_direct.go`, `internal/actionscache/remote.go`) and
  `native/client.ts`, and direct reads in `action/cache`, with PostgreSQL, S3 and
  loopback fixture tests. Remaining: separate direct-byte and fallback counts on
  the dashboard, and the real-R2 `qa/r2-native-oidc` qualification.

- [x] **Fence hosted upload publication against staging expiry.**
  Owner: LayerCache cloud/storage. An admitted direct upload should finish
  publication and restore its verified bytes even when a maintenance replica
  reaches the staging expiry during finalization. The
  [direct claim](internal/cloud/direct.go) and [cloud sweep](internal/cloud/maintenance.go)
  previously used separate ownership rules. Serialize claim, copy, publication
  and stage deletion with the existing PostgreSQL lock order. Reject an inactive
  stage before publication and retain its cleanup row when the object store
  refuses deletion. Disposable PostgreSQL and the S3 SDK fixture reproduced
  lost finalization and discarded cleanup ownership on the previous source.
  The [direct recovery tests](internal/cloud/upload_ownership_integration_test.go)
  exercise both orderings, cleanup retry, and reopen after an interrupted copy.
  The [proxied tests](internal/cloud/proxy_upload_ownership_integration_test.go)
  cover expiry and a late PUT after collection. Coordinated rollout across all
  maintenance replicas remains open.

- [ ] **Launch hosted private caches with R2-backed storage pools.**
  Owner: LayerCache cloud/storage. The October 19 user priority is a usable
  hosted service so teams can accumulate compatible results and restore them
  quickly across local machines and CI. Reuse the existing PostgreSQL metadata,
  S3-compatible byte store, project gateway and access model. Default managed
  storage to Cloudflare R2; keep storage placement separate from Personal/Team
  visibility and trusted-publisher Public access. Bind projects explicitly to
  persistent storage pools and enforce plan capacity/admission independently
  of Local Cache size. Separate operator-provisioned beta access from public
  signup, paid entitlement/billing and launched self-serve claims.
  November 30, LayerCache cloud/observability owns explaining the HTTP 507
  refusals reported for Turbo saves and savings reports. The
  [gateway OTLP test](internal/server/project_gateway_telemetry_test.go)
  verifies static route and method, bounded host reserve, pool reserve, probe
  failure and project quota reasons, and exclusion of private request data.
  Confirm these reasons reach the hosted collector after deployment.
  November 17 reliability slice is source-qualified in
  [`d9c23bf`](https://github.com/layercompute/layercache/commit/d9c23bf56fc444e46c3f1cc9dfd3250011083437).
  Owner: LayerCache cloud/storage. Operator projects can change `minFreeBytes`
  on restart without changing identity. Refused proxied verified reads warn
  once per project per minute with cause, artifact size and reserve diagnostics.
  [Operator regressions](internal/portal/operator_test.go),
  [HTTP/logging controls](internal/server/turbo_verification_test.go) and
  [filesystem diagnostics](internal/artifact/store_space_test.go) pass with
  Go 1.26.11, alongside `go build ./...`, `go vet ./...`, portal/server/artifact
  tests and focused race tests. [PR #103](https://github.com/layercompute/layercache/pull/103)
  passed all seventeen checks and merged as
  `a16bcb34b6942570763d50d1b107f863c7aff524`.
  An old persisted fingerprint is normalized on the first upgraded restart
  with the reserve unchanged; changing it during that first upgrade is
  unsupported. Later restarts allow reserve changes. HTTP status, degraded
  headers and health behavior are unchanged. Deployment and operator
  configuration updates remain separate outcomes.
  Named pools and operator-assigned capacity plans now persist backend identity
  and project allocations. SQLite/PostgreSQL controls cover atomic admission,
  restart, credential rotation and managed quota enforcement. Two private R2
  buckets and separate bucket-scoped credentials are provisioned outside Git;
  [Actual R2 transport](docs/evidence/r2-private-source-20261019.md) now passes
  scoped authority, exact bytes, restart, quota, retained publication and expiry.
  [Operator hosting](docs/evidence/r2-operator-hosting-20261019.md) is live with
  two private R2-backed projects, real GitHub human authentication, exact reads
  after API/SQL restarts and trusted public TLS. Existing services are preserved.
  [External native Turbo acceptance](docs/evidence/r2-native-oidc-20261019.md)
  now uses real GitHub OIDC and separate fresh hosted runners: default-ref
  publication, non-default-ref read-only restoration, matching native keys and
  full output hashes, zero executions or artifact uploads during baseline
  restores, and keyed invalidation/failed-test controls. It is a small synthetic fixture, not
  application or economic acceptance. The operator-run
  [fixture](qa/r2-native-oidc/README.md) preserves service permissions and reports
  denied optional reader telemetry separately from artifact failures.
  The October 20 operator rollout adds existing-workload namespace migration,
  cloud-only clients and an authenticated hosted dashboard. Next: supported
  ongoing recovery, remote compute hosting, OAuth signup and paid-plan
  activation. The API and SQL still run on the current operator host.
  Operator hosting does not activate
  managed billing or the portal's plan lifecycle.
  See [hosted storage](docs/hosted-storage.md). Prepare and review the complete
  runtime candidate before changing operator services.
  Acceptance: authenticated producer and independent read-only consumer, exact
  native bytes after gateway restart, project/owner isolation and revocation,
  enforced pool/project quotas, supported retention/eviction, upgrade/rollback,
  and real request/metadata/byte-transfer timings. Qualify direct transfers or
  nearby read-through only through existing integrity and authority contracts.
  Unknown publication must reconcile without duplicate work. GitHub artifacts
  remain required until application retained-handoff acceptance passes.
  December 3 source qualification, owned by LayerCache cloud storage: a direct
  upload retry repairs a same-size object when storage reports a conflicting
  full SHA-256. The [PostgreSQL and S3 fixture regression](internal/cloud/direct_integration_test.go)
  verifies that the retry keeps the original entry and restores its exact bytes.
  November 28, LayerCache cloud storage owns multipart publication for Relay's
  6,261,055,330-byte DerivedData archive. Acceptance is one verified immutable
  R2 object, automatic cleanup within the project's hosted target, and a fresh
  Xcode Cloud restore observed in LayerFleet's production PostHog project.
  November 25 gateway recovery, owned by LayerCache cloud/operators: the
  [failed HTTPS probe](https://github.com/layercompute/layercache/actions/runs/45541791995)
  confirmed that the public listener was down. The host reboot left ingress
  and the hosted stack stopped. Two startup guards still enforced the previous
  filesystem ceiling after the pool and gateway settings were enlarged.
  Operators restored ingress, aligned both guards with the deployed ceiling,
  and started the existing hosted stack. Both guards accepted the configured
  limit and rejected an oversized filesystem or an incorrect pool marker.
  Health checks returned HTTP 200 on the canonical, compatibility and
  qualification endpoints. The
  [external recovery check](https://github.com/layercompute/layercache/actions/runs/45586375979)
  passed at `c37956681296bb6ac26c558107fd71a4d8cb2e7b`, and a GitHub-authenticated
  read of an existing Turbo entry matched the stored size and SHA-256.
  The operator runbook now includes both startup guards in the pool-resize
  checks. LayerCache cloud/operators added an enabled systemd startup unit
  for the shared ingress after Docker skipped the Caddy container at boot.
  The unit recovered a stopped Caddy fixture and passed its production HTTPS
  check while the running container kept its start time. The
  [external health check](https://github.com/layercompute/layercache/actions/runs/45588208216)
  passed at `a9ab7f3215f8b9fdb314771b212d41abf053a42a`. A controlled November 25
  host reboot confirmed automatic startup from a new boot ID. Systemd
  completed the Caddy and hosted LayerCache units about 17 and 24 seconds
  after kernel startup, respectively. The first gateway probe returned 502
  while the backend started. All four public health endpoints subsequently
  returned HTTP 200 and a GitHub-authenticated Turbo read matched the stored
  size and SHA-256. The
  [post-reboot external check](https://github.com/layercompute/layercache/actions/runs/45617427631)
  passed at `94888b32ebcdfe27c45f07eef9159060c9ea8c74`.

- [x] **Release the merged CLI capabilities as beta.7.**
  Owner: LayerCache release. The immutable beta.5 binary predates native Bazel,
  storage inspection and hosted storage plans. Qualify the current candidate
  and downloaded binary with the existing real Bazel client on Linux amd64;
  keep the ordinary acceptance fixture separate from the large pressure test.
  Exercise bounded installed `storage inspect` fixtures on Linux amd64/arm64
  and macOS arm64, including preserved source bytes, allocation accounting and
  a visibly incomplete scan with nonzero exit. Require the exact release
  source's hosted-pool PostgreSQL check, reusing its existing dedicated fixture.
  Qualify installed dashboard backend ownership, remote selection, read-only
  defaults and confirmed administrative maintenance with isolated fixtures.
  Publish through the immutable attested pipeline, then qualify fresh installers
  before changing default installation or Local daemon pins. Server deployment, Swift
  replay, self-serve signup and required retained handoffs have separate gates.
  The beta.6 tag remains at `86d2383d` without a published release after its
  macOS worker-test environment assertion failed. Node's
  [Darwin test](https://github.com/nodejs/node/blob/3e5c8afba6dcff91d46b8204276d62e3843b23b6/test/embedding/test-embedding-permission-env.js#L28-L30)
  accounts for `__CF_USER_TEXT_ENCODING` despite a minimal supplied environment,
  so [PR #77](https://github.com/ziahamza/layercache/pull/77) corrected that test
  while preserving production isolation. All 15 required checks passed,
  including all 14 native macOS worker tests and the full macOS Go suite.
  Immutable [beta.7](https://github.com/ziahamza/layercache/releases/tag/v0.1.0-beta.7)
  is published at source `104b3fb7483986dcad485ceb30e9c8b37973b286`;
  its [release qualification](https://github.com/ziahamza/layercache/actions/runs/39474876385)
  and all post-merge checks passed. Keep beta.6 unchanged. The published
  installer workflow binds provenance, platform metadata and 24 lifecycle/archive
  controls to the downloaded binary on three fresh platforms. These checks must
  pass before merging the default pin refresh or updating a Local daemon.

- [x] **Expose an honest local storage inventory.**
  Owner: LayerCache. User outcome: identify the owners of disk growth before
  collecting another cache or deleting useful work. Add account-free
  `storage inspect` for explicit paths, with allocated and apparent bytes,
  inode-aware hardlink accounting, sparse files and filesystem headroom.
  Never initialize or repair a cache, follow symlinks, traverse nested mounts,
  or label path categories as deletion eligibility. Bound error details and
  report incomplete live scans. Qualify overlap, links, cancellation and platform
  limits through the CLI. This first slice measures storage; it neither deduplicates
  existing files nor establishes reclaimable bytes.
  [Reviewed source](https://github.com/ziahamza/layercache/commit/b1045376e7469f10ab5811a753995fe746061e8b) passes
  complete CLI/module tests, focused race tests, vet and local lint; independent
  Standards/Spec reviews have zero findings. The
  [built CLI fixture](docs/evidence/storage-inspect-20261017.json) confirms
  cross-root hardlink and overlap accounting, sparse allocation, preserved bytes
  and metadata, unvisited symlinks and partial JSON with nonzero exit. A live
  explicit-root scan matches an independent native `du` allocation total. Darwin
  arm64 and Windows amd64 module compilation passed; target tests were not
  executed. Mounted-file boundaries and root-relative categories have scanner
  regression tests and independent follow-up review. Hosted checks and landing
  are tracked by [#58](https://github.com/ziahamza/layercache/pull/58); this
  records source qualification, not a released CLI or reclaimed storage.

- [ ] **Prevent repeated local outputs and abandoned build-slot growth.**
  Owner: LayerCache storage/materialization, coordinated with native and
  application execution owners. October 23 user outcome: share immutable
  expanded data across worktrees on a laptop's internal disk, an optional
  removable SSD, one self-hosted cache host and a local VM; avoid repeated
  extraction or full copies without allowing one consumer to mutate another's
  bytes. M4 in the
  [personal storage design](docs/personal-storage-design.md#milestones-and-acceptance)
  covers leased read-only generations, versioned safe tree identity and native
  APFS/Btrfs/XFS CoW adapters with explicit require-clone versus copy-fallback
  policy. Preserve native package-store sharing; ordinary permission bits do not
  make hardlinked writable outputs safe. Accept only after mutation, mmap,
  truncation, rename, mode/metadata, concurrent divergence, cross-volume fallback,
  ENOSPC, cancellation, crash/restart and lease/GC isolation controls, plus total
  allocation and full-command evidence including packed and expanded baselines.
  M5 is a conditional source-pinned OSS workspace experiment only after M4
  evidence justifies it: evaluate LayerFS and alternatives against durability,
  platform, bounded-history/GC, native semantics and dependency-license gates.
  [The source audit](docs/research/personal-storage-oss-20261023.md) records
  LayerFS's current disposable Linux Store limits; no engine is adopted or run.
  Deliver materially less compute and allocated storage across short-lived
  workspaces.
  Rank immutable final outputs and native package/task caches before writable
  workspace sharing. Use complete native identities and one bounded managed
  copy where existing clients support it. New managed materializations require
  explicit ownership, active-reader leases, admission before publication, and
  restart-safe release/GC; count packed bytes, expanded bytes and concurrent
  deltas together. Preserve required handoffs and source/evidence retention.
  Accept one representative workload only after measuring total allocated bytes
  and complete command time, changed-input isolation, concurrent readers,
  cancellation, quota pressure and restart cleanup. The
  [storage decision](docs/research/local-workspace-storage-20261017.md) records
  why native clone support is optional and rootless overlays remain a separate
  experiment. Do not rewrite active worktrees, hardlink mutable outputs, or
  create a generic filesystem layer for this milestone.
  November 25 Xcode worktree follow-up, owned by LayerCache native integrations:
  [the pinned macOS fixture](docs/evidence/xcslot-layercache-20261125.md)
  logged zero Swift or C compile entries in the second worktree with an intact
  slot. With fresh DerivedData, compiler replay produced a byte-identical
  executable.
  Edited source changed the output and two terminal commands both ran fresh.
  Before adopting one slot for a representative project, measure complete
  command time, peak allocated disk, edit correctness and concurrent waits.
  Benchmark snapshot setup and transfer through the existing CI worker before
  changing its DerivedData policy. Keep required test artifacts retained and
  execute current runtime assertions against them.

- [ ] **Make LayerFleet cache reuse faster than a fresh Relay build.**
  Owner: LayerFleet build orchestration and LayerCache storage/measurement.
  December 26 follow-up. Cut time lost to R2 restores and explain zero
  compiler action hits. [PostHog evidence](docs/evidence/layerfleet-compiler-snapshot-20261203.md#posthog-cross-check-and-r2-fallback-december-26)
  shows 11 preparation timeouts across Fleet and no adapter hits in the
  Relay candidate. [Fleet #307](https://github.com/layercompute/layerfleet/pull/307)
  retries stalled ranges within the existing restore budget. Its focused
  tests passed, including digest verification after a partial range stalled.
  Verify progress, stage times, missing keys and rejection counters on live
  builds. Retain the same archive validation and clean fallback. Confirm
  the full gate on matched workers before claiming time saved.

  December 19 follow-up with Relay CI. Reduce Release compilation and
  CocoaPods time in the native gate. Compare complete owned simulator
  runs from allocation through lease release with the same app inputs,
  test selection and toolchain. Check pod resolution, JavaScript digests,
  full XCTest results and retained archives. Distinguish warm local reuse
  from changes that help a fresh worker. The
  [December 8 rollout](docs/evidence/layerfleet-compiler-snapshot-20261203.md#relay-scoped-install-rollout-december-8)
  is historical context only.
  [Relay #4281](https://github.com/relayphone/relay/pull/4281) merged as
  `97a4d395` with 50 passing checks. The
  [owned baseline](docs/evidence/layerfleet-compiler-snapshot-20261203.md#relay-release-compilation-and-cocoapods-december-19)
  passed 115 tests in 2,891 s including 468 s in CocoaPods and 1,926 s
  in the Release app build. Measure the first and warm candidate gates
  separately and retain worker disconnects in the comparison.
  The first candidate on the updated 12-core owned worker passed the same
  115 tests in 951 s from lease placement through cleanup. Its build
  operation was 739 s with 191 s setup, 180 s CocoaPods and 312 s Release
  compilation. The gate took 67% less time with both the worker update
  and Relay [candidate](https://github.com/relayphone/relay/commit/3a0fb3ba536b837ca529d114a1b69ff5c892b2ce).
  Release hit 1,117 of 1,144 cacheable tasks. Test preparation grew by
  63.371 s with only 6 of 593 hits and 96 Swift cache upload deadlines.
  Separate compiler writes from test artifact packaging and upload.
  Compare plugin on/off for test builds on the same worker while keeping
  Release caching fixed. Require fresh passing tests and no gate regression.
  [Candidate evidence](docs/evidence/layerfleet-compiler-snapshot-20261203.md#relay-candidate-release-compilation-and-cocoapods-december-20).

  December 12 Relay follow-up (LayerCache CLI and gateway owner). Bind local
  cache runs to the checked-out tree, recent ancestry and known origin tip.
  Require dirty runs to be read-only and preserve native compatibility keys.
  [Discovery](internal/project/discovery.go) and [hosted exchange tests](internal/server/auth_local_run_test.go)
  passed with `go test ./internal/project ./internal/access ./internal/cli ./internal/server`
  on the feature branch. Relay's
  production Android and iOS receipt probes reused exact builds across commits.
  [Gateway rollout](https://github.com/layercompute/layercache/commit/485acdede4dd82ef4d7d04422a114cbc0df6bf1f)
  passed all five authenticated status probes and the Relay main clean-write
  and dirty-read checks. Live detached checkouts and 24-hour report timeouts
  need [exchange](internal/server/auth.go) and [query](internal/measurement/postgres.go)
  follow-up. Verify detached commit identity and full-run report boundaries
  before relying on weekly results. Protected main verification is pending.
  December 3 user outcome: shorten the whole command on rented Macs, including
  restore, packing, publication, retries and fresh fallback. The
  [November 28 Relay comparison](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/docs/layercache-plan.md#L119-L137)
  observed 803.0 s with a 6.26 GB whole archive versus 474.8 s with caching
  disabled. Restore and blocking pack accounted for 344.2 s. The
  [current reader](https://github.com/layercompute/layerfleet/blob/eb137ee54491e627388430f097b6668c65c995ea/packages/worker/src/DerivedDataLayerCache.ts#L232-L324)
  already uses verified, resumable parallel byte ranges. See the
  [performance investigation](docs/research/layercache-end-to-end-performance-20261203.md)
  for timing boundaries, source findings and the qualification matrix.
  First qualify no-restore/no-save and restore-only controls on fresh rented
  workers. Join existing telemetry through the whole command and test the
  integrated single-Xcode-invocation compiler snapshot with fresh DerivedData
  before adding a plan seed. The first benchmark fixes Relay source `798768a`
  and runs an integrated producer, fresh control and receipt-based consumer on
  Xcode Cloud. Measure command and worker wall time, queue, Xcode, snapshot
  transfer/verification/publication and output identity. A source-bundle base
  rotation changed the worker's synthetic commit on the same Git tree and made
  the initial reader fall back to a clean build. Qualify reproducible receipt
  replay across that rotation, with the original immutable checkout and scoped
  authorization. Keep recommendations in shadow mode until the measured cohorts
  support each decision. Keep native local hits and required retained test
  handoffs on their qualified paths.
  The [integrated benchmark](docs/evidence/layerfleet-compiler-snapshot-20261203.md)
  verified 4,230 action hits and matching JavaScript outputs after pinning the
  source bundle. Xcode saved 26.452 s. The complete worker took 595.870 s versus
  453.330 s on the clean control, with 158.461 s more setup time. Producer upload
  took 148.077 s and accounted for 84% of publication. First make exact receipt
  replay reproducible and distinguish setup time from prefetch contention.
  Existing PostHog fields and the benchmark query are documented.
  Follow-up: carry repository, authored revision, tree and source fingerprint
  in LayerFleet build receipts. Use the producer's verified source-bundle base
  when the reader declares the same inputs. Surface the compiler snapshot
  fingerprint, exact-read outcome and reasons in the CLI and PostHog. Add setup,
  prefetch, activation and successful multipart timings. Use the
  [reuse policy and qualification plan](docs/research/layercache-end-to-end-performance-20261203.md#exact-receipts-and-ancestor-candidates)
  for ancestor candidates, conservative automatic admission and rollout checks.
  LayerFleet source `5d70631` passed typecheck, lint, builds and 840 tests. A
  [hosted receipt replay](docs/evidence/layerfleet-compiler-snapshot-20261203.md#rotation-fix-qualification)
  used the candidate CLI against the original immutable compiler snapshot on
  a fresh worker, with 4,230 hits and matching JavaScript outputs. The worker
  and PostHog field changes are source-qualified. Deploy them and run repeated
  fresh, prefetch-on and prefetch-off builds before enforcing a cache policy.
  [LayerFleet #138](https://github.com/layercompute/layerfleet/pull/138) merged
  and the [main release](https://github.com/layercompute/layerfleet/actions/runs/47223412193/job/144671484189)
  deployed and verified both bundles. The Relay setup trace found a 129 s CocoaPods attempt that failed
  fetching a podspec over HTTP/2, plus a 30 s retry wait. Capture the second
  attempt, bootstrap and input hashing through merged
  [Relay #2439](https://github.com/relayphone/relay/pull/2439). The
  [production setup comparison](docs/evidence/layerfleet-compiler-snapshot-20261203.md#production-setup-measurements)
  verified both PostHog rows. Limiting CocoaPods CDN concurrency to eight cut
  CocoaPods time from 112 s to 108 s in one pair. Both CLI builds took about
  459 s. Keep the default and isolate the expensive native setup work next.
  The [production canary](docs/evidence/layerfleet-compiler-snapshot-20261203.md#production-replay-and-publication-canary)
  matched the producer's checkout and JavaScript outputs. PostHog recorded
  4,230 actions served from cache, zero post-setup prefetch wait and a new
  32-part upload totaling 1.05 GB with no retries. Publication held the build
  open for 172.933 s. The separate pnpm archive hit cost 78.734 s. Measure
  fresh builds with and without that archive, and qualify compiler reads with
  publication disabled before changing defaults.
  The [compiler read comparison](docs/evidence/layerfleet-compiler-snapshot-20261203.md#production-compiler-read-comparison)
  measured both exact read modes in production. Prefetch cut the post-setup
  snapshot phase by 27.269 s. CocoaPods varied by 76 s across the two reads,
  so repeat matched controls before promoting either read mode. Three
  [dependency-archive comparison](docs/evidence/layerfleet-compiler-snapshot-20261203.md#production-cocoapods-and-dependency-archive-comparison)
  pairs saved 20.21 s, 24.16 s and 36.79 s by installing the pinned packages
  directly on fresh workers. The four-thread CocoaPods trial saved 4.91 s
  overall. Use
  the [PostHog dashboard](https://us.posthog.com/project/771702/dashboard/2453260)
  to track these phases and coverage. [LayerFleet #143](https://github.com/layercompute/layerfleet/pull/143)
  carries managed DerivedData shadow history through the reader grant.
  [LayerFleet #145](https://github.com/layercompute/layerfleet/pull/145)
  deployed a bounded opt-in multipart publication mode. The
  [production pair](docs/evidence/layerfleet-compiler-snapshot-20261203.md#production-multipart-upload-comparison)
  saved 3.090 s on upload and used 63 requests instead of 32. Keep the
  standard mode and measure connection and R2 acknowledgement separately.
  [LayerFleet #146](https://github.com/layercompute/layerfleet/pull/146)
  deployed the dependency-archive bypass per iOS build. The fresh Relay
  canary reported zero archive restore time and matched both JavaScript
  digests. A CocoaPods CDN timeout and retry raised setup to 379.826 s.
  [Relay #2451](https://github.com/relayphone/relay/pull/2451) enabled the
  bypass in the native gate on Relay main at `21d46f7`. Its
  [exact-head check](https://github.com/relayphone/relay/actions/runs/47236939267/job/144718387354)
  retained the xcresult and passed all 100 reported tests with zero archive
  restore time. Build `bmx8922bo0c5dce` queued for 339.102 s, fetched source
  for 124.291 s and spent 268.179 s in setup. Include queue and source time
  in the next native-gate comparison.
  [LayerFleet #148](https://github.com/layercompute/layerfleet/pull/148)
  deployed separate dependency archive download and unpack metrics.
  The fresh Relay canary `bmx89adb9731c2e` restored 1,717,931,427 bytes.
  PostHog recorded 38.498 s for download and 37.411 s for unpack within a
  76.400 s restore. The [Setup table](https://us.posthog.com/project/771702/insights/M9RhsV8M)
  showed both timings after refresh.
  December 4 follow-up: reduce CocoaPods metadata timeout recovery and
  trace build-lock wait and source checkout on the exact native gate.
  Relay owns setup and required checks. LayerFleet owns worker admission,
  checkout and telemetry. LayerCache owns the cache cost model and evidence.
  Use the retained native proof for `bmx8922bo0c5dce` and the CocoaPods
  timeout trace for `bmx88fzl1f1ead2` as baselines. Preserve the resolved
  dependency graph and native coverage. Record a red/green setup regression,
  the measured cause or instrumentation coverage for each wait, and an
  exact-head production comparison before changing cache defaults.
  The [timeout trial](docs/evidence/layerfleet-compiler-snapshot-20261203.md#cocoapods-metadata-timeout)
  reproduced the failure on unselected PostHog versions and exercised
  on-demand reads on Core 1.17.0 in Xcode Cloud. The matched builds kept the
  lock graph and JavaScript outputs. The
  [queue and source trace](docs/evidence/layerfleet-compiler-snapshot-20261203.md#native-gate-queue-and-source-checkout)
  ties the 339 s wait to two builds on the same Mac. Relay enabled the
  bounded reservation and on-demand PostHog specs on main at `0df3f81e`.
  LayerFleet shipped source phase telemetry and shared-base preservation
  at `83e3f99`. Its fresh Relay canary `bmx9hkqod7fa324` recorded 8.664 s
  of source checkout and 5.622 s downloading 151,624,310 bytes.
  [Relay #2496](https://github.com/relayphone/relay/pull/2496) ·
  [LayerFleet #155](https://github.com/layercompute/layerfleet/pull/155) ·
  [LayerFleet production publish](https://github.com/layercompute/layerfleet/actions/runs/47425700840)
  Relay reused test products on the build lease and removed the controller
  archive round trip on main at `bbff5e491`. A later main OTA gate tested
  source `51e63a1e` with build `bmxb25w2a464fb2`. The reserved worker
  waited 1 ms for the build lock. CocoaPods Core 1.17.0 used on-demand specs
  and installed in 97 s on its first attempt. All 104 reported tests
  passed. The job retained a valid xcresult and released the lease.
  [Relay #2528](https://github.com/relayphone/relay/pull/2528) ·
  [Relay #2532](https://github.com/relayphone/relay/pull/2532) ·
  [Main OTA gate](https://github.com/relayphone/relay/actions/runs/47583669828/job/145873778919) ·
  [Native proof](https://github.com/relayphone/relay/actions/runs/47583669828/artifacts/15959629548)
  Measure CocoaPods retries, placement and build-lock wait together,
  source checkout phases, and whole-gate latency across routine runs.
  December 6 follow-up: reduce the native gate's setup and app compile time.
  Relay owns setup and required gate coverage. LayerFleet owns worker reuse
  and timing. LayerCache owns cache qualification and the cost comparison.
  Production setup timing is live for Relay simulator test builds. Seven
  joined gates spent 94–100 s in pnpm, 92–100 s in CocoaPods, and 207–214 s
  compiling the Release app. On two fresh Macs, the scoped frozen install
  saved 37 s in pnpm and 36.23 s in the build command. Both builds matched
  the resolved pod graph and JavaScript digests. Qualify the full native
  suite and whole-job tail before adopting the filter in the gate. Include
  install scope in warm setup invalidation. The observed warm handoff across
  source revisions took 268 s for the complete gate, down from 555 s on the
  preceding lease. The same-source repeat across a bundle base change took
  85.71 s versus 481.63 s for the fresh build, with remote cache reads
  disabled. Measure how often ready Macs can reuse the checkout and DerivedData
  without adding placement wait. Profile the CocoaPods installer and Release
  Xcode tasks to choose the next cold-path cache experiment.
  [LayerFleet #163](https://github.com/layercompute/layerfleet/pull/163) ·
  [Native gate and hosted benchmarks](docs/evidence/layerfleet-compiler-snapshot-20261203.md#relay-native-gate-setup-and-app-compilation-december-6)
  December 8 rollout, owned by Relay CI: the scoped frozen install merged in
  [Relay #2811](https://github.com/relayphone/relay/pull/2811) as `36cbcc7b`.
  The exact PR head passed all 109 tests on an owned Mac and matched the
  baseline pod graph and JavaScript digests. The checked-main gate passed the
  same 109 tests on the merge commit and retained the scoped setup evidence.
  PostHog matched the 2 s pnpm install and 49.153 s setup for the main build.
  Continue measuring whole-job tails across comparable worker and placement
  cohorts.
  [Rollout evidence](docs/evidence/layerfleet-compiler-snapshot-20261203.md#relay-scoped-install-rollout-december-8) ·
  [Main gate](https://github.com/relayphone/relay/actions/runs/48041386981)
  Measure R2 range throughput against the worker's measured ceiling and report
  hashing, decompression, materialization and peak disk separately. If whole
  archives still pay for themselves, test independently compressed chunks and
  versioned manifests under existing project authority. Fetch required groups
  first, upload missing sealed chunks and publish the generation atomically.
  Qualify shared-reference cleanup, corruption, interruption, missing chunks,
  rollback and volume detach. Gate any lazy filesystem on access traces and
  measured blocked I/O. Keep writable Xcode databases native.
  Acceptance: equivalent unchanged and one-edit products and checks, improved
  paired median whole-command time with no p95 regression in the qualified
  runner cohort, and a separate producer and lease cost report. The historical
  pair had competing leases. Repeated matched production qualification remains
  open.

- [x] **Qualify the first hosted native Gradle producer and full reader.**
  Owner: Phone CI, with LayerCache protocol/client support. [Phone #317](https://github.com/ziahamza/phone-app/pull/317)
  merged as `0fd189000d1166a91ca39a2a94f3de6e1e2c8cc9`; main Check is green.
  The [hosted qualification](docs/evidence/gradle-android-hosted-20261016.md)
  records the exact-source trusted main writer and independent read-only full
  reader, matching profile and 297 matching restored task paths/native keys.
  App filesystem task caching is disabled. APK inspection, Kotlin tests and
  all eight fresh Contacts emulator steps pass, with no measured OOM events.
  The narrow main writer includes no C++/JNI/signing/APK tasks, including its
  separate Kotlin test graph. PR/manual/`workflow_run` builds remain readers.
  This completes the first hosted correctness gate, not economic acceptance.

- [ ] **Measure net benefit of hosted Gradle adoption.**
  Owner: Phone CI/release owner. The final warm reader restores 297 matching
  native tasks in a 644s complete two-vCPU compile job, versus the earlier 864s
  warm baseline. Both have 94/94 compiler hits. Another warm consumer takes
  834s and a normal PR restores 296 tasks. Source, VM and network differences
  prevent causal or monthly savings claims. Warm publisher jobs cost 309s and
  316s separately; the first cold publisher costs 797s. Complete workflow latency
  includes queue time and has not shown the same stage improvement. Retain
  fresh APK inspection, Kotlin tests and device assertions. Signed/ARM and
  observed PUT/GET byte costs remain separate acceptance targets.

- [x] **Land retained private storage and the direct action.**
  Owner: LayerCache storage/protocol/qualification.
  Required retrieval plus verification of a reported 124,078,900-byte artifact
  takes 229s in the first reader and 87s in the warm reader. These are step
  durations, not pure transfer bandwidth. [#53](https://github.com/ziahamza/layercache/pull/53)
  merged at `b0d39011fa703944b4f7cd9c7936f067db1347ed` after all fourteen PR
  checks, independent Standards/Spec review and external review passed.
  Immutable action source `29489e8e9b132df4cf2f9625ea49cb7c3150e858` has the
  same tree. The [contract](docs/retained-artifacts.md) and
  [source evidence](docs/evidence/retained-source-20261017.json) cover reserved
  admission, fixed TTL, immutable receipts, deletion fencing, durable commit,
  lost-acknowledgement reconciliation and full-file integrity. PostgreSQL/S3
  race tests and signed OIDC eligibility fixtures remain distinct from the
  locally authorized large-file fixture. The direct action streams one opaque
  file and records consumed bytes and overlapping phase timings. Full main
  CI, PostgreSQL and local-to-CI workflows pass at the merged source. This
  implementation does not establish issue #34's historical miss cause.

- [x] **Qualify the retained service deployment.**
  Owner: LayerCache operations. The [gateway receipt](docs/evidence/retained-gateway-20261017.json)
  records a fresh full cold backup, 191 isolated checks over five phases and
  exact legacy bytes through upgrade/restart/rollback/forward. Retained 4 KiB
  and 124,078,900-byte files pass after candidate restart and forward. The
  old-binary rollback begins with zero reservations or staging uploads and
  preserves published receipts and claims. Forward upgrade restores full reads.
  Live HTTPS publication and full-file reads pass before and
  after a gateway-only restart. Only the gateway image pin and Phone feature
  flag change; quotas, physical reserve, signing authority, other projects and
  the beta.5 CLI installation remain unchanged. The [interface](docs/retained-artifacts.md)
  records the exact source/action/image pins. A live 25-second fixed-TTL canary
  rejects read-only publication, foreign-run/other-job access and over-quota
  admission, then expires and releases its claim, pin and reservation. These
  operator-minted capabilities qualify service behavior, not real GitHub OIDC
  or application adoption.

  **GitHub artifacts remain the required-transfer path.** Fresh actual Phone
  workflow OIDC and required-consumer acceptance remain outstanding. Phone owns
  those workflow changes and dispatches, including a consumer-only rerun within
  the retained deadline.
  Optional exact-input APK reuse is independently evictable and rebuilds on a
  miss.

- [ ] **Make local Gradle results available to authorized private CI.**
  Owner: LayerCache. The direct hosted native path is now qualified; automatic
  Local-to-Personal/Team forwarding remains outstanding. Reuse Gradle's native
  keys/archives and the existing bounded artifact store, durable upload queue
  and remote confirmation patterns. Preserve complete selected-model context,
  Personal ownership, Team membership and read-only consumers. A Local admission
  or successful duplicate PUT alone does not prove the exact requested remote
  archive or retained handoff. Qualify read-through, durable publication,
  canonical-winner confirmation, restart repair, revocation, incompatible
  profiles, failed tasks, outages, cancellation, duplicates and quota pressure.
  Report actual native outcomes, bytes and full command/job time. Public Gradle
  publication remains disabled; this task does not supply retained artifacts.

  Protocol source is qualified at `3b9ded989140abadedb476cfc29fc100163c9597`;
  [native](docs/evidence/gradle-native-private-20261015.json),
  [Personal](docs/evidence/gradle-personal-policy-20261015.json) and
  [PostgreSQL/S3 integrity](docs/evidence/gradle-cloud-upload-integrity-20261015.json)
  controls remain separate from the [local Android pair](docs/evidence/gradle-android-private-20261016.json)
  and hosted application proof. The [immutable beta.5 release](https://github.com/ziahamza/layercache/releases/tag/v0.1.0-beta.5),
  [published installation](docs/evidence/beta5-installed-20261016.json) and
  [existing gateway/five-daemon rollout](docs/evidence/gateway-beta5-rollout-20261016.json)
  are complete at reviewed source `53ec27443a406a508b7e8faeab3f46292e0ba07b`.
  Existing `workflow_run` jobs remain readers. The [conditional producer-policy
  alternative](docs/research/trusted-ci-producer-20261016.md) is not required for
  the landed actual main-push writer. Phone retains workflow/release routing;
  remote Mac dependency hooks and full signed-release publication remain separate.

- [x] **Publish reusable CI optimization lessons.**
  Owner: LayerCache documentation. [#46](https://github.com/ziahamza/layercache/pull/46)
  merged as `a1d944efc22f34fd9b291f9ab92cc0272f98d9f7` after all fourteen
  hosted PR jobs, the external review and independent Standards/Spec reviews
  passed. The eight [public recipes](docs/ci-optimization/README.md) cover
  workflow selection, task reuse, native builds, handoffs, trusted release
  validation, inference, storage and measurement. Examples omit application
  names, private repository/run links, source identities, hosts and credentials.
  Measured examples retain their coverage and timing limits. The upstream
  recipe includes native GitHub parallel steps with dependency joins, bounded
  workers and parser/runner compatibility.
  Full main [CI](https://github.com/ziahamza/layercache/actions/runs/38822434257),
  [PostgreSQL](https://github.com/ziahamza/layercache/actions/runs/38822434141)
  and [local-to-CI](https://github.com/ziahamza/layercache/actions/runs/38822434236)
  validation passed all fourteen jobs at that merged source.

- [x] **Make CI optimization tips discoverable and usable by agents.**
  Owner: LayerCache documentation. Saved the requested
  [superseded-run and draft tip](https://x.com/JinjingLiang/status/2111211135542362334)
  with primary-source checks, an agent discovery pointer and an ordered
  [playbook](docs/ci-optimization/agent-playbook.md), checked on 2026-10-17.
  Guidance covers stable concurrency groups, draft transitions and required-check
  semantics, plus focused edit loops, honest failure logs, compression and
  retained-input reruns. Local lint, 81 relative links/anchors and the combined
  workflow fragments pass; independent Standards/Spec review checks the guidance.
  [Reviewed recipe source](https://github.com/ziahamza/layercache/commit/07bd184ddd75153fb2a06a42b301fb0ac6207fd4)
  passes all fourteen hosted jobs across [CI](https://github.com/ziahamza/layercache/actions/runs/39037344552),
  [PostgreSQL](https://github.com/ziahamza/layercache/actions/runs/39037344535)
  and [local-to-CI](https://github.com/ziahamza/layercache/actions/runs/39037344532).
  Independent Standards/Spec reviews have zero findings at that source.
  The [documentation PR](https://github.com/ziahamza/layercache/pull/55) records
  the subsequent evidence-only update separately from qualified recipes.
  Application workflows and service adoption remain owned by their separate
  tasks.

- [x] **Publish the audited mobile CI case study.**
  Owner: LayerCache documentation. Added the reviewed
  [guide](docs/ci-optimization/case-study/ci-cd-optimization-guide.md) and its
  [six anonymized measurements](docs/ci-optimization/case-study/case-study-measurements.json)
  together, linked from the recipe index, agent playbook and measurement guide.
  Preserve private-source boundaries, distinct reuse identities, observed
  versus causal savings, publisher cost and the required GitHub artifact path.
  [Reviewed content source](https://github.com/ziahamza/layercache/commit/c976ee37d8a6f7c37b9c668abdb8ed4b9e8bf8bc)
  corrects producing-run UTC dates, distinguishes different compression payloads
  and reconciles the older accepted-QA reuse row. The
  [source-bound measurement record](https://github.com/ziahamza/layercache/blob/c976ee37d8a6f7c37b9c668abdb8ed4b9e8bf8bc/docs/ci-optimization/case-study/case-study-measurements.json)
  retains each case's limits. Primary-source and private-evidence review,
  public-pattern checks, all six arithmetic cases, 83 local links/anchors,
  example actionlint and local lint pass. Independent Standards/Spec reviews
  have zero findings at that source. Hosted checks and landing belong to the
  publication PR; these are documentation checks, not new application benchmarks.
  No application workflow, service or diagnostic dispatch is part of publication.

- [x] **Apply the confirmed case-study provenance correction.**
  Owner: LayerCache documentation. The
  [corrected source](https://github.com/ziahamza/layercache/commit/522984f87a866e733cd511f42414f518319fc6c4)
  and [schema 2 record](https://github.com/ziahamza/layercache/blob/522984f87a866e733cd511f42414f518319fc6c4/docs/ci-optimization/case-study/case-study-measurements.json)
  supersede the initial digest comparison and metric names. ZIP size differences
  are non-controlled; producing-run UTC intervals, changed browser coverage and
  zero fresh assertions in accepted iOS QA reuse are explicit. Percentage
  arithmetic, six UTC intervals, 41 local links/anchors, privacy scans and local
  lint pass; independent Standards/Spec reviews check the correction. Hosted
  checks and landing remain in the documentation PR. GitHub artifacts remain
  required; no application benchmark, workflow/service change or diagnostic
  dispatch is part of this correction.

- [ ] **Complete representative native step-overlap qualification.**
  Owner: application CI owners. The first hosted two-vCPU execution overlaps
  both complete tooling command families and joins them before workspace tasks.
  Its [anonymous observation](docs/ci-optimization/measurement.md#observed-examples-and-their-limits)
  records a 56-second group versus 85 seconds in an earlier sequential stage.
  Retain the actual producing source and run evidence in the consumer repository.
  Collect paired same-resource samples with equivalent toolchains and cache
  warmth, including failure/cancellation behavior and complete job allocation,
  before claiming a controlled whole-job or cost improvement. Broader setup,
  cache and provider work remains prioritized by whole-job savings.

- [ ] **Keep LayerCache's own CI fast and exercise its OSS cache path.**
  Owner: LayerCache. Use standard GitHub-hosted runners for this public OSS
  repository. Keep main, manual qualification and relevant code-change gates
  complete. Reduce unrelated work for conservatively classified prose-only PRs
  without losing required check names; comparison failures and unknown files
  run full checks. Reuse native Go compilation and dependency outputs while
  keeping tests and race checks fresh. Preserve isolated cold protocol and
  performance fixtures. Qualify bounded, account-free standalone dogfooding
  through existing native clients before claiming local-to-CI reuse or adopting
  an extra transport whose setup/transfer costs erase the saving.
  Compare actual allocated job spans and full command time. The prior docs-only
  #42 PR used 40m54s across its selected workflows and main used 36m52s, without
  queue time or billing multipliers. Record cold/warm controls and hosted checks
  before marking the delivered slice complete.
  Source: [#43](https://github.com/ziahamza/layercache/pull/43) landed the
  conservative prose lane and native Go compilation reuse, with all 18 checks
  green and independent Standards/Spec reviews. The prose-only
  [#44](https://github.com/ziahamza/layercache/pull/44) measurement preserved all
  13 required contexts and reduced selected workflow allocation from 40m54s to
  2m15s (94.5%); its active execution span was 27s versus 5m21s. Exact source
  and runs are recorded in [self-CI evidence](docs/self-ci.md). The subsequent
  full main run verified an arm64 compiler-cache hit with fresh tests (109s
  versus the preceding 225s miss); x64 and macOS correctly missed changed
  runner-image profiles. Broader hit-rate and whole-job economics remain
  measurement work; standalone LayerCache transport adoption stays unqualified.
  The [opt-in Go archive qualification](qa/go-dogfood/README.md) now uses the
  existing stock Actions v1 client and account-free standalone daemon. On
  Linux amd64 / Go 1.25.13 it reduced a stdlib-only package's cold compile plus
  fresh tests from 4.623s to 0.755s including a 13,076,823-byte loopback restore.
  Source, native compiler-profile, signed-profile, repeated fresh failure and
  forced-cleanup controls passed; [the receipts](docs/evidence/go-dogfood-20261015.json)
  pin exact source `32e3446` and driver/binary digests. Publication, startup and
  bootstrap make first use slower. This is qualification, not routine CI
  adoption, module download, Phone or live local-to-cloud savings. Measure real
  network/setup cost before enrolling another transport.

- [ ] **Keep standalone OSS independent from managed cloud enrollment.**
  Owner: LayerCache product and control plane. October 23 product decision:
  users' own internal storage, removable SSDs and explicitly configured
  self-hosted SSH cache endpoints remain free, account-free OSS, with no online
  entitlement check for those capabilities. One private remote per configuration
  is the current implementation limit, not a paid host-count restriction.
  Future manual routing must stay OSS; automatic managed enrollment/coordination
  and LayerCache-hosted storage retain their cloud-service gates. Signup and
  scoped tokens authorize the managed service's collaboration and capacity;
  they do not prohibit self-hosted collaboration. Accounts can bring their own
  hosts, choose hosted storage, or both. Acceptance: consistent product docs,
  account-free internal+SSD+one-peer qualification in M1-M3 of the
  [design](docs/personal-storage-design.md#milestones-and-acceptance), and refusal
  to turn an unavailable cloud login into a requirement for local native builds.
  Documentation is updated; runtime routing, enrollment and device acceptance
  remain open.
  Preserve Personal/Team/Public visibility and complete native input context.
  Document the boundary now; qualify account enrollment, host registration,
  project authorization, token revocation and storage routing before claiming a
  deployed managed service. Existing private-cache fixtures are not that rollout.

- [ ] **Qualify required file handoffs independently of evictable caches.**
  Owner: Phone workflow/held-stack owners, coordinated with LayerCache.
  LayerCache owns the separate [retained service contract](docs/retained-artifacts.md)
  and service evidence in P0 above. This application acceptance keeps GitHub
  artifacts as the required provider until fresh actual workflow OIDC and the
  required consumer qualify against the deployed immutable pins.
  [Phone #299](https://github.com/ziahamza/phone-app/pull/299) repairs exact
  retained web/APK handoffs and qualifies hosted producer/consumer use;
  [Phone #305](https://github.com/ziahamza/phone-app/pull/305#issuecomment-6178375570)
  qualifies the production signed-IPA handoff through Linux inspection and ASC;
  [Phone #273](https://github.com/ziahamza/phone-app/pull/273) remains the
  historical held-stack reference. Prove an exact producer-to-consumer
  transfer and consumer-only rerun with source/run/attempt/job/digest checks.
  Required publication fails visibly. The separate fourteen-day release-package
  policy does not establish this handoff. Preserve the held stack's unrelated
  acceptance requirements.

- [x] **Roll out shared cloud rejection of failed input streams.**
  Owner: LayerCache storage and gateway rollout. The October 15 native Gradle
  qualification exposed a shared S3 SDK edge case. A failed `io.Reader` ending
  in `io.ErrUnexpectedEOF` could publish a partial artifact under an Nx or Turbo
  key. Source `3d5e2df8aa9530dc1b80aaa1f87ea77233f3f2bd` guards the shared staging
  boundary with wrapped, retained input failures and a final publication fence.
  [Evidence](docs/evidence/cloud-stream-integrity-20261015.json) covers actual
  PostgreSQL and the production SDK, including failure after an observed part
  upload, zero remaining metadata/objects/parts with a working endpoint, valid
  complete multipart bytes/digests and unchanged quota refusal. Preserve the
  global error sanitizer. This does not explain the separate historical Actions
  lookup miss or qualify cleanup during an object-endpoint outage. The fix is
  included in the immutable beta.5 release, verified installed binaries and the
  [qualified existing gateway upgrade](docs/evidence/gateway-beta5-rollout-20261016.json).
  Only the gateway image pin changed; configuration, authority and storage bounds
  were preserved. Malformed-stream regressions ran against disposable backends.

- [ ] **Explain acknowledged Actions uploads that miss before consumption.**
  Owner: LayerCache; investigation in progress. Migrated from
  [issue #34](https://github.com/ziahamza/layercache/issues/34).
  The reported 124,108,800-byte acknowledgement followed by GET lookup HTTP 204
  is unexplained; 204 denotes a miss. Establish an isolated PostgreSQL/S3
  upload/finalize/lookup/restore loop at deployed `16868d9` and current source.
  Verify exact lookup/profile/ref identity and full bytes, including concurrent
  maintenance. Distinguish eviction, expiry, integrity rejection, scope mismatch
  and interrupted commit with bounded evidence. Add meaningful regression
  coverage for any proven bug and document acknowledgement/read-back guarantees.
  Qualify a separate gateway rollout if a service fix is needed.

  Evidence on 2026-10-14: [#36](https://github.com/ziahamza/layercache/pull/36)
  merged reviewed source `276400c70b1fe4d0a65f069f73b877ba674200eb` at
  `fc98937922f69daad788a89cc132845ff4c0c79e`. It adds the
  [acknowledgement/miss contract](docs/actions-cache-contract.md) and a real
  PostgreSQL 16/production S3 SDK loop with a disposable HTTP S3 fixture.
  Deployed `16868d9` and current source both restore a varied 124,108,800-byte
  payload with complete size/SHA-256 verification after commit acknowledgement.
  Controlled quota, expiry, deletion, integrity, scope, failed-copy and lost
  response cases distinguish expected behavior; pin, healthy-fallback and
  concurrent-maintenance/read-lease controls pass. The bounded miss header
  reports only this lookup's observations, not a durable removal history.
  The historical cause remains unproven; no backend bug was reproduced.
  Next: obtain exact request identity and authoritative removal/commit evidence
  for the reported incident. The [existing gateway rollout](docs/evidence/gateway-beta5-rollout-20261016.json)
  is complete without establishing that historical cause.

- [ ] **Measure representative Phone reuse and whole-job allocation after landing.**
  Owner: LayerCache with the Phone CI owner. Phone #298 is merged and its
  source, private publication, fresh consumers, failure/input controls and native
  gates are qualified. Collect representative subsequent PR/main jobs with
  source/profile, exact task hits/misses, direct Team versus runner snapshot
  attribution, setup/transfer/tooling time and allocated runner spans. Current
  8m28s/7m13s unit observations are not a controlled baseline or monthly saving.
  Separate vendor queue/execution from Actions allocation and use actual billing
  evidence before publishing a monthly-dollar comparison.

  The first post-merge main observation at `716c8442`,
  [Check 38718878987](https://github.com/ziahamza/phone-app/actions/runs/38718878987),
  passes all selected gates. Its unit job takes 6m15s, including a 2m02.667s
  Turbo stage with 20 of 27 tasks cached. A prior runner snapshot restores;
  the direct Team report has zero hits among seven eligible tasks. Keep those
  native hits separate from the earlier directly attributed Team qualification.

- [x] **Reuse trusted exact-commit Check results in manual release preparation.**
  Owner: Phone CI/release owner. [Phone #310](https://github.com/ziahamza/phone-app/pull/310)
  merged as `9f38e36db94d1161e5cfd561293cc0a1ba214ca8`.
  [Main Check 38727776394](https://github.com/ziahamza/phone-app/actions/runs/38727776394)
  and the exact-source [signed canary 38730000568](https://github.com/ziahamza/phone-app/actions/runs/38730000568)
  pass. Preparation takes 3m16s versus 28m18s in prior signed run 38629591949;
  a two-second trusted proof lookup removes the 23m18s repeated-validation block.
  RunCloud's signed controller takes 10m17s and Linux IPA inspection 37s.
  All allocated Actions jobs use Ubicloud two-core runners, with zero GitHub Mac
  jobs. The separate matching native-QA reuse run takes 2m12s versus 19m46s fresh.
  Preserve latest-run/current-attempt checks, exact source/context binding,
  fresh fallback and explicit fresh validation. Signing, package inspection,
  publication and live-provider gates remain required. The canary is build-only:
  it skips TestFlight upload and deployed smoke, whose qualification remains
  separate. Provider/cache variation prevents attributing other stage changes
  or comparing whole workflow totals to the earlier full publishing run.

- [ ] **Reduce repeated Phone setup and deterministic tooling checks.**
  Owner: Phone CI owner. The same sample has 4m07s median outside Turbo.
  Break down dependencies, tooling contracts and resources before caching them.
  Reuse complete deterministic contracts and qualified runner/toolchain images;
  validate misses when their inputs change. Compare whole-job time, including
  transfer and setup, rather than presenting task time as total CI savings.

  The 2026-10-15 installed Phone profile confirms 28/28 results in Team Cache.
  The first warm replay restores 25 results from Local in 13.714s. Its three
  analysis misses come from generated native evidence entering broad root
  lint/format/Fallow inputs. On the same `b7279389` source, after generated
  outputs stabilize, the second replay restores all 28 from Local with zero
  executions in an 807ms native stage and confirms 28/28 Team results.
  [Phone #309](https://github.com/ziahamza/phone-app/pull/309) then fixes those
  three inputs at reviewed source `913e03fe`, merged as `716c8442`. It excludes
  only the declared generated output directory. Real Turbo controls preserve
  hashes across generated evidence changes and invalidate for genuine source
  and configuration edits; all 28 local tasks and
  [hosted Check](https://github.com/ziahamza/phone-app/actions/runs/38717692698) pass.
  The package-input fix changes no native or workflow source. Qualify Git-base
  changes separately for cached local Git-dependent analysis; required CI Fallow
  still executes fresh. Setup, tooling contracts and image work remain open.


## P1: LLM and native outputs across machines

- [ ] **Complete native usage and tenant cost metering for the dashboard.**
  Owner: LayerCache measurements and cloud accounting. Extend existing native
  reporting interfaces for Gradle, Nx, Bazel, Xcode and Expo instead of inferring
  task hits from transport requests. Keep native task/compiler/archive results
  distinct and report source, complete bytes and timing coverage. Reuse native
  engine metrics for separate stores, with scoped capacity and maintenance.
  Add persistent byte-hours, request/transfer meters, provider cost imports and
  an explicit shared-overhead policy before reconciling tenant invoices.
  Reuse established telemetry and provider exports rather than a second event
  pipeline. Cover restart, gaps, deduplication, period boundaries and currency
  precision; distinguish estimates, recorded charges and provider reconciliation.
  Historical charts need actual time-series evidence. Current operator cost
  ledgers and project allocations do not complete this work.

- [ ] **Make Android compiler reuse portable across Workspaces.**
  Owner: LayerCache native integration, coordinated with the application CI owner.
  The [real Android pair](docs/evidence/gradle-android-private-20261016.json)
  restored 318 Gradle tasks, but its separately copied warm ccache seed restored
  zero of 94 cacheable compiler calls. Each build also declined 206 PCH calls;
  five link calls account for the remaining uncacheable calls. The
  [primary-source investigation](docs/research/android-compiler-cache-20261016.md)
  identifies differing Debug CWD and external Gradle-home include paths as
  testable causes. First prove a same-root hit and cross-root input difference
  with one actual non-PCH translation unit. Qualify explicit debug path mapping
  or stable logical roots against uncached consumer outputs and dependency paths.
  Test PCH changes, transitive headers, macros and time separately before changing
  engines or transport. Preserve native hashing and complete declared context;
  do not suppress path/macro/header inputs to manufacture hits. Repeat the whole
  Android pair only after the small compiler qualification passes. Keep task,
  compiler, transfer, full-job and billing measures separate.

- [ ] **Qualify dependency reuse on RunCloud through supported provider hooks.**
  Owner: LayerCache cache integration, coordinated with the Phone CI owner.
  Prior signed worker 38629591949 spent 2m13s in pnpm and 6m25s in CocoaPods,
  totaling 8m38s. Its provider log reports dependency storage disabled by operator
  policy. [Phone #310](https://github.com/ziahamza/phone-app/pull/310) records the
  evidence and [published API boundaries](https://docs.run.cloud/ios/build-with-xcode#intentional-differences).
  The published [Xcode SDK](https://docs.run.cloud/sdk/latest#xcodebuildsclient)
  and [CLI](https://docs.run.cloud/cli/latest#xcode-builds) expose no dependency
  cache toggle or restore/save hook. Native-shell rebundling is a separate
  simulator Release path, not a signed-device dependency cache. The prior
  timings are an opportunity, not current or avoidable work. First establish a
  supported dependency-cache setting or restore/save
  hooks on the remote Mac. Do not recreate the removed worker bypass.
  Capture current per-phase timings and provider cache-hit/miss evidence before
  comparing a paired cold/warm build. A LayerCache integration must preserve
  private project authority, complete toolchain/lockfile context, bounded bytes,
  exact restored data, failure/input controls and fresh native/runtime checks.
  Include restore/save transfer and allocated controller time in the result.
  Phone-native Gradle qualification can proceed independently of this gate.

- [ ] **Deliver exact LLM response replay through existing model interfaces.**
  Owner: LayerCache; first slice merged, application adoption pending.
  First target: the AI SDK model
  seam used by Callstack/TesterArmy e2e. Reuse its model interface and LayerCache's
  bounded private artifact storage. Identity includes provider configuration,
  model revision, complete messages/tools/tool results, sampling/options,
  multimodal bytes, execution context, recording generation and sample slot.
  Absolute expiry never renews on a hit. Prove cold capture, zero-call replay,
  a fresh private consumer, changed-input misses, failures/cancellation,
  per-result/storage bounds, and explicit fresh bypass using actual OSS client
  calls and a deterministic provider fixture. Preserve historical usage without
  crediting it as newly billed inference. Never infer model determinism from a
  seed or temperature setting. Streaming and external mutable inputs require
  separately qualified support.

  Evidence on 2026-10-14: [#37](https://github.com/ziahamza/layercache/pull/37)
  merged reviewed head `7df375d9a1b40394496b51038a55a4ea0b77cbac` at
  `453c09487a2268700821417e830d2fb1e3296526`.
  [Hosted source qualification](https://github.com/ziahamza/layercache/actions/runs/38580949339)
  passed at that reviewed head. Runtime source
  `c2fe2f9d2c990bb9918bb6a69ec7b813f9bfc4be` provides
  [`@layercache/native/llm`](native/LLM.md) through pinned AI SDK 7.0.107.
  Actual `generateText`/`ToolLoopAgent` fixtures prove zero-call replay, live tool
  execution and a separately fresh judge. An authenticated disposable Go
  artifact service proves a concurrent committed winner and an empty consumer.
  Local validation passes 72 tests with the installed service and a packed,
  separately typechecked SDK consumer. Independent Standards and Spec reviews
  completed without remaining findings at that runtime source. Strict pinned
  Ajv 8.17.1 and secure-json-parse 4.1.0 validate visible tool names/JSON and
  synchronous normalized structured schemas; later custom validators,
  tool execution and app assertions remain outside this middleware's success
  contract. First-writer consistency lasts only while retained; strict replay
  fails on eviction/expiry, while read-through may record again after eviction.
  A [direct private gateway checkpoint](docs/evidence/llm-private-gateway-20261014.json)
  at that source also proves plain/structured recording, empty-consumer replay
  and changed-input/slot strict misses with two fixture calls and no paid
  inference, configuration change or deployment. Immutable admission rejects
  degraded/pending/full acknowledgements and preserves possibly accepted or
  queued server bytes. First-writer qualification covers the chosen endpoint;
  a Local daemon may retain its unconfirmed/conflicting copy without establishing
  the canonical Team winner. Frozen samples across machines require the direct
  shared private endpoint until Local-to-Team reconciliation is qualified.
  Streaming replay, provider-hidden observations, durable frozen corpora, paid
  provider/live Phone adoption and Local-to-Team winner reconciliation remain
  pending. Next: coordinate the smallest real planner integration with an
  explicit raw judge. Gateway and CLI release qualification remain separate.

- [ ] **Qualify Phone E2E action replay with fresh runtime assertions.**
  Owner: Phone E2E owner with LayerCache integration. Use upstream e2e and
  agent-device rather than another device driver. Record successful actions,
  execute them on the current app, and validate current assertions. Configure
  the judge explicitly when wrapping a planner; upstream defaults can share the
  same model. A saved plan or LLM result alone is not a current passing test.
  Validate changed UI/context, divergent replay, exact assertions and retained
  failure evidence on an actual device target before adoption.

- [ ] **Add a shared HTTP LLM gateway through an OSS gateway cache seam.**
  Owner: LayerCache. Evaluate pinned LiteLLM core and its custom backend/key
  hooks after the first real-client adapter. Preserve provider-native request
  semantics, full identity, private project isolation, cancellation, bounded
  streams and truthful hit/current-cost reporting. Default gateway key
  allowlists do not establish complete context. Require real HTTP client
  cold/restore/miss/failure qualification. Document supported protocols and
  providers rather than claiming universal compatibility.

- [ ] **Separate frozen eval corpora from fresh model benchmarks.**
  Owner: LayerCache/eval integration. Record independent sample slots and model
  revisions; replay exact recorded outputs for regression comparisons. Fresh
  benchmarks bypass reads and writes. Changed evaluator/judge/data/tool context
  invalidates the applicable result. Qualify promptfoo or other existing eval
  clients through their native provider/cache interfaces. Keep current billing
  distinct from historical token usage and estimated avoided calls. Current
  response storage is evictable; qualify retained corpus storage/manifest policy
  before promising durable frozen replay.

- [ ] **Productize Expo remote build caching through its native provider hook.**
  Owner: LayerCache native integration. The October 20 user request points to
  Expo's [build-cache provider guide](https://docs.expo.dev/guides/cache-builds-remotely/).
  Build on the existing `native/expo.ts` adapter and Expo's
  `resolveBuildCache`/`uploadBuildCache` interface rather than another build
  service. Qualify the supported, pinned Expo SDK/CLI and default fingerprint
  implementation with cold publication and independent fresh-workspace restore
  through Local, Personal and authorized Team caches. Keep Public population
  restricted to trusted publishers. Preserve complete build configuration,
  toolchain, platform and architecture identity, bounded storage, byte integrity,
  read-only consumers and ordinary compilation on misses or unavailable caches.
  Verify current Metro JavaScript after reuse and changed-native-input rebuilds;
  expose attributed outcomes, bytes and complete command timings in the shared
  dashboard before claiming savings. The documented hook serves local
  `npx expo run:android` and iOS Simulator `npx expo run:ios`, not `eas build`
  or physical iOS device builds. Keep embedded build-number behavior explicit.
  Acceptance: released provider setup, install/launch on actual supported targets,
  cross-machine reuse, invalidation, bypass, corruption, cancellation, expiry and
  tenant isolation. General product qualification remains separate from the
  application-owned adoption below; no new build dispatch is requested here.

- [ ] **Qualify shared Debug development clients for Phone.**
  Owner: Phone native owner with LayerCache client support. The existing Expo
  provider is configured, but trusted CI production and fresh local consumption
  need end-to-end proof. Use the app's pinned Expo fingerprint and actual
  Xcode/SDK/architecture or Android toolchain identity. Verify install/launch
  and current Metro JS. Debug clients and bundled Release QA apps have distinct
  identities; physical iOS devices and EAS Build retain their own contracts.

- [ ] **Measure residual iOS work before extending shared LLVM transport.**
  Owner: Phone native owner with LayerCache artifact support. Two retained
  RunCloud samples already hit all 1,725
  cacheable compiler tasks but occupied Macs for 16m44s/18m28s. Time setup,
  packaging, runtime acceptance and receipt misses separately. Qualify released
  graph retention on Phone's exact toolchain/scale before expanded use. Swift
  replay and signed-build cost remain separate evidence targets. The
  [October 19 Linux/Mac research](docs/research/bazel-and-layercache-20261019.md#reduce-mac-work-before-migrating-an-expo-app)
  prioritizes native-shell reuse with current JS/assets over a full build-system
  migration. Qualify a compatible JS-only change and a changed-native control,
  fresh simulator assertions, exact native/toolchain/Hermes/environment identity,
  and source/provenance checks. Separate native-shell, bundled-app and QA-verdict
  identities. Measure native seed amortization, actual Apple worker allocation,
  Linux preparation/repack, transfers and whole-workflow time; a Linux controller
  does not establish reduced Mac use. Keep store release, experimental signing
  and simulator QA qualification separate. Turbo can remain the JS orchestrator;
  consider a bounded Bazel pilot only if residual native action work justifies it.

- [ ] **Qualify compiler-cache lifecycle with Apple-managed Xcode builds.**
  Owner: LayerCache compiler client with the application build owner. On October
  20 the user authorized standalone lifecycle, scoped authentication and joint
  Xcode Cloud acceptance after cache-enabled managed builds still missed their
  compiler actions. Preserve Apple's managed build/test lifecycle. Reuse the
  existing native archive save/restore transport for closed stores, with a
  bounded rootless service mode, explicit readiness and instance-safe shutdown
  acknowledgment only after RPC handlers and SQLite close. Provision separate
  revocable reader and trusted-publisher bootstrap grants bound to one project,
  exact toolchain profile and snapshot namespace. Exchange them for short-lived
  exact-artifact capabilities; an operator-provisioned shared credential does
  not attest to Apple identity or a caller-reported branch. Keep writer secrets
  out of untrusted source execution. Reject local/queued acceptance as hosted
  snapshot publication, and keep required retained handoffs separate. Qualify actual
  worker/toolchain/SDK/target identities, fresh-worker restores and relevant
  changed-input misses, complete graph integrity, readiness, cancellation,
  closure before snapshots and trusted publication. Do not reuse GitHub OIDC
  as an Apple workload identity or introduce a broad publication secret.
  Xcode 27 source replay, managed producer/consumer acceptance and external
  Swift replay have separate gates; the Xcode 26.6 Clang proof does not establish
  later toolchain or language coverage. LayerCache owns its implementation,
  deployment and pins; the application owner owns hook/settings changes and
  bounded Cloud producer/consumer acceptance. Record source, installed binary,
  deployed authorization, restored snapshots and language-specific replay
  separately before marking this complete.

  [PR #76](https://github.com/ziahamza/layercache/pull/76) merged standalone
  readiness/closure, revocable scoped grants and the existing native immutable
  archive client. The actual server/CLI fixture passes 24 synthetic-CAS controls
  locally and in the [hosted macOS job](https://github.com/ziahamza/layercache/actions/runs/39467518289/job/118782677413).
  The strict Xcode 27 gate passed at `fc8b449` in the
  [candidate job](https://github.com/ziahamza/layercache/actions/runs/39467518317/job/118783279071)
  and repeated after merge at `86d2383d` in the
  [post-merge job](https://github.com/ziahamza/layercache/actions/runs/39468895209/job/118788090537).
  Both recorded 10/10 action and 20/20 CAS hits, main-source/PCH replay and a
  changed-source compilation miss producing 43 instead of 42 with correct
  disassembly. This is Clang/Objective-C and PCH proof on the same VM and source
  path with fresh processes, native CAS and DerivedData, not fresh-worker or
  managed Cloud acceptance. Its phase timings establish no application savings.
  Merged source `86d2383d` is live and healthy with scoped reader and
  trusted-publisher grants active. All 13 live gateway controls passed. An
  independent read-only audit checked SQL/R2 metadata and verified SHA256 over
  the complete 4,443-byte archive. Six live revocation controls passed; the
  original grant-file identity and bytes were restored without restart or
  bootstrap rotation. All 132 dashboard checks pass. Beta.6 stays
  tagged at `86d2383d` and unpublished. Beta.7 is published and immutable at
  `104b3fb7`; its installer and application acceptance remain separate gates.
  No managed Xcode Cloud seed is available;
  fresh-worker producer/consumer acceptance, external Swift replay and
  application savings remain unqualified.
  The [native qualification contract](docs/xcode-cache.md#compiler-behavior-and-native-qualification)
  records the bounded inline-leaf grammar and native API proof. Its QA manifest
  fails closed above 64 KiB per child, 256 children per target or 1,024 overall;
  optional root-only counts are deferred and cannot qualify replay.

## P1: complete supported private protocols

- [ ] **Complete Nx Local-to-private reuse and confirmed durable publication.**
  Owner: LayerCache. Migrated from
  [issue #33](https://github.com/ziahamza/layercache/issues/33).
  Beta.4 provides Local and direct private endpoints; the bridge remains absent.
  Reuse native Nx hashing/packing and existing bounded storage, capabilities,
  durable queues and conflict/pin lifecycle. Read through and publish only to an
  explicitly configured Personal/Team destination, preserving project/profile
  identity. Recover after outages/restarts, release verified permanent-conflict
  pins, and distinguish uploads from already-present winners. Confirm exact
  requested native hashes at the destination before reporting CI availability.
  Extend the compiled-client fixture through an empty consumer with zero task
  executions and exact outputs/logs, changed-input/profile misses, failed-test
  reruns, interruption, quota pressure, owner/Team revocation and authorized CI.
  Report transfer overhead and direct attribution. Nx's separate filesystem
  cache remains outside LayerCache's byte budget until its lifecycle is bounded.
  Public Nx stays disabled until separately qualified.

- [ ] **Support native Bazel caching through an isolated OSS engine.**
  Owner: LayerCache. User outcome: share native Bazel build/test results across
  local machines and authorized CI without duplicating Bazel's build graph or
  requiring non-Bazel applications to migrate. The October 19 user decision
  advances this integration into P1; required retained handoffs remain P0.
  First source slice: an opt-in native HTTP endpoint backed by a dedicated
  pinned `bazel-remote` executable. Bind its project and compatibility explicitly,
  preserve current membership and server-enforced read-only authority, and reject
  Public access. Use a separate bounded engine volume; LayerCache's artifact
  quota does not cap sidecar bytes. Instance labels alone do not isolate CAS.
  See the [Bazel comparison](docs/research/bazel-and-layercache-20261019.md).
  Acceptance: real native producer and independent empty read-only consumer,
  exact outputs, changed-input/profile misses, failed-test reruns, revoked and
  foreign-project denial, incomplete-CAS fallback, quota/eviction and restart
  behavior. Record whole-command time and allocated storage including setup and
  transfers. Distinguish source qualification from installation, deployment and
  application adoption. Local forwarding, gRPC, remote execution and trusted
  Public publication need separate qualification. Follow the
  [OSS plan](docs/oss-integration-plan.md).
  [Source qualification](docs/evidence/bazel-native-private-20261019.json) passes
  ten real Bazel 9.3.0 commands at `d3f9bda`, including empty/restart readers,
  source/tool/environment misses, repeated failing tests and incomplete CAS.
  A 1 GiB logical engine accepts 1,050 MiB of unique CAS writes under eviction;
  read-only rebuild remains correct. This does not reach the 2 GiB hard fence
  or establish an application speedup. The source passes the Go suite, focused
  race tests, vet and independent Standards/Spec reviews. [PR #60](https://github.com/ziahamza/layercache/pull/60)
  merged as `42411411ebe50102e9e462fd186be2305961b98e` after all fifteen
  hosted checks passed, including the real native Bazel client. Published
  installation, cloud deployment, actual Bazel application adoption
  and account/CLI credential-helper onboarding remain separate gates.

- [ ] **Qualify Swift compilation replay through Xcode 26's native cache seam.**
  Owner: LayerCache native integration. Existing Clang/C-family replay and graph
  retention are qualified; the mixed-language fixture does not establish Swift
  source compilation hits. Audit the actual Apple plugin/socket integration and
  native Swift action identity before choosing an implementation. Reuse the
  toolchain's provided plugin and upstream protocol where available. Acceptance:
  clean producer and independent consumer with fresh DerivedData/native CAS,
  attributable Swift compilation replay, exact executable, changed-source and
  incompatible-toolchain misses, bounded graph retention and truthful counters.
  Preserve application compiler compatibility; do not enable unsupported flags
  merely to obtain hits. SwiftPM support, native network transport and full
  application/signed-release economics remain separate targets.

## P2: broaden after measured value

- [ ] **Qualify sccache when a measured workload justifies it.**
  Owner: LayerCache. Reuse its native compiler identity and permissively licensed
  engine. Preserve bounded storage, private authority and honest whole-command
  evidence; keep unsupported compiler/toolchain cases explicit.

- [x] **Qualify the existing operator gateway upgrade.**
  Owner: LayerCache/operator. Exact source `53ec27443a406a508b7e8faeab3f46292e0ba07b`
  passed the 91-check hardened image rehearsal, then 170 checks against a full
  cold recovery copy through old, new, restart, old rollback and forward phases.
  The same scoped credentials and exact legacy bytes survived the transitions.
  [Live acceptance](docs/evidence/gateway-beta5-rollout-20261016.json) preserves
  all five project configurations, backend images, authority, routes and storage
  limits while changing only the gateway image pin. Existing user deployment
  edits remain untouched; rollback image and protected recovery copies are retained.
- [ ] **Deploy limited self-serve only after live inputs are configured.**
  Owner: LayerCache/operator. Next: configure the approved cohort and real OAuth.
  Real OAuth, numeric cohort, isolated bounded storage and two-user upload,
  fresh restore, removal and restart acceptance remain launch gates.
- [ ] **Make private CI onboarding repeatable.**
  Owner: LayerCache, with application workflow owners. Next: qualify one pinned
  example through a trusted producer and an empty compatible consumer.
  Provide copyable setup pinned to a verified release and execution profile.
  Prove publication and an empty
  consumer restore, preserve task execution on misses, and report source,
  bytes, hit status, transfer overhead and whole-job time in the dashboard.
  Resolve repository renames against the stored immutable numeric GitHub
  repository identity. Qualify Parle's native Safari reuse separately after
  Phone's cache path is working.
- [ ] **Improve measured cache admission and reporting.**
  Owner: LayerCache. Next: collect native traces with physical storage and
  whole-job timings. Preserve hard budgets and correct graph/read leases.
  Collect representative native traces
  before changing LRU. Count physical staging/deletion/metadata and report
  avoided work after lookup/transfer/verification overhead.
- [ ] **Revisit machine management, hosted runners, Windows, Actions v2,
  a wider adapter SDK and Public Builds.**
  Owner: LayerCache. Next: reassess scope after useful private reuse is measured.
  Promote only after useful cross-machine reuse and costs are established.
  Public population stays confined to LayerCache-controlled builds.

## Delivered baseline

- [x] **Return the Actions storage error when server startup fails.**
  January 1, 2027, LayerCache server owner. The [startup regression](https://github.com/layercompute/layercache/blob/fe9de75975467f6b3b40d80e91eace23ea1b92d5/internal/server/runtime_lock_test.go#L70-L103)
  reproduced a nil receiver panic twice on `be477a2`. The [server fix](https://github.com/layercompute/layercache/blob/fe9de75975467f6b3b40d80e91eace23ea1b92d5/internal/server/server.go#L298-L314)
  registers local and cloud Actions storage only after a successful open.
  On Linux with Go 1.26.11, startup returned `ENOTDIR` for a file blocking
  `actions-staging` and succeeded in the same directory after its removal.
  Three consecutive regression runs passed. With small test fixtures on a
  disk above the free-space reserve, `go test -count=1` and `go vet` passed
  for `internal/server`, `internal/actionscache` and `internal/cloud`.
  Local source qualification only. No live PostgreSQL or S3 checks.

- [x] **Reuse Go compilation across Team Cache image rebuilds.** December 28,
  LayerCache image owner. On an isolated BuildKit 0.35.1 builder, the
  [Go 1.26.11 cache mount](https://github.com/layercompute/layercache/blob/05c371d494c99a79207fc488c1d321f4e5861439/Dockerfile#L9-L11)
  reduced the linux/amd64 compile record from 453.5 to 48.5 MB. `buildctl du`
  measured one reusable cache growing from 405.1 to 405.6 MB. Cold compilation
  took 46.7 s against 42.1 s on [main](https://github.com/layercompute/layercache/commit/080285975d28da22b7a03a285e0fd763541e570e).
  An identical build hit the layer, a text-only input forced a 2.8 s compile,
  and a Go source edit took 1.8 s against 40.3 s. Both source versions matched
  their respective baseline binaries, CLI output and image digests. Cross-building
  linux/arm64 produced a static AArch64 binary and a separate 395.4 MB cache.
  Local build qualification only. Existing builder records remain untouched.

- [x] **Point install instructions at immutable beta.13.**
  Owner: LayerCache release documentation. November 18 user outcome: install
  beta.13 through the documented CLI and Actions examples, pinned to protected
  main source [`1df80bdbe4a54644c53c1d527d04ca8631bff385`](https://github.com/layercompute/layercache/commit/1df80bdbe4a54644c53c1d527d04ca8631bff385),
  while retaining historical provenance controls and evidence. The
  [release workflow](https://github.com/layercompute/layercache/actions/runs/44407565588)
  passed, with one native QA job passing on rerun, before immutable
  publication; the public-build evidence gate is skipped for beta tags as
  designed. The
  [published installer dispatch](https://github.com/layercompute/layercache/actions/runs/44410568602)
  targets that tag and source with native bundle SHA256
  `e11d291ecabde8dcc2412cb41ec19e007dea86d490591edee381c2347cda1ca8`.
  Pins in [the install docs](scripts/README.md) and
  [runner setup](action/setup/README.md) were updated. The
  [installer policy test](scripts/install.test.mjs) passed with
  `node --test scripts/install.test.mjs`. This release reports why the Xcode
  adapter rejects native output graphs through `graphRejectReasons`,
  structure-only `graphRejectSamples`, and `actionRejectReasons` statistics,
  and qualifies external Swift compilation replay at the same checkout path
  on Xcode 27. All remaining previous-release references are historical.
  [PR #111](https://github.com/layercompute/layercache/pull/111) passed all
  seventeen checks and merged as `5cbfa39ef6af6dc9a89a7ef1de16e5b84542676e`.
  Published installer checks passed on macOS arm64, Linux x64 and Linux arm64.

- [x] **Point install instructions at immutable beta.12.**
  Owner: LayerCache release documentation. November 18 user outcome: install
  beta.12 through the documented CLI and Actions examples, pinned to protected
  main source [`438472ddfa4ed0489244316ad6b4c96dc7f34426`](https://github.com/layercompute/layercache/commit/438472ddfa4ed0489244316ad6b4c96dc7f34426),
  while retaining historical provenance controls and evidence. The
  [release workflow](https://github.com/layercompute/layercache/actions/runs/44322947038)
  passed before immutable publication; the public-build evidence gate is
  skipped for beta tags as designed. The
  [published installer dispatch](https://github.com/layercompute/layercache/actions/runs/44326403417)
  targets that tag and source with native bundle SHA256
  `e11d291ecabde8dcc2412cb41ec19e007dea86d490591edee381c2347cda1ca8`.
  Pins in [the install docs](scripts/README.md) and
  [runner setup](action/setup/README.md) were updated. The
  [installer policy test](scripts/install.test.mjs) passed with
  `node --test scripts/install.test.mjs`. This release adds an explicit
  `--min-free-bytes` free-space reserve with a 5 GiB floor to
  `layercache xcode run` and `xcode serve`, reported as `minFreeBytes` and
  `minFreeSpaceRefusals` in statistics. All remaining previous-release
  references in that change were historical.
  [PR #105](https://github.com/layercompute/layercache/pull/105) passed all
  seventeen checks and merged as `ef66cd90db5a85538f5d34af8070559bf7f92d85`.
  Published installer checks passed on macOS arm64, Linux x64 and Linux arm64.
  Beta.13 superseded these pins.

- [x] **Point install instructions at immutable beta.11.**
  Owner: LayerCache release documentation. November 17 user outcome: install
  beta.11 through the documented CLI and Actions examples, pinned to protected
  main source [`646a83db14d17ea52468e89265e36d28ee1c92f6`](https://github.com/layercompute/layercache/commit/646a83db14d17ea52468e89265e36d28ee1c92f6), while retaining
  historical provenance controls and evidence. The
  [release workflow](https://github.com/layercompute/layercache/actions/runs/43978101971)
  passed before immutable publication. The
  [published installer dispatch](https://github.com/layercompute/layercache/actions/runs/43981108422)
  targets that tag and source with native bundle SHA256
  `e11d291ecabde8dcc2412cb41ec19e007dea86d490591edee381c2347cda1ca8`;
  all three supported platforms passed. Pins in
  [the install docs](scripts/README.md) and [runner setup](action/setup/README.md)
  were updated. Both [installer policy tests](scripts/install.test.mjs) passed
  with `node --test scripts/install.test.mjs`; `bash qa/lint.sh` passed. The
  setup and CI controls passed serially with 37 passes and one installed-binary
  skip after an intermittent worker-exit assertion in the first parallel run.
  [PR #102](https://github.com/layercompute/layercache/pull/102) passed all
  seventeen checks and merged as `f7a067447cae955c0a0ff1e0d3aacb945a83b190`.
  Later releases superseded these pins.

- [x] Source-qualified rejection of failed streams at the shared S3 boundary,
  source `3d5e2df`. Real SDK and PostgreSQL controls cover multipart cleanup and
  publication fences. [Contract](docs/retention.md#upload-completion) and
  [evidence](docs/evidence/cloud-stream-integrity-20261015.json). The beta.5
  gateway rollout is qualified above.
- [x] Source-qualified native Gradle HTTP over existing bounded artifact storage,
  expiring process credentials and an opt-in init script, source `3b9ded9`.
  The [22-command real-client qualification](docs/evidence/gradle-native-private-20261015.json)
  and [managed Personal policy proof](docs/evidence/gradle-personal-policy-20261015.json)
  pass. The Linux native-client CI gate uses the pinned Gradle distribution and
  candidate binary. Beta.5 installation and the existing gateway rollout are
  qualified above, as is the first hosted Phone producer/full-reader gate.
  Local forwarding, net-benefit measurement and signed/ARM qualification remain
  open.
- [x] Phone's ten independent mobile test groups, all thirty isolated workflow
  processes and mandatory typechecking, reviewed source `b7279389` merged in
  [Phone #298](https://github.com/ziahamza/phone-app/pull/298) as
  `3bae98fefadda18a21a5353a726a4567f00084fb`. The existing Check command and
  two-task limit remain. [Qualification](docs/phone-test-reuse.md) includes real
  local publication/fresh consumption, exact input/failure controls, current
  hosted Check and passing actual Android Contacts/iOS startup-CallKit acceptance.
  The simulator has one entitlement producer and unchanged strict verification.
  The installed persistent Local profile confirms all 28 results in Team Cache;
  its stable full native stage restores all 28 from Local in 807ms with zero
  execution. This does not establish full signed-in iOS Contacts coverage,
  physical calling, monthly savings or a self-serve cloud deployment.
- [x] Reviewed beta.4 CLI, immutable publication and installed Turbo/Nx proof
  on Linux x64/arm64 and macOS arm64, source
  `ca3d5889a52815bce9565d3825b081839ac7077b`.
- [x] Owner-only Personal projects, native Nx Local/direct private endpoints,
  permanent Turbo conflict pin retirement and complete native Xcode graph
  retention under quota pressure, merged in #27–#31.
- [x] Five Local services upgraded with preserved data/profiles/budgets and
  authenticated health. This does not establish a gateway/cloud deployment.

New evidence belongs beside its acceptance target. Move completed items here
with exact sources and tests; keep unresolved qualifications unchecked.
