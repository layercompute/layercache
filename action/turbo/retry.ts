import { constants, open, realpath } from 'node:fs/promises';
import { join } from 'node:path';
import { zstdDecompressSync } from 'node:zlib';
import { object, type ReportState } from './reports.ts';

const maxTasks = 16;
const maxArchive = 8 * 1024 ** 2;
const maxBatch = 32 * 1024 ** 2;
const mainPush = (env: NodeJS.ProcessEnv) =>
  process.platform === 'linux' &&
  env.GITHUB_EVENT_NAME === 'push' &&
  env.GITHUB_REF === 'refs/heads/main' &&
  !env.TURBO_CACHE_DIR &&
  !env.TURBO_REMOTE_CACHE_READ_ONLY &&
  !env.TURBO_REMOTE_CACHE_SIGNATURE_KEY;

function validTasks(ids: unknown): ids is string[] {
  return (
    Array.isArray(ids) &&
    ids.length > 0 &&
    ids.length <= maxTasks &&
    ids.every(
      (id) =>
        typeof id === 'string' &&
        id.length <= 256 &&
        /^(?:\/\/|(?:@[\w.-]+\/)?[\w.-]+)#[\w.:-]+$/.test(id),
    )
  );
}

export function retryTasks(env: NodeJS.ProcessEnv, mode: string) {
  if (!mainPush(env) || (mode !== '' && mode !== 'read-write')) return [];
  const ids = (env['INPUT_RETRY-TASKS'] || '')
    .split(/\r?\n/)
    .map((id) => id.trim())
    .filter(Boolean);
  if (ids.length && !validTasks(ids))
    throw new Error('Invalid Turbo retry task IDs');
  return ids;
}

export function canRetry(env: NodeJS.ProcessEnv, state: ReportState) {
  return (
    mainPush(env) &&
    validTasks(state.retryTasks) &&
    /^[a-f0-9]{40}$/.test(env.GITHUB_SHA ?? '') &&
    env.TURBO_API === state.endpoint &&
    env.TURBO_TEAM === state.project &&
    env.TURBO_CACHE === 'local:rw,remote:rw'
  );
}

interface Candidate {
  hash: string;
  start: number;
  end: number;
}

// Keep run provenance local. Never add the SCM or command to the report.
export function collectRetries(state: ReportState, sha: string) {
  const seen = new Set<string>();
  const candidates = new Map<string, Candidate>();
  function observe(source: Record<string, unknown>) {
    const run = object(source.execution);
    const eligible =
      source.turboVersion === '2.10.12' &&
      run.exitCode === 0 &&
      (source.scm as { sha?: unknown } | null)?.sha === sha &&
      typeof run.startTime === 'number' &&
      run.startTime >= state.startedAt &&
      typeof run.endTime === 'number' &&
      run.endTime <= Date.now();
    for (const value of source.tasks as unknown[]) {
      const task = object(value);
      const hash = task.hash;
      if (typeof hash !== 'string' || !/^[0-9a-f]{16}$/.test(hash)) continue;
      if (seen.has(hash)) {
        candidates.delete(hash);
        continue;
      }
      seen.add(hash);
      if (
        !eligible ||
        candidates.size >= maxTasks ||
        typeof task.taskId !== 'string' ||
        !state.retryTasks?.includes(task.taskId)
      )
        continue;
      const cache = object(task.cache);
      const {
        startTime: start,
        endTime: end,
        exitCode,
      } = object(task.execution);
      if (
        cache.status === 'MISS' &&
        cache.local === false &&
        cache.remote === false &&
        object(task.resolvedTaskDefinition).cache === true &&
        exitCode === 0 &&
        typeof start === 'number' &&
        typeof end === 'number' &&
        start >= Number(run.startTime) &&
        end >= start &&
        end <= Number(run.endTime)
      )
        candidates.set(hash, { hash, start, end });
    }
  }
  return { observe, candidates };
}

async function readFile(path: string, task: Candidate, limit: number) {
  const file = await open(
    path,
    constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
  );
  try {
    const before = await file.stat();
    if (
      !before.isFile() ||
      before.nlink !== 1 ||
      before.size <= 0 ||
      before.size > limit ||
      before.mtimeMs < task.start ||
      before.mtimeMs > task.end + 5000 ||
      (await realpath('/proc/self/fd/' + file.fd)) !== path
    )
      return;
    const bytes = Buffer.alloc(before.size);
    const read = await file.read(bytes);
    const after = await file.stat();
    if (
      read.bytesRead === before.size &&
      before.ctimeMs === after.ctimeMs &&
      before.size === after.size &&
      after.nlink === 1
    )
      return bytes;
  } finally {
    await file.close();
  }
}

async function localArtifact(
  directory: string,
  task: Candidate,
  sha: string,
  limit: number,
) {
  const prefix = join(directory, '.turbo/cache', task.hash);
  const meta = await readFile(prefix + '-meta.json', task, 4096);
  if (!meta) return;
  const {
    hash,
    duration,
    sha: commit,
    dirty_hash,
  } = object(JSON.parse(meta.toString()));
  if (
    hash !== task.hash ||
    commit !== sha ||
    dirty_hash !== null ||
    typeof duration !== 'number' ||
    !Number.isSafeInteger(duration) ||
    duration < 0 ||
    duration > task.end - task.start + 1000
  )
    return;
  const body = await readFile(
    prefix + '.tar.zst',
    task,
    Math.min(maxArchive, limit),
  );
  if (!body) return;
  // Avoid publishing a truncated local write under an immutable task key.
  // Check the completed tar framing without extracting or repacking it.
  const tar = zstdDecompressSync(body, { maxOutputLength: 32 * 1024 ** 2 });
  if (
    tar.length >= 1536 &&
    tar.length % 512 === 0 &&
    tar.toString('ascii', 257, 262) === 'ustar' &&
    tar.subarray(-1024).every((byte) => byte === 0)
  )
    return { body, duration };
}

export async function retryMissingUploads(
  state: ReportState,
  sha: string,
  candidates: Iterable<Candidate>,
  token: string,
  fetcher: typeof fetch = fetch,
) {
  const signal = AbortSignal.timeout(8000);
  const headers = { Authorization: 'Bearer ' + token };
  const options = { headers, signal, redirect: 'error' } as const;
  let remaining = maxBatch;
  let recovered = 0,
    present = 0,
    skipped = 0;
  for (const task of candidates) {
    signal.throwIfAborted();
    const url = new URL('/v8/artifacts/' + task.hash, state.endpoint);
    const head = await fetcher(url, { ...options, method: 'HEAD' });
    await head.body?.cancel();
    if (head.headers.has('x-layercache-degraded'))
      throw new Error('Artifact availability unknown');
    if (head.status === 200) {
      present++;
      continue;
    }
    if (head.status !== 404) throw new Error('Artifact availability unknown');
    const archive = await localArtifact(
      state.directory,
      task,
      sha,
      remaining,
    ).catch(() => undefined);
    if (!archive) {
      skipped++;
      continue;
    }
    remaining -= archive.body.length;
    signal.throwIfAborted();
    const response = await fetcher(url, {
      ...options,
      method: 'PUT',
      body: archive.body,
      headers: {
        ...headers,
        'Content-Type': 'application/octet-stream',
        'x-artifact-duration': String(archive.duration),
        'x-artifact-source-sha': sha,
      },
    });
    await response.body?.cancel();
    if (
      response.status !== 200 ||
      response.headers.has('x-layercache-degraded')
    )
      throw new Error('Artifact retry rejected');
    recovered++;
  }
  return { recovered, present, skipped };
}
