// Linux observation producer. Install outside the checkout. This process never
// executes task code on the host or accepts an argv, key, or verdict from it.
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { createHash, sign } from "node:crypto";
import { closeSync, existsSync, mkdirSync, openSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { pipeline } from "node:stream/promises";
import { pathToFileURL } from "node:url";

const sha = value => createHash("sha256").update(value).digest("hex");
const digest = (...values) => sha(JSON.stringify(values));
const identity = {
  project: "github.com/ziahamza/phone-app",
  repository: "relayphone/relay",
  task: "@phone-app/mobile#test:workflow:shared",
};
const command = ["pnpm", "--dir", "apps/mobile", "run", "test:workflow:shared"];
const platform = "linux/amd64";
const executor = "relay-managed-linux-amd64/shadow-c105-v1";
const gitArgs = ["--no-replace-objects", "-c", "core.attributesFile=/dev/null"];
const clean = { PATH: "/usr/bin:/bin", GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: "/dev/null", GIT_ATTR_NOSYSTEM: "1" };

function git(repo, ...args) {
  return execFileSync("/usr/bin/git", [...gitArgs, ...args], {
    cwd: repo, env: clean, encoding: "utf8", maxBuffer: 8 << 20, timeout: 30000,
  });
}

function inputs(repo, tree) {
  const files = new Map();
  for (const row of git(repo, "ls-tree", "-r", "-z", tree).split("\0")) {
    if (!row) continue;
    const match = /^(100644|100755) blob ([a-f0-9]{40})\t([^\t\n\r\uFFFD]+)$/u.exec(row);
    if (!match || match[3].split("/").some(part => [".gitattributes", "node_modules", ".git"].includes(part)))
      throw new Error("Unsupported Git input");
    const [, mode, blob, path] = match;
    if (/^(?:.*\/)?(?:package\.json|\.npmrc|\.node-version|\.pnpmfile\..+|pnpm-workspace\.yaml|pnpm-lock\.yaml)$|^patches\/|^scripts\/ci\/workspace\.Dockerfile$/u.test(path)
      || ["mise.toml", "turbo.json", "apps/mobile/test/workflows/run.mjs"].includes(path)) {
      if (mode !== "100644") throw new Error("Unexpected input mode");
      files.set(path, blob);
    }
  }
  return files;
}

// Independently reproduce Relay's sharedWorkflowTask. Fail on any change to
// frozen installation inputs or the reviewed runner until a new image is pinned.
export function plan({ repo, image, base, reviewedPolicies = [] }, commit) {
  if (![base, commit].every(id => /^[a-f0-9]{40}$/u.test(id)) || !/^sha256:[a-f0-9]{64}$/u.test(image))
    throw new Error("Expected immutable source and image IDs");
  if (existsSync(resolve(repo, git(repo, "rev-parse", "--git-path", "info/attributes").trim())))
    throw new Error("Local Git archive attributes are unsupported");
  const tree = git(repo, "rev-parse", "--verify", commit + "^{commit}^{tree}").trim();
  const files = inputs(repo, tree);
  const frozen = inputs(repo, base + "^{commit}");
  // Reviewed changes to tooling outside the container can keep the exact
  // image. Permit only complete tuples, never mixing approved revisions.
  const policyPaths = ["mise.toml", "turbo.json", "scripts/ci/workspace.Dockerfile"];
  if (reviewedPolicies.some(policy => policyPaths.every(path =>
    frozen.has(path) && files.has(path) && policy[path] === files.get(path)))) {
    for (const path of policyPaths) frozen.set(path, files.get(path));
  }
  if (JSON.stringify([...files]) !== JSON.stringify([...frozen]))
    throw new Error("Unqualified dependency image or runner");
  function file(path) {
    if (!files.has(path)) throw new Error("Missing required input");
    return files.get(path);
  }
  return { tree, task: {
    ...identity, command,
    inputsSha256: digest("git-tree", tree),
    dependenciesSha256: digest("frozen-workspace", tree, file("pnpm-lock.yaml"), file("pnpm-workspace.yaml")),
    toolchainSha256: digest(image, file(".node-version"), file("mise.toml"), file("package.json")),
    platform: platform.replace("/", "-"),
    policySha256: digest("clean-full-suite-v1", "CI=true", "PHONE_CI_VITEST_WORKERS=1",
      file("turbo.json"), file("apps/mobile/package.json"), file("apps/mobile/test/workflows/run.mjs")),
  } };
}

function completed(child) {
  return new Promise((ok, fail) => {
    child.once("error", fail);
    child.once("close", code => code === 0 ? ok() : fail(new Error("Execution failed: " + code)));
  });
}

export function dockerRunArgs(image, inspect = execFileSync) {
  const actual = inspect("/usr/bin/docker", [
    "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", image,
  ], { env: clean, encoding: "utf8", timeout: 10000 }).trim();
  if (actual !== platform) throw new Error("Unqualified execution platform");
  return [
    "run", "--platform=" + platform, "--rm", "-i", "--pull=never", "--network=none", "--cap-drop=ALL",
    "--security-opt=no-new-privileges", "--pids-limit=384", "--memory=5g", "--cpus=1",
    "--env", "CI=true", "--env", "PHONE_CI_VITEST_WORKERS=1", image,
    "sh", "-ec", 'tar --no-same-owner -xf -; exec timeout -k 10s 1200s "$@"', "task", ...command,
  ];
}

async function execute({ repo, image }, tree) {
  const args = dockerRunArgs(image);
  const archive = spawn("/usr/bin/git", [...gitArgs, "archive", "--format=tar", tree], {
    cwd: repo, env: clean, stdio: ["ignore", "pipe", "inherit"], timeout: 120000,
  });
  const task = spawn("/usr/bin/docker", args, { env: clean, stdio: ["pipe", 2, 2], timeout: 1350000 });
  await Promise.all([completed(archive), completed(task), pipeline(archive.stdout, task.stdin)]);
}

function envelope(dir, task, key, now) {
  const completed = Math.floor(now / 1000) * 1000;
  const utc = ms => new Date(ms).toISOString().replace(".000Z", "Z");
  const payloadType = "application/vnd.in-toto+json";
  const body = Buffer.from(JSON.stringify({
    _type: "https://in-toto.io/Statement/v1",
    predicateType: "https://layercache.com/attestations/managed-task/v1",
    subject: [{ name: task.repository, digest: { sha256: key } }],
    predicate: { ...task, executor, result: "success", completedAt: utc(completed), expiresAt: utc(completed + 900000) },
  }));
  const pae = Buffer.concat([Buffer.from(`DSSEv1 ${payloadType.length} ${payloadType} ${body.length} `), body]);
  const pin = JSON.parse(readFileSync(join(dir, "pin.json")));
  const sig = sign(null, pae, readFileSync(join(dir, "executor.pem")));
  return JSON.stringify({
    payloadType, payload: body.toString("base64"),
    signatures: [{ keyid: "sha256:" + sha(Buffer.from(pin.publicKey, "base64")), sig: sig.toString("base64") }],
  });
}

// On Linux flock(2) is held by the shared open file description, including
// after the flock helper exits. Never unlink the inode while a waiter can exist.
export async function singleFlight(path, check, produce, wait = 1320) {
  const fd = openSync(path, "a", 0o600);
  try {
    const lock = spawnSync("/usr/bin/flock", ["-w", String(wait), "3"], {
      stdio: ["ignore", "ignore", "inherit", fd], env: clean,
    });
    if (lock.status !== 0) throw new Error("Task lock unavailable");
    if (check()) return "reused";
    await produce();
    if (!check()) throw new Error("Fresh receipt rejected");
    return "executed";
  } finally {
    closeSync(fd);
  }
}

// The acknowledgement is only a retry hint. It never authorizes reuse.
// Called under the same per-task lock, after offline verification.
export function publishPending(file, publish) {
  const marker = file + ".published";
  const digest = sha(readFileSync(file));
  try {
    if (readFileSync(marker, "utf8") === digest) return;
  } catch (error) {
    if (error.code !== "ENOENT") throw error;
  }
  publish();
  writeFileSync(marker, digest, { mode: 0o600 });
}

// An acknowledged local hit needs neither a Team credential nor a network round trip.
export function receiptCommand(dir, verb, expected, args) {
  const command = [join(dir, "layercache"), "receipt", verb, "--expect", expected, ...args];
  if (verb === "key" || verb === "verify") return command;
  return [command[0], "run", "--config", join(dir, "..", "relay-ci-workspace.json"), "--", ...command];
}

async function run(dir, commit) {
  const config = JSON.parse(readFileSync(join(dir, "policy.json")));
  const { tree, task } = plan(config, commit);
  const state = join(dir, "state");
  mkdirSync(state, { recursive: true, mode: 0o700 });
  const expected = join(state, task.inputsSha256 + "." + process.pid + ".json");
  writeFileSync(expected, JSON.stringify(task), { mode: 0o600, flag: "wx" });
  try {
    const cli = (verb, ...args) => {
      const [program, ...flags] = receiptCommand(dir, verb, expected, args);
      return execFileSync(program, flags, {
        timeout: 8000, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"],
      }).trim();
    };
    const key = cli("key");
    if (!/^[a-f0-9]{64}$/u.test(key)) throw new Error("Unexpected key");
    const file = join(state, key + ".json");
    const trust = ["--trust", join(dir, "pin.json"), "--max-age", "15m"];
    const args = [...trust, "--envelope", file];
    const verified = (verb, flags) => {
      try {
        const result = JSON.parse(cli(verb, ...flags));
        return result.verified === true && result.key === key;
      } catch {
        return false;
      }
    };
    // Only the leader needs a network probe. After execution, the candidate
    // itself must verify, even if another producer published during the run.
    let fresh = false;
    const verify = () => {
      if (!verified("verify", args)) return !fresh && verified("lookup", trust);
      try {
        publishPending(file, () => {
          // A lookup could return an earlier completion for this key.
          const result = JSON.parse(cli("publish", ...args));
          if (result.published !== true || result.key !== key) throw new Error("PUT unconfirmed");
        });
      } catch {
        console.error("Team publication unconfirmed. The next local hit will retry.");
      }
      return verified("verify", args);
    };
    const source = await singleFlight(file + ".lock", verify, async () => {
      fresh = true;
      await execute(config, tree);
      const candidate = envelope(dir, task, key, Date.now());
      const temp = file + "." + process.pid;
      try {
        writeFileSync(temp, candidate, { flag: "wx", mode: 0o600 });
        renameSync(temp, file);
      } finally {
        rmSync(temp, { force: true });
      }
    });
    console.log(JSON.stringify({ key, source, tree, shadow: true }));
  } finally {
    rmSync(expected, { force: true });
  }
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  if (process.argv.length !== 4) throw new Error("Pass operator directory and commit");
  await run(resolve(process.argv[2]), process.argv[3]);
}
