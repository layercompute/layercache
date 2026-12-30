import assert from 'node:assert/strict';
import {
  link,
  mkdir,
  mkdtemp,
  rename,
  rm,
  symlink,
  truncate,
  utimes,
  writeFile,
} from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test, { type TestContext } from 'node:test';
import { zstdCompressSync } from 'node:zlib';
import { setupTurbo } from './main.ts';
import { reportTurbo } from './post.ts';
import {
  canRetry,
  collectRetries,
  retryMissingUploads,
  retryTasks,
} from './retry.ts';
import { type ReportState } from './reports.ts';

const linux = { skip: process.platform !== 'linux' };
const hash = 'abc0123456789def';
const sha = 'a'.repeat(40);
const taskId = '@acme/mobile#test:unit';
const tar = Buffer.alloc(1536);
tar.write('ustar', 257);
const archive = zstdCompressSync(tar);
const endpoint = 'https://cache.example';
const project = 'github.com/acme/widget';
const env: NodeJS.ProcessEnv = {
  GITHUB_EVENT_NAME: 'push',
  GITHUB_REF: 'refs/heads/main',
  GITHUB_SHA: sha,
  TURBO_API: endpoint,
  TURBO_TEAM: project,
  TURBO_CACHE: 'local:rw,remote:rw',
  'INPUT_RETRY-TASKS': taskId,
};
async function fixture(t: TestContext) {
  const workspace = await mkdtemp(join(tmpdir(), 'turbo-upload-'));
  t.after(() => rm(workspace, { recursive: true, force: true }));
  const cache = join(workspace, '.turbo/cache');
  const runs = join(workspace, '.turbo/runs');
  await mkdir(cache, { recursive: true });
  await mkdir(runs);
  const state: ReportState = {
    workspace,
    directory: workspace,
    existing: [],
    startedAt: Date.now() - 1500,
    endpoint,
    project,
    compatibility: 'linux',
    retryTasks: [taskId],
  };
  const endTime = Date.now(),
    startTime = endTime - 1000;
  const execution = { startTime, endTime, exitCode: 0 };
  const task = {
    hash,
    taskId,
    execution,
    resolvedTaskDefinition: { cache: true },
    cache: { status: 'MISS', local: false, remote: false },
  };
  const source = {
    turboVersion: '2.10.12',
    scm: { sha },
    execution,
    tasks: [task],
  };
  const path = join(cache, hash + '.tar.zst');
  const meta = join(cache, hash + '-meta.json');
  await writeFile(path, archive);
  await writeFile(
    meta,
    JSON.stringify({ duration: 999, hash, sha, dirty_hash: null }),
  );
  return { state, source, task, path, meta, runs, cache };
}

test('root and package retries match exact task IDs', linux, async (t) => {
  const { state, source, task } = await fixture(t);
  const ids = ['//#lint', '//#format:check', 'app#build', taskId];
  state.retryTasks = retryTasks(
    { ...env, 'INPUT_RETRY-TASKS': ids.join('\r\n') },
    'read-write',
  );
  assert.deepEqual(state.retryTasks, ids);
  assert.ok(canRetry(env, state));
  const batch = collectRetries(state, sha);
  batch.observe({
    ...source,
    tasks: [
      { ...task, taskId: '//#lint' },
      { ...task, taskId: 'app#lint', hash: '0123456789abcdef' },
    ],
  });
  assert.deepEqual([...batch.candidates.keys()], [hash]);
  for (const value of ['/#lint', '///#lint', '//#', '//#*', '//app#lint'])
    assert.throws(() => retryTasks({ ...env, 'INPUT_RETRY-TASKS': value }, ''));
});

test(
  'retries require opt-in and matching main write policy',
  linux,
  async (t) => {
    const { state } = await fixture(t);
    assert.deepEqual(retryTasks(env, ''), [taskId]);
    assert.deepEqual(retryTasks(env, 'read-write'), [taskId]);
    assert.deepEqual(retryTasks(env, 'read-only'), []);
    assert.deepEqual(retryTasks(env, 'fresh'), []);
    assert.deepEqual(retryTasks({ ...env, 'INPUT_RETRY-TASKS': '' }, ''), []);
    for (const value of ['*#test', 'foo', (taskId + '\n').repeat(17)])
      assert.throws(() =>
        retryTasks({ ...env, 'INPUT_RETRY-TASKS': value }, ''),
      );
    assert.ok(canRetry(env, state));
    for (const override of [
      { GITHUB_EVENT_NAME: 'pull_request' },
      { GITHUB_EVENT_NAME: 'workflow_dispatch' },
      { GITHUB_REF: 'refs/heads/feature' },
      { GITHUB_SHA: 'abc' },
      { TURBO_CACHE: 'local:rw,remote:r' },
      { TURBO_CACHE: 'local:,remote:' },
      { TURBO_CACHE_DIR: 'other' },
      { TURBO_REMOTE_CACHE_READ_ONLY: '1' },
      { TURBO_REMOTE_CACHE_SIGNATURE_KEY: 'secret' },
      { TURBO_TEAM: 'other' },
      { TURBO_API: 'https://other.example' },
    ])
      assert.equal(canRetry({ ...env, ...override }, state), false);
  },
);

test('only unique completed cacheable misses from this run qualify', async (t) => {
  const { state, source, task } = await fixture(t);
  const batch = collectRetries(state, sha);
  batch.observe(source);
  assert.equal(batch.candidates.size, 1);
  batch.observe(source);
  assert.equal(batch.candidates.size, 0);
  for (const altered of [
    { ...source, turboVersion: '3' },
    { ...source, scm: { sha: 'other' } },
    { ...source, execution: { ...source.execution, exitCode: 1 } },
    { ...source, execution: { ...source.execution, startTime: 0 } },
    ...[
      { taskId: 'other#build' },
      { hash: '../test' },
      { resolvedTaskDefinition: { cache: false } },
      { execution: { ...task.execution, exitCode: 1 } },
      { cache: { ...task.cache, local: true } },
      { cache: { ...task.cache, status: 'HIT' } },
    ].map((fields) => ({ ...source, tasks: [{ ...task, ...fields }] })),
  ]) {
    const rejected = collectRetries(state, sha);
    rejected.observe(altered);
    assert.equal(rejected.candidates.size, 0);
  }
});

test(
  'post uses fresh authority and keeps retry failures separate from reporting',
  linux,
  async (t) => {
    const { state, source, runs } = await fixture(t);
    const job = {
      ...env,
      'INPUT_RETRY-TASKS': `//#lint\n${taskId}`,
      'INPUT_TEAM-URL': endpoint,
      INPUT_COMPATIBILITY: 'linux',
      GITHUB_REPOSITORY: 'acme/widget',
      GITHUB_WORKSPACE: state.workspace,
      GITHUB_ENV: 'env',
      GITHUB_OUTPUT: 'output',
      GITHUB_STATE: 'state',
      ACTIONS_ID_TOKEN_REQUEST_URL: 'https://oidc.example/token',
      ACTIONS_ID_TOKEN_REQUEST_TOKEN: 'request',
    };
    let saved = '';
    let post = false;
    const requests: string[] = [];
    const logs: string[] = [];
    const fetcher: typeof fetch = async (url, init) => {
      const { pathname } = new URL(String(url));
      if (pathname === '/token') return Response.json({ value: 'identity' });
      if (pathname.endsWith('/exchange'))
        return Response.json({
          teamToken: post ? 'fresh' : 'setup',
          expiresAt: new Date(Date.now() + 180_000).toISOString(),
        });
      assert.equal(
        new Headers(init?.headers).get('authorization'),
        'Bearer fresh',
      );
      if (pathname === '/v1/reports/turbo') {
        assert.ok(!String(init?.body).includes(sha));
        return Response.json({
          report: {
            eligible: 1,
            hits: 0,
            misses: 1,
            netEstimatedBuildTimeSaved: {},
          },
        });
      }
      assert.equal(pathname, '/v8/artifacts/' + hash);
      assert.equal(init?.redirect, 'error');
      if (init?.method === 'HEAD') {
        requests.push('head');
        return new Response(null, { status: 404 });
      }
      assert.equal(init?.method, 'PUT');
      assert.deepEqual(init.body, archive);
      assert.equal(new Headers(init.headers).get('x-artifact-duration'), '999');
      requests.push('put');
      return new Response('private response', { status: 507 });
    };
    await setupTurbo(job, {
      fetcher,
      log: () => {},
      write: (path, _, value) => {
        if (path === 'state') saved = value;
      },
    });
    assert.deepEqual(JSON.parse(saved).retryTasks, ['//#lint', taskId]);
    assert.ok(!saved.includes('setup'));
    post = true;
    const now = Date.now();
    const execution = { startTime: now, endTime: now, exitCode: 0 };
    await writeFile(
      join(runs, 'fresh.json'),
      JSON.stringify({
        ...source,
        execution,
        tasks: [{ ...source.tasks[0], execution }],
      }),
    );
    await utimes(
      join(state.directory, '.turbo/cache', hash + '.tar.zst'),
      now / 1000,
      (now + 1) / 1000,
    );
    await utimes(
      join(state.directory, '.turbo/cache', hash + '-meta.json'),
      now / 1000,
      (now + 1) / 1000,
    );
    await reportTurbo(
      { ...job, STATE_layercache_turbo: saved },
      { fetcher, log: (value) => logs.push(value) },
    );
    assert.deepEqual(requests, ['head', 'put']);
    assert.match(logs.join(''), /1 eligible/);
    assert.match(logs.join(''), /upload retry stopped/);
    assert.doesNotMatch(logs.join(''), /private response|report unavailable/);
  },
);

test(
  'never overwrites existing entries or retries past pressure or unknown availability',
  linux,
  async (t) => {
    const { state, source } = await fixture(t);
    const batch = collectRetries(state, sha);
    batch.observe(source);
    const tasks = [...batch.candidates.values()];
    for (const status of [200, 403, 404, 507]) {
      const methods: string[] = [];
      const result = retryMissingUploads(
        state,
        sha,
        tasks.concat(tasks),
        'token',
        async (_, init) => {
          methods.push(init!.method!);
          return new Response(null, {
            status: init!.method === 'HEAD' ? status : 507,
          });
        },
      );
      if (status === 200) assert.equal((await result).present, 2);
      else await assert.rejects(result);
      assert.deepEqual(
        methods,
        status === 200
          ? ['HEAD', 'HEAD']
          : status === 404
            ? ['HEAD', 'PUT']
            : ['HEAD'],
      );
    }
    await assert.rejects(
      retryMissingUploads(
        state,
        sha,
        tasks,
        'token',
        async () =>
          new Response(null, {
            status: 404,
            headers: { 'x-layercache-degraded': 'remote-read-failed' },
          }),
      ),
      /availability unknown/,
    );
    const success = await retryMissingUploads(
      state,
      sha,
      tasks,
      'token',
      async (_, init) =>
        new Response(null, { status: init!.method === 'HEAD' ? 404 : 200 }),
    );
    assert.deepEqual(success, { recovered: 1, present: 0, skipped: 0 });
  },
);

test(
  'unsafe, stale, oversized or mismatched local archives cannot be published',
  linux,
  async (t) => {
    const { state, source, path, cache, meta } = await fixture(t);
    const batch = collectRetries(state, sha);
    batch.observe(source);
    const skip = async () => {
      const result = await retryMissingUploads(
        state,
        sha,
        batch.candidates.values(),
        'token',
        async (_, init) => {
          assert.equal(init?.method, 'HEAD');
          return new Response(null, { status: 404 });
        },
      );
      assert.equal(result.skipped, 1);
    };
    await utimes(path, 1, 1);
    await skip();
    await truncate(path, 8 * 1024 ** 2 + 1);
    await skip();
    await writeFile(path, 'wrong format');
    await skip();
    await writeFile(path, archive.subarray(0, -1));
    await skip();
    await writeFile(path, zstdCompressSync(tar.subarray(0, 512)));
    await skip();
    await writeFile(path, archive);
    await link(path, path + '.link');
    await skip();
    await rm(path);
    await symlink(path + '.link', path);
    await skip();
    await rm(path);
    await rename(path + '.link', path);
    await rename(cache, cache + '-elsewhere');
    await symlink(cache + '-elsewhere', cache);
    await skip();
    await rm(cache);
    await rename(cache + '-elsewhere', cache);
    for (const fields of [
      { sha: 'other' },
      { hash: 'other' },
      { dirty_hash: 'dirty' },
      { duration: -1 },
    ]) {
      await writeFile(
        meta,
        JSON.stringify({
          duration: 999,
          hash,
          sha,
          dirty_hash: null,
          ...fields,
        }),
      );
      await skip();
    }
  },
);
