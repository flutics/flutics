#!/usr/bin/env node
/** Summarize k6 JSON output (streaming): RPS and p95 by time window. */
import fs from 'fs';
import readline from 'readline';

const path = process.argv[2];
const windowSec = Number(process.env.WINDOW_SEC || 30);
const warmupSec = Number(process.env.WARMUP_SEC || 0); // leaves the login burst out of the endpoint table
if (!path) {
  console.error('usage: analyze-k6.mjs results.json');
  process.exit(1);
}

function pctl(arr, p) {
  if (!arr.length) return 0;
  const s = arr.sort((a, b) => a - b);
  const i = Math.ceil((p / 100) * s.length) - 1;
  return s[Math.max(0, i)];
}

const buckets = new Map(); // windowIndex -> { dur: [], ok, fail, vu }
const byName = new Map();
let t0 = Infinity;
let tEnd = 0;
let lastVu = 0;

const rl = readline.createInterface({ input: fs.createReadStream(path), crlfDelay: Infinity });
for await (const line of rl) {
  let o;
  try {
    o = JSON.parse(line);
  } catch {
    continue;
  }
  if (o.type !== 'Point') continue;
  const t = typeof o.data.time === 'string' ? Date.parse(o.data.time) : o.data.time;
  if (o.metric === 'vus') {
    lastVu = o.data.value;
    continue;
  }
  if (o.metric !== 'http_req_duration') continue;
  t0 = Math.min(t0, t);
  tEnd = Math.max(tEnd, t);
  const win = Math.floor(t / (windowSec * 1000));
  if (!buckets.has(win)) buckets.set(win, { dur: [], ok: 0, fail: 0, vu: 0 });
  const b = buckets.get(win);
  b.vu = lastVu;
  const st = o.data.tags?.status || '';
  const ok = st === '200' || st === '201' || st === '204';
  if (ok) {
    b.ok++;
    b.dur.push(o.data.value);
    const name = o.data.tags?.name || 'unknown';
    if (!byName.has(name)) byName.set(name, []);
    byName.get(name).push([t, o.data.value]);
  } else b.fail++;
}

if (t0 === Infinity) {
  console.error('no http_req_duration points');
  process.exit(1);
}

console.log('window_sec', windowSec);
console.log('from', new Date(t0).toISOString(), 'to', new Date(tEnd).toISOString());

let best500 = { rps: 0, vu: 0, p95: 0 };
let best1000 = { rps: 0, vu: 0, p95: 0 };

for (const [win, b] of [...buckets.entries()].sort((a, c) => a[0] - c[0])) {
  const total = b.ok + b.fail;
  if (!total) continue;
  const start = new Date(win * windowSec * 1000).toISOString().slice(11, 19);
  const rps = b.ok / windowSec;
  const p95 = pctl(b.dur, 95);
  const p50 = pctl(b.dur, 50);
  const failRate = b.fail / total;
  console.log(
    [start, `vus~${b.vu}`, `rps=${rps.toFixed(1)}`, `ok=${b.ok}`, `fail=${b.fail}`, `p50=${p50.toFixed(0)}ms`, `p95=${p95.toFixed(0)}ms`].join(' '),
  );
  if (b.ok >= 20 && p95 < 500 && failRate < 0.02 && rps > best500.rps) best500 = { rps, vu: b.vu, p95 };
  if (b.ok >= 20 && p95 < 1000 && failRate < 0.05 && rps > best1000.rps) best1000 = { rps, vu: b.vu, p95 };
}

const slow = [...byName.entries()]
  .map(([name, pts]) => {
    const vals = pts.filter(([t]) => t - t0 >= warmupSec * 1000).map(([, v]) => v);
    return { name, p50: pctl(vals, 50), p95: pctl(vals, 95), n: vals.length };
  })
  .sort((a, b) => b.p95 - a.p95)
  .slice(0, 20);
console.log(`\nslowest endpoints (after ${warmupSec}s warm-up):`);
for (const s of slow) console.log(`  ${s.name}: p50=${s.p50.toFixed(0)}ms p95=${s.p95.toFixed(0)}ms n=${s.n}`);
console.log('\ncapacity (sustained 30s windows):');
console.log('  p95<500ms:', best500);
console.log('  p95<1s:', best1000);
