// Test-only interoperability fixture. No external keys, tasks or pass flags.
import assert from "node:assert/strict";
import { execFile, execFileSync, spawnSync } from "node:child_process";
import { createHash, generateKeyPairSync, sign } from "node:crypto";
import { once } from "node:events";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { promisify } from "node:util";

const binary = process.argv[2];
assert.ok(binary, "usage: node qa/local-ci-reuse/receipt.mjs PATH_TO_LAYERCACHE");
const sha = value => createHash("sha256").update(value).digest("hex");
const digest = file => sha(readFileSync(file));
const command = [process.execPath, "--test", "qa/relay-attestations.test.mjs"];
const task = {
  project: "github.com/layercompute/layercache",
  repository: "layercompute/layercache",
  task: "qa/relay-attestations",
  command,
  inputsSha256: digest(command[2]),
  dependenciesSha256: digest("qa/relay-attestations.mjs"),
  toolchainSha256: digest(process.execPath),
  platform: process.platform + "-" + process.arch,
  policySha256: digest(new URL(import.meta.url)),
};
const predicateType = "https://layercache.com/attestations/managed-task/v1";
const key = sha([predicateType, task.project, task.repository, task.task, task.inputsSha256,
  task.dependenciesSha256, task.toolchainSha256, task.platform, task.policySha256, ...command].join("\0"));
const dir = mkdtempSync(join(tmpdir(), "managed-receipt-"));
function file(name, value) {
  const path = join(dir, name);
  writeFileSync(path, JSON.stringify(value), { mode: 0o600 });
  return path;
}

// Exercise the same hosted wrapper as Relay, including a revoked grant.
async function checkHostedLookup(expected, trust, envelope) {
  const requests = [];
  const auth = "/v1/auth/github/exchange";
  const observations = "/v1/executions/observations";
  let revoked = false;
  let degraded = false;
  const server = createServer((request, response) => {
    requests.push(request.method + " " + request.url);
    request.resume();
    if (request.url === auth && !revoked) {
      response.end(JSON.stringify({
        teamToken: "fixture-team", expiresAt: new Date(Date.now() + 3600000),
        runId: "fixture-run", workspaceId: "fixture-workspace",
        nativeTokens: { turbo: "fixture-turbo", actions: "actions", nx: "nx", gradle: "gradle" },
        executionObservations: { version: 1, path: observations },
      }));
    } else if (request.url.startsWith("/v8/artifacts/lc-receipt-v1-") &&
               request.headers.authorization === "Bearer fixture-turbo") {
      if (degraded) response.writeHead(404, { "X-LayerCache-Degraded": "remote-read-failed" }).end();
      else if (request.url.includes("-" + key + "-")) response.end(readFileSync(envelope));
      else response.writeHead(404).end();
    } else {
      response.writeHead(403).end();
    }
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  try {
    const cli = resolve(binary);
    const gh = join(dir, "gh");
    writeFileSync(gh, "#!/bin/sh\nprintf fixture-github\n", { mode: 0o700 });
    const config = join(dir, "client.json");
    const options = {
      cwd: dir, timeout: 8000,
      env: { HOME: dir, TMPDIR: dir, PATH: "/usr/bin:/bin", GOMAXPROCS: "2", GIT_CEILING_DIRECTORIES: dirname(dir) },
    };
    execFileSync(cli, ["setup", "--config", config, "--non-interactive", "--remote-only",
      "--team-url", "http://127.0.0.1:" + server.address().port, "--project", task.project,
      "--actions-repository", task.repository], options);
    file("client.json", { ...JSON.parse(readFileSync(config)), githubCliPath: gh });
    const lookup = (child, extra = []) => promisify(execFile)(cli, ["run", "--config", config, "--",
      child, "receipt", "lookup", "--expect", expected, "--trust", trust, ...extra], options);
    assert.deepEqual(JSON.parse((await lookup(cli)).stdout), { verified: true, key });
    assert.equal(requests.length, 2, requests.join(", "));
    assert.equal(requests[0], "POST " + auth);
    assert.ok(requests[1].startsWith("GET /v8/artifacts/lc-receipt-v1-" + key + "-"));

    // One verified hit and four missing tasks must yield no partial verdict.
    const pin = JSON.parse(readFileSync(trust));
    const extra = [1, 2, 3, 4].flatMap(i => {
      const name = "fixture/missing-" + i;
      return ["--expect", file("task-" + i, { ...task, task: name }),
        "--trust", file("pin-" + i, { ...pin, task: name })];
    });
    requests.length = 0;
    await assert.rejects(lookup(cli, extra), error => error.code === 3 && error.stdout === "");
    assert.equal(requests[0], "POST " + auth);
    assert.equal(requests.length, 10); // One exchange, one hit, two slots per miss.
    assert.ok(requests.slice(1).every(req => req.startsWith("GET /v8/artifacts/lc-receipt-v1-")));
    assert.equal(new Set(requests.slice(1).map(req => req.slice(0, req.lastIndexOf("-")))).size, 5);

    requests.length = 0;
    const observed = JSON.parse((await lookup(cli, ["--observe", ...extra])).stdout);
    assert.deepEqual(Object.keys(observed), ["observations"]);
    assert.equal(observed.observations.length, 5);
    const [hit, ...misses] = observed.observations;
    assert.ok(Number.isInteger(hit.ageMs) && hit.ageMs >= 0);
    assert.deepEqual(hit, { key, status: "verified", ageMs: hit.ageMs });
    for (const [i, miss] of misses.entries()) {
      const expectedKey = execFileSync(cli, ["receipt", "key", "--expect", extra[i * 4 + 1]], options);
      assert.deepEqual(miss, { key: expectedKey.toString().trim(), status: "miss" });
    }
    assert.equal(requests.length, 10);
    assert.equal(requests[0], "POST " + auth);

    // The operator dispatches only on a confirmed single-task miss under its lease.
    degraded = true;
    requests.length = 0;
    await assert.rejects(lookup(cli), error => error.code === 1 && error.stdout === "" &&
      error.stderr.startsWith("degraded receipt lookup\n") && !error.stderr.includes("remote cache miss"));
    assert.equal(requests.length, 3); // One exchange and both strict slot reads.
    assert.equal(requests[0], "POST " + auth);
    degraded = false;

    revoked = true;
    for (const pairs of [[], extra, ["--observe", ...extra]]) {
      requests.length = 0;
      await assert.rejects(lookup(cli, pairs), error => error.code === 1 && error.stdout === "");
      assert.deepEqual(requests, ["POST " + auth]);
    }

    // A different executable with the same name and arguments is still a workload.
    const other = join(dir, "layercache");
    writeFileSync(other, "#!/bin/sh\nexit 0\n", { mode: 0o700 });
    revoked = false;
    requests.length = 0;
    await lookup(other);
    assert.deepEqual(requests, ["POST " + auth, "POST " + observations, "POST " + observations]);
  } finally {
    server.close();
  }
}

try {
  const expected = file("expected.json", task);
  const lookup = execFileSync(binary, ["receipt", "key", "--expect", expected], { encoding: "utf8" });
  assert.equal(lookup.trim(), key);

  // The key exists only after a fresh, successful execution of the fixed test.
  execFileSync(command[0], command.slice(1), { env: { TZ: "UTC" }, stdio: "inherit", timeout: 30000 });
  const completed = Math.floor(Date.now() / 1000) * 1000;
  const utc = ms => new Date(ms).toISOString().replace(".000Z", "Z");
  const { publicKey, privateKey } = generateKeyPairSync("ed25519");
  const raw = Buffer.from(publicKey.export({ format: "jwk" }).x, "base64url");
  const executor = "fixture/isolated-test";
  const trust = file("pin.json", {
    project: task.project, repository: task.repository, task: task.task, executor, publicKey: raw.toString("base64"),
  });
  const body = Buffer.from(JSON.stringify({
    _type: "https://in-toto.io/Statement/v1", predicateType,
    subject: [{ name: task.repository, digest: { sha256: key } }],
    predicate: { ...task, executor, result: "success", completedAt: utc(completed), expiresAt: utc(completed + 300000) },
  }));
  const payloadType = "application/vnd.in-toto+json";
  const pae = Buffer.concat([Buffer.from(`DSSEv1 ${payloadType.length} ${payloadType} ${body.length} `), body]);
  const envelope = file("receipt.json", {
    payloadType, payload: body.toString("base64"),
    signatures: [{ keyid: "sha256:" + sha(raw), sig: sign(null, pae, privateKey).toString("base64") }],
  });
  const args = ["receipt", "verify", "--expect", expected, "--envelope", envelope, "--trust", trust];
  assert.deepEqual(JSON.parse(execFileSync(binary, args)), { verified: true, key });
  const changed = file("changed.json", { ...task, dependenciesSha256: sha("changed closure") });
  for (const invalid of [
    args.slice(0, 6), [...args, "--max-age", "2h"], args.map(arg => arg === expected ? changed : arg),
    args.map(arg => arg === envelope ? file("local.json", { passed: true }) : arg), ["receipt", "sign"],
  ]) {
    const result = spawnSync(binary, invalid, { encoding: "utf8" });
    assert.ok(result.status > 0);
    assert.equal(result.stdout, "");
  }
  console.log("Managed task receipt verified with a test-only key. All five negative controls failed closed.");
  await checkHostedLookup(expected, trust, envelope);
  console.log("Hosted single and five-task lookups used one exchange each. Revocation blocked the next lookup.");
} finally {
  rmSync(dir, { recursive: true, force: true });
}
