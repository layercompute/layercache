import assert from "node:assert/strict";
import { execFile, execFileSync, spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { plan, publishPending, receiptCommand, singleFlight } from "./relay-executor.mjs";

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
    }, 5));
  `;
  const run = () => promisify(execFile)(process.execPath, ["--input-type=module", "-e", script], { cwd: dir });
  const results = await Promise.all([run(), run(), run()]);
  assert.deepEqual(results.map(r => r.stdout.trim()).sort(), ["executed", "reused", "reused"]);
  assert.equal(readFileSync(join(dir, "executions"), "utf8"), "1");
});

test("failures, invalid evidence and wait timeouts never return reuse", async t => {
  const lock = join(temporary(t), "key.lock");
  await assert.rejects(singleFlight(lock, () => false, () => { throw new Error("failed"); }), /failed/);
  await assert.rejects(singleFlight(lock, () => false, () => {}), /rejected/);
  let ready = false;
  assert.equal(await singleFlight(lock, () => ready, async () => {
    await assert.rejects(singleFlight(lock, () => true, () => {}, 0), /unavailable/);
    ready = true;
  }), "executed");
});

test("only exact frozen inputs qualify, source changes select a new key", t => {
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
