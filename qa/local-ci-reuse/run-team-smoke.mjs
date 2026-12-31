import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { parseArgs } from 'node:util';

const { values } = parseArgs({ options: {
  live: { type: 'boolean' }, config: { type: 'string' }, cwd: { type: 'string' },
} });
if (!values.live || !values.config || !values.cwd || process.platform === 'win32') {
  console.error('Use --live --config PROFILE --cwd CHECKOUT on Linux or macOS');
  process.exit(1);
}

// The CLI can exit before the worker. Own a separate process group and its
// temporary directory so we can also stop the worker on a CLI-only signal.
const root = mkdtempSync(join(resolve(tmpdir()), 'layercache-team-launch-'));
try {
  const child = spawn('layercache', ['run', '--config', resolve(values.config), '--', process.execPath,
    join(import.meta.dirname, 'team-smoke.mjs'), '--live'], {
    cwd: values.cwd, env: { ...process.env, TMPDIR: root }, detached: true, stdio: ['ignore', 'pipe', 'pipe'],
  });
  const group = signal => {
    if (!child.pid) return false;
    try { return process.kill(-child.pid, signal); }
    catch (error) { if (error.code !== 'ESRCH') throw error; return false; }
  };
  const cancelled = Promise.withResolvers();
  let stopping, output = '', diagnostics = '';
  const stop = reason => {
    if (stopping) return;
    stopping = reason;
    group('SIGTERM');
    cancelled.resolve();
  };
  process.on('SIGINT', () => stop('interrupted'));
  process.on('SIGTERM', () => stop('interrupted'));
  child.stdout.on('data', chunk => {
    if (output.length + chunk.length > 64 << 10) stop('output-limit');
    else output += chunk;
  });
  child.stderr.on('data', chunk => { diagnostics = (diagnostics + chunk).slice(-4096); });
  // Act on exit immediately. Close can be delayed by an orphan holding a pipe.
  child.once('exit', (code, signal) => {
    if (signal) stop('interrupted');
    else if (code !== 0) stop('command-failed');
  });
  const timeout = setTimeout(() => stop('timeout'), 180_000);
  const closed = once(child, 'close');
  try {
    await Promise.race([closed, cancelled.promise]);
  } finally { clearTimeout(timeout); }
  if (stopping) {
    for (let i = 0; i < 60 && group(0); i++) await delay(50);
    if (group(0)) {
      group('SIGKILL');
      for (let i = 0; i < 20 && group(0); i++) await delay(50);
      if (group(0)) stopping = 'cleanup-timeout';
    }
    // Drain final diagnostics, but never wait forever on inherited pipes.
    await Promise.race([closed, delay(250, null, { ref: false })]);
    child.stdout.destroy();
    child.stderr.destroy();
    child.unref();
    const detail = diagnostics.match(/^Team Turbo smoke failed: ([a-z0-9-]+)$/m)?.[1];
    console.error('Team Turbo smoke failed: ' + (stopping === 'command-failed' && detail ? detail : stopping));
    process.exitCode = 1;
  } else {
    if (JSON.parse(output).passed !== true) throw new Error('incomplete-smoke');
    process.stdout.write(output);
  }
} catch {
  console.error('Team Turbo smoke launcher failed');
  process.exitCode = 1;
} finally {
  rmSync(root, { force: true, recursive: true });
}
