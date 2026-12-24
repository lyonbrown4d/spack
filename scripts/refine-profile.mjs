import { execFile } from 'node:child_process';
import { writeFile } from 'node:fs/promises';
import { performance } from 'node:perf_hooks';
import { setTimeout as sleep } from 'node:timers/promises';
import { promisify } from 'node:util';

const exec = promisify(execFile);
const MiB = 1024 ** 2;

// Private cgroup namespaces expose the container at the mount root.
// With a shared namespace, resolve the container's own v2 membership.
const readCgroup = `
set -eu
root=/sys/fs/cgroup
dir=$root
while IFS=: read -r id controllers path; do
  if [ "$id" = 0 ] && [ "$path" != / ] && [ -r "$root$path/memory.current" ]; then
    dir=$root$path
    break
  fi
done < /proc/self/cgroup
cd "$dir"
read -r current < memory.current
printf 'current %s\\n' "$current"
cat memory.stat cpu.stat
awk '/^VmRSS:/ {rss += $2} END {print "rss", rss*1024}' /proc/[0-9]*/status
`;

async function collect(promises) {
  const results = await Promise.allSettled(promises);
  const errors = results.filter(r => r.status === 'rejected').map(r => r.reason);
  if (errors.length === 1) throw errors[0];
  if (errors.length) throw new AggregateError(errors, 'Multiple profiling operations failed');
  return results.map(r => r.value);
}

function required(fields, key, source) {
  const value = Number(fields[key]);
  if (!Number.isFinite(value) || value < 0) throw new Error(`${source}: invalid or missing ${key}`);
  return value;
}

async function readContainer(name) {
  const { stdout } = await exec('docker', ['exec', name, 'sh', '-c', readCgroup], {
    timeout: 10000, windowsHide: true,
  });
  const fields = Object.fromEntries(stdout.trim().split(/\r?\n/).map(line => line.split(/\s+/)));
  const get = key => required(fields, key, name);
  const current = get('current');
  const inactiveFile = get('inactive_file');
  return {
    name, current, rss: get('rss'), anon: get('anon'), file: get('file'), inactiveFile,
    workingSet: Math.max(0, current - inactiveFile), cpuUsec: get('usage_usec'),
  };
}

async function request(url) {
  const response = await fetch(url, { signal: AbortSignal.timeout(15000), redirect: 'error' });
  if (!response.ok) {
    await response.body?.cancel();
    throw new Error(`GET ${url}: HTTP ${response.status}`);
  }
  return response;
}

async function readGo(url) {
  const text = await (await request(url)).text();
  const fields = {};
  for (const line of text.split('\n')) {
    const match = /^(go_memstats_heap_alloc_bytes|go_memstats_alloc_bytes_total|go_gc_duration_seconds_count|go_gc_duration_seconds_sum)(?:\{.*\})?\s+(\S+)/.exec(line);
    if (match) fields[match[1]] = match[2];
  }
  const get = key => required(fields, key, url);
  return {
    heapBytes: get('go_memstats_heap_alloc_bytes'),
    allocBytes: get('go_memstats_alloc_bytes_total'),
    gcCount: get('go_gc_duration_seconds_count'),
    gcSeconds: get('go_gc_duration_seconds_sum'),
  };
}

async function profile(root, output, kind) {
  const file = `${output}.${kind}.pprof`;
  const response = await request(`${root}/${kind}`);
  const bytes = Buffer.from(await response.arrayBuffer());
  if (!bytes.length) throw new Error(`Empty ${kind} profile`);
  await writeFile(file, bytes);
  const { stdout } = await exec('go', ['tool', 'pprof', '-top', file], {
    timeout: 30000, windowsHide: true, maxBuffer: 8 * MiB,
  });
  await writeFile(`${output}.${kind}.top.txt`, stdout);
}

function summarize(samples) {
  const idle = samples[0];
  const end = samples.at(-1);
  const peak = key => samples.reduce((max, row) => Math.max(max, row[key]), 0);
  const summary = {
    rssMiB: peak('rss') / MiB, idleMiB: idle.workingSet / MiB, peakMiB: peak('workingSet') / MiB,
    endMiB: end.workingSet / MiB, anonMiB: peak('anon') / MiB,
    fileMiB: peak('file') / MiB, currentMiB: peak('current') / MiB,
    cpuPercent: (end.cpuUsec - idle.cpuUsec) / ((end.ms - idle.ms) * 10),
    peakCpuPercent: peak('cpuPercent'),
  };
  if (idle.go) {
    Object.assign(summary, {
      heapMiB: samples.reduce((max, row) => Math.max(max, row.go.heapBytes), 0) / MiB,
      allocMiB: (end.go.allocBytes - idle.go.allocBytes) / MiB,
      gcCount: end.go.gcCount - idle.go.gcCount,
      gcPauseMs: (end.go.gcSeconds - idle.go.gcSeconds) * 1000,
    });
  }
  return summary;
}

export async function sample({ containers, baseURL, output, run }) {
  if (!containers.length || new Set(containers).size !== containers.length) {
    throw new Error('Expected a non-empty list of distinct containers');
  }
  const base = baseURL?.replace(/\/+$/, '');
  const metrics = base && base + (process.env.SPACK_METRICS_PREFIX || '/prometheus');
  const pprof = base && base + (process.env.SPACK_DEBUG_PPROF_PREFIX || '').replace(/\/+$/, '') + '/debug/pprof';
  const samples = [];
  const started = performance.now();

  async function snapshot(phase) {
    const [go, ...rows] = await collect([metrics ? readGo(metrics) : null, ...containers.map(readContainer)]);
    const ms = performance.now() - started;
    const prev = samples.at(-1);
    const point = { phase, ms, containers: rows, go };
    for (const key of ['current', 'rss', 'anon', 'file', 'workingSet', 'cpuUsec']) {
      point[key] = rows.reduce((sum, row) => sum + row[key], 0);
    }
    if (prev && rows.some((row, i) => row.cpuUsec < prev.containers[i].cpuUsec)) {
      throw new Error('Container CPU counter reset during profiling');
    }
    point.cpuPercent = prev ? (point.cpuUsec - prev.cpuUsec) / ((ms - prev.ms) * 10) : 0;
    samples.push(point);
  }

  await snapshot('idle');
  const stop = new AbortController();
  const { signal } = stop;
  const loadStart = performance.now();
  async function workload() {
    try {
      await run();
    } finally {
      stop.abort();
    }
  }

  async function poll() {
    let next = loadStart + 1000;
    while (!signal.aborted) {
      try {
        await sleep(Math.max(0, next - performance.now()), undefined, { signal });
      } catch (error) {
        if (signal.aborted && error.name === 'AbortError') return;
        throw error;
      }
      await snapshot('load');
      // Skip missed ticks rather than stacking Docker processes.
      do { next += 1000; } while (next <= performance.now());
    }
  }

  // Capture both profiles once, independently of the sampling cadence.
  async function capture() {
    if (!pprof) return;
    await sleep(3000);
    if (signal.aborted) throw new Error('Load ended before profiling; increase K6_DURATION');
    await collect(['heap', 'allocs'].map(kind => profile(pprof, output, kind)));
  }

  const work = workload();
  const polling = poll();
  async function finish() {
    try {
      await collect([work, polling]);
    } finally {
      await snapshot('end');
      const summary = summarize(samples);
      await writeFile(output + '.memory.json', JSON.stringify({ summary, samples }, null, 2) + '\n');
    }
    return summarize(samples);
  }
  const [summary] = await collect([finish(), capture()]);
  return summary;
}
