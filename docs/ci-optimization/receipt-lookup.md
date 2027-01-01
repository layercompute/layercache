# Check a set of managed tasks before dispatch

Use one `layercache run` with an operator-controlled CLI and the existing Team
profile. Derive each [expectation and executor pin](managed-task-receipts.md#planner-contract)
independently of the candidate checkout.

```sh
layercache run --config "$PROFILE" -- layercache receipt lookup \
  --expect lint.json --trust lint.pin.json \
  --expect unit.json --trust unit.pin.json \
  --max-age 15m
```

Two to eight pairs opt into a batch. The first `--expect` uses the first
`--trust`, the second uses the second, and so on. Supply one pin file per
task, even when the executor is shared. Every task must match `TURBO_TEAM`
and name the same repository. Task names and receipt keys must be unique.
The CLI checks all plans and pins before any GET.

One scoped grant and one client serve the parallel lookups. Each task
[searches completion slots](managed-task-receipts.md#share-a-signed-candidate-through-team-storage)
newest first, continuing only on HTTP 404. All reads share a four-second
timeout. After the last read the CLI verifies signatures, task identities
and freshness at one common instant. The shared age limit defaults to
15 minutes and must be positive and at most one hour. Reaching either
the signed expiry or the age limit invalidates the receipt.

| Batch exit | Standard output | Meaning |
| --- | --- | --- |
| 0 | `{"verified":true,"keys":["<lint hex>","<unit hex>"]}` | Every task verified, in expectation order. |
| 3 | Empty | At least one task returned 404 for every eligible slot and every other candidate verified. |
| 1 | Empty | Invalid inputs, unavailable transport, timeout, or any untrusted, malformed or stale receipt, even alongside a miss. |

Accept only exit zero with the entire ordered array of independently
computed keys. Older CLIs can accept repeated flags and return only the
last key. Run fresh on any other outcome, including unexpected output or
an interrupted command. No subset is authorized. Required artifacts still
need their own retained handoff.

One pair keeps the original `{"key":"<hex>","verified":true}` output on
success and exit 1 with no verdict on a miss or error. When all slots
return 404, a single-key lookup reports `remote cache miss` only if all
responses were plain misses. If any included `X-LayerCache-Degraded`,
it reports `degraded receipt lookup` instead. A coordinator holding a
task lease must treat that diagnostic as unavailable. Both strict modes
can still verify a receipt in an older slot. The batch exit codes above
are unchanged. `receipt publish` and `receipt verify` operate on one task.

## Observe individual tasks

Add `--observe` to `receipt lookup` to see which tasks a coordinator
would need to run. Supply the same one to eight expectation and trust
pairs. The CLI uses the same scoped grant, concurrent reads and common
verification time. Exit zero means the report is available. It grants no
permission to skip work.

```json
{"observations":[{"key":"<first hex>","status":"verified","ageMs":0},{"key":"<second hex>","status":"miss"},{"key":"<third hex>","status":"unavailable"}]}
```

Check the entire ordered list against independently derived keys. Only
`verified` rows include the age in whole milliseconds since signed
completion. A `miss` requires a plain HTTP 404 for every eligible slot.
A 404 with `X-LayerCache-Degraded` stops the search for that task and
reports `unavailable`. Failed
reads, timeouts, expired or untrusted candidates return `unavailable`
for the affected tasks. Invalid input, client setup failure or caller
cancellation fails the command without a report.

Treat missing or unexpected output as unavailable. Never derive a future
expiry from the age. The signed deadline may be earlier. Repeat strict
verification of the full selection at the decision point, including after
waiting for workers. Keep required checks and artifact handoffs intact.
