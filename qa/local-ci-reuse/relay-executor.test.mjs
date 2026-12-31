import assert from "node:assert/strict";
import childProcess, { execFile, execFileSync, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync, readFileSync } from "node:fs";
import { createServer } from "node:http";
import { syncBuiltinESMExports } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { claimSlot, dockerRunArgs, plan, publishPending, receiptCommand, singleFlight } from "./relay-executor.mjs";

function temporary(t) {
  const dir = mkdtempSync(join(tmpdir(), "relay-test-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

test("parallel clients share one producer and independently recheck the result", async t => {
  const dir = temporary(t);
  const script = `
    import { singleFlight } from "${new URL("./relay-executor.mjs", import.meta.url).href}";
    import { appendFileSync, existsSync, writeFileSync } from "node:fs";
    import { setTimeout } from "node:timers/promises";
    console.log(await singleFlight("task.lock", () => existsSync("proof"), async () => {
      appendFileSync("executions","1");
      await setTimeout(200);
      writeFileSync("proof","success");
    }, { wait: 5 }));
  `;
  const run = () => promisify(execFile)(process.execPath, ["--input-type=module", "-e", script], { cwd: dir });
  const results = await Promise.all([run(), run(), run()]);
  assert.deepEqual(results.map(r => r.stdout.trim()).sort(), ["executed", "reused", "reused"]);
  assert.equal(readFileSync(join(dir, "executions"), "utf8"), "1");
});

test("the local lock covers the full Team wait, Docker takeover and receipt publication", async t => {
  // Observe the actual flock deadline without waiting for it to expire.
  const spawn = t.mock.method(childProcess, "spawnSync");
  syncBuiltinESMExports();
  try {
    await singleFlight(join(temporary(t), "task.lock"), () => true, () => assert.fail("unexpected execution"));
    const [program, args] = spawn.mock.calls[0].arguments;
    assert.equal(program, "/usr/bin/flock");
    assert.deepEqual(args, ["-w", String(23 * 60 + 1350 + 120), "3"]);
  } finally {
    spawn.mock.restore();
    syncBuiltinESMExports();
  }
});

const key = "a".repeat(64);
const first = "1".repeat(32);
const second = "2".repeat(32);

async function teamFixture(t, { conflict = 409, source = "team", deny = false } = {}) {
  const artifacts = new Map();
  const owners = new Set();
  const team = createServer(async (req, res) => {
    assert.equal(req.headers.authorization, "Bearer fixture");
    assert.match(req.url, /^\/v8\/artifacts\/lc-receipt-claim-v1-[ab]{64}-\d+$/u);
    if (req.method === "PUT") {
      let body = "";
      for await (const chunk of req) body += chunk;
      if (deny) return res.writeHead(507).end();
      owners.add(body);
      if (artifacts.has(req.url)) res.writeHead(conflict);
      else artifacts.set(req.url, body);
      return res.end();
    }
    assert.equal(req.method, "GET");
    if (!artifacts.has(req.url)) return res.writeHead(404).end();
    res.setHeader("x-layercache-source", source);
    res.end(artifacts.get(req.url));
  });
  await new Promise(resolve => team.listen(0, "127.0.0.1", resolve));
  t.after(() => team.close());
  const grant = {
    TURBO_TEAM: "github.com/ziahamza/phone-app", TURBO_TOKEN: "fixture",
    TURBO_API: "http://127.0.0.1:" + team.address().port,
  };
  return { artifacts, owners, grant };
}

function host(t, grant, proof) {
  const dir = temporary(t);
  const state = join(dir, "state");
  mkdirSync(state);
  writeFileSync(join(dir, "layercache"), `#!/bin/sh
case "$1" in
  run)
    shift 4
    export TURBO_TEAM=${grant.TURBO_TEAM} TURBO_TOKEN=fixture TURBO_API=${grant.TURBO_API}
    exec "$@" ;;
  receipt)
    [ "$2" = lookup ] || exit 1
    touch "${proof}.waiting"
    [ -f "${proof}" ] || exit 1
    echo '{"verified":true,"key":"${key}"}' ;;
esac
`, { mode: 0o700 });
  return { dir, key, expected: join(state, "expected.json"), timeoutMs: 8000 };
}

test("cross-host cold requests with isolated state roots share one execution", async t => {
  const { grant, owners } = await teamFixture(t);
  const proof = join(temporary(t), "proof");
  let executions = 0;
  const request = () => {
    const team = host(t, grant, proof);
    const check = () => existsSync(proof) && readFileSync(proof, "utf8") === key;
    return singleFlight(join(team.dir, "state/task.lock"), check, async () => {
      executions++;
      // Require actual contention, even when one helper starts much later.
      for (let i = 0; i < 250 && !existsSync(proof + ".waiting"); i++) await sleep(20);
      assert.ok(existsSync(proof + ".waiting"));
      writeFileSync(proof, key);
    }, { team });
  };
  assert.deepEqual((await Promise.all([request(), request()])).sort(), ["executed", "reused"]);
  assert.equal(executions, 1);
  assert.ok(owners.size > 0);
});

test("ownership requires readback even if a losing PUT returns success", async t => {
  const { grant } = await teamFixture(t, { conflict: 200 });
  assert.equal(await claimSlot(key, 1, first, grant), true);
  assert.equal(await claimSlot(key, 1, second, grant), false);
  assert.equal(await claimSlot("b".repeat(64), 1, second, grant), true);
});

test("a live claim spans slot rollover and a crashed producer stops blocking contenders", async t => {
  const { grant } = await teamFixture(t);
  assert.equal(await claimSlot(key, 1, first, grant), true);
  assert.equal(await claimSlot(key, 2, second, grant), false);
  assert.equal(await claimSlot(key, 2, first, grant), true);
  assert.equal(await claimSlot(key, 3, second, grant), false);
  assert.equal(await claimSlot(key, 4, second, grant), true);
});

test("a foreign project, a local response and a malformed claim cannot elect a producer", async t => {
  const { grant, artifacts } = await teamFixture(t);
  await assert.rejects(claimSlot(key, 1, first, { ...grant, TURBO_TEAM: "another" }), /scoped/);
  await assert.rejects(claimSlot(key, 1, first, { ...grant, TURBO_API: "http://example.org" }), /scoped/);
  assert.equal(artifacts.size, 0);
  artifacts.set("/v8/artifacts/lc-receipt-claim-v1-" + key + "-1", '{"verified":true}');
  await assert.rejects(claimSlot(key, 2, first, grant), /Invalid/);
  const local = await teamFixture(t, { source: "local" });
  await assert.rejects(claimSlot(key, 1, first, local.grant), /Invalid/);
});

test("denied writes, an unverified wakeup and a bounded wait all require fresh work", async t => {
  for (const reason of ["denied", "unverified", "deadline"]) {
    const { grant } = await teamFixture(t, { deny: reason === "denied" });
    const proof = join(temporary(t), "proof");
    const team = host(t, grant, proof);
    if (reason !== "denied") await claimSlot(key, Math.floor(Date.now() / 60_000), first, grant);
    if (reason === "unverified") writeFileSync(proof, "wrong task");
    if (reason === "deadline") team.timeoutMs = 500;
    let fresh = false;
    assert.equal(await singleFlight(join(team.dir, "state/task.lock"), () => fresh, () => {
      fresh = true;
    }, { team }), "executed", reason);
    if (reason === "unverified") assert.ok(existsSync(proof + ".waiting"));
  }
});

test("failures, invalid evidence and wait timeouts never return reuse", async t => {
  const lock = join(temporary(t), "key.lock");
  await assert.rejects(singleFlight(lock, () => false, () => { throw new Error("failed"); }), /failed/);
  await assert.rejects(singleFlight(lock, () => false, () => {}), /rejected/);
  let ready = false;
  assert.equal(await singleFlight(lock, () => ready, async () => {
    await assert.rejects(singleFlight(lock, () => true, () => {}, { wait: 0 }), /unavailable/);
    ready = true;
  }), "executed");
});

function gitFixture(t) {
  const repo = temporary(t);
  const git = (...args) => execFileSync("git", args, { cwd: repo, encoding: "utf8" }).trim();
  git("init", "--quiet");
  function commit(path) {
    writeFileSync(join(repo, path), path + "\n");
    git("add", ".");
    git("-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgSign=false", "commit", "-qm", "test");
    return git("rev-parse", "HEAD");
  }
  mkdirSync(join(repo, "apps/mobile/test/workflows"), { recursive: true });
  for (const path of [".node-version","mise.toml","package.json","pnpm-lock.yaml","pnpm-workspace.yaml","turbo.json","apps/mobile/package.json"])
    writeFileSync(join(repo, path), path);
  mkdirSync(join(repo, "scripts/ci"), { recursive: true });
  writeFileSync(join(repo, "scripts/ci/workspace.Dockerfile"), "image");
  const base = commit("apps/mobile/test/workflows/run.mjs");
  const config = { repo, base, image: "sha256:" + "a".repeat(64) };
  return { config, base, git, commit };
}

test("only exact frozen inputs qualify, source changes select a new key", t => {
  const { config, base, git, commit } = gitFixture(t);
  const expected = plan(config, base);
  const next = plan(config, commit("new.ts"));
  assert.notEqual(expected.task.inputsSha256, next.task.inputsSha256);
  assert.notEqual(expected.task.dependenciesSha256, next.task.dependenciesSha256);
  assert.throws(() => plan(config, "main"), /immutable/);
  const revision = commit("turbo.json");
  assert.throws(() => plan(config, revision), /Unqualified/);
  const reviewed = Object.fromEntries(["mise.toml", "turbo.json", "scripts/ci/workspace.Dockerfile"]
    .map(path => [path, git("rev-parse", "HEAD:" + path)]));
  config.reviewedPolicies = [reviewed];
  assert.notEqual(plan(config, revision).task.policySha256, expected.task.policySha256);
  assert.throws(() => plan(config, commit("pnpm-lock.yaml")), /Unqualified/);
  assert.throws(() => plan(config, commit(".gitattributes")), /Unsupported/);
});

test("inspect the pinned image and require its signed platform at launch", () => {
  const image = "sha256:" + "a".repeat(64);
  const args = dockerRunArgs(image, (docker, flags) => {
    assert.equal(docker, "/usr/bin/docker");
    assert.deepEqual(flags, ["image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", image]);
    return "linux/amd64\n";
  });
  assert.deepEqual(args.slice(0, 2), ["run", "--platform=linux/amd64"]);
  assert.ok(args.includes(image));
  for (const other of ["linux/arm64", "windows/amd64", ""]) {
    assert.throws(() => dockerRunArgs(image, () => other), /platform/);
  }
  assert.throws(() => dockerRunArgs(image, () => { throw new Error("missing image"); }), /missing image/);
});

test("the wrapper rejects extra arguments, refs and shell syntax before bootstrapping", () => {
  const wrapper = fileURLToPath(new URL("./relay-managed-shared", import.meta.url));
  for (const args of [[], ["main"], ["a".repeat(39) + ";"], ["a".repeat(40), "extra"]])
    assert.equal(spawnSync(wrapper, args).status, 2);
});

test("only remote operations acquire a scoped Team grant", () => {
  const cli = "/operator/pin/layercache";
  for (const verb of ["key", "verify", "lookup", "publish"]) {
    const cmd = [cli, "receipt", verb, "--expect", "task.json", "--example"];
    const prefix = ["lookup", "publish"].includes(verb)
      ? [cli, "run", "--config", "/operator/relay-ci-workspace.json", "--"] : [];
    assert.deepEqual(receiptCommand("/operator/pin", verb, "task.json", ["--example"]), [...prefix, ...cmd]);
  }
});

test("retry interrupted publication on a local hit without refreshing the receipt", t => {
  const file = join(temporary(t), "candidate");
  writeFileSync(file, "first");
  const puts = [];
  const publish = () => puts.push(readFileSync(file, "utf8"));
  assert.throws(() => publishPending(file, () => { throw new Error("507"); }), /507/);
  publishPending(file, publish);
  publishPending(file, publish);
  writeFileSync(file, "new signed completion");
  publishPending(file, publish);
  assert.deepEqual(puts, ["first", "new signed completion"]);
});

test("an older verified Team result cannot acknowledge a failed PUT", t => {
  const { config, base } = gitFixture(t);
  const dir = temporary(t);
  const key = "a".repeat(64);
  const file = join(dir, "state", key + ".json");
  mkdirSync(join(dir, "state"));
  writeFileSync(file, "new local receipt");
  writeFileSync(join(dir, "policy.json"), JSON.stringify(config));
  writeFileSync(join(dir, "layercache"), `#!/bin/sh
case " $* " in
  *" receipt key "*) echo '${key}' ;;
  *" receipt verify "*|*" receipt lookup "*) echo '{"verified":true,"key":"${key}"}' ;;
  *" receipt publish "*)
    echo attempt >> attempts
    [ -f allow ] || exit 1
    echo '{"published":true,"key":"${key}"}' ;;
  *) exit 2 ;;
esac
`, { mode: 0o700 });
  const script = fileURLToPath(new URL("./relay-executor.mjs", import.meta.url));
  const hit = () => JSON.parse(execFileSync(process.execPath, [script, dir, base],
    { cwd: dir, stdio: ["ignore", "pipe", "pipe"] })).source;
  assert.equal(hit(), "reused");
  assert.throws(() => readFileSync(file + ".published"), { code: "ENOENT" });
  writeFileSync(join(dir, "allow"), "");
  assert.equal(hit(), "reused");
  assert.equal(hit(), "reused");
  assert.equal(readFileSync(join(dir, "attempts"), "utf8"), "attempt\nattempt\n");
});
