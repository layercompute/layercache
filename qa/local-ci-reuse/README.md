# Local results available to CI acceptance

This command runs a real Turbo 2.10.12 client against an installed LayerCache
candidate. It creates loopback Team and Local Cache daemons, disposable git
clones and an external execution counter. No production cache or CI dispatch is
used. The command stops its daemons and removes its temporary directory.

```bash
pnpm --dir qa/fixtures/local-ci-reuse install --frozen-lockfile
go build -o /tmp/layercache-local-ci-reuse ./cmd/layercache
python3 qa/local-ci-reuse/run.py \
  --binary /tmp/layercache-local-ci-reuse \
  --turbo "$PWD/qa/fixtures/local-ci-reuse/node_modules/.bin/turbo" \
  --output /tmp/layercache-local-ci-reuse.json
```

Successful builds and tests publish with `run --sync-team --sync-timeout 10s`.
The cold publication and recovered fresh restore include 400 ms metadata delays
under the production two-second metadata budget. Offline confirmation retains a
one-second deadline. This acceptance checks reuse correctness; calibrated timing
tests remain separate.
Warm repetition and a fresh read-only consumer must restore byte-identical
outputs without executing tasks. Failed tests retain exit code 7 and run again.
Changing source, a declared dependency input, a declared environment variable
or the runtime's compatibility namespace must miss. Main's fresh-test profile
uses `--cache=local:,remote:` and must execute without storing task
artifacts.

Turbo 2.10.12 rejects combining `--force` and `--cache`. Empty read/write modes
already disable task-result caching and force actual execution.

The command also checks same-hash archives with different package-manager logs,
confirmation while unrelated uploads remain pending, offline local reuse and
durable queued publication after a daemon restart. Readiness must appear only
after Team confirms the completed tasks. JSON evidence contains native task
hashes, real Turbo summaries, execution counts, output digests, elapsed times
and publication warnings. It never contains daemon configuration or tokens.

Current candidates must retire verified immutable conflicts. When qualifying
the immutable beta.3 release only, pass `--allow-legacy-conflict-pins` to preserve
its known [#24](https://github.com/ziahamza/layercache/issues/24) limitation.
This exception does not weaken fresh restore, failed-test, input-change,
offline-recovery or archive-digest assertions.

The small fixture is an acceptance test, not a Phone performance benchmark.
`--keep-workspace` retains its isolated installation for diagnosis. Treat the
retained configuration files as temporary credentials.

## Smoke test an existing Team profile

Use a trusted LayerCache checkout, Node 24, pnpm 10.34.5 and a CLI with
[remote-only support](../../docs/self-serve-cloud.md#existing-projects-and-operator-password-sign-in).
Set `TEAM_PROFILE` to the absolute path of your existing remote-only Team
writer configuration and `PROJECT_CHECKOUT` to its clean repository checkout.
From the LayerCache root, run

```bash
pnpm --dir qa/fixtures/local-ci-reuse install --frozen-lockfile
node qa/local-ci-reuse/run-team-smoke.mjs --live \
  --config "$TEAM_PROFILE" --cwd "$PROJECT_CHECKOUT"
```

`--live` writes two small, uniquely keyed cache entries. The smoke checks
the CLI grant against the configured origin, project, repository and
compatibility. Choose a Team project explicitly. The Turbo grant alone
cannot distinguish Team from Personal membership.

Expect JSON with `passed: true` and execution counts **2, 0, 2**. The
[pinned Turbo fixture](../r2-native-oidc/README.md) must upload both tasks,
restore identical archives and outputs in a fresh Workspace with writes
disabled, then miss on a changed input. The smoke removes its temporary
Workspaces and leaves remote entries to normal eviction. Share only stdout.
This tests one writer's access. It does not prove a separate reader's
permissions or guarantee retention.

On Linux or macOS, supervise the launcher PID. It runs `layercache run`
in a private process group. SIGINT, SIGTERM, CLI cancellation or a three-minute
timeout stops the group before cleanup, with three seconds for graceful exit.
Cancellation cannot undo uploads already accepted by the server.

To check cancellation on loopback with synthetic credentials, install the
fixture above and run `LAYERCACHE_BIN=/absolute/path/to/layercache node --test qa/local-ci-reuse/team-smoke.test.mjs`.
