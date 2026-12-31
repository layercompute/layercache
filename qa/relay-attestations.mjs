// Read Relay's main Check aggregates and audio job metadata. The planner verifies DSSE.
import { execFile } from "node:child_process";
import { parseArgs, promisify } from "node:util";
import { pathToFileURL } from "node:url";

const exec = promisify(execFile);
const repo = "relayphone/relay";
const workflow = ".github/workflows/check.yml";
const migration = "2026-12-28T09:41:46Z";
const inputs = [".github/actions", ".node-version", "package.json", "pnpm-lock.yaml"];
// Relay scripts/ci/check-attestation.mjs at a26dab0d5c and the approved project labels.
const checks = {
  unit: ["celesto-xl", {
    "Verify production admission through both real CLI entrypoints": 1,
    "Verify Linux local-auth lock recovery and owned shutdown": 1,
    "Run unit integration and rollback proofs": 1,
    "Preserve the WhatsApp worker isolation receipt": 1,
  }],
  "unit-audio": ["celesto-xl", {
    "Check native resource gates and audio verification": 1,
    "Verify upstream celld and build completed-request retirement repair": 1,
    "Build the Worker bundle used by the release image": 1,
    "Prove the Worker on celld with real room audio": 1,
  }],
  tooling: ["celesto-memory", {
    "Check release runtime contracts": 1,
    "Check native release tooling without signing credentials": 1,
  }],
  fallow: ["celesto-large", {
    "Run fallow-rs/fallow@v3": 3,
    "Enforce test-import coverage gaps": 1,
  }],
  desktop: ["celesto-memory", {
    "Run xvfb-run -a pnpm --filter @phone-app/desktop test:e2e": 1,
  }],
};

const positive = n => Number.isSafeInteger(n) && n > 0;
const sha = value => typeof value === "string" && /^[a-f0-9]{40}$/.test(value);
const own = r => r?.full_name === repo && r.id === 1367664458;
const utc = ms => new Date(ms).toISOString().slice(0, 19) + "Z";
const stamp = value => typeof value === "string" && Number.isFinite(Date.parse(value)) &&
  utc(Date.parse(value)) === value;

function requireEvidence(ok) {
  if (!ok) throw new Error("Missing or ambiguous evidence");
}

async function github(path) {
  const { stdout } = await exec("gh", ["api", "--hostname", "github.com", "--method", "GET",
    "--allow-escape-sequences", `repos/${repo}/${path}`], {
    timeout: 20000, maxBuffer: path.endsWith("/logs") ? 1024 ** 2 : 4 * 1024 ** 2,
  });
  return path.endsWith("/logs") ? stdout : JSON.parse(stdout);
}

async function toolchain(dir, commit) {
  requireEvidence(sha(commit));
  const { stdout } = await exec("git", ["-C", dir, "ls-tree", "--full-tree", commit, "--", ...inputs], {
    timeout: 5000, env: { ...process.env, GIT_NO_LAZY_FETCH: "1", GIT_NO_REPLACE_OBJECTS: "1" },
  });
  const entries = stdout.trimEnd().split("\n");
  requireEvidence(entries.length === inputs.length && inputs.every((path, i) =>
    entries[i].startsWith(i ? "100644 blob " : "040000 tree ") && entries[i].endsWith("\t" + path)));
  return entries;
}

export function decisions(log) {
  const rows = new Map();
  let gate = false, output = false, seen = false;
  for (const line of log.split(/\r?\n/)) {
    const message = line.match(/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d+Z (.*)$/)?.[1];
    if (!message) continue;
    if (message.startsWith("##[group]")) {
      gate = message === "##[group]Run node scripts/ci/check-scope.mjs --gate";
      if (gate) requireEvidence(!seen);
      seen ||= gate;
      output = false;
    }
    if (gate && message === "##[endgroup]") output = true;
    if (!output || !message.startsWith("check_attestation ")) continue;
    const raw = message.slice("check_attestation ".length);
    const row = JSON.parse(raw);
    // Relay emits compact JSON. Reject repeated members as well as duplicate decisions.
    requireEvidence(JSON.stringify(row) === raw && typeof row.check === "string" && Object.hasOwn(checks, row.check) &&
      !rows.has(row.check) && typeof row.proven === "boolean");
    rows.set(row.check, row);
  }
  requireEvidence(seen);
  return rows;
}

function complete(job, run, attempt) {
  return positive(job.id) && job.run_id === run.id && job.run_attempt === attempt &&
    job.head_sha === run.head_sha && job.head_branch === run.head_branch && job.workflow_name === "Check" &&
    job.status === "completed";
}

function stepsPassed(job, required) {
  return Object.entries(required).every(([name, count]) => {
    const matches = job.steps.filter(step => step.name === name);
    return matches.length === count && matches.every(s => s.status === "completed" && s.conclusion === "success");
  });
}

// Recognizing a routing label here never approves it for receipt qualification.
function audioLabel(job) {
  const labels = job?.labels;
  return Array.isArray(labels) && labels.length === 1 &&
    ["celesto-large", "celesto-xl", "relay-agent37-4x"].includes(labels[0]) ? labels[0] : "unknown";
}

async function checkPRWorkflow(run, mainHead, api) {
  requireEvidence(typeof run.path === "string");
  const [file, ref, extra] = run.path.split("@");
  requireEvidence(file === workflow && extra === undefined);
  if (ref === undefined || ref === "main" || ref === "refs/heads/main") return;
  requireEvidence(/^refs\/pull\/[1-9]\d*\/merge$/.test(ref));
  // Match the resolver's commit association. Merged runs can have an empty pull_requests array.
  const pulls = await api(`commits/${mainHead}/pulls?per_page=2`);
  requireEvidence(Array.isArray(pulls) && pulls.length === 1);
  const [pr] = pulls;
  requireEvidence(positive(pr.number) && ref === `refs/pull/${pr.number}/merge` &&
    stamp(pr.merged_at) && pr.merge_commit_sha === mainHead && pr.base?.ref === "main" &&
    own(pr.base.repo) && own(pr.head?.repo) && pr.head.sha === run.head_sha && pr.head.ref === run.head_branch);
}

async function prAudioLabel(id, mainHead, api) {
  const run = await api(`actions/runs/${id}`);
  // The aggregate records the PR run ID without its attempt. Never guess after a rerun.
  requireEvidence(run.id === id && run.run_attempt === 1 && run.event === "pull_request" &&
    run.name === "Check" && own(run.repository) &&
    own(run.head_repository) && sha(run.head_sha) && typeof run.head_branch === "string" && run.head_branch &&
    run.status === "completed" && run.conclusion === "success");
  await checkPRWorkflow(run, mainHead, api);
  const { total_count, jobs } = await api(`actions/runs/${id}/attempts/1/jobs?per_page=100`);
  requireEvidence(total_count === jobs.length && jobs.length <= 100);
  const passed = name => {
    const matches = jobs.filter(j => j.name === name);
    requireEvidence(matches.length === 1 && complete(matches[0], run, 1) && matches[0].conclusion === "success");
    return matches[0];
  };
  const gate = passed("check"), job = passed("unit-audio");
  const markers = gate.steps.filter(s => /^Full PR [a-f0-9]{40}$/.test(s.name));
  requireEvidence(gate.id !== job.id && markers.length === 1 && markers[0].status === "completed" &&
    markers[0].conclusion === "success" && stepsPassed(job, checks["unit-audio"][1]));
  return audioLabel(job);
}

async function checkAudioRunners(observation, api) {
  const pair = observation.audio;
  try {
    pair.prLabel = await prAudioLabel(pair.pr, observation.head, api);
  } catch {
    // Missing metadata or exhausted read budget affects only the audio comparison.
    pair.prLabel = "unknown";
  }
  pair.policy = pair.prLabel === "unknown" || pair.mainLabel === "unknown" ? "unverified" :
    pair.prLabel !== pair.mainLabel ? "differentRunners" :
    pair.prLabel !== checks["unit-audio"][0] ? "outsidePolicy" : "approved";
  if (!pair.signed || pair.policy === "approved") return;
  // Keep a signed failure blocking even when no runner comparison is possible.
  observation.result["unit-audio"] = observation.result["unit-audio"] === "disagreement" ? "invalid" :
    pair.policy === "unverified" ? "unverifiedRunner" : "incompatibleRunner";
}

// Relay's planner, registry and receipt verifier at beed4a7239. Keep log text
// out of observations, including step names, HTTP statuses and error names.
const missCategories = {
  missingCheckMarker: reason => reason === "no pull request Check marker on this base and tree",
  invalidCheckMarker: reason => reason === "no pull request Check marker is current and from this repository",
  noMatchedBaseTree: reason => reason === "no pull request Check passed on the same base and files" ||
    reason === "GitHub's test merge is not of this base, head and tree",
  changedWorkflow: reason => reason === "the pull request changed the Check workflow",
  jobNotRunOrPassed: (reason, required) => reason === "the pull request did not run and pass it" ||
    Object.keys(required).some(step => reason === `the pull request did not pass "${step}"`),
  // Resolve also returns 404 for ineligible or unavailable evidence.
  missingReceipt: reason => reason === "LayerCache answered 404" || reason === "no receipt",
  registryResponse: reason => /^LayerCache answered (?:\d{3}|too much)$/.test(reason),
  githubIdentity: reason => /^GitHub's identity service answered (?:\d{3}|too much)$/.test(reason),
  githubMetadata: reason => /^GitHub Actions metadata returned \d{3}$/.test(reason),
  lookupFailure: reason => /^the lookup failed \((?:AbortError|TimeoutError|TypeError|SyntaxError|Error)\)$/.test(reason),
  policyWitness: reason => [
    "main's tree lacks a workflow or toolchain file",
    "the pull request Check does not name the merge it tested",
    "GitHub shows no pull request for this commit, or not yet",
    "main did not get this commit from the pull request that was tested",
    "GitHub's list does not show this Check as passed, or not yet",
    "a newer Check of the same pull request commit exists",
    "GitHub does not say which runner the pull request used",
    "this job may not request a GitHub identity",
    "GitHub's identity address is not secure",
    "GitHub gave no identity",
    "no LayerCache key is pinned here",
    "the expected receipt is incomplete",
    "the receipt is not strict Base64",
    "the receipt is too large",
    "the receipt is not signed by the pinned key",
    "the receipt's signature is wrong",
    "the receipt has no valid time",
    "the receipt is for something else",
    "the receipt is not valid at this time",
    "the receipt names another time than GitHub",
  ].includes(reason),
};

function missReason(reason, required) {
  if (typeof reason !== "string") return "unknown";
  return Object.keys(missCategories).find(key => missCategories[key](reason, required)) ?? "unknown";
}

async function inspect(run, attempt, api, changedInputs) {
  const { total_count, jobs } = await api(`actions/runs/${run.id}/attempts/${attempt}/jobs?per_page=100`);
  requireEvidence(total_count === jobs.length && jobs.length <= 100);
  const gates = jobs.filter(j => j.name === "check");
  requireEvidence(gates.length === 1 && complete(gates[0], run, attempt));
  const gate = gates[0];
  const gateSteps = gate.steps.filter(s => s.name === "Require every selected Check job");
  requireEvidence(gateSteps.length === 1 && gateSteps[0].status === "completed" &&
    ["success", "failure"].includes(gateSteps[0].conclusion));
  const rows = decisions(await api(`actions/jobs/${gate.id}/logs`));
  const result = {}, missReasons = {};
  for (const [name, [label, required]] of Object.entries(checks)) {
    const row = rows.get(name);
    const matching = jobs.filter(j => j.name === name);
    const job = matching[0];
    if (!row && attempt > 1 && !matching.length) {
      result[name] = "unselected";
      continue;
    }
    if (!row) {
      result[name] = matching.length === 1 && job.conclusion === "skipped" ? "skipped" : "missing";
      continue;
    }
    if (!row.proven) {
      result[name] = "miss";
      if (attempt === 1) missReasons[name] = missReason(row.reason, required);
      continue;
    }
    if (row.mode !== "observe" || row.left_out !== false) {
      result[name] = row.mode === "enforce" && row.left_out === true ? "enforced" : "invalid";
      continue;
    }
    if (Object.keys(row).length !== 9 || !positive(row.run) || row.run >= run.id || typeof row.key !== "string" ||
        !/^[a-f0-9]{64}$/.test(row.key) || row.reason !== "a signed receipt covers the same files") {
      result[name] = "invalid";
    } else if (row.main === "failure") {
      result[name] = "disagreement";
    } else if (row.main === "missing") {
      result[name] = "missing";
    } else if (row.main !== "success") {
      result[name] = ["skipped", "cancelled"].includes(row.main) ? "unavailable" : "invalid";
    } else if (attempt > 1 && !matching.length) {
      // Partial reruns can repeat an earlier result without allocating a job.
      result[name] = "inherited";
    } else if (row.outcome !== "ran, main agreed" || matching.length !== 1 ||
        !complete(job, run, attempt) || job.conclusion !== "success") {
      result[name] = "invalid";
    } else if (!stepsPassed(job, required)) {
      result[name] = "incompleteSteps";
    } else if (job.labels?.length !== 1 || job.labels[0] !== label) {
      result[name] = "incompatibleRunner";
    } else {
      result[name] = { pr: row.run, key: row.key, job: job.id };
    }
  }
  const signed = Object.values(result).filter(v => typeof v === "object");
  requireEvidence(new Set(signed.map(v => v.pr)).size <= 1 &&
    new Set(signed.map(v => v.key)).size === signed.length);
  const row = rows.get("unit-audio"), verdict = result["unit-audio"];
  const firstPair = attempt === 1 && (typeof verdict === "object" || verdict === "incompatibleRunner" ||
    missReasons["unit-audio"] === "missingReceipt");
  let audio;
  if ((firstPair || verdict === "disagreement") && row.mode === "observe" && row.left_out === false &&
      positive(row.run) && row.run < run.id) {
    const matches = jobs.filter(j => j.name === "unit-audio");
    const job = matches[0];
    const fresh = matches.length === 1 && complete(job, run, attempt) && job.conclusion === row.main &&
      ["success", "failure"].includes(row.main);
    audio = { pr: row.run, signed: row.proven, main: fresh ? row.main : "unknown",
      mainLabel: fresh ? audioLabel(job) : "unknown" };
  }
  return { run: run.id, attempt, gate: gate.id, head: run.head_sha, result, missReasons, audio,
    changed: signed.length ? await changedInputs(run.head_sha) : [] };
}

export async function collect({ relay, until = utc(Date.now()),
    since = utc(Math.max(Date.parse(migration), Date.parse(until) - 8 * 3600000)) },
    request = github, files = toolchain) {
  requireEvidence(stamp(since) && stamp(until) && since >= migration && since <= until);
  let calls = 0;
  async function api(path) {
    requireEvidence(calls < 98);
    calls++;
    return request(path);
  }
  const main = (await api("git/ref/heads/main")).object.sha;
  const current = await files(relay, main);
  const { total_count: total, workflow_runs: runs } = await api(
    "actions/workflows/check.yml/runs?event=push&branch=main&per_page=100&created=" +
    encodeURIComponent(since + ".." + until));
  requireEvidence(Number.isSafeInteger(total) && total >= 0 && runs.length === Math.min(100, total) &&
    new Set(runs.map(r => r.id)).size === runs.length);
  const pending = [], cancelled = [], omitted = [], attempts = [];
  for (const run of runs) {
    requireEvidence(positive(run.id) && positive(run.run_attempt) && sha(run.head_sha) &&
      run.name === "Check" && run.path === workflow && run.event === "push" &&
      run.head_branch === "main" && own(run.repository) && own(run.head_repository) &&
      stamp(run.created_at) && run.created_at >= since && run.created_at <= until);
    if (run.status !== "completed") pending.push(run.id);
    else if (run.conclusion === "cancelled") cancelled.push(run.id);
    else if (!["success", "failure"].includes(run.conclusion)) omitted.push(run.id);
    // A rerun can obscure the original comparison even if the rerun was cancelled.
    const last = run.status === "completed" && ["success", "failure"].includes(run.conclusion)
      ? run.run_attempt : run.run_attempt - 1;
    if (attempts.length + last > 48) {
      omitted.push(run.id);
      continue;
    }
    for (let attempt = 1; attempt <= last; attempt++) attempts.push({ run, attempt });
  }
  const observations = [];
  async function changedInputs(head) {
    const observed = await files(relay, head);
    return inputs.filter((_, i) => observed[i] !== current[i]);
  }
  async function worker() {
    while (attempts.length) {
      const { run, attempt } = attempts.shift();
      try {
        observations.push(await inspect(run, attempt, api, changedInputs));
      } catch {
        omitted.push(run.id);
      }
    }
  }
  await Promise.all([worker(), worker(), worker()]);
  observations.sort((a, b) => a.run - b.run || a.attempt - b.attempt);
  // Keep the main inventory complete, then prioritize signed comparisons over miss diagnostics.
  for (const signed of [true, false]) {
    for (const observation of observations) {
      if (observation.audio?.signed === signed) await checkAudioRunners(observation, api);
    }
  }
  return { since, until, main, total, calls, pending, cancelled: cancelled.length, omitted: [...new Set(omitted)].sort(),
    truncated: total > runs.length, observations };
}

// A failed comparison survives a successful retry. An inherited plan cannot add
// a second pass, and an unavailable first attempt cannot be reconstructed.
export function summarize({ observations, ...window }) {
  const runs = Map.groupBy(observations, o => o.run);
  const jobs = {};
  const completeWindow = !window.truncated && !window.omitted.length && !window.pending.length;
  for (const name of Object.keys(checks)) {
    const evidence = [], disagreements = [], gaps = {}, missReasons = {};
    const keys = new Set(), prs = new Set(), heads = new Set(), ids = new Set();
    function gap(reason) {
      gaps[reason] = (gaps[reason] ?? 0) + 1;
    }
    for (const [run, attempts] of runs) {
      // Recheck stored observations against today's approved label. Older reports
      // recorded only the main runner and cannot establish a comparable pair.
      if (name === "unit-audio" && attempts.some(({ result, attempt, audio }) =>
        (result[name] === "disagreement" || (attempt === 1 && typeof result[name] === "object")) &&
        (audio?.signed !== true || audio.prLabel !== checks[name][0] || audio.mainLabel !== checks[name][0]))) {
        gap("unverifiedRunner");
        continue;
      }
      const conflict = attempts.find(o => o.result[name] === "disagreement");
      if (conflict) {
        disagreements.push({ run, gate: conflict.gate });
        continue;
      }
      if (attempts.some(o => o.result[name] === "invalid")) {
        gap("invalid");
        continue;
      }
      if (attempts.some(o => o.result[name] === "missing")) {
        gap("missing");
        continue;
      }
      const first = attempts.find(o => o.attempt === 1);
      if (!first) {
        gap("missingFirstAttempt");
        continue;
      }
      const row = first.result[name];
      if (typeof row === "string") {
        gap(row);
        if (row === "miss") {
          const reason = first.missReasons?.[name];
          const key = typeof reason === "string" && Object.hasOwn(missCategories, reason) ? reason : "unknown";
          missReasons[key] = (missReasons[key] ?? 0) + 1;
        }
        continue;
      }
      if (keys.has(row.key) || prs.has(row.pr) || heads.has(first.head) || ids.has(row.job)) {
        gap("duplicate");
        continue;
      }
      keys.add(row.key);
      prs.add(row.pr);
      heads.add(first.head);
      ids.add(row.job);
      evidence.push({ run, gate: first.gate, pr: row.pr, job: row.job, changed: first.changed });
    }
    const current = evidence.filter(e => !e.changed.length).length;
    jobs[name] = {
      current, previousToolchain: evidence.length - current, disagreements, gaps, missReasons, evidence,
      meetsObservationTarget: completeWindow && !gaps.invalid && !gaps.missing && !gaps.missingFirstAttempt &&
        !gaps.unverifiedRunner && !disagreements.length && current >= 10,
    };
  }
  jobs["unit-audio"].runnerPairs = observations.filter(o => o.audio)
    .map(({ run, attempt, audio }) => ({ run, attempt, ...audio }));
  return { ...window, inspectedRuns: runs.size, jobs };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    const { values } = parseArgs({ options: {
      relay: { type: "string" }, since: { type: "string" }, until: { type: "string" },
    } });
    requireEvidence(values.relay);
    console.log(JSON.stringify(summarize(await collect(values)), null, 2));
  } catch {
    // Never echo GitHub responses, commands or raw log lines, even on failure.
    console.error("Observation unavailable. Check gh access, Relay history and UTC bounds. " +
      "Usage: node qa/relay-attestations.mjs --relay PATH [--since UTC] [--until UTC]");
    process.exitCode = 1;
  }
}
