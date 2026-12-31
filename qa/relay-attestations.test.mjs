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

function miss(i, reason, attempt = 1, check = "fallow") {
  const s = sample(i, attempt);
  s.row = { mode: "observe", check, proven: false, reason, left_out: false,
    main: "success", outcome: `ran: ${typeof reason === "string" ? reason : "private"}` };
  return s;
}

function audioSample(i, prLabel, mainLabel, signed = true) {
  const s = sample(i);
  s.job.name = s.row.check = "unit-audio";
  s.job.labels = [mainLabel];
  s.job.steps = [
    step("Check native resource gates and audio verification"),
    step("Verify upstream celld and build completed-request retirement repair"),
    step("Build the Worker bundle used by the release image"),
    step("Prove the Worker on celld with real room audio"),
  ];
  if (!signed) s.row = { ...miss(i, "LayerCache answered 404", 1, "unit-audio").row, run: i };
  s.pr = { ...s.run, id: i, event: "pull_request", head_branch: "topic", head_sha: "b".repeat(40) };
  const common = { run_id: i, head_branch: s.pr.head_branch, head_sha: s.pr.head_sha };
  s.prJobs = [
    { ...s.gate, ...common, id: 20000 + i, steps: [step("Full PR " + "c".repeat(40))] },
    { ...structuredClone(s.job), ...common, id: 30000 + i, labels: [prLabel] },
  ];
  return s;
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
    for (const { run, gate, job, row, unavailable, pr, prJobs, pulls } of samples) {
      if (pulls && path === `commits/${run.head_sha}/pulls?per_page=2`) return pulls;
      if (pr && path === `actions/runs/${pr.id}`) return pr;
      if (pr && path === `actions/runs/${pr.id}/attempts/1/jobs?per_page=100`) {
        return { total_count: prJobs.length, jobs: prJobs };
      }
      if (path === `actions/runs/${run.id}/attempts/${run.run_attempt}/jobs?per_page=100`) {
        const jobs = job ? [gate, job] : [gate];
        return { total_count: jobs.length, jobs };
      }
      if (path === `actions/jobs/${gate.id}/logs`) {
        if (unavailable) throw new Error("private diagnostic");
        return log(command, "CHECK_NEEDS: private", "##[endgroup]", ...[row].flat().filter(Boolean).map(line));
      }
    }
    assert.fail("unexpected request");
  }, files);
  assert.equal(result.calls, calls);
  assert.doesNotMatch(JSON.stringify(result.observations), /private|Bearer/);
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

const xl = "celesto-xl", agent = "relay-agent37-4x";

test("audio accepts the resolver's exact Check paths, including the associated PR merge ref", async () => {
  const paths = ["", "@main", "@refs/heads/main", "@refs/pull/42/merge"];
  const samples = paths.map((suffix, i) => {
    const s = audioSample(i + 1, xl, xl);
    s.pr.path += suffix;
    return s;
  });
  const s = samples[3];
  s.pr.pull_requests = []; // GitHub can remove the association from a merged run.
  s.pulls = [{ number: 42, merged_at: since, merge_commit_sha: s.run.head_sha,
    head: { repo: repository, sha: s.pr.head_sha, ref: s.pr.head_branch }, base: { repo: repository, ref: "main" } }];
  const result = await report(samples);
  assert.equal(result.jobs["unit-audio"].current, 4);
  assert.equal(result.calls, 2 + 4 * samples.length + 1);
  for (const pulls of [[], [...s.pulls, ...s.pulls], [{ ...s.pulls[0], number: 43 }],
    [{ ...s.pulls[0], merge_commit_sha: s.pr.head_sha }],
    [{ ...s.pulls[0], head: { ...s.pulls[0].head, sha: s.run.head_sha } }]]) {
    const audio = (await report([{ ...s, pulls }])).jobs["unit-audio"];
    assert.deepEqual(audio.gaps, { unverifiedRunner: 1 });
  }
});

test("audio rejects other workflow files, unrelated refs and multiple suffixes", async () => {
  const paths = [".github/workflows/other.yml@main", ".github/workflows/check.yml@refs/heads/topic",
    ".github/workflows/check.yml@main@refs/heads/main", ".github/workflows/check.yml@",
    ".github/workflows/check.yml@refs/pull/42/head", ".github/workflows/check.yml@refs/pull/042/merge"];
  const samples = paths.map((path, i) => {
    const s = audioSample(i + 1, xl, xl);
    s.pr.path = path;
    return s;
  });
  const result = await report(samples);
  assert.deepEqual(result.jobs["unit-audio"].gaps, { unverifiedRunner: paths.length });
  assert.equal(result.calls, 2 + 3 * paths.length);
});

test("audio distinguishes an unsigned Agent37 pair from a signed runner change, in either direction", async () => {
  const samples = [
    audioSample(1, xl, agent), audioSample(2, agent, agent, false), audioSample(3, agent, xl),
    audioSample(4, agent, agent), audioSample(5, xl, xl), audioSample(6, xl, "celesto-large"),
    audioSample(7, xl, xl, false),
  ];
  const { jobs, calls } = await report(samples);
  const audio = jobs["unit-audio"];
  assert.equal(calls, 2 + samples.length * 4);
  assert.deepEqual(audio.evidence.map(e => e.job), [samples[4].job.id]);
  assert.deepEqual(audio.gaps, { incompatibleRunner: 4, miss: 2 });
  assert.deepEqual(audio.missReasons, { missingReceipt: 2 });
  assert.deepEqual(audio.runnerPairs.map(p => [p.prLabel, p.mainLabel, p.signed, p.policy]), [
    [xl, agent, true, "differentRunners"], [agent, agent, false, "outsidePolicy"],
    [agent, xl, true, "differentRunners"], [agent, agent, true, "outsidePolicy"],
    [xl, xl, true, "approved"], [xl, "celesto-large", true, "differentRunners"], [xl, xl, false, "approved"],
  ]);
});

test("audio requires unambiguous PR provenance and never publishes unfamiliar labels", async () => {
  const samples = Array.from({ length: 10 }, (_, i) => audioSample(i + 1, xl, xl));
  samples[0].pr.run_attempt = 2;
  samples[1].pr.head_repository = {};
  samples[2].pr.event = "push";
  samples[3].prJobs[1].run_id++;
  samples[4].prJobs[1].steps.pop();
  samples[5].prJobs.push(samples[5].prJobs[1]);
  samples[6].prJobs[0].steps[0].conclusion = "skipped";
  samples[7].prJobs[1].labels.push("private");
  samples[8].prJobs[1].labels = ["private"];
  samples[9].job.labels = ["Bearer private"];
  const { jobs } = await report(samples);
  assert.equal(jobs["unit-audio"].current, 0);
  assert.deepEqual(jobs["unit-audio"].gaps, { unverifiedRunner: samples.length });
  assert.doesNotMatch(JSON.stringify(jobs), /private|Bearer/);
});

test("a signed audio failure on another runner blocks readiness without comparing the platforms", async () => {
  const samples = Array.from({ length: 10 }, (_, i) => audioSample(i + 1, xl, xl));
  const failed = audioSample(11, xl, agent);
  failed.row.main = failed.job.conclusion = "failure";
  failed.row.outcome = "ran, main disagreed (failure)";
  const audio = (await report([...samples, failed])).jobs["unit-audio"];
  assert.equal(audio.current, 10);
  assert.equal(audio.meetsObservationTarget, false);
  assert.deepEqual(audio.disagreements, []);
  assert.equal(audio.runnerPairs.at(-1).main, "failure");
  failed.job.labels = [xl];
  assert.equal((await report([failed])).jobs["unit-audio"].disagreements.length, 1);
});

test("a retry without the signed failure's fresh audio job cannot clear the blocker", async () => {
  const samples = Array.from({ length: 11 }, (_, i) => audioSample(i + 1, xl, xl));
  const retry = audioSample(11, xl, xl);
  retry.run.run_attempt = retry.gate.run_attempt = 2;
  retry.gate.id++;
  retry.job = null;
  retry.row.main = "failure";
  retry.row.outcome = "ran, main disagreed (failure)";
  const audio = (await report([...samples, retry])).jobs["unit-audio"];
  assert.equal(audio.current, 10);
  assert.equal(audio.meetsObservationTarget, false);
  assert.deepEqual(audio.gaps, { invalid: 1 });
  assert.deepEqual(audio.disagreements, []);
});

test("signed pairs use the remaining reads before an older unsigned miss, preserving output order", async () => {
  const samples = [audioSample(1, agent, agent, false),
    ...Array.from({ length: 10 }, (_, i) => audioSample(i + 2, xl, xl)),
    ...Array.from({ length: 27 }, (_, i) => miss(i + 12, "no pull request Check marker on this base and tree", 1, "unit-audio"))];
  const result = await report(samples);
  const audio = result.jobs["unit-audio"];
  assert.equal(result.calls, 98);
  assert.equal(result.inspectedRuns, 38);
  assert.deepEqual(result.omitted, []);
  assert.equal(audio.current, 10);
  assert.equal(audio.meetsObservationTarget, true);
  assert.equal(audio.runnerPairs[0].pr, 1);
  assert.equal(audio.runnerPairs[0].policy, "unverified");
  assert.equal(audio.missReasons.missingReceipt, 1);
  const spare = (await report(samples.slice(0, -1))).jobs["unit-audio"];
  assert.equal(spare.current, 10);
  assert.equal(spare.runnerPairs[0].policy, "outsidePolicy");
});

test("PR reads cannot consume the main inventory budget or qualify an unverified pass", async () => {
  const samples = Array.from({ length: 48 }, (_, i) => audioSample(i + 1, xl, xl));
  const result = await report(samples);
  assert.equal(result.calls, 98);
  assert.deepEqual(result.omitted, []);
  assert.equal(result.inspectedRuns, 48);
  assert.deepEqual(result.jobs["unit-audio"].gaps, { unverifiedRunner: 48 });
  const audio = (await report(samples.slice(0, 38))).jobs["unit-audio"];
  assert.equal(audio.current, 10);
  assert.equal(audio.meetsObservationTarget, false);
  assert.deepEqual(audio.gaps, { unverifiedRunner: 28 });
});

test("classify first-attempt misses per signed job without changing qualification", async () => {
  const reasons = [
    "no pull request Check marker on this base and tree",
    "no pull request Check marker is current and from this repository",
    "no pull request Check passed on the same base and files",
    "GitHub's test merge is not of this base, head and tree",
    "the pull request changed the Check workflow",
    "the pull request did not run and pass it",
    'the pull request did not pass "Run fallow-rs/fallow@v3"',
    "LayerCache answered 404",
    "LayerCache answered 503",
    "GitHub Actions metadata returned 404",
    "GitHub's identity service answered 403",
    "the lookup failed (TimeoutError)",
    "a newer Check of the same pull request commit exists",
    "the receipt is not signed by the pinned key",
    "the pull request Check does not name the merge it tested",
  ];
  const misses = reasons.map((reason, i) => miss(i + 11, reason));
  const others = ["unit", "unit-audio", "tooling", "desktop"];
  misses[0].row = [misses[0].row, ...others.map(name => miss(11, "LayerCache answered 404", 1, name).row)];
  const { jobs } = await report([...batch(10), ...misses]);
  assert.deepEqual(jobs.fallow.missReasons, {
    missingCheckMarker: 1, invalidCheckMarker: 1, noMatchedBaseTree: 2, changedWorkflow: 1, jobNotRunOrPassed: 2,
    missingReceipt: 1, registryResponse: 1, githubMetadata: 1, githubIdentity: 1,
    lookupFailure: 1, policyWitness: 3,
  });
  assert.deepEqual(jobs.fallow.gaps, { miss: reasons.length });
  assert.equal(jobs.fallow.meetsObservationTarget, true);
  for (const name of others) {
    assert.deepEqual(jobs[name].missReasons, { missingReceipt: 1 });
    assert.equal(jobs[name].gaps.miss, 1);
  }
});

test("unknown and malicious miss details never become report keys or values", async () => {
  const reasons = [undefined, null, 404, ["LayerCache answered 404"], { toString: "private" },
    "__proto__", "constructor", "toString", "Bearer private", "LayerCache answered 404\nprivate",
    'the pull request did not pass "private"', "the lookup failed (private)"];
  const result = await report(reasons.map((reason, i) => miss(i + 1, reason)));
  assert.deepEqual(result.jobs.fallow.gaps, { miss: reasons.length });
  assert.deepEqual(result.jobs.fallow.missReasons, { unknown: reasons.length });
  assert.doesNotMatch(JSON.stringify(result), /private|__proto__|constructor|toString|Bearer/);
});

test("summarizing older observations or unrecognized categories still accounts for every miss", () => {
  const result = { fallow: "miss", unit: "miss", "unit-audio": "miss", tooling: "miss", desktop: "miss" };
  const observations = [
    { run: 1, attempt: 1, result },
    { run: 2, attempt: 1, result, missReasons: { fallow: "private", unit: "__proto__" } },
  ];
  const { jobs } = summarize({ observations, pending: [], omitted: [] });
  for (const job of Object.values(jobs)) {
    assert.deepEqual(job.missReasons, { unknown: 2 });
    assert.deepEqual(job.gaps, { miss: 2 });
  }
});

test("saved observations without both approved audio labels need to be collected again", () => {
  const result = { fallow: "miss", unit: "miss", tooling: "miss", desktop: "miss" };
  const pass = { pr: 1, job: 50, key: digest(1) };
  const observations = [
    { run: 101, attempt: 1, result: { ...result, "unit-audio": pass }, changed: [] },
    { run: 102, attempt: 1, result: { ...result, "unit-audio": "disagreement" } },
  ];
  const audio = summarize({ observations, pending: [], omitted: [] }).jobs["unit-audio"];
  assert.equal(audio.current, 0);
  assert.deepEqual(audio.disagreements, []);
  assert.deepEqual(audio.gaps, { unverifiedRunner: 2 });
});

test("only count a miss when it survives duplicate, retry and disagreement checks", async () => {
  const reason = "LayerCache answered 404";
  const duplicate = miss(1, reason);
  duplicate.row = [duplicate.row, duplicate.row];
  const missing = sample(2);
  missing.row = null;
  const conflict = sample(3, 2);
  conflict.row.main = "failure";
  const invalid = sample(4, 2);
  invalid.row.key = "bad";
  const missingRetry = sample(5, 2);
  missingRetry.row = null;
  const result = await report([
    duplicate, missing, miss(3, reason), conflict, miss(4, reason), invalid, miss(5, reason), missingRetry,
    miss(6, reason, 2), sample(7), miss(7, reason, 2),
    miss(8, reason), miss(8, "somebody ran this Check again", 2), miss(9, reason), sample(9, 2),
  ]);
  const { fallow } = result.jobs;
  assert.deepEqual(result.omitted, [101, 106]);
  assert.deepEqual(fallow.disagreements, [{ run: 103, gate: conflict.gate.id }]);
  assert.equal(fallow.current, 1);
  assert.deepEqual(fallow.gaps, { missing: 2, invalid: 1, missingFirstAttempt: 1, miss: 2 });
  assert.deepEqual(fallow.missReasons, { missingReceipt: 2 });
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
