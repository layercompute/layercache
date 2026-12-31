# Verify one managed task before dispatch

The CLI checks a candidate for one task offline or through Team storage.
It has no signing command, built-in trust pins or scheduling authority. [GitHub check evidence](check-attestations.md)
keeps its existing issuer, policy and verifier. Neither format qualifies the other.

## Planner contract

Use an operator-controlled binary and files outside the candidate checkout.
Derive the expectation from the exact planned task. Load the executor pin
from a separate protected policy. Only the envelope may come from an
untrusted source. Never execute a command taken from a receipt.

```sh
layercache receipt key --expect expected.json
layercache receipt verify --expect expected.json --trust executor.json \
  --envelope candidate.json --max-age 15m
```

The first command prints a lookup key. The second exits zero and prints
`{"verified":true,"key":"<same hex>"}` only for matching evidence. On missing
inputs, a timeout, nonzero exit, unexpected output or conflicting results,
**execute the task**. A local cache hit or a developer-provided key, pass
flag or verdict has no authority. A required artifact still needs its own
retained handoff. Never apply this to an aggregate job or release approval.

The expectation is one JSON object. The first proposed Relay task uses
these values. Substitute independently derived lowercase 64-digit SHA-256
hex strings for the placeholders.

```json
{
  "project": "github.com/ziahamza/phone-app",
  "repository": "relayphone/relay",
  "task": "@phone-app/mobile#test:workflow:shared",
  "command": ["pnpm", "--dir", "apps/mobile", "run", "test:workflow:shared"],
  "inputsSha256": "<direct inputs>",
  "dependenciesSha256": "<transitive closure>",
  "toolchainSha256": "<immutable tools and environment>",
  "platform": "linux-amd64",
  "policySha256": "<execution and reuse policy>"
}
```

Both sides must agree on the file manifest encoding, paths, modes, contents,
working directory, environment, task selection and configuration. Include
the entire dependency closure, even when it is an explicitly empty set.
Bind the runtime, package manager, tool versions and executor image. Change
the policy digest when any selection, isolation or hashing rule changes.
If the task has unaccounted inputs or side effects, run it fresh. The CLI
compares these claims and cannot establish completeness or isolation.

The trust file contains exactly `project`, `repository`, `task` (same values
as above), `executor` (managed executor identity) and `publicKey` (standard
padded base64 of its 32-byte Ed25519 public key). Pin a dedicated key per
executor. A trusted supervisor must derive inputs from its immutable
workspace, run the exact argv without result reuse, observe exit zero and
sign only that execution. Keep signing keys inaccessible to tasks, their
descendants and developers. Removing the pin disables verification. This
offline verifier cannot observe later revocation or a newer failed run.

## Wire format

Compute the lowercase hex SHA-256 of these UTF-8 strings joined by a single
NUL, with no trailing separator. No field may contain NUL. Keep the argv
boundaries, order, whitespace and empty arguments.

```js
[predicateType, project, repository, task, inputsSha256, dependenciesSha256,
 toolchainSha256, platform, policySha256, ...command]
```

Use the [same DSSE framing](check-attestations.md#identity-and-signature)
and in-toto Statement v1 with one subject named `repository`, its only
digest `sha256` set to the lookup key. The predicate type is
`https://layercache.com/attestations/managed-task/v1`. Its flat predicate
contains every expectation field plus `executor`, `result` equal to
`success`, `completedAt` and `expiresAt`. Emit UTC RFC 3339 whole seconds
with a Z suffix. Use the actual completion time, never the publication
time. Completion cannot be in the future. Expiry and the verifier age
limit are exclusive. Both lifetime and maximum age are capped at one hour.
Each file is limited to 32 KiB. Duplicate and unknown fields are rejected.

## Offline qualification

```sh
go build -o "$TMPDIR/layercache" ./cmd/layercache
node qa/local-ci-reuse/receipt.mjs "$TMPDIR/layercache"
go test ./internal/attest ./internal/cli
```

The [Node fixture](../../qa/local-ci-reuse/receipt.mjs) runs a fixed test
suite, creates an ephemeral test key and independently assembles a receipt.
It tests the CLI and negative controls. It does not provision a trusted
executor or qualify any live task for reuse. Before enabling even one
task, coordinate with its CI owner, provision an isolated supervisor and
compare shadow results with fresh executions.

## Share a signed candidate through Team storage

Run these commands in a trusted process with a scoped LayerCache Turbo
grant. Use the same project and compatibility profile on both sides.
The publisher needs write access. The consumer only needs read access.

```sh
layercache receipt publish --expect expected.json --trust executor.json \
  --envelope candidate.json --max-age 15m
layercache receipt lookup --expect expected.json --trust executor.json --max-age 15m
```

The client uses the operator's `TURBO_API`, `TURBO_TEAM` and `TURBO_TOKEN`
from `layercache run`. The project must match the expectation. The gateway
gets compatibility from the grant. These values must never come from the
task under test. Publication verifies the candidate before sending it.
A successful PUT says only that the endpoint accepted the bytes. Check
availability independently from another process. A lookup returns the same
verified key as offline verification, or exits nonzero with no verdict.

With a remote-only profile, use the same CLI executable for both commands.

```sh
layercache run --config team.json -- layercache receipt lookup \
  --expect expected.json --trust executor.json --max-age 15m
```

Each invocation still exchanges credentials for a fresh scoped grant.
The wrapper skips the optional start and finish observations for this
lookup because it executes no task. A current-slot hit needs one exchange
and one GET. Credential refresh and earlier slots can add requests.

The raw DSSE JSON is the entire body of a private Team artifact at
`/v8/artifacts/lc-receipt-v1-<key>-<slot>`. The slot is Unix time divided
by 900, rounded down, at the verified signed completion time. Retrying
unchanged bytes always targets the original slot. This rotates immutable keys every
15 minutes. A reader tries the current slot and earlier slots overlapping
the allowed age, at most five requests in four seconds. Only a 404 permits
an older slot. No error, conflict, unavailable object, expired or malformed
candidate is proof. Freshness is checked after transfer against the signed
completion time. The transport is untrusted and cannot confer authority.

## Relay observation producer on Linux

The [supervisor](../../qa/local-ci-reuse/relay-executor.mjs) accepts a
single locally available Git commit through the [enrolled host wrapper](../../qa/local-ci-reuse/relay-managed-shared).
This is an opt-in observation lane. It cannot replace a required CI job.
A developer who administers the host can control its Docker daemon and
signing identity. Never promote this observation pin to enforcement.

1. On a clean reviewed Relay revision, build the dependency image with
   `docker buildx build --platform=linux/amd64 --load --target mac-workspace -f scripts/ci/workspace.Dockerfile -t relay-managed:reviewed .`.
   Inspect and pin the image ID, Node and pnpm versions. The supervisor
   checks the image OS and architecture before streaming the tree and
   explicitly requires Linux amd64 at launch. The target name
   refers to its original client. It contains the frozen Linux installation.
   Review the full shared test selection and dependency inputs on each change.
2. Install the CLI as `layercache` and the supervisor as `relay-executor.mjs`
   in a private 0700 directory at `~/.config/layercache/relay-shadow-c105`.
   Install the wrapper in `~/.local/bin`. The existing Relay CI workspace
   profile stays in `~/.config/layercache/relay-ci-workspace.json`.
   Set `policy.json` in the private directory to an object containing
   `repo` (absolute Relay path), `base` (reviewed 40-character commit)
   and `image` (immutable sha256 ID). Never run the wrapper with sudo.
   An optional `reviewedPolicies` array allows a reviewed tooling-only
   transition that leaves the pinned image valid. Each object must give
   the exact Git blob IDs for all three paths `mise.toml`, `turbo.json`
   and `scripts/ci/workspace.Dockerfile`. No combination can override
   lockfiles, package manifests or the actual runner. The new Git tree
   still gets a different key.
3. Generate a dedicated Ed25519 PKCS8 PEM at `executor.pem` outside the
   checkout, mode 0600. Install `pin.json` with the public trust fields
   above and executor `relay-managed-linux-amd64/shadow-c105-v1`. Supply
   only the public pin and image digest to the independent observer.
4. Run `relay-managed-shared "$commit"` twice concurrently. Count the
   actual suite starts. Expect one execution and one verified reuse.
   Compare the key with Relay's independently derived plan and check Team
   lookup separately. A modified runner, lockfile, unsupported archive entry
   or missing policy must fail before execution and produce no verdict.

The supervisor streams a Git tree into a fresh offline container with no
host mounts. It passes only the fixed command and test environment. It
rejects symlinks, submodules, node_modules and archive attribute overrides.
A Linux file lock in the operator directory serializes equal task keys
across local worktrees. A waiting process verifies the receipt itself.
A failed producer leaves no success. A timeout or nonzero exit means
run normally.

If publication fails, the next verified local hit retries the same signed
bytes under the lock. Only a successful PUT records the envelope digest
locally. That marker only suppresses repeat uploads. It cannot authorize
reuse, extend freshness or guarantee retention. Local verification of an
acknowledged result works offline.

### Coordinate cold requests across hosts

After both local and Team verification miss, the supervisor starts a
helper under one scoped `layercache run` grant. Use a remote-only Team
profile with write access, matching project and compatibility, the same
trusted executor pin and synchronized clocks. The helper competes for
`/v8/artifacts/lc-receipt-claim-v1-<key>-<Unix minute>`. It writes a
random 128-bit owner ID and reads the immutable winner back from Team
storage, including after HTTP 409. A claim contains no test verdict.

The winner renews in each new minute while the supervisor is active.
Contenders respect the previous minute during rollover and poll for signed
evidence with delays up to 15 seconds. After a crash, a claim stops
blocking new producers within two minutes. The supervisor caps the Team
wait at 23 minutes and independently verifies the exact receipt again
before reporting reuse. Missing proof means fresh execution. Clock skew,
eviction, interrupted renewal, unavailable storage or a timeout can cause
duplicate work. Required checks always run.

A second caller on the same host waits up to 47 minutes 30 seconds for
the local lock. This covers the holder's 23-minute Team wait, a fresh
Docker run of up to 22 minutes 30 seconds, and two minutes for image
inspection, receipt verification and publication. If the lock still
times out, the wrapper exits without a verdict.

Run `node --test qa/local-ci-reuse/relay-executor.test.mjs` on Linux
for two isolated state roots and a loopback Team fixture. For a live
observation, start the enrolled wrapper simultaneously on two hosts with
empty, independent `state/` directories and the same cold task key.
Count suite starts across both hosts. Expect one start, one `executed`
and one `reused` for the same key, then verify the signed receipt from a
third clean reader. Keep existing state and active lock files intact.

To retire a pin, remove consumer enrollment first, stop new invocations
and let active tasks finish. Only then remove the private state directory
and unneeded image. Never delete a lock inode with live waiters. Keep the
observation identity separate from any independently operated production
executor. Production rollout needs fresh comparisons and negative controls
in the real CI planner.

## Live Relay observation on December 30, 2026

Two simultaneous requests for [Relay 2d123edc](https://github.com/relayphone/relay/commit/2d123edc3047e8e3b87d08a370cfe6d056d347c0)
on the same Linux host started one offline container. The seven groups
reported 1,854 passes and 63 existing skips, matching the group counts
of a separate fresh run on [49fd46f](https://github.com/relayphone/relay/commit/49fd46fc87eca5fdbea38f7efd5d28607d4e5d41).
The waiter verified the local result after 851.9 seconds. This saved one
execution. Both callers waited for the cold suite.

- The image ID was `sha256:e97dedbbcd6bb2f3b43af62940d8169494045fc2326eaa4030e6f9768cac06e4`.
- The receipt key was `460c7697988e936bfaf65c63105b7ad6095212c9c29a5be7c938dde029869789`.
  Completion was 15:35:25 UTC with expiry at 15:50:25 UTC.
- The first wrapper exited nonzero after a successful suite because Team
  publication returned HTTP 507 under host disk pressure. Removing build
  stages from this trial restored write capacity without changing the
  reserve. The original signed bytes reached Team storage on retry.
- Three lookups with an existing grant took 286, 262 and 202 ms. Relay's
  [independent Node observer](https://github.com/relayphone/relay/pull/5628)
  verified the receipt at age 133.8 seconds. Shortening allowed age to one
  nanosecond, changing the dependency digest or changing the executor pin
  each yielded no verdict.
- With authorization deferred until network access, three local hits took
  223, 210 and 216 ms. Two Team lookups including grant acquisition took
  1,093 and 816 ms. The latter crossed the 15:45 UTC slot boundary.

The separate main check audit from 08:45:36 to 15:25 UTC inspected 19
runs among 32 pushes. Twelve were cancelled and one was pending. Each
check had 16 misses without a matching landed check marker. Tooling and
Fallow each had two agreements, unit had one, and desktop and unit-audio
had none. No disagreements were observed. No check met the ten-comparison
target. The shared mobile trial does not count toward those totals.
