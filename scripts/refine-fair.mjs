import { execFile } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { cpus } from 'node:os';
import { resolve } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import { promisify } from 'node:util';
import { sample } from './refine-profile.mjs';
import { verify } from './refine-verify.mjs';

const exec = promisify(execFile);
const env = process.env;
const id = 'fair-' + randomUUID().slice(0, 12);
const out = resolve('tmp/k6/results', id);
const dist = resolve('tmp/refine-aot/dist');
const compiler = env.SPACK_COMPILER_BENCH_IMAGE || 'spack-compiler-bench:local';
const ports = { direct: 18182, aot: 18183, nginx: 18184, caddy: 18185, traefik: 18186 };
const targets = (env.REFINE_BENCH_TARGETS || Object.keys(ports).join(',')).split(',');
const encodings = (env.FAIR_ENCODINGS || 'identity,gzip').split(',');
const rounds = Number(env.FAIR_ROUNDS || 3);
const duration = env.K6_DURATION || '30s';
const vus = Number(env.K6_VUS || 64);
const workloads = (env.FAIR_WORKLOADS || 'page,static').split(',');
if (![rounds, vus].every(n => Number.isSafeInteger(n) && n > 0) ||
    targets.some(t => !Object.hasOwn(ports,t)) || workloads.some(w => !['page','static'].includes(w)) ||
    encodings.some(e => !['identity','gzip'].includes(e)) || !/^[1-9]\d*[sm]$/.test(duration)) {
  throw new Error('Invalid benchmark matrix');
}
env.REFINE_DIST_VOLUME = id + '-dist';
env.REFINE_BUNDLE_VOLUME = id + '-bundle';
const docker = async (...args) => (await exec('docker',args,{windowsHide:true,maxBuffer:8*1024**2})).stdout.trim();
const compose = (...args) => docker('compose','-p',id,'-f','deploy/bench/docker-compose.refine-fair.yml','--profile','*',...args);
const save = (name,data) => writeFile(out+'/'+name+'.json', JSON.stringify(data,null,2)+'\n');
const rows = [];
const hashes = new Map();
const metadata = { targets, encodings, rounds, duration, vus, workloads, cpu: cpus()[0].model, images:{} };
const url = t => 'http://127.0.0.1:'+ports[t];

async function prepareVolumes() {
  for (const v of [env.REFINE_DIST_VOLUME, env.REFINE_BUNDLE_VOLUME]) await docker('volume','create',v);
  // Generate the gzip bytes once. The compiler imports them as validated sidecars.
  await docker('run','--rm','--user','0:0','--entrypoint','sh','-v',dist+':/src:ro',
    '-v',env.REFINE_DIST_VOLUME+':/dist','-v',env.REFINE_BUNDLE_VOLUME+':/bundle',compiler,
    '-ec',`cp -R /src/. /dist/
      find /dist -type f \\( -name '*.js' -o -name '*.css' -o -name '*.html' \\) -exec gzip -nkf {} +
      chmod -R a+rX /dist
      chown 65532:65532 /bundle`);
  await docker('run','--rm','-v',env.REFINE_DIST_VOLUME+':/dist:ro','-v',env.REFINE_BUNDLE_VOLUME+':/bundle',
    compiler,'compile','/dist','-o','/bundle/app.spack','--compression.mode=off','--image.enable=false');
}

async function start(target) {
  await compose('up','-d',target);
  for (let i=0;i<60;i++) {
    const res = await fetch(url(target), {signal:AbortSignal.timeout(1500)}).catch(()=>null);
    await res?.body?.cancel();
    if (res?.status===200) return;
    await sleep(250);
  }
  throw new Error(target+' not ready');
}

async function validate(target,paths) {
  for (const encoding of encodings) {
    const manifest = await verify({baseURL:url(target),dist,paths,encoding});
    await save(target+'-'+encoding,manifest);
    for (const item of manifest) {
      const key = encoding+':'+item.path;
      if (hashes.has(key) && hashes.get(key)!==item.sha256) throw new Error(target+' wire mismatch '+key);
      hashes.set(key,item.sha256);
    }
  }
  console.log('Verified',target,paths.length,'paths',encodings.join(','));
}

async function measure(target,encoding,workload,round,paths,containers) {
  const name = [target,encoding,workload,round].join('-');
  const output = out+'/'+name;
  const k6 = id+'-load';
  const page = workload==='page';
  const baseURL = ['direct','aot'].includes(target) ? url(target) : null;
  console.log('Running', name);
  const launch = () => compose('run','--name',k6,'--no-deps','-d',
    '-e','TARGET_URL=http://'+target+':'+(target==='nginx'?8080:80),
    '-e','ASSET_PATHS='+paths.slice(1).join(','),'-e','BENCH_PATHS='+paths.join(','),
    '-e','ACCEPT_ENCODING='+encoding,'-e','VUS='+vus,'-e','DURATION='+duration,
    'k6','run','--quiet','--summary-export=/tmp/result.json','/scripts/'+(page?'frontend-page':'static-assets')+'.js');
  try {
    const stats = await sample({containers,baseURL,output,run:async()=>{
      await launch();
      const code = await docker('wait',k6);
      if (code!=='0') throw new Error('k6 exited '+code+' '+await docker('logs',k6));
    }});
    await docker('cp',k6+':/tmp/result.json',output+'.json');
    const {metrics:m} = JSON.parse(await readFile(output+'.json','utf8'));
    if (!m.http_reqs.rate || m.http_req_failed.passes || m.checks.fails || !m.checks.passes) throw new Error(name+' failed HTTP checks');
    const row = {target,encoding,workload,round,qps:m.http_reqs.rate,iterations:m.iterations.rate,
      p95:m.http_req_duration['p(95)'],p99:m.http_req_duration['p(99)'],...stats};
    rows.push(row);
    console.log(name,Math.round(row.qps),'req/s',row.peakMiB.toFixed(1),'MiB');
    await report();
  } finally { await docker('rm','-f',k6).catch(e=>{if (!e.stderr?.includes('No such container')) throw e;}); }
}

async function report() {
  await save('report',{metadata,rows});
  const lines = ['# Refine benchmark: '+vus+' VUs, '+duration+' per run',
    'Median of runs; memory peaks are sampled maxima. Traefik includes nginx. RSS sums processes and can count shared pages twice.',
    '|Target / coding / workload|Runs|QPS|Iterations/s|P95 ms|P99 ms|Warm MiB|Peak MiB|RSS MiB|File MiB|CPU %|Heap MiB|GC|',
    '|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|'];
  for (const [key,group] of Object.entries(Object.groupBy(rows,r=>[r.target,r.encoding,r.workload].join(' / ')))) {
    const values = ['qps','iterations','p95','p99','idleMiB','peakMiB','rssMiB','fileMiB','cpuPercent','heapMiB','gcCount'].map(k=>{
      const a = group.map(r=>r[k]).sort((x,y)=>x-y);
      if (a[0]==null) return '-';
      return (['peakMiB','rssMiB','fileMiB','heapMiB'].includes(k) ? a.at(-1) :
        (a[Math.floor((a.length-1)/2)]+a[Math.floor(a.length/2)])/2).toFixed(2);
    });
    lines.push('|'+[key,group.length,...values].join('|')+'|');
  }
  await writeFile(out+'/report.md',lines.join('\n')+'\n');
}

if (env.REFINE_AOT_SKIP_PREPARE!=='true') {
  const bash = process.platform==='win32' ? resolve(env.ProgramFiles,'Git/bin/bash.exe') : 'bash';
  await exec(bash,['scripts/refine-aot-bench.sh','prepare'],{maxBuffer:16*1024**2});
}
const pathsFile = await readFile('tmp/refine-aot/paths.env','utf8');
const paths = ['/',...pathsFile.match(/^REFINE_K6_ASSET_PATHS=(.+)$/m)[1].trim().split(',')];
await mkdir(out,{recursive:true});
console.log(out);
metadata.docker = JSON.parse(await docker('info','--format','{"cpus":{{.NCPU}},"memory":{{.MemTotal}}}'));
metadata.config = JSON.parse(await compose('config','--format','json')).services;
try {
  await prepareVolumes();
  for (const t of targets) await start(t);
  for (const t of targets) {
    await validate(t,paths);
    metadata.images[t] = await docker('inspect','--format','{{.Image}}',await compose('ps','-q',t));
  }
  await compose('down');
  for (const target of targets) {
    await start(target);
    const containers = (await compose('ps','-q')).split(/\s+/);
    await validate(target,paths);
    for (let round=1;round<=rounds;round++) {
      for (const encoding of encodings) for (const workload of workloads) {
        await measure(target,encoding,workload,round,paths,containers);
      }
    }
    await compose('down');
  }
} finally {
  await compose('down','--remove-orphans');
  await docker('volume','rm',env.REFINE_DIST_VOLUME,env.REFINE_BUNDLE_VOLUME);
}
