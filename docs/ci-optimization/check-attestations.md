# Signed CI check evidence

The first consumer is Relay's main planner. The planner can reuse a full
pull request's Fallow result after a squash or rebase when GitHub confirms
the tested merge tree and base. A miss, timeout, invalid signature, changed
scope or newer run means **run the check**. Never reuse an aggregate gate,
a skipped job, a release approval or a required artifact through this API.

Routes are disabled by default. An operator can enable them on the existing
cloud portal for one project. The planner controls observation and reuse
separately. The registry uses a dedicated namespace in a bounded instance
of the [artifact store](../../internal/artifact/store.go).

For isolated task-level qualification, see [managed task receipts](managed-task-receipts.md).
Those receipts cannot authorize this GitHub gate.

## Count live Relay agreements

Use Node 22+, an authenticated GitHub CLI with Relay Actions and contents
read access, and a Relay checkout containing the relevant main commits.
The [report](../../qa/relay-attestations.mjs) reads Git objects without
fetching or checking out files. It prints JSON and never changes reuse.

```sh
node qa/relay-attestations.mjs --relay "$RELAY_CHECKOUT"
node --test qa/relay-attestations.test.mjs
```

The default window covers the last eight hours. Use inclusive UTC bounds
such as `--since 2026-12-29T05:30:00Z --until 2026-12-29T06:00:00Z` to
inspect a specific interval after the [Celesto migration](https://github.com/relayphone/relay/commit/52131d4d67d82922cc318d9a1e2233a7450672c6).
Each invocation reads at most 100 pushes and 48 main attempts, makes at most
98 GitHub API calls and reads only aggregate job logs, capped at 1 MiB
each. After the main inventories and logs, the report checks signed audio
pairs first and uses any remaining calls to diagnose unsigned misses.
Each pair needs two reads for PR run and job metadata. A workflow path
ending in `@refs/pull/N/merge` needs one more to confirm the merged PR
associated with the main commit. Narrow the interval on truncation,
omissions or unverified runners. Recheck pending runs. Cancelled attempts
supply no fresh evidence.

The [Relay planner](https://github.com/relayphone/relay/blob/a26dab0d5c8a8fb5c32ebe2dc486be0a366afed1/scripts/ci/check-attestation.mjs)
verifies signatures and exact inputs at planning time. The report trusts
that verdict. It cannot verify a signature from a log. It matches each
observed pass to a first-attempt main job, runner label and required steps.
Repeated receipt keys, PR runs, main heads and job IDs count once per job.
A missing main result or signed disagreement on any attempt blocks that job, including
when another job failed or a retry passed. Review `gaps` and `omitted`
before interpreting zero observed disagreements.

`missReasons` separates GitHub metadata and identity failures from LayerCache
responses. A lookup exception alone cannot identify the failing service.

`current` requires unchanged toolchain files against the reported main SHA.
`previousToolchain` lists older agreements separately with the changed inputs.
`meetsObservationTarget` requires ten current agreements per job, zero
disagreements and complete evidence in the requested interval. Follow
[Relay's rollout policy](https://github.com/relayphone/relay/blob/a26dab0d5c8a8fb5c32ebe2dc486be0a366afed1/docs/ci-performance.md#rollout-and-rollback)
and verify the live PR identity and mismatch control separately.

### Audio runner compatibility

[Relay routes audio](https://github.com/relayphone/relay/blob/a26dab0d5c8a8fb5c32ebe2dc486be0a366afed1/.github/workflows/check.yml#L1345-L1352)
independently on the PR and main. A first attempt can use `relay-agent37-4x`.
Retries and runs without a fresh pool heartbeat use `celesto-xl`. Only the
exact singleton `["celesto-xl"]` is approved in the Relay project and report.
The self-hosted OIDC callers are the PR aggregate and main planner. Their
identities give no approval to a new audio worker.

`jobs["unit-audio"].runnerPairs` reports the two observed labels for signed
comparisons and first-attempt receipt misses that name a PR run. A signed
failure on a retry is checked too. The report requires one successful
same-repository PR Check, its full marker and all four audio proof steps.
The log omits the PR attempt, so a rerun leaves the original attempt uncertain.
Recollect older observations that lack either label.

| `policy` | Interpretation |
| --- | --- |
| `approved` | Both jobs used the approved label. Only a verified receipt can support a comparison. |
| `differentRunners` | The labels differ. Do not compare the outcomes. |
| `outsidePolicy` | Both labels match but the project has not approved that runner. |
| `unverified` | The report lacks exact evidence or recognizes no unique label. Unknown labels stay private. |

An unverified signed pass blocks the observation target. A signed failure
without a comparable runner remains a blocking `invalid` gap. An unsigned
404 stays a `missingReceipt` miss regardless of the labels. Only the
[operator diagnostics](#reading-resolver-diagnostics) distinguish server failures.

On December 31 from 07:30:53 to 21:12:38 UTC, the report inspected 36
completed main runs in 88 reads. One [Celesto PR](https://github.com/relayphone/relay/actions/runs/52988916662/job/164066701967)
had a signed pass and [main used Agent37](https://github.com/relayphone/relay/actions/runs/52990655138/job/164072611835).
Three Agent37 pairs returned 404 on main runs
[53002989675](https://github.com/relayphone/relay/actions/runs/53002989675/job/164118983322),
[53022004120](https://github.com/relayphone/relay/actions/runs/53022004120/job/164181899909)
and [53033800997](https://github.com/relayphone/relay/actions/runs/53033800997/job/164221235980).
The older portal sampled `toolchain` within each of those three planner
jobs. That category included label mismatches. The other 32 runs lacked a
decision. Zero audio comparisons qualified.

#### Qualify a different audio runner

1. Keep `PHONE_CI_ATTESTATIONS=observe` and every audio check running.
   Have Relay CI verify the worker identity, isolation and proof coverage.
   Require explicit project operator approval for the new label and policy.
2. After approval, replace only `policy.labels["unit-audio"]` with
   `["relay-agent37-4x"]` in the protected Relay deployment. Two entries
   would require both labels on one job. Preserve the project, repository ID,
   caller environment, signing key, workflow and verified step requirements.
   Align the report's approved label and tests with the deployment. Restart
   the portal and use a **new** full PR because a restart clears observations.
3. Confirm the PR identity was recorded, the planner verified the receipt
   and both audio jobs ran on that exact label. Test rejection of a different
   label. Start a separate window with ten current agreements, no disagreements
   and complete evidence. Restore the earlier singleton and report together
   to roll back, then collect new observations.
4. Keep audio out of enforcement. The [planner resolves receipts](https://github.com/relayphone/relay/blob/a26dab0d5c8a8fb5c32ebe2dc486be0a366afed1/.github/workflows/check.yml#L212-L243)
   before [checking capacity](https://github.com/relayphone/relay/blob/a26dab0d5c8a8fb5c32ebe2dc486be0a366afed1/.github/workflows/check.yml#L368-L391).
   Relay would first need to verify that the planned main runner matches
   the signed PR runner before omitting any audio job.

### Historical baseline

On December 29 at 21:00 UTC, the [first](https://github.com/relayphone/relay/actions/runs/52363381800/job/161966019867),
[second](https://github.com/relayphone/relay/actions/runs/52444696003/job/162241576323),
[third](https://github.com/relayphone/relay/actions/runs/52460068107/job/162291180684)
and [fourth](https://github.com/relayphone/relay/actions/runs/52469637080/job/162324596430)
matching main runs since migration gave four agreements each for tooling
and Fallow, two each for unit and unit-audio, and one for desktop. The
first audio job was skipped. All four runs predated changes to
`.github/actions` and `package.json` on [main](https://github.com/relayphone/relay/commit/693d7572290b1a61178dbc029f6bf4d47de5ab0d).
No job had a current agreement. Across 271 pushes, 165 were cancelled,
two were pending and three retries lacked a first-attempt aggregate.
The other 101 first attempts showed no signed disagreement.

## Verify a fresh synthetic example

From a LayerCache checkout, run the Go test with an empty private output
directory. It exercises the unregistered HTTP handler with an ephemeral
OIDC issuer, synthetic GitHub responses, a real local store and a fresh
signing key. Only the public key and synthetic vectors leave the test. The command-line verifier uses the current clock.
An independent verifier can use the UTC timestamp in `now.txt`.

```sh
d=$(mktemp -d)
LAYERCACHE_ATTEST_FIXTURE_DIR="$d" go test -count=1 -p 1 ./internal/attest -run '^TestAttestationFixture$'
go build -p 1 -o "$d/layercache" ./cmd/layercache
"$d/layercache" attest key --expect "$d/expected.json"
"$d/layercache" attest verify --expect "$d/expected.json" \
  --envelope "$d/receipt.json" --public-key "$(cat "$d/public-key.txt")" --max-age 24h
```

The key line matches `key.txt`. Verification returns exit 0 and JSON
containing `verified: true`, `key` and the verified `predicate`. Substitute
`expired.json`, `changed.json`, `two-signatures.json` or `wrong-key.txt`
for the corresponding input to require a nonzero exit with empty stdout.
Only a protected configuration may supply the trusted public key in real
use. There is no signing command. The offline verifier cannot observe a
subsequent rerun or prove where the planner got its inputs.

For offline planner interoperability, the same Go test accepts
`LAYERCACHE_ATTEST_FIXTURE_INPUT` pointing to a separate directory with
Relay's `expected.json`, raw `check.yml` and `toolchain.json` in the format
below. An optional `completedAt.txt` supplies a recent UTC RFC 3339 job
time. The handler enforces real freshness. The test checks that omitting
the marker prevents issuance, then simulates a successful full PR check.
Only the test reads these files. Never use these synthetic responses to
qualify a real job.

## Identity and signature

[Expected](../../internal/attest/statement.go) uses the following JSON
string fields in key order. Objects can arrive in any member order.
Reject duplicates, additional fields and inputs over 32 KiB.

| Fields | Source |
| --- | --- |
| `project`, `repository`, `repositoryId` | Stable project, GitHub owner/repo and decimal repository ID |
| `baseSha`, `treeSha` | Main push's exact before commit and after tree |
| `check`, `scope` | Exact job name and `full-pull-request` |
| `workflowSha256`, `toolchainSha256`, `policySha256` | Raw workflow bytes, verified toolchain inputs, approved reuse policy |
| `runId`, `runAttempt`, `mergeSha`, `checkRunId` | Full PR run, attempt, GitHub test merge commit and exact job ID |

Git object IDs use 40 lowercase hex digits. SHA-256 values use 64 lowercase
hex digits. IDs and attempts use positive canonical decimal strings. The
evidence key is the SHA-256 hex of the predicate type followed by the field
values above, joined with a single NUL between UTF-8 strings. The key
includes the attempt. It never certifies a pass by itself.

The [in-toto Statement v1](https://github.com/in-toto/attestation/blob/main/spec/v1/statement.md)
has type `https://in-toto.io/Statement/v1`, one subject named after the
repository with `digest.sha256` equal to that evidence key, and predicate
type `https://layercache.com/attestations/ci-check/v1`. Its predicate contains
the flat expected fields plus `result` equal to `success`, the GitHub job's
`completedAt` and an exclusive `expiresAt` in UTC RFC 3339. Neither the signed
lifetime nor the verifier age limit may exceed 24 hours. Reissuance cannot
extend the lifetime.

The [DSSE envelope](https://github.com/secure-systems-lab/dsse/blob/master/envelope.md)
uses `application/vnd.in-toto+json`, standard padded Base64 and exactly one
Ed25519 signature over the DSSE pre-authentication encoding of those
payload bytes. The key ID is `sha256:` followed by the lowercase hex SHA-256
of the pinned 32-byte public key. The CLI takes that public key in standard
padded Base64.

### Toolchain identity

The [resolver](../../internal/attest/toolchain.go) reads two nonrecursive
GitHub trees at the verified merge tree and its `.github` directory. It
requires a complete response for each requested object, an actions tree,
and three ordinary files. It sorts the selected PR job's runner labels and
requires an exact match to the operator's approved set. The aggregate
job's runner can differ. The toolchain digest covers the UTF-8 bytes of
this compact JSON in the displayed order without a trailing newline.

```json
{"files":[[".github/actions","<tree ID>"],[".node-version","<blob ID>"],["package.json","<blob ID>"],["pnpm-lock.yaml","<blob ID>"]],"labels":["warp-ubuntu-2404-x64-2x"]}
```

For Relay PR #4801 the [test vector](../../internal/attest/registry_test.go)
gives `04ac01c422475e23e47eb61892d8432598c1540a4e6d03e01f1d6410ac86a43c`.
This confirms the digest calculation. The original run lacked the required
marker and remains ineligible.

## Enable one operator project

Add this optional block to the protected `serve-cloud` configuration. Use
absolute paths to distinct files owned by the service user with mode 0600
in a private, read-only mount. No project configuration or CLI credential
can activate these routes.

```json
{
  "checkAttestations": {
    "deploymentFile": "/etc/layercache/checks/deployment.json",
    "signerSeedFile": "/etc/layercache/checks/signer.seed"
  }
}
```

[Startup](../../internal/cli/cloud_attestations.go) requires a dedicated
32-byte raw Ed25519 seed and the approved deployment JSON described below.
The public key must match the seed. The project, repository, numeric ID and
main default ref must match the same managed operator project. Invalid
signing configuration prevents startup. Keep the seed separate from session
keys and ordinary cache credentials. Pin only the public key in the planner.

Configure the [GitHub App](../github-app.md) on the same portal and use
**Verify & connect** for this one project. Until then only observation works.
Each planner batch opens a fresh single-repository installation session.
The portal rechecks the connection before signing and returning a receipt.
An installation lookup and a token request add two GitHub calls per batch.
No planner or policy changes are required.

An existing explicit `checkAttestations.githubReadTokenFile` selects the
legacy dedicated reader and takes precedence over the App. Its
reader loads its protected file on demand, sends only GET requests to the
configured repository at `api.github.com` and follows no redirects. A missing
file leaves PR observation available. Issuance and lookup require successful
independent GitHub reads, including for previously stored results. Replace
the file atomically for rotation. Never forward a job token or a personal
CLI session.

The existing [portal](../../internal/portal/portal.go) serves exactly the
three paths below with its existing host check. Receipt data lives under
`check-attestations` in the cloud data directory with a 64 MiB payload
limit. Up to eight requests share six concurrent GitHub reads. Excess
requests return 503. Concurrent checks from one planner job for the same
main commit, PR attempt, base, merge, tree, workflow and policy share
in-flight GitHub reads. Each request verifies its own OIDC identity, job ID,
runner labels, required steps and receipt. The five-check fixture needs ten
GitHub reads. Once the reads finish, a new request fetches fresh evidence,
including the latest workflow history, even on a receipt hit.

Start with all checks running. Confirm the full PR job records its signed
identity and a matching main push verifies each receipt alongside a fresh
successful check. Include a mismatch control before allowing skips. Disable
reuse in the planner before changing keys or policy. Remove the optional
block and restart the portal to remove all routes. A downgrade also needs
the previous configuration without this block. Preserve existing project
data and keys.

## HTTP contract

[NewHandler](../../internal/attest/http.go) takes a project configuration,
store, authenticated GitHub transport and private signing key. Construct it
only with trusted server dependencies. It registers no routes. The
[handler test](../../internal/attest/http_test.go) exports `config.json`
as a synthetic deployment example and `response.json` with `status`, `headers`
and a string `body` identical to `receipt.json`. These wrappers are for
testing. The HTTP request and response carry the JSON objects directly.

| Method and path | OIDC audience suffix | Operation |
| --- | --- | --- |
| `POST /v1/attestations/observe` | `/attestations/v1/observe` | Record the signed PR job identity only |
| `POST /v1/attestations/resolve` | `/attestations/v1/resolve` | Read or issue after checking GitHub |
| `POST /v1/attestations/lookup` | `/attestations/v1/read` | Read existing evidence only |

Use a fixed HTTPS origin without redirects, one `Authorization: Bearer <OIDC>`
header, `Content-Type: application/json` and the flat expected object for resolve and lookup.
No request fields specify a result, signing key or URL. Only a 200 response
with a verified DSSE envelope can support reuse. Responses set
`Cache-Control: no-store`. Invalid inputs return 400, 405, 413 or 415.
Missing or rejected credentials return 401 or 403. Ineligible, missing
or unavailable evidence returns 404. Treat every failure as a fresh run.
Bound header and body reads at the hosting server as well as the client.

Configuration contains `publicKey`, `maxAgeSeconds` (1 to 86,400) and
`policy`. The latter contains `project`, `repository`, `repositoryId`,
`workflow`, `policySha256`, `runnerEnvironment`, `labels` and `steps`.
For every check, `labels` supplies the exact sorted nonempty list of
permitted runner labels, without duplicates. The `steps` field maps
each eligible job name to required step names and exact positive counts.
The constructor checks the key pair, policy shape and required dependencies.
The operator must independently approve the policy digest and step mapping.
The example uses test digests and a disposable key. Never deploy either.

## Bind the full PR job to the merge

The aggregate `check` job on a full pull request sends exactly `{}` to
`observe` with its own GitHub OIDC token. Its audience is
`githubauth.ProjectAudience(project) + "/attestations/v1/observe"`. A 204
with no body records only the identity. No verdict is accepted. Missing
or rejected authorization returns 401 or 403, invalid JSON or fields return
400 and a full observation store returns 503. Observation failure leaves
the PR checks running normally and makes reuse unavailable.

The [observation](../../internal/attest/observation.go) requires the approved
repository name and ID, PR subject and event, `base_ref=main`,
`ref=refs/pull/N/merge`, approved workflow at that ref, matching `sha` and
`workflow_sha`, approved runner environment, run ID, attempt and
`check_run_id`. These appear in GitHub's
[discovery document](https://token.actions.githubusercontent.com/.well-known/openid-configuration).
The [Actions job](https://docs.github.com/en/rest/actions/workflow-jobs#get-a-job-for-a-workflow-run)
must report the exact `check_run_url` for that ID on the aggregate job.
This ID is independent of the Fallow job ID in the planner request.

GitHub uses [immutable subjects](https://docs.github.com/en/actions/reference/security/oidc#immutable-subject-claims)
for transferred repositories. The observer and main planner accept GitHub's
exact default `repo:OWNER/REPO` or `repo:OWNER@OWNER-ID/REPO@REPO-ID`
prefix with the required `:pull_request` or `:ref:refs/heads/main` suffix.
Both require the configured repository name and numeric ID in the signed
claims. The immutable prefix also has to match the signed owner name and
numeric owner ID. Keep the existing GitHub subject settings.

For a 403, operators can inspect `check_attestation_observation rejected=`
in the portal log. Each fixed category appears at most once per minute per
process. No token, claim value or upstream error is logged. The observer
uses only GitHub OIDC. The dedicated GitHub API credential is used later
for resolve and lookup.

Each registry retains up to 1,024 bindings in memory for two hours from
token issuance. Duplicate observations do not renew them. No token goes
into storage. Resolve and lookup require the same registry instance,
including for stored hits. A restart, eviction, missing claim, missing URL
or different PR number, merge, job or attempt requires fresh execution.
The CLI alone cannot establish that the observation is still present.
The synthetic issuer covers the protocol. Real runner claims and API
responses remain unqualified.

## On-demand resolution

The [in-process registry](../../internal/attest/registry.go) accepts
`Resolve(ctx, oidc, expected, maxAge)` or read-only
`Lookup(ctx, oidc, expected, maxAge)`. Both return verified envelope bytes
or an error. Resolve can issue and store a missing statement after successful
checks. This avoids starting another publisher job after auto-merge.
The HTTP handler allows four seconds from entry for resolve or lookup,
including body time, OIDC, GitHub and storage. Earlier caller deadlines win.
A timeout returns an empty miss. Work blocked on a shared request, file sync
or lock keeps its admission slot until it exits. Its diagnostic can arrive
later and show a longer duration. The caller must bound its own wait and
fall back to fresh execution. Relay allows five seconds including token
acquisition and network time.

[Shared GitHub reads](../../internal/attest/batch.go) have a separate
four-second deadline starting when the batch begins. Joining a batch
cannot extend its lifetime. Each HTTP request keeps its original deadline,
so one slow upload cannot shorten another request’s wait. If the provider
ignores cancellation at batch expiry, one worker keeps a slot until the
provider returns. Other workers release their slots immediately. When all
callers leave, the registry cancels and removes the batch. A later request
starts fresh after cancellation, expiry or completion.

Up to five GitHub reads overlap within one planner batch. The registry
still limits all batches to six simultaneous evidence reads. The latest
workflow history is fetched last. There are no retries. Independent staging
files can flush together. Each write still requires free-space admission,
a successful sync and a new reserve check before commit. Registry responses
require a current connection, a live exact observation and a fresh verified
receipt after storage.

### December 26 timing evidence

On [Relay #4891](https://github.com/relayphone/relay/pull/4891) the
[PR run](https://github.com/relayphone/relay/actions/runs/52017469168)
led to three sampled main resolutions under the old three-second deadline.

| Check | Evidence | Storage | Total | Server outcome |
| --- | ---: | ---: | ---: | --- |
| unit-audio | 2723 ms | 228 ms | 2965 ms | Issued |
| fallow | 2720 ms | 281 ms | 3015 ms | Deadline after storage |
| tooling | 2726 ms | 280 ms | 3021 ms | Deadline during storage |

No sample established a cause for unit or desktop. The logs do not
separate individual GitHub calls or disk operations.

A local HTTP experiment used the [sibling fixture](../../internal/attest/batch_test.go)
with these three checks, an ephemeral issuer and a fresh local store for
each batch. A Go overlay delayed session setup by 720 ms, each GitHub read
by 500 ms and each staged sync by 100 ms. These are simulated delays.
Three runs on [the previous version](https://github.com/layercompute/layercache/commit/44f74c26690f81fe7c3fdb59912e2cd8393d0b74)
finished in 3026, 3025 and 3024 ms with six of nine receipts verified.
The same experiment with overlapping reads and flushes finished in 2326,
2325 and 2325 ms with nine of nine verified.
After isolating caller deadlines, the same experiment took 2328, 2327
and 2332 ms with nine of nine verified. A virtual clock test gives one
caller two seconds and the other four. The first times out and the second
finishes at 2.4 seconds using one inventory in either arrival order. The
[flush test](../../internal/artifact/store_space_test.go) checks independent
flushes and reserve rejection. Confirm live results with the next eligible
planner and compare against fresh checks before claiming savings.

### Reading resolver diagnostics

For an opaque miss, operators can inspect `check_attestation_resolve` in
the service log. The configured job name appears only after policy and
planner verification. Each line gives a fixed result, whether the request
deadline expired, and elapsed milliseconds for OIDC, evidence (including
waiting on a shared GitHub read), receipt load, store and total resolution.
Zero can mean a phase was skipped or took less than one millisecond.
`issued` means a missing receipt was verified and stored. `hit` means the
existing receipt passed fresh checks. Neither proves the caller skipped work.
The result `runner_labels` means the PR job's sorted label list failed
the exact project policy before the digest check. `toolchain` means the
labels matched but toolchain digest verification failed. Earlier versions
reported both as `toolchain`. The result `step` means a required step was
missing, repeated the wrong number of times or unsuccessful. `github_read`
means the server could not obtain complete GitHub evidence. The response
stays empty on a miss.

Each registry accepts at most 64 samples per one-minute window, once per
job, result and deadline flag. A background writer holds at most 64 samples,
including the current write. A full queue drops new samples. Resolution
times exclude queue delay and output. These samples exclude request coordinates,
credentials and upstream errors. Use the planner's decisions for counts.

Configure the project on the server with its approved workflow path, runner
environment, policy digest, allowed checks and required step counts. Use a
dedicated server-held signing key and matching pinned public key, the GitHub
Actions OIDC verifier and an authenticated GitHub transport with read access
to Actions, contents and pull requests. The planner OIDC audience is
`githubauth.ProjectAudience(project) + "/attestations/v1/"` followed by
`resolve` or `read`. Caller-provided GitHub origins, tokens for ordinary
caches, PR OIDC tokens and developer claims cannot issue evidence.

1. The planner must verify the protected main push, exact event before SHA,
   first attempt, unchanged check semantics and non-forced update. It must
   derive toolchain and policy inputs independently. The server recomputes
   the toolchain digest before issuing or accepting stored evidence. This
   cannot prove equivalence of mutable external tools or services.
2. The server verifies main push OIDC, including repository ID, workflow
   and runner environment. It checks the main tree and base ancestry, one
   associated merged same-repository PR targeting main, and the observed PR number and verified
   GitHub test merge with exact base and PR head parents and tree. The
   workflow bytes at the base and test merge must have the same digest.
3. [GitHub evidence checks](../../internal/attest/github.go) require a
   successful `check` job with a successful full-only step named
   `Full PR <mergeSha>` derived from GitHub's SHA in the protected workflow.
   Relay's initial policy requires a successful `fallow` job, three
   successful `Run fallow-rs/fallow@v3` steps and one successful
   `Enforce test-import coverage gaps`. A PR artifact may suggest IDs only.
4. The newest workflow run for the PR head must be the same successful PR
   run and attempt, with the merged PR's head branch, even on a hit. A
   rerun retains its original run number. Every other listed run must be
   complete with an earlier `run_started_at` and an `updated_at` no later
   than the selected run's. Incomplete inventories, more than 100
   jobs or runs, and GitHub responses over 2 MiB fail closed. A new attempt
   after this read can invalidate a result. Resolve at planning time.
5. The registry checks the signature, identity, completion and freshness
   before returning any result. Immutable storage conflicts fail closed.

Before enabling reuse, qualify real OIDC claims, GitHub API response shapes,
protected workflow ownership, the full-only marker and identical Fallow
audit baselines. Measure lookup latency, timeouts, misses, runner minutes
and fresh-vs-reused outcomes in shadow mode. No live savings are established.

## Later reuse

Keep a separate input-only index for cross-commit candidate discovery once
each job has a complete declared input model. An ancestor or index entry
can locate evidence but cannot override missing or changed inputs. For
coalescing, limit a shared lookup to one project and identical inputs with
a short deadline. Each waiter still checks current authority, freshness
and the exact attempt. Never share a pass solely because work is in flight.
