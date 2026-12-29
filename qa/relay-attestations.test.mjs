import assert from "node:assert/strict";
import test from "node:test";
import { collect, decisions, summarize } from "./relay-attestations.mjs";

const since = "2026-12-29T04:00:00Z", until = "2026-12-29T08:00:00Z";
const repository = { full_name: "relayphone/relay", id: 1367664458 };
const step = name => ({ name, status: "completed", conclusion: "success" });
const command = "##[group]Run node scripts/ci/check-scope.mjs --gate";
const log = (...messages) => messages.map(m => "2026-12-29T04:03:00.1234567Z " + m).join("\r\n");
const line = row => "check_attestation " + JSON.stringify(row);
const digest = i => i.toString(16).padStart(64, "0");

function sample(i, attempt = 1) {
  const run = {
    id: 100 + i, run_attempt: attempt, name: "Check", path: ".github/workflows/check.yml",
    head_sha: digest(i).slice(-40), event: "push", head_branch: "main", repository,
    head_repository: repository, created_at: since, status: "completed", conclusion: "success",
  };
  const common = {
    run_id: run.id, run_attempt: attempt, head_sha: run.head_sha, head_branch: "main",
    workflow_name: "Check", status: "completed", conclusion: "success",
  };
  const gate = { ...common, id: run.id * 10 + attempt, name: "check",
    steps: [step("Require every selected Check job")] };
  const job = { ...common, id: 10000 + gate.id, name: "fallow", labels: ["celesto-large"],
    steps: [...Array.from({ length: 3 }, () => step("Run fallow-rs/fallow@v3")),
      step("Enforce test-import coverage gaps")] };
  const row = {
    mode: "observe", check: "fallow", proven: true, reason: "a signed receipt covers the same files",
    key: digest(i), run: i, left_out: false, main: "success", outcome: "ran, main agreed",
  };
  return { run, gate, job, row };
}

function batch(n) {
  return Array.from({ length: n }, (_, i) => sample(i + 1));
}

async function report(samples, total, files = () => ["actions", "node", "package", "lock"]) {
  const runs = [...new Map(samples.map(s => [s.run.id, s.run])).values()];
  let calls = 0;
  const result = await collect({ since, until }, async path => {
    calls++;
    if (path === "git/ref/heads/main") return { object: { sha: "a".repeat(40) } };
    if (path.startsWith("actions/workflows/check.yml/runs?event=push&branch=main&")) {
      return { total_count: total ?? runs.length, workflow_runs: runs };
    }
    for (const { run, gate, job, row, unavailable } of samples) {
      if (path === `actions/runs/${run.id}/attempts/${run.run_attempt}/jobs?per_page=100`) {
        const jobs = job ? [gate, job] : [gate];
        return { total_count: jobs.length, jobs };
      }
      if (path === `actions/jobs/${gate.id}/logs`) {
        if (unavailable) throw new Error("private diagnostic");
        return log(command, "CHECK_NEEDS: private", "##[endgroup]", row ? line(row) : "");
      }
    }
    assert.fail("unexpected request");
  }, files);
  assert.equal(result.calls, calls);
  return summarize(result);
}

test("only compact decisions in the gate output count, never environment or PR observation lines", () => {
  const { row } = sample(1);
  const output = log(command, line(row), "##[endgroup]", "check_attestation_observation {}",
    "echo " + line(row), line(row), "##[group]Run another step", line(row));
  assert.deepEqual([...decisions(output).values()], [row]);
  for (const bad of [line(row), "check_attestation {", line(row).replace("{", '{"proven":false,')]) {
    assert.throws(() => decisions(log(command, "##[endgroup]", line(row), bad)));
  }
});

test("ten distinct current passes meet only that job's target, nine do not", async () => {
  const group = batch(10);
  group[0].run.conclusion = "failure"; // A different job failed.
  group[0].gate.conclusion = group[0].gate.steps[0].conclusion = "failure";
  const { jobs } = await report(group);
  assert.equal(jobs.fallow.current, 10);
  assert.equal(jobs.fallow.meetsObservationTarget, true);
  assert.equal(jobs.unit.meetsObservationTarget, false);
  assert.equal((await report(group.slice(1))).jobs.fallow.meetsObservationTarget, false);
});

test("a missing signed main result on either attempt blocks ten other agreements", async () => {
  for (const attempt of [1, 2]) {
    const group = batch(11);
    const retry = sample(11, 2);
    const missing = attempt === 1 ? group[10] : retry;
    missing.row.main = "missing";
    missing.row.outcome = "ran, main disagreed (missing)";
    missing.job = null;
    const { jobs: { fallow } } = await report([...group, retry]);
    assert.equal(fallow.meetsObservationTarget, false);
    assert.equal(fallow.current, 10);
    assert.equal(fallow.gaps.missing, 1);
  }
});

test("a disagreement survives a retry, and duplicate receipt, PR, job or head cannot add a pass", async () => {
  const group = batch(16);
  group[1].row.key = group[0].row.key;
  group[2].row.run = group[0].row.run;
  group[3].job.id = group[0].job.id;
  group[4].run.head_sha = group[4].gate.head_sha = group[4].job.head_sha = group[0].run.head_sha;
  const failed = group[5];
  failed.run.conclusion = failed.job.conclusion = failed.row.main = "failure";
  failed.row.outcome = "ran, main disagreed (failure)";
  const { jobs: { fallow } } = await report([...group, sample(6, 2), sample(7, 2)]);
  assert.equal(fallow.current, 11);
  assert.equal(fallow.gaps.duplicate, 4);
  assert.deepEqual(fallow.disagreements, [{ run: failed.run.id, gate: failed.gate.id }]);
  assert.equal(fallow.meetsObservationTarget, false);
});

test("retrying only another job leaves the first comparison intact", async () => {
  const group = batch(10);
  const retry = sample(10, 2);
  retry.row = null;
  const { jobs } = await report([...group, { ...retry, job: null }]);
  assert.equal(jobs.fallow.current, 10);
  assert.equal(jobs.fallow.meetsObservationTarget, true);
  // An allocated job without its decision still blocks readiness.
  assert.equal((await report([...group, retry])).jobs.fallow.meetsObservationTarget, false);
});

test("a partial retry repeats the comparison without adding fresh evidence", async () => {
  const retry = sample(1, 2);
  retry.job = null;
  const { jobs } = await report([sample(1), retry]);
  assert.equal(jobs.fallow.current, 1);
  assert.equal(jobs.fallow.evidence[0].gate, sample(1).gate.id);
});

test("misses, omissions, reduced work, incompatible runners and stale toolchains remain separate", async () => {
  const group = batch(8);
  group[0].row.proven = false;
  Object.assign(group[1].row, { mode: "enforce", left_out: true, main: "skipped" });
  group[2].row.main = "skipped";
  group[3].job.labels = ["warp-ubuntu-2404-x64-2x"];
  group[4].job.steps.shift();
  group[5].job.steps[1].conclusion = "skipped";
  group[6].job.steps.push(step("Run fallow-rs/fallow@v3"));
  const { jobs: { fallow } } = await report(group, undefined, (_, sha) => ["actions", "node", sha, "lock"]);
  assert.equal(fallow.current, 0);
  assert.equal(fallow.previousToolchain, 1);
  assert.deepEqual(fallow.evidence[0].changed, ["package.json"]);
  assert.deepEqual(fallow.gaps, { miss: 1, enforced: 1, unavailable: 1, incompatibleRunner: 1, incompleteSteps: 3 });
});

test("ambiguous evidence and inaccessible logs block the target and stay private", async () => {
  const group = batch(19);
  group[10].row.reason = "private";
  group[11].row.key = "bad";
  group[12].row.run = 0;
  group[13].row.left_out = "false";
  group[14].row.outcome = "left out";
  group[15].job.conclusion = "skipped";
  group[16].job.run_attempt++;
  group[17].gate.head_sha = "b".repeat(40);
  group[18].unavailable = true;
  const result = await report(group);
  assert.equal(result.jobs.fallow.gaps.invalid, 7);
  assert.equal(result.jobs.fallow.meetsObservationTarget, false);
  assert.deepEqual(result.omitted, [118, 119]);
  assert.doesNotMatch(JSON.stringify(result), /private|0000000000000/);
});

test("refuse non-main, wrong repository and dispatch inventories", async () => {
  for (const change of [{ head_branch: "topic" }, { head_repository: {} }, { event: "workflow_dispatch" },
    { path: "other.yml" }, { run_attempt: 0 }]) {
    const s = sample(1);
    Object.assign(s.run, change);
    await assert.rejects(report([s]));
  }
});

test("cap calls, expose truncation and skip pending or cancelled pushes", async () => {
  const group = batch(100);
  group[0].run.conclusion = "cancelled";
  group[1].run.status = "in_progress";
  const result = await report(group, 101);
  assert.equal(result.calls, 98);
  assert.equal(result.truncated, true);
  assert.equal(result.cancelled, 1);
  assert.deepEqual(result.pending, [102]);
  assert.equal(result.omitted.length, 50);
  assert.equal(result.jobs.fallow.meetsObservationTarget, false);
});
