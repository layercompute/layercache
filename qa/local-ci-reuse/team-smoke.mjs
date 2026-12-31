import { execFileSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { lstatSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { request as requestHTTP } from 'node:http';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { capabilityClaims, fixtureRevision, nativeScenarios, observe, prepareWorkspace } from '../r2-native-oidc/run.mjs';

const repo = resolve(import.meta.dirname, '../..');
const turbo = join(repo, 'qa/fixtures/local-ci-reuse/node_modules/.bin/turbo');
const check = (ok, code) => { if (!ok) throw new Error(code); };

// Only layercache run's short-lived Turbo grant goes upstream. Never substitute
// a saved project token or accept a separately supplied destination.
export function teamScope(args, env) {
  check(args.length === 1 && args[0] === '--live', 'explicit-live-opt-in-required');
  check(env.LAYER_CACHE_CONFIG && env.LAYER_CACHE_RUN_ID && env.TURBO_TOKEN, 'layercache-run-required');
  const stat = lstatSync(env.LAYER_CACHE_CONFIG);
  check(stat.isFile() && stat.uid === process.getuid() && stat.nlink === 1 &&
    stat.size <= 1 << 20 && !(stat.mode & 0o077), 'protected-profile-required');
  const { remoteOnly, teamUrl, projectId, actionsRepository, compatibilityId } =
    JSON.parse(readFileSync(env.LAYER_CACHE_CONFIG, 'utf8'));
  const url = new URL(teamUrl);
  const loopback = url.protocol === 'http:' && url.hostname === '127.0.0.1';
  check(remoteOnly === true && (url.protocol === 'https:' || loopback) &&
    !url.username && !url.password && url.pathname === '/' && !url.search && !url.hash &&
    url.origin === env.TURBO_API && projectId && projectId === env.TURBO_TEAM, 'remote-profile-mismatch');
  const claims = capabilityClaims(env.TURBO_TOKEN);
  check(claims.project === projectId && claims.integration === 'turbo' && compatibilityId && actionsRepository &&
    claims.compatibility === compatibilityId && claims.repository === actionsRepository.toLowerCase() &&
    claims.runId === env.LAYER_CACHE_RUN_ID && /^(github|github-id):.+$/.test(claims.sub) &&
    claims.runId.startsWith(`github-local:${claims.sub}:run-`) &&
    Array.isArray(claims.capabilities) && claims.capabilities.length === 1 && claims.capabilities[0] === 'write' &&
    Date.parse(claims.expiresAt) > Date.now() + 30_000, 'scoped-writer-required');
  const scopeSHA256 = createHash('sha256').update(JSON.stringify([
    url.origin, projectId, claims.repository, compatibilityId,
  ])).digest('hex');
  return { origin: url.origin, project: projectId, loopback, scopeSHA256 };
}

async function smoke(scope, env, signal) {
  const root = mkdtempSync(join(tmpdir(), 'layercache-team-smoke-'));
  let observer, closing;
  const closeRelay = () => closing ??= observer?.close();
  try {
    const tools = { PATH: env.PATH, HOME: env.HOME, TMPDIR: root, XDG_CONFIG_HOME: root,
      GIT_CONFIG_NOSYSTEM: '1', GIT_CONFIG_GLOBAL: '/dev/null', TURBO_TELEMETRY_DISABLED: '1' };
    const writer = join(root, 'writer'), reader = join(root, 'reader');
    for (const workspace of [writer, reader]) prepareWorkspace(repo, workspace, tools);
    const version = command => execFileSync(command, ['--version'], { cwd: writer, env: tools,
      encoding: 'utf8', stdio: 'pipe', timeout: 10_000, maxBuffer: 64 << 10 }).trim();
    check(version('pnpm') === '10.34.5' && version(turbo) === '2.10.12', 'wrong-fixture-client');

    const profile = 'smoke-' + randomBytes(16).toString('hex');
    const clientToken = randomBytes(32).toString('hex');
    observer = await observe(scope.origin, env.TURBO_TOKEN, scope.loopback ? requestHTTP : undefined, clientToken);
    // Stop accepting uploads immediately, even while Turbo is winding down.
    signal.throwIfAborted();
    signal.addEventListener('abort', closeRelay, { once: true });
    const scenarios = [];
    const fixture = workspace => nativeScenarios({
      cfg: { workspace, counter: join(root, 'executions'), project: scope.project, profile },
      env: { ...tools, TURBO_TOKEN: clientToken }, turbo, observer, scenarios, signal,
    });
    await fixture(writer).run('cold-writer', { cache: 'local:,remote:rw' });
    const consumer = fixture(reader);
    await consumer.run('independent-reader', { hit: true, executed: 0 });
    const [cold, warm] = scenarios;
    check(cold.tasks.every((task, i) => task.nativeKey === warm.tasks[i].nativeKey) &&
      JSON.stringify(cold.outputs) === JSON.stringify(warm.outputs), 'restored-results-differ');
    const archives = cold.tasks.map(({ nativeKey }) => {
      const upload = observer.rows.find(row => row.method === 'PUT' && row.nativeKey === nativeKey);
      const read = observer.rows.find(row => row.digestVerified && row.nativeKey === nativeKey);
      check(upload.archiveSHA256 === read.archiveSHA256 && upload.uploadBytes === read.downloadBytes,
        'restored-archive-differs');
      return { nativeKey, bytes: read.downloadBytes, sha256: read.archiveSHA256 };
    });
    await consumer.run('changed-environment', { profile: profile + '-changed' });
    signal.throwIfAborted();
    return { passed: true, fixtureRevision, scopeSHA256: scope.scopeSHA256, nodeVersion: process.version,
      pnpmVersion: '10.34.5', turboVersion: '2.10.12', archives, scenarios };
  } catch (error) {
    const refusal = observer?.rows.find(row => row.artifact && row.status >= 400 &&
      (row.method === 'PUT' || row.status !== 404));
    if (refusal) throw new Error(`artifact-${refusal.method.toLowerCase()}-http-${refusal.status}`);
    throw error;
  } finally {
    signal.removeEventListener('abort', closeRelay);
    try { await closeRelay(); }
    finally { rmSync(root, { force: true, recursive: true }); }
  }
}

if (resolve(process.argv[1] || '') === fileURLToPath(import.meta.url)) {
  const controller = new AbortController();
  for (const signal of ['SIGINT', 'SIGTERM']) process.once(signal, () => controller.abort());
  try {
    const scope = teamScope(process.argv.slice(2), process.env);
    const result = await smoke(scope, process.env, controller.signal);
    console.log(JSON.stringify(result));
  } catch (error) {
    // Child process errors can contain command output, paths and credentials.
    const reason = controller.signal.aborted ? 'interrupted' :
      /^[a-z][a-z0-9-]{1,100}$/.test(error.message) ? error.message : 'smoke-failed';
    console.error(`Team Turbo smoke failed: ${reason}`);
    process.exitCode = 1;
  }
}
