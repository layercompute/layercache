# Native Turbo action

The action and its tests are TypeScript. The Node 24 action runtime executes
erasable TypeScript directly, with no generated bundle. CI separately runs
strict typechecking because Node's type stripping does not check types.
The older setup action still supplies shared JavaScript OIDC helpers; this
change does not rewrite that existing implementation or the Go service.

This action connects Turbo directly to Team Cache. It requires no CLI download,
consumer script, extra npm dependency, or long-lived CI secret. Its tests belong
in this repository. Use `action/setup` instead when you also want a Layer Cache
local daemon and CLI.

```yaml
permissions:
  contents: read
  id-token: write
steps:
  - uses: actions/checkout@v4
  - uses: layercompute/layercache/action/turbo@7b5861df3db72882b4122dd66af5e87bb37a625e
    with:
      team-url: https://cache.example.com
      compatibility: linux-amd64-node24-schema1
  - run: pnpm turbo run build
```

The examples pin beta.8's reviewed source commit so workflow reruns use the same
action code. Repository visibility and action access must
permit the caller to use it. Configure the language tools
and dependencies as usual. The project defaults to the lowercase GitHub repository
identity. Choose compatibility explicitly; only compatible builds should share it.

Credentials default to 30 minutes. Authentication failures fail setup with a
redacted error. Invoke only for trusted workflows; this action does not decide
which repository events you trust. Do not use `pull_request_target` to execute
untrusted checkout contents. No Actions cache environment variables are changed.

Team Cache enforces write authority independently of the workflow step condition.
Turbo writes require the configured default branch and a signed GitHub `push`,
`workflow_dispatch`, or `schedule` event. Other refs/events get read-only
credentials. This prevents PRs from overwriting main's shared Turbo cache.
GitHub's signature, issuer, expiry, repository, and project audience are checked;
workflow filenames are not separately allowlisted. Project members and the cache
administrator remain trusted writers through their own credentials.

## Cache policy

Set the optional `cache-mode` input to control subsequent Turbo commands:

| Mode | `TURBO_CACHE` | Behavior |
| --- | --- | --- |
| `read-only` | `local:rw,remote:r` | Reuse workspace and Team Cache results; write only to the workspace cache. |
| `read-write` | `local:rw,remote:rw` | Reuse and publish results where the credential permits writes. |
| `fresh` | `local:,remote:` | Execute tasks without reading or writing either cache. |

Leaving the input unset exports no `TURBO_CACHE` value and preserves existing
behavior. Mode names are exact and case-sensitive. `read-write` does not grant
additional authority; the server still enforces the writer rules above.

Required PR checks can keep running their Turbo commands while reusing matching
results. To force fresh tasks on main, choose a policy in the workflow:

```yaml
- uses: layercompute/layercache/action/turbo@7b5861df3db72882b4122dd66af5e87bb37a625e
  with:
    team-url: https://cache.example.com
    compatibility: linux-amd64-node24-schema1
    cache-mode: ${{ github.ref == 'refs/heads/main' && 'fresh' || 'read-only' }}
- run: pnpm turbo run test build
```

Fresh mode still authenticates and collects run summaries. It applies to Turbo's
task-result caches; test runners and build tools may have their own caches.
An explicit Turbo `--cache` flag overrides `TURBO_CACHE`, so remove conflicting
flags when selecting policy through this input. See the
[Turbo cache options](https://turborepo.dev/docs/reference/run#--cache-options).

This action does not require Public Builds or a published CLI release. Turbo
keeps its ordinary local cache unless `cache-mode: fresh` disables it. Full Local
Cache management is provided by `action/setup`.

## Retry missing uploads on trusted main pushes

The optional `retry-tasks` input authorizes a second publication attempt for
specific tasks. It defaults to empty. Pin a revision containing this feature
before adding the input. The older example pins above predate it.

```yaml
with:
  team-url: https://cache.example.com
  compatibility: linux-amd64-node24-schema1
  cache-mode: read-write
  retry-tasks: |
    //#lint
    @acme/mobile#build
    @acme/mobile#test:unit
```

Use this only for trusted Linux pushes to `main` running unsigned Turbo
2.10.12 with the default `.turbo/cache` directory. Every listed task must
allow Team publication throughout the job. The action checks the final
`TURBO_CACHE=local:rw,remote:rw` policy. Summaries cannot prove per-command
overrides, so exclude tasks with different policies, signing, cache roots
or credentials. PRs, read-only and fresh jobs do not opt in.

After a successful report, the post step checks Team Cache for unique,
successful cache misses from the current commit. Only an unambiguous HTTP
404 permits a PUT of the original local archive. Metadata, timestamps,
file locations and compressed tar framing must match the supported layout.
The step never executes tasks or extracts archives. It allows up to 16
exact IDs, 8 MiB compressed and 32 MiB expanded per archive, 32 MiB of
uploads total and an eight-second network budget. The first network error
or rejected write stops retries. If capacity stays low through job end,
publication can still be lost. Keep required outputs in retained artifacts.

## Build-time reports

Setup enables `TURBO_RUN_SUMMARY=true`. Its post step submits new `.turbo/runs`
summaries to Team Cache, then prints eligible tasks, hits, misses and estimated
build time saved in the job log and step summary. The server persists those outcomes for period reports. Turbo
tasks satisfied by its own workspace cache are not credited to Layer Cache.
Missing timing stays unknown. These estimates are task/critical-path wall time,
not CPU savings or a measurement of the whole workflow's elapsed time.

Use the action once per job, after checkout and before Turbo commands. For Turbo
invoked below the workspace root, set `working-directory` to that workspace-relative
directory. Multiple Turbo commands at that same root are collected together.
Summaries from before setup are excluded. Commands overriding summary generation
or running at other roots are not reported by this action.

The post step obtains fresh GitHub OIDC credentials, so the initial Turbo token's
lifetime does not limit reporting. The service binds reports to the signed
repository, workflow run/attempt and check/job ID; matrix jobs cannot replace
each other's graphs. The submitted payload contains only task identities, graph,
cache outcome and timing fields, not the summary's environment or command data.
Team/Public source attribution requires server-observed artifact transfers.

Reports are bounded to 32 new summaries, 4,096 total tasks, 64 MiB of raw local
summary data per batch and an 8 MiB projected request, within a 24-hour job
window. Raw input maps and environment metadata stay on the runner. Missing
transit tasks in a native summary leave critical-path savings unknown; they do
not invalidate the observed task outcomes. Files must remain within the workspace
and may not be symlinks. Failed report collection, expired OIDC access or an older server without
the reporting endpoint produces a warning and does not change the build result.
Deploy the server update before expecting reports from this action revision.
