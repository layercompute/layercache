# Relay Team Cache qualification, December 31, 2026 to January 1, 2027

Use the [local CI setup](../local-ci-reuse.md) to share ordinary Turbo
outputs. The [Team smoke test](https://github.com/layercompute/layercache/commit/33aaf2bddc4e3936abd480aeaea8d05ecbfa49cc)
is available on main. Keep the signed mobile observer separate. Required
checks and retained artifacts still run through Relay CI.

## Reproduce the handoff

The [supervised smoke](../../qa/local-ci-reuse/README.md#smoke-test-an-existing-team-profile)
at [bf62ad3](https://github.com/layercompute/layercache/pull/183/commits/bf62ad3072cb4c8036930ddce0ab3ee1c92c0933)
used Node 24.13.0, pnpm 10.34.5 and Turbo 2.10.12 with a fresh scoped grant
on Relay's production Team profile. A writer ran both tasks. An empty
read-only workspace restored both tasks and their exact outputs. Changing
one environment input caused both tasks to run again.

| Turbo key | Bytes read | SHA-256 verified against upload |
| --- | ---: | --- |
| `56bedc9d8d9c1822` | 417 | `8ecd7a0dd161f13c30ed3cb7ef0f5357b99fcdde23845376574941495379d352` |
| `f218aa21b2f2ff32` | 395 | `cd549b7024ebcf436a283bdfc7e47ff20f360903a82f95c1583aad826399b9d5` |

After updating [the branch](https://github.com/layercompute/layercache/commit/d8af3e873ce23bd40613fba0ff8ce3034fef64f5)
to include the batch CLI, all 11 local tests passed. A second live smoke
with the installed CLI restored both archives (421 and 398 bytes) with
zero executions. The changed input again caused both tasks to run.

Both workspaces used one account. The separate cancellation controls used
a disposable service. Signalling only the CLI or only the launcher during
lookup stopped the upload in each case. Already accepted writes remain
subject to ordinary eviction.

The [timeout regression](https://github.com/layercompute/layercache/commit/8cb4e2da27a51542a91c813a83e3c131e64b2894)
blocked authentication after the CLI started but before the first lookup.
The original fixture left the CLI alive. The corrected fixture waited for
the launcher to stop the group and confirmed that the group no longer
existed. All 12 smoke and OIDC tests passed with the installed CLI.

After integrating [Team coordination and runner diagnostics](https://github.com/layercompute/layercache/commit/86316839b7694fe495a888c6f3c9e09bed2cd300),
all 49 tests passed with no skips. All 15 PR checks passed. The live reader restored both archives
(417 and 396 bytes) and produced identical outputs with zero executions.
The changed environment caused two remote misses and two executions.

## Coordinate simultaneous misses

At 21:41 UTC the [supervisor](https://github.com/layercompute/layercache/pull/184/commits/e14f05df39fba2b949d3bcf9888cedd2e709eb19)
ran a [Relay task definition test](https://github.com/relayphone/relay/blob/a26dab0d5c8a8fb5c32ebe2dc486be0a366afed1/scripts/ci/managed-mobile-task.test.mjs)
in a network-isolated Linux amd64 sandbox. Four callers had independent
lock files and state directories on one host. Each spawned its own CLI.
Two started cold, one joined during execution and the fourth joined after
publication. One executed. Both waiters and the later reader verified the
same signed result through the live Team service. The test used its own
task name and ephemeral key. It grants no mobile workflow authority.

The [merged supervisor](https://github.com/layercompute/layercache/commit/8e4e2e3eb7802305d19422c607dc88adc9c31dd4)
passed all 15 checks. For a [two-host trial](managed-task-receipts.md#coordinate-cold-requests-across-hosts),
use two enrolled Linux hosts with independent storage. This run establishes
coordination across processes on one host. It cannot establish savings
between machines.

After the 15-minute receipt expired, all four callers checked the original
result again with the installed batch CLI. Both offline verification and
live Team lookup rejected it as expired for each caller. All eight checks
returned exit 1 with empty standard output.

The producer returned after 12.1 seconds. Both waiters finished within
19.5 seconds of the first call. These figures include the sandbox and
coordination. They measure a single trial. A lost claim can duplicate
work. Always verify the receipt independently and fall back to fresh
execution on missing or invalid proof.

## Measure dispatch lookup

Each sample includes a new CLI process, scoped authorization and Team
reads. The [single-task change](https://github.com/layercompute/layercache/commit/8d96c2704ca2bd6647d3283e175b79488464da4f)
removed optional reporting from lookups. Four alternating live misses
took 831, 821, 752 and 818 ms with the new CLI and 1289, 976, 1014 and
1201 ms with the previous build.

The [five-task candidate](https://github.com/layercompute/layercache/pull/186/commits/d17c0b6da5a3c4be63c81e86dc3dc81be524214a)
returned five confirmed batch misses in 793, 701, 656, 685 and 627 ms.
The [merged build](https://github.com/layercompute/layercache/commit/3a5ec6f1b2254949b8f36b9b14407d9105c5bcd2)
matched the candidate byte for byte. After installation on the advisory
coordinator, the same [batch lookup](receipt-lookup.md) took 665, 583,
603, 542 and 577 ms.
An altered input returned exit 3. A mismatched task pin returned exit 1.
Neither printed a verdict. The separate Relay Node observer took 3341 ms
for one all-miss request. These are diagnostic samples on a shared host.
No CI time savings are credited to this trial.

## Qualify the mobile observer

The [initial Relay revision](https://github.com/relayphone/relay/commit/a26dab0d5c8a8fb5c32ebe2dc486be0a366afed1)
matched the independent main counts for `native` and `native-navigation`.
The shared group failed twice, after 549 and 547 seconds. The second run
had 27 failures in the WhatsApp recorder test. A focused probe reproduced
`EACCES` twice on the sandbox's non-executable temporary filesystem.
The test had written an executable helper there. Running the probe on an
executable mount reached the recording phase in 86 ms.

The [recorder fix](https://github.com/relayphone/relay/commit/9b80070b0a28189fb109562a76d80fc49626579f)
runs the helper from the checkout and keeps recordings in temporary
storage. Applying only that commit's changes under `apps/mobile/test/workflows`
and `scripts/ci` to the initial revision reproduced the trial tree
`0ecfd1d3d9c91c67cd7105eb9ad6e6e1c5a60b2c`. This excludes an unrelated
lint configuration change. The production recorder, sandbox mounts and
test selection stayed unchanged. Two clean plans selected the same five
groups. All five Team lookups missed on the new tree.

The [managed executor](https://github.com/relayphone/relay/blob/a26dab0d5c8a8fb5c32ebe2dc486be0a366afed1/scripts/ci/managed-executor/run.mjs)
ran each group fresh on Linux amd64. Every ordered invocation and count
matched the [independent CI job](https://github.com/relayphone/relay/actions/runs/53022603860/job/164182362858).
Elapsed seconds exclude time waiting for a worker.

| Group | Invocations | File runs | Passed | Skipped | Seconds |
| --- | ---: | ---: | ---: | ---: | ---: |
| Native | 16 | 51 | 1,991 | 93 | 1,004 |
| Native WhatsApp | 2 | 16 | 5,823 | 3,087 | 1,789 |
| Native navigation | 2 | 2 | 1,807 | 584 | 985 |
| Shared | 7 | 33 | 1,873 | 63 | 809 |
| Web WhatsApp | 1 | 11 | 3,589 | 428 | 817 |

These runs established the expected inventories. They issued no receipts.
The longest run finished 11 seconds inside the sandbox timeout. The web
group waited 22,717 seconds for local capacity. Neither queue time nor
execution time here measures savings on a hosted runner.

On January 1 at 06:21 UTC the Relay CI owner enabled the
[pre-dispatch observer](https://github.com/relayphone/relay/blob/d90b01748dab4bcd75d0d471aeb0215a94e0ac27/.github/workflows/check.yml#L325-L365)
and read back both repository variables. The public pin file had SHA-256
`1b6a6fc7d99589255ca13c84c815688b99faa48daecc67f21803eb04939f4000`.
The observer uses read-only access on eligible pull requests. It cannot
remove required checks. Offline replay kept all three shards when the
receipts were absent and when the plan required native evidence.
To stop new observations, clear `PHONE_CI_MOBILE_OBSERVE_ABI` and
`PHONE_CI_MOBILE_PIN` in Relay. Let existing jobs finish before retiring
the coordinator.

## Signed readback on January 1

The coordinator executed all five groups again on the trial tree above.
Each matched its approved inventory, published to Team and passed a
separate authenticated CLI read. Each changed-input and expiry control
failed verification. Two overlapping requests for Shared produced one
execution. The waiter verified the same key through Team.

| Group | Execution and publication (s) | Independent lookup (ms) |
| --- | ---: | ---: |
| Native WhatsApp | 1,586 | 720 |
| Native | 845 | 754 |
| Native navigation | 861 | 984 |
| Shared | 691 | 831 |
| Web WhatsApp | 791 | 1,131 |

The first and last publications were 2,317 seconds apart. The web group
alone waited 1,370 seconds for capacity. At 07:30 UTC the live observer
found one fresh receipt and four misses. Strict batch lookup exited 3
with empty output. Offline replay of the actual envelopes kept shards
0, 1 and 2. Individual successes cannot establish a full-shard hit.
[Relay main](https://github.com/relayphone/relay/commit/11ee6aea6270e67d327eef07b88b0e625cc20d7b)
had since changed the workflow runner and Turbo configuration. All five
keys changed. Review the new baseline and compare fresh inventories
before updating the pin.

The [operator CLI](receipt-lookup.md#observe-individual-tasks) reported
the same four misses and one verified result on five live reads. A
single-task read also verified. A mismatched task pin produced no report.

For a separate all-hit test, the coordinator ran five distinct
[managed client cases](https://github.com/relayphone/relay/blob/658dd9e2e2b62aa78a75c17b3fa1cc32c1d0c0f7/scripts/ci/managed-client.test.mjs)
in the sandbox. Each had a QA task identity and a test-only signer.
The [CLI candidate](https://github.com/layercompute/layercache/commit/3d3056ad3ae4e5b6f5967f65203ead3fa9101ccf)
read all five keys in one call with fresh authorization. Five observations
took 963, 863, 1,258, 791 and 720 ms. Five alternating strict lookups
took 868, 988, 953, 970 and 1,005 ms. A changed input and an incorrect
public key in the same request produced one miss, one unavailable result
and three verified rows. This tests live transport and verification only.
The subsecond target was missed on some requests. No CI jobs were skipped.
