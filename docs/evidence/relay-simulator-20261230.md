# Relay simulator replays on December 29–30, 2026

These runs exercised the owned Mac with [one previously accepted source](https://github.com/relayphone/relay/commit/77d13c135590f53ae114cb25c230849e638552e3)
and [its admitted baseline](https://github.com/relayphone/relay/actions/runs/52568435971).
The workflow rechecks acceptance and skips publication. A replay tests
archive reconstruction, JS refresh, signing and fresh execution. Transfer
savings on this input do not predict savings across arbitrary JS edits.

## Qualification

Run `python3 -B qa/xcode/relay_products.py` from the LayerCache root
with GitHub read access. The [verifier](../../qa/xcode/relay_products.py)
counts consecutive valid gates from newest to oldest. It rejects a miss,
incomplete proof, repeated lease, repeated test run or repeated xcresult.
The [controls](../../qa/xcode/relay-products.test.py) cover failures and reruns.

Each qualifying gate must reuse both products, restore in under 30 seconds,
prepare JS in under 60 seconds and finish in under 240 seconds. Restore
is `productDownload`. Transfers overlap setup. For staged XCTest, this
interval also covers retention and any fallback.
Preparation is the larger of `productJavaScript` and `productRefresh`.
These phases overlap. Gate time includes GitHub queueing and the final
acceptance recheck. The test job must execute all 137 tests and retain
the result on the same lease with matching app, JS and test digests.

## Observations through 04:36:47 UTC

Of 22 attempts, 17 reused both products, two rebuilt the app and three
ended before testing. The 19 completed suites passed all 137 tests on
distinct leases with distinct run and xcresult identities. Only replay
27 met all three timing targets. The current streak at this cutoff was
zero. Replays use the same source, so these 2,603 passes exercise the
same suite repeatedly.

Among the 17 dual hits, seven test jobs read both inputs locally.
Median time to retrieve and unpack the inputs was 4.311 s on those
seven runs and 30.586 s on the other ten. These groups span different
worker versions and host conditions. Other factors may explain part of the gap.

Run links open the exact workflow. Artifact IDs identify its evidence
while retained. The first three artifacts record failures. Dashes mark
unscored phases. “Ranges” means the build reconstructed the app from a
verified seed and changed R2 ranges. The last column reports where the
test job read the resulting app and XCTest archives, in that order.

| Replay | Artifact | Reused | Restore (s) | Prep (s) | Gate (s) | App retrieval | Test inputs |
| --- | --- | --- | ---: | ---: | ---: | --- | --- |
| [12](https://github.com/relayphone/relay/actions/runs/52611644896) | 18186109460 | Timed out | — | — | 3020 | — | — |
| [13](https://github.com/relayphone/relay/actions/runs/52625515247) | 18188384185 | Timed out | — | — | 1182 | — | — |
| [14](https://github.com/relayphone/relay/actions/runs/52641535126) | 18194723044 | No lease | — | — | 86 | — | — |
| [15](https://github.com/relayphone/relay/actions/runs/52642204650) | 18195507794 | Both | 18.929 | 41.564 | 288 | Full | SSD / SSD |
| [16](https://github.com/relayphone/relay/actions/runs/52643033846) | 18195124256 | Both | 29.673 | 79.135 | 306 | Full | SSD / R2 |
| [17](https://github.com/relayphone/relay/actions/runs/52644208327) | 18197970029 | Both | 34.053 | 39.857 | 347 | Full | SSD / R2 |
| [18](https://github.com/relayphone/relay/actions/runs/52645155951) | 18196609715 | Both | 39.853 | 60.945 | 352 | Full | R2 / R2 |
| [19](https://github.com/relayphone/relay/actions/runs/52647666039) | 18199976579 | XCTest | — | — | 1854 | Full | R2 / R2 |
| [20](https://github.com/relayphone/relay/actions/runs/52654734642) | 18201925517 | Both | 67.281 | 54.780 | 341 | Full | SSD / SSD |
| [21](https://github.com/relayphone/relay/actions/runs/52655725688) | 18200723535 | Both | 40.388 | 88.049 | 305 | Full | SSD / SSD |
| [22](https://github.com/relayphone/relay/actions/runs/52656669672) | 18200858975 | Both | 35.518 | 76.102 | 302 | Full | SSD / SSD |
| [23](https://github.com/relayphone/relay/actions/runs/52657503883) | 18202093483 | Both | 40.787 | 55.271 | 272 | Full | SSD / SSD |
| [24](https://github.com/relayphone/relay/actions/runs/52665497632) | 18206175603 | Both | 26.158 | 82.820 | 303 | Full | SSD / SSD |
| [25](https://github.com/relayphone/relay/actions/runs/52666257853) | 18206770302 | Both | 54.296 | 79.497 | 369 | Ranges | R2 / R2 |
| [26](https://github.com/relayphone/relay/actions/runs/52667134247) | 18204669803 | Both | 21.266 | 89.248 | 332 | Full | SSD / R2 |
| [27](https://github.com/relayphone/relay/actions/runs/52667984891) | 18207225612 | Both | 29.077 | 52.303 | 231 | Ranges | SSD / SSD |
| [28](https://github.com/relayphone/relay/actions/runs/52668653990) | 18206802188 | Both | 22.931 | 47.446 | 257 | Full | SSD / R2 |
| [29](https://github.com/relayphone/relay/actions/runs/52669349943) | 18207526616 | Both | 21.217 | 53.910 | 444 | Ranges | R2 / R2 |
| [30](https://github.com/relayphone/relay/actions/runs/52672809456) | 18210680252 | XCTest | — | — | 1592 | Full | R2 / R2 |
| [31](https://github.com/relayphone/relay/actions/runs/52677452010) | 18211226066 | Both | 18.998 | 59.919 | 378 | Full | SSD / R2 |
| [32](https://github.com/relayphone/relay/actions/runs/52678345663) | 18210709182 | Both | 23.780 | 158.104 | 390 | Full | SSD / R2 |
| [33](https://github.com/relayphone/relay/actions/runs/52679249274) | 18210119862 | Both | 37.094 | 153.265 | 457 | Full | R2 / R2 |

## What changed on the Mac

- **12–14.** The worker at [#363](https://github.com/layercompute/layerfleet/pull/363)
  completed both native builds twice but timed out before testing.
  Replay 14 failed at placement. [Relay #5475](https://github.com/relayphone/relay/pull/5475)
  keeps the admitted baseline selectable after a failed attempt.
- **15–19.** [8a6fa64](https://github.com/layercompute/layerfleet/commit/8a6fa646d84a77730c6d138c95031dd5ed71fa8a)
  included [bounded archive retries and timings](https://github.com/layercompute/layerfleet/pull/371),
  [progress-aware transfers](https://github.com/layercompute/layerfleet/pull/377)
  and [verified XCTest retention](https://github.com/layercompute/layerfleet/pull/382).
  The [upload on 18](https://us.posthog.com/project/771702/events/575dd61e-02fc-4622-a44c-aa7486e8f4df/2026-12-30T00%3A26%3A01.167Z?event=layerfleet_backend_operation)
  sent 2,121,615 of 50,947,017 app bytes. The next run downloaded both
  archives in 29.5 s but JS preparation timed out. Xcode rebuilt the
  app. The selector rejected the zero app key and recovered the last pair.
- **20–23.** [20ef70f](https://github.com/layercompute/layerfleet/commit/20ef70f09f24a068c307fc579b4d70fad10164b3)
  included [SSD refill after remote verification](https://github.com/layercompute/layerfleet/pull/389).
  All four test jobs read both archives locally. Replay 20 waited 94 s
  for the final eligibility job. On 22 and 23 the prior app's SSD entry
  was touched but its verified read counter never advanced. The worker
  fell back after six seconds without requesting any changed ranges.
- **24–29.** [8b4b852](https://github.com/layercompute/layerfleet/commit/8b4b85235b01946f1b3f141c13f2dabed6299aca)
  allowed twelve seconds for verified local reads during setup. Delaying
  headers by 6.2 s for the app and 3.2 s for XCTest had reproduced the misses.
  The test-stage limit was still three seconds. On 28, a 3.004 s SSD
  miss forced a second XCTest download. On 29, initial queueing took 82 s
  and the test job spent 85.651 s retrieving and unpacking both inputs.
- **30.** [84a9349](https://github.com/layercompute/layerfleet/commit/84a93491361f1f2c96baa9f5906da56fb2109924)
  included [an eight-second test-stage budget](https://github.com/layercompute/layerfleet/pull/397)
  shared across destination lookup, source reauthorization and source read.
  The newly started worker downloaded both products in 18.060 s. JS
  preparation timed out at 121.326 s. Xcode spent 1,082.833 s rebuilding
  the app. XCTest was reused. The test job missed both archives locally
  and fetched both from R2. All 137 tests passed and the lease was released.

- **31–33.** [48b3b27](https://github.com/layercompute/layerfleet/commit/48b3b27ba88594e2626b8b075a5088a63ff3d8d8)
  includes [#401](https://github.com/layercompute/layerfleet/pull/401).
  A compatible, verified and extracted app can wait up to 180 seconds
  for JS. Failed downloads and extractions keep the earlier cutoff.
  Tests reproduced a valid 150 s embed, a stalled embed and both failed
  restore paths. The 60 s qualification limit is unchanged.
  GitHub [blocked the hosted job before startup](https://github.com/layercompute/layerfleet/actions/runs/52675053898/job/163015247730)
  because of billing. On the merged tree all 176 Linux test files
  passed (2,903 passes, 19 skips) and the Mac passed 766 checks.
  Both production origins served the independently built worker and
  CLI. At 04:13 UTC the Mac adopted worker `047ee4aa`. Replay 31 then
  refreshed the app in 59.919 s without needing the extension. The
  worker read the app locally but downloaded XCTest again. The initial
  job started 64 s after dispatch.
  Replay 32 took 147.346 s to prepare JS and 158.104 s to refresh
  the app. It exercised the extended window on the live worker. Both
  products hit and Xcode did no native compilation or linking.
  The performance gate still missed. The prior app seed returned no
  headers within 12 s, so the worker downloaded the complete app.
  The XCTest seed returned 404 in 3 ms, and the test job had to
  download the archive again. Neither run shared the Mac with another
  lease. Gate times were 378 s and 390 s.
  [Replay 31](https://us.posthog.com/project/771702/events/f01a5e55-fcb9-4a1c-b8c6-423d24dc2079/2026-12-30T04%3A19%3A21.336Z?event=layerfleet_backend_operation)
  uploaded 2,121,614 of 50,947,016 app bytes.
  [Replay 32](https://us.posthog.com/project/771702/events/0d9af609-f2c1-4dc3-aaf4-a6a2d169f253/2026-12-30T04%3A26%3A20.062Z?event=layerfleet_backend_operation)
  uploaded 2,121,619 of 50,947,021 app bytes.
  Replay 33 exercised the extension again with a 142.847 s embed and
  153.265 s refresh. It also avoided native compilation and linking.
  Setup took 63.979 s, including 56 s in pnpm with an up-to-date
  lockfile. The app seed timed out again, and the worker fetched both
  full archives. App download continued past 30 s because it had
  received 16 MiB. The restore still missed its target at 37.094 s.

On 31–33 the test-stage XCTest downloads took 13.584 s, 11.358 s and
14.273 s. Subtracting the recorded transfer and verification left
3.008 s, 3.004 s and 3.004 s for the other work, including the SSD refill.
The [optional writes](https://github.com/layercompute/layerfleet/blob/48b3b27ba88594e2626b8b075a5088a63ff3d8d8/packages/worker/src/Backend.ts#L533-L545)
and [post-upload fills](https://github.com/layercompute/layerfleet/blob/48b3b27ba88594e2626b8b075a5088a63ff3d8d8/packages/worker/src/Backend.ts#L854-L865)
have a three-second budget. The [local PUT](https://github.com/layercompute/layerfleet/blob/48b3b27ba88594e2626b8b075a5088a63ff3d8d8/packages/worker/src/TestInputCache.ts#L211-L226)
does not record HTTP status. A missing mapping cannot distinguish a
deadline from an HTTP error. Record the stage, elapsed time and HTTP
status before tuning that budget. R2 remains authoritative.

## Bytes across the network

Only the app payload at build time is counted here. The test job can
download either archive again. The figures exclude headers, other assets
and any unmeasured retries.

| Worker report | App bytes requested / total | App bytes uploaded / total | Test job |
| --- | ---: | ---: | --- |
| [25](https://us.posthog.com/project/771702/events/06b5993a-ecaa-46f0-b254-4a15b62d8b28/2026-12-30T02%3A55%3A32.728Z?event=layerfleet_backend_operation) | 2,121,616 / 50,947,018 | 2,121,631 / 50,947,033 | Fetched both in full |
| [27](https://us.posthog.com/project/771702/events/1293c713-d503-42f4-b80b-7338d0beac22/2026-12-30T03%3A07%3A03.571Z?event=layerfleet_backend_operation) | 2,121,616 / 50,947,018 | 2,121,622 / 50,947,024 | Both local |
| [29](https://us.posthog.com/project/771702/events/3e93224a-814d-4dd9-8bd2-80a6e86f0d7b/2026-12-30T03%3A18%3A11.614Z?event=layerfleet_backend_operation) | 2,121,621 / 50,947,023 | 2,121,622 / 50,947,024 | Fetched both in full |

Replay 27 saved 95.84% of the app payload in each direction and passed
all three time limits. Its test job read the app in 139 ms and XCTest
in 219 ms. Replay 28 reset the streak even though restore and preparation
both met their targets. Keep the opt-in until ten consecutive gates pass.

## December 30 follow-up

[LayerFleet #403](https://github.com/layercompute/layerfleet/commit/003948912ea3878646e0b9a91ec2819a8f273fc4)
removed the write under the prior lease's XCTest key and moved the new
lease's optional SSD write alongside app work. A confirmed R2 retention
is still required. The writer has 20 seconds and shares the lifetime of
the staged archive. The worker now reports the phase, outcome, elapsed
time and HTTP status when available. Loopback coverage included an HTTP
507 and a blocked request interrupted at cleanup. Linux passed 2,928 tests
and skipped 19. The Mac passed 1,201 tests.
[Production publication](https://github.com/layercompute/layerfleet/actions/runs/52690921226)
completed at 06:11:51 UTC. Both public origins served the same CLI and
worker. The idle Mac adopted the release at 06:17:48 UTC. Its worker
matched both builds at
SHA-256 `4ed173a981f0ce42c5b98ec2145f7f79b1864821482d5e0ce664cfc64179c695`.

[Relay #5569](https://github.com/relayphone/relay/pull/5569) changes how
the standalone embed retains Metro transforms. The Linux experiment used
[Relay 62654bd](https://github.com/relayphone/relay/commit/62654bdfc9)
with the change applied, Node 24.24.0, two Metro workers and Expo's
production iOS export before Hermes, with minification disabled. The two
stores generated identical bundles and 119 identical assets. The bundle
SHA-256 was `b62d543d5efcfc0333093bfb777736549c09e3529d5267db81c3c9f163425b30`.
Changing the public API URL produced a fresh bundle containing the new
URL. The packed store uses two files for the 5,711 entries.

| Metro bundling time in seconds | Expo file store | Packed store |
| --- | ---: | ---: |
| Cold | 48.642 | 48.507 |
| First warm | 3.115 | 2.819 |
| Second warm | 2.923 | 2.518 |
| Warm with a new temporary directory | 3.013 | 2.452 |

After [the publication fix](https://github.com/relayphone/relay/commit/d0c781d20524d9939fa01f38840f8b66b6ed4f57),
a new cold and warm pair took 43.573 and 2.660 seconds with the same
bundle and asset digests. The 28 focused tests covered an interrupted
save, a failed index write, a wrong key and damaged bytes.

These figures cover Metro on Linux. A replay of the December 29 source
still uses the old Metro configuration. Only an accepted source containing
the change can qualify the new configuration on the Mac.

## Owned Mac after the XCTest write change

[Replay 34](https://github.com/relayphone/relay/actions/runs/52693575897)
passed in **209 seconds**. Artifact 18217885157 verified both remote hits,
matching digests, a fresh xcresult, all 137 passes and a successful
read-only recheck. The build restored in 7.141 s and refreshed in
40.165 s, including 38.846 s preparing JS. The worker compiled and linked
no native products. It uploaded 2,121,620 of 50,947,022 app bytes.

The initial XCTest lookup returned HTTP 404 in 4 ms. After R2 retention
the SSD write returned 200 in 1.019 s. The app write returned 200 in
0.977 s. Both archives were local during testing. Retrieving and unpacking
them took 1.800 s. The worker deleted the simulator and cleaned the lease
at 06:21:58 UTC. This write also fit the previous three-second limit.
Its success does not establish why earlier writes failed.

[Replay 35](https://github.com/relayphone/relay/actions/runs/52694270004)
confirmed cross-run reuse. The XCTest seed opened in 2.129 s. The app
used the verified SSD seed and R2 ranges in 6.726 s. The worker made
no full archive downloads. Both outputs were local for the test job.
The optional XCTest write returned 200 in 4.886 s, longer than the old
budget. The app write took 1.087 s. Setup took 23.493 s, and the total
restore including retained XCTest reached 31.426 s. The refresh took
175.155 s, including 169.280 s of JS preparation. Samples showed the
Hermes process running for at least 116 s under memory pressure.

The [test job](https://github.com/relayphone/relay/actions/runs/52694270004/job/163078189114)
lost the worker during execution. Artifact 18217562308 contains a successful
build and the expected JS and XCTest archive hashes, but no test result
or xcresult. The 869 s gate failed. The CLI reported release at 06:38:15
UTC, the simulator was removed at 06:38:22, and the same worker version
returned with zero leases by 06:39:18. This resets the streak to **0/10**.

## Exact Hermes bytecode on Linux

The [Hermes change](https://github.com/relayphone/relay/commit/4d31543785d204f81f476ed869b2bc0ac98f2792)
uses the same private scope and successful refresh or qualification as
the Metro store. The wrapper only accepts the standard Release invocation
without a source map. Metro regenerates JS and assets. The cache binds the
compiler bytes, platform, architecture, flags, input name and exact JS to
the bytecode with SHA-256. It also checks the Hermes header, length and
embedded source hash. The existing app checks and signing still run.

The pinned Linux compiler from hermes-compiler 260318099.0.4 produced
25,854,632 bytes with SHA-256
`0855f4e8fa0cd84435090169ab7ab313fa37b9bbad3af0f80065a8635453d7d0`.
An uncached compile took 66.748 s, a cold fill took 81.732 s and a warm
restore after exporting in a new directory took 0.248 s. All three files
matched byte for byte. Changing the public API URL forced a fresh 68.552 s
compile with SHA-256
`371106c8fa069eab8913998bdbfc2d4390fd9f0d29d1cf8ed0db0de9d208b1e9`.
These are individual measurements of the compiler step. The speedup only
applies to identical JS. All 45 simulator and setup tests passed, including
changes to the compiler, source map flags, corruption and compiler failure.

## Metro and Hermes on the owned Mac

[Relay #5569](https://github.com/relayphone/relay/commit/3b8a5b2bb7c54ff19952af981d26d29984073c4a)
landed before [the checked source](https://github.com/relayphone/relay/commit/ceaa00180acfda19262dffcbf609595bffecb792).
The main [Check](https://github.com/relayphone/relay/actions/runs/52703610322)
passed. The simulator gates requested product reuse without an OTA callback.

The [cold qualification](https://github.com/relayphone/relay/actions/runs/52707220947)
took 837 s. Artifact 18223696738 recorded two misses. The lockfile, app
package manifest and Apple scripts had changed since the earlier benchmark.
Setup took 107.650 s, including 92 s for Pods. The app build took 466.562 s
and the native test build took 73.156 s. JS preparation took 53.332 s.
The phases overlap.

The worker had no retained Metro or Hermes files at the start. It ran
`hermesc` for about 34 s. After cleanup at 08:10:23 UTC, the retained scope
contained `transforms.bin` (72,670,177 bytes), `index.json` (904,918 bytes)
and `hermes.bin` (25,299,442 bytes). The original xcresult passed its ZIP
integrity check. All 137 distinct tests in the reviewed suite passed with
matching app, JS and test product digests on the same lease. This establishes
a cold fill. Neither native product qualified for reuse on this run.

[The first warm gate](https://github.com/relayphone/relay/actions/runs/52709401396)
passed in 165 s. Artifact 18223846984 recorded hits for both products,
20.024 s for restore and 13.877 s for preparation, including 12.957 s
for JavaScript. No native compile or link ran. The setup phase took
13.666 s and reused Pods. The app upload fell back to the full file
and took 12.028 s. Both test inputs were local. All 137 tests passed on
a new lease with a different test run ID and xcresult root. The bound JS
digest matched the cold gate.

After cleanup the worker verified contiguous coverage and checksums for
5,652 Metro entries. The Hermes record finished 0.439 s after the Metro
index closed. Process sampling began after JS preparation on this run.
These timings suggest reuse, but the index alone cannot count transform
hits or establish that the compiler never ran. The difference in whole
gate time includes native compilation, setup and transfer effects.

[The second warm gate](https://github.com/relayphone/relay/actions/runs/52709974885)
passed in 163 s. Artifact 18223902598 recorded two product hits, 20.893 s
for restore and 13.955 s for refresh, including 12.038 s for JS. Fleet
sent 2,074,320 of 48,019,958 app bytes. The upload took 6.156 s.
Both test inputs were local and all 137 tests passed again.

Before assignment and after cleanup, the 25,299,442-byte Hermes record
had SHA-256 `bc16759227e225e28a2573564ff17275158c9e8a87964084e270cadcb7c8927f`.
Across 171 process samples covering preparation and refresh, the observer
saw `ota-hermes.mjs` and no `hermesc`. The longest sampling gap was 271 ms.
Bytecode finished 0.508 s after the Metro index. This is strong evidence
of reuse. Both Metro stores verified all 5,652 entries. The sorted mapping
from key to digest had the same SHA-256 on both sides
(`a364b8c4ff48236f5b4f389d7b9cb026a3c14998437651bf0af871a85e597fdb`).
The physical order changed, so comparing whole pack hashes would have
missed that equivalence.

## Warm qualification on ceaa00180a

Times are in seconds. Each row links to one main dispatch. Restore
includes retention of the staged test archive when applicable. A full
app download after a range miss can still reuse the native product.

| Gate | Artifact | Restore | Preparation | Total |
| --- | ---: | ---: | ---: | ---: |
| [1](https://github.com/relayphone/relay/actions/runs/52709401396) | 18223846984 | 20.024 | 13.877 | 165 |
| [2](https://github.com/relayphone/relay/actions/runs/52709974885) | 18223902598 | 20.893 | 13.955 | 163 |
| [3](https://github.com/relayphone/relay/actions/runs/52710631132) | 18224710840 | 27.211 | 6.797 | 159 |
| [4](https://github.com/relayphone/relay/actions/runs/52711104175) | 18223762703 | 23.857 | 17.115 | 171 |
| [5](https://github.com/relayphone/relay/actions/runs/52711589800) | 18223164375 | 20.667 | 14.343 | 170 |
| [6](https://github.com/relayphone/relay/actions/runs/52712049996) | 18225165417 | 24.398 | 8.913 | 164 |
| [7](https://github.com/relayphone/relay/actions/runs/52712536381) | 18225107071 | 19.329 | 14.229 | 173 |
| [8](https://github.com/relayphone/relay/actions/runs/52713035418) | 18225081381 | 18.034 | 10.962 | 155 |
| [9](https://github.com/relayphone/relay/actions/runs/52713476750) | 18225258000 | 22.194 | 9.985 | 161 |
| [10](https://github.com/relayphone/relay/actions/runs/52713932819) | 18226000723 | 15.914 | 9.918 | 180 |

Gate 3 reconstructed the app in 9.184 s. Setup took 17.377 s and
retaining XCTest took another 8.320 s. The combined restore clock
reached 27.211 s. Gate 4 fell back to the full app after 13.012 s.
The worker received SSD headers after 6.579 s and returned a miss
at 12.036 s. Its range or digest diagnostic is consistent with the
shared 12 s deadline but does not identify which check failed.
Gates 6, 9 and 10 also reported range fallbacks at 1.033 s, 12.802 s
and 6.640 s. All four still reused the app without compiling it.

The verifier read the ten consecutive successful dispatches after gate 10.
All had both native hits, 137 passing tests from the reviewed suite,
matching product and JS digests and distinct leases, test runs and xcresult
roots. Median gate time was 164.5 s. All ten used the same application
revision and bound JS. This measures repeated execution on a warm host.
A changed JS input still needs a live measurement with this version of
the Hermes wrapper.

At 08:45:36 UTC on December 30, the Relay repository variable
`RELAY_IOS_SIMULATOR_PRODUCTS` changed from `0` to `1`. The GitHub API
confirmed the new value. The [workflow](https://github.com/relayphone/relay/blob/a041fc3904dffaa741ee33478e25179ee81705ea/.github/workflows/native-ios-gate.yml#L157-L162)
selects verified products by default except for fresh DerivedData runs.
Setting it back to `0` disables default selection. The ten runs explicitly
requested reuse before that switch. They do not prove automatic selection
on the next eligible OTA.
