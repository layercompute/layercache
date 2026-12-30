# Verify one managed task before dispatch

This offline CLI checks a candidate for one task. It has no signer, configured
executors, registry or scheduling authority. [GitHub check evidence](check-attestations.md)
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
