// Test-only interoperability fixture. No external keys, tasks or pass flags.
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { createHash, generateKeyPairSync, sign } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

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
} finally {
  rmSync(dir, { recursive: true, force: true });
}
