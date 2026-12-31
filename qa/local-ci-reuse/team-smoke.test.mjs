import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtempSync, readFileSync, readdirSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import test from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import { prepareWorkspace } from '../r2-native-oidc/run.mjs';

const repo = resolve(import.meta.dirname, '../..');
const binary = process.env.LAYERCACHE_BIN && resolve(process.env.LAYERCACHE_BIN);
const launcher = join(import.meta.dirname, 'run-team-smoke.mjs');

function killGroup(pid) {
  if (!Number.isSafeInteger(pid) || pid <= 1) return;
  try { process.kill(-pid, 'SIGKILL'); }
  catch (error) { if (error.code !== 'ESRCH') throw error; }
}

async function stopFixture(child, closed, pidFile) {
  if (!child) return;
  // Let the launcher stop and reap its detached group while the fixture
  // server and PID file are still available, even before the first GET.
  if (child.exitCode === null && child.signalCode === null) child.kill('SIGTERM');
  const done = closed.then(() => true, () => true);
  if (!await Promise.race([done, delay(5000, false, { ref: false })])) {
    child.kill('SIGKILL');
  }
  try { killGroup(Number(readFileSync(pidFile))); }
  catch (error) { if (error.code !== 'ENOENT') throw error; }
  await Promise.race([done, delay(1000, null, { ref: false })]);
}

for (const target of ['CLI', 'launcher']) {
  test(`cancel only the ${target} PID during a real Turbo miss`, { skip: !binary, timeout: 30_000 },
    () => cancelDuringLookup(target));
}

async function cancelDuringLookup(target, onBlockedExchange) {
  const root = mkdtempSync(join(tmpdir(), 'smoke-cancel-'));
  const checkout = join(root, 'project'), config = join(root, 'profile.json');
  // Keep the installed Node/pnpm shims available. All config, login and Git
  // state for the CLI and the fixture belongs to the temporary directory.
  const env = { PATH: root + ':' + process.env.PATH, HOME: process.env.HOME, TMPDIR: root,
    XDG_CONFIG_HOME: root, XDG_CACHE_HOME: root, GIT_CONFIG_GLOBAL: '/dev/null', GIT_CONFIG_NOSYSTEM: '1',
    QA_CLI_PID: join(root, 'cli.pid') };
  const lookup = Promise.withResolvers();
  let puts = 0;
  const server = createServer(async (req, res) => {
    if (req.url === '/v1/auth/github/exchange') {
      if (onBlockedExchange) {
        // The gh shim has recorded the group, but no artifact GET can arrive.
        onBlockedExchange(Number(readFileSync(env.QA_CLI_PID)));
        lookup.reject(new Error('no lookup'));
        return;
      }
      let body = '';
      for await (const chunk of req) body += chunk;
      const { project, repository, compatibility } = JSON.parse(body);
      const sub = 'github-id:123', runId = 'github-local:' + sub + ':run-test', expiresAt = new Date(Date.now() + 300_000);
      const claims = { project, repository, compatibility, sub, runId, integration: 'turbo', capabilities: ['write'], expiresAt };
      const turbo = 'lc2.' + Buffer.from(JSON.stringify(claims)).toString('base64url') + '.synthetic';
      res.end(JSON.stringify({ runId, workspaceId: 'test', expiresAt, token: 'fixture',
        nativeTokens: { turbo, actions: 'fixture', nx: 'fixture', gradle: 'fixture' } }));
      return;
    }
    req.resume();
    if (req.method === 'PUT') puts++;
    if (req.method === 'GET' && /^\/v8\/artifacts\/[a-f0-9]{16}/.test(req.url)) {
      lookup.resolve();
      await delay(300);
      res.writeHead(404).end();
    } else res.end('{"status":"enabled"}');
  });
  let child, closed;
  try {
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    prepareWorkspace(repo, checkout, env);
    const opts = { cwd: checkout, env, stdio: 'pipe', timeout: 10_000 };
    execFileSync('git', ['remote', 'add', 'origin', 'https://github.com/acme/demo.git'], opts);
    execFileSync(binary, ['setup', '--non-interactive', '--config', config, '--data-dir', join(root, 'unused'),
      '--team-url', 'http://127.0.0.1:' + server.address().port, '--remote-only'], opts);
    const gh = join(root, 'gh');
    writeFileSync(gh, '#!/bin/sh\necho "$PPID" > "$QA_CLI_PID"\necho synthetic\n', { mode: 0o700 });
    writeFileSync(config, JSON.stringify({ ...JSON.parse(readFileSync(config)), githubCliPath: gh }));
    symlinkSync(binary, join(root, 'layercache'));
    child = spawn(process.execPath, [launcher, '--live', '--config', config, '--cwd', checkout],
      { cwd: root, env, stdio: ['ignore', 'pipe', 'pipe'] });
    let stdout = '', stderr = '';
    child.stdout.on('data', data => { stdout += data; });
    child.stderr.on('data', data => { stderr += data; });
    closed = once(child, 'close');
    await Promise.race([lookup.promise, closed.then(() => { throw new Error('early exit: ' + stderr); }),
      delay(12_000, null, { ref: false }).then(() => { throw new Error('no lookup'); })]);
    const cli = Number(readFileSync(env.QA_CLI_PID));
    assert.ok(cli > 1);
    process.kill(target === 'CLI' ? cli : child.pid, 'SIGTERM');
    const [code] = await Promise.race([closed, delay(6000, null, { ref: false }).then(() => { throw new Error('launcher hung'); })]);
    assert.notEqual(code, 0);
    assert.equal(stdout, '');
    assert.match(stderr, /interrupted/);
    assert.throws(() => process.kill(-cli, 0), { code: 'ESRCH' });
    assert.deepEqual(readdirSync(root).filter(name => name.startsWith('layercache-team-')), []);
    await delay(500);
    assert.equal(puts, 0, 'artifact uploaded after CLI cancellation');
    assert.deepEqual(readdirSync(root).filter(name => name.startsWith('layercache-team-')), []);
  } finally {
    try { await stopFixture(child, closed, env.QA_CLI_PID); }
    finally {
      server.closeAllConnections();
      server.close();
      rmSync(root, { force: true, recursive: true });
    }
  }
}

test('missing lookup cleans up the detached CLI before deleting the workspace',
  { skip: !binary, timeout: 30_000 }, async () => {
    let group;
    try {
      await assert.rejects(cancelDuringLookup('timeout', pid => { group = pid; }), /no lookup/);
      assert.ok(group > 1);
      assert.throws(() => process.kill(-group, 0), { code: 'ESRCH' });
    } finally {
      killGroup(group);
    }
  });

test('launcher escalates a stalled CLI and discards partial output', { timeout: 12_000 }, async () => {
  const root = mkdtempSync(join(tmpdir(), 'smoke-stall-'));
  const ready = join(root, 'pid');
  let child, closed;
  try {
    writeFileSync(join(root, 'layercache'), `#!/bin/sh
trap '' TERM
echo '{"passed":true}'
echo "$$" > "$HOME/pid.tmp"
mv "$HOME/pid.tmp" "$HOME/pid"
exec sleep 30
`, { mode: 0o700 });
    child = spawn(process.execPath, [launcher, '--live', '--config', 'unused', '--cwd', root], {
      env: { PATH: root + ':' + process.env.PATH, HOME: root, TMPDIR: root }, stdio: ['ignore', 'pipe', 'pipe'],
    });
    let output = '';
    child.stdout.on('data', chunk => { output += chunk; });
    closed = once(child, 'close');
    for (let i = 0; i < 100 && !readdirSync(root).includes('pid'); i++) await delay(25);
    const pid = Number(readFileSync(ready));
    assert.ok(pid > 1);
    child.kill('SIGINT');
    const [code] = await Promise.race([closed, delay(6000, null, { ref: false }).then(() => { throw new Error('launcher hung'); })]);
    assert.equal(code, 1);
    assert.equal(output, '');
    assert.throws(() => process.kill(-pid, 0), { code: 'ESRCH' });
    assert.deepEqual(readdirSync(root).filter(name => name.startsWith('layercache-team-')), []);
  } finally {
    try { await stopFixture(child, closed, ready); }
    finally { rmSync(root, { force: true, recursive: true }); }
  }
});
