#!/usr/bin/env node
/**
 * SSE load clients for shared-cell tests. Limits (internal/core/realtime_stream.go):
 * 10 streams/user, 200/org, 1000/instance — HTTP 429 with "too many open realtime streams" is OK.
 */
import http from 'node:http';

const PORT = process.env.FLUTICS_PORT || '8080';
const PASSWORD = process.env.LOADTEST_PASSWORD;
if (!PASSWORD) {
  console.error('LOADTEST_PASSWORD is required');
  process.exit(2);
}
const SHELL_ORIGIN = process.env.FLUTICS_PUBLIC_URL || `http://cells.test:${PORT}`;
const WS = process.env.FLUTICS_WORKSPACE || 'default';
const APP = process.env.RT_APP || 'rt-ping';
const CHANNEL = process.env.RT_CHANNEL || 'ping';
const N = Math.max(0, parseInt(process.env.RT_CONNECTIONS || '0', 10));
const HOLD_SEC = Math.max(1, parseInt(process.env.RT_SECONDS || '60', 10));
const RAMP_SEC = Math.max(0, parseInt(process.env.RT_RAMP_SECONDS || '30', 10));
const PING_EVERY_MS = Math.max(2000, parseInt(process.env.RT_PING_MS || '5000', 10));
const ONE_USER = process.env.RT_ONE_USER || '';
const MAX_STREAMS = 200;
const LIMIT_MSG = 'too many open realtime streams';

const ORGS = [1, 2, 3, 4, 5].map((n) => ({
  slug: `org${n}`,
  host: `org${n}.cells.test`,
  users: [1, 2, 3, 4].map((u) => `org${n}-user${u}@load.test`),
}));

const ALL_USERS = ORGS.flatMap((org) =>
  org.users.map((email) => ({ org, email })),
);

function pct(sorted, p) {
  if (!sorted.length) return null;
  const i = Math.min(sorted.length - 1, Math.max(0, Math.ceil((p / 100) * sorted.length) - 1));
  return sorted[i];
}

async function healthz() {
  return new Promise((resolve) => {
    const req = http.request(
      { host: '127.0.0.1', port: Number(PORT), path: '/healthz', method: 'GET', timeout: 3000 },
      (res) => {
        res.resume();
        resolve(res.statusCode === 200);
      },
    );
    req.on('timeout', () => {
      req.destroy();
      resolve(false);
    });
    req.on('error', () => resolve(false));
    req.end();
  });
}

function httpJson({ host, path, method, headers, body, cookies }) {
  return new Promise((resolve, reject) => {
    const h = { Host: host, ...headers };
    if (cookies) h.Cookie = cookies;
    const req = http.request(
      { host: '127.0.0.1', port: Number(PORT), path, method, headers: h },
      (res) => {
        const chunks = [];
        res.on('data', (c) => chunks.push(c));
        res.on('end', () => {
          const raw = Buffer.concat(chunks).toString('utf8');
          let json = null;
          try {
            json = raw ? JSON.parse(raw) : null;
          } catch {
            json = null;
          }
          resolve({
            status: res.statusCode,
            headers: res.headers,
            body: raw,
            json,
            setCookies: res.headers['set-cookie'] || [],
          });
        });
      },
    );
    req.on('error', reject);
    if (body != null) req.write(body);
    req.end();
  });
}

function mergeCookies(existing, setCookie) {
  const jar = new Map();
  for (const part of (existing || '').split(';').map((s) => s.trim()).filter(Boolean)) {
    const eq = part.indexOf('=');
    if (eq > 0) jar.set(part.slice(0, eq), part.slice(eq + 1));
  }
  for (const line of setCookie) {
    const bit = line.split(';')[0];
    const eq = bit.indexOf('=');
    if (eq > 0) jar.set(bit.slice(0, eq).trim(), bit.slice(eq + 1).trim());
  }
  return [...jar.entries()].map(([k, v]) => `${k}=${v}`).join('; ');
}

async function loginUser(org, email) {
  const res = await httpJson({
    host: org.host,
    path: '/api/v1/auth/login',
    method: 'POST',
    headers: { Origin: SHELL_ORIGIN, 'Content-Type': 'application/json' },
    body: JSON.stringify({ email, password: PASSWORD }),
  });
  if (res.status !== 200 || !res.json?.csrf_token) {
    throw new Error(`login ${email}: HTTP ${res.status}`);
  }
  return {
    org,
    email,
    cookies: mergeCookies('', res.setCookies),
    csrf: res.json.csrf_token,
  };
}

async function appToken(sess) {
  const res = await httpJson({
    host: sess.org.host,
    path: `/api/v1/w/${WS}/apps/${APP}/token`,
    method: 'POST',
    headers: {
      Origin: SHELL_ORIGIN,
      'Content-Type': 'application/json',
      'X-CSRF-Token': sess.csrf,
    },
    cookies: sess.cookies,
    body: '{}',
  });
  if (res.status !== 200 || !res.json?.token) {
    throw new Error(`token ${sess.email}: HTTP ${res.status} ${res.body?.slice(0, 120)}`);
  }
  return res.json.token;
}

function openStream(org, bearer, holdSec = HOLD_SEC) {
  const started = Date.now();
  return new Promise((resolve) => {
    const state = {
      opened: false,
      refused: null,
      droppedEarly: false,
      events: 0,
      openMs: null,
      delays: [],
    };
    const body = JSON.stringify({ subscribe: [{ channel: CHANNEL }] });
    let holdTimer;
    let intentionalClose = false;
    const finish = () => {
      clearTimeout(holdTimer);
      resolve(state);
    };
    const req = http.request(
      {
        host: '127.0.0.1',
        port: Number(PORT),
        path: `/api/v1/w/${WS}/apps/${APP}/realtime`,
        method: 'POST',
        headers: {
          Host: org.host,
          Authorization: `Bearer ${bearer}`,
          'Content-Type': 'application/json',
          'Content-Length': Buffer.byteLength(body),
        },
      },
      (res) => {
        if (res.statusCode !== 200) {
          const chunks = [];
          res.on('data', (c) => chunks.push(c));
          res.on('end', () => {
            state.refused = { status: res.statusCode, body: Buffer.concat(chunks).toString('utf8').slice(0, 240) };
            finish();
          });
          return;
        }
        state.opened = true;
        state.openMs = Date.now() - started;
        let buf = '';
        const handleBlock = (block) => {
          const m = /^event: (\w+)\r?\ndata: (.*)$/s.exec(block.trim());
          if (!m) return;
          const name = m[1];
          let data;
          try {
            data = JSON.parse(m[2]);
          } catch {
            return;
          }
          if (name === 'message' && data?.data?.sent_ms != null) {
            state.events++;
            state.delays.push(Date.now() - Number(data.data.sent_ms));
          }
        };
        holdTimer = setTimeout(() => {
          intentionalClose = true;
          req.destroy();
        }, holdSec * 1000);
        res.on('data', (chunk) => {
          buf += chunk.toString('utf8');
          const parts = buf.split('\n\n');
          buf = parts.pop();
          for (const p of parts) handleBlock(p);
        });
        res.on('end', () => {
          if (!intentionalClose) state.droppedEarly = true;
          finish();
        });
        res.on('error', () => {
          if (!intentionalClose) state.droppedEarly = true;
          finish();
        });
      },
    );
    req.on('error', (e) => {
      if (!state.refused) state.refused = { status: 0, body: String(e.message) };
      finish();
    });
    req.write(body);
    req.end();
  });
}

async function pingWrite(sess, n) {
  const res = await httpJson({
    host: sess.org.host,
    path: `/api/v1/w/${WS}/apps/${APP}/actions/ping`,
    method: 'POST',
    headers: {
      Origin: SHELL_ORIGIN,
      'Content-Type': 'application/json',
      'X-CSRF-Token': sess.csrf,
    },
    cookies: sess.cookies,
    body: JSON.stringify({ args: { n } }),
  });
  return res.status >= 200 && res.status < 300;
}

function assignStreams(total) {
  const slots = [];
  if (ONE_USER) {
    const u = ALL_USERS.find((x) => x.email === ONE_USER);
    if (!u) throw new Error(`RT_ONE_USER unknown: ${ONE_USER}`);
    for (let i = 0; i < total; i++) slots.push(u);
    return slots;
  }
  for (let i = 0; i < total; i++) slots.push(ALL_USERS[i % ALL_USERS.length]);
  return slots;
}

function countByUser(slots) {
  const m = new Map();
  for (const { email } of slots) m.set(email, (m.get(email) || 0) + 1);
  return m;
}

async function main() {
  if (N === 0) {
    console.log('realtime-clients: RT_CONNECTIONS=0, nothing to do');
    return;
  }
  if (N > MAX_STREAMS) {
    console.error(`realtime-clients: at most ${MAX_STREAMS} streams (20 users × 10/user)`);
    process.exit(2);
  }
  if (!(await healthz())) {
    console.error('realtime-clients: server unreachable on /healthz');
    process.exit(1);
  }

  const slots = assignStreams(N);
  const perUser = countByUser(slots);
  const sessions = new Map();

  for (const [email, count] of perUser) {
    if (count > 10) {
      console.error(`realtime-clients: ${email} would have ${count} streams (max 10/user)`);
      process.exit(2);
    }
    const slot = slots.find((s) => s.email === email);
    try {
      const sess = await loginUser(slot.org, email);
      const bearer = await appToken(sess);
      sessions.set(email, { ...sess, bearer });
    } catch (e) {
      console.error(`realtime-clients: ${e.message}`);
      process.exit(1);
    }
  }

  let pingSeq = 0;
  const pingByOrg = new Map();
  for (const org of ORGS) {
    const sess = [...sessions.values()].find((s) => s.org.slug === org.slug);
    if (sess) pingByOrg.set(org.slug, sess);
  }
  const pingTimer = setInterval(() => {
    for (const [, sess] of pingByOrg) pingWrite(sess, pingSeq++).catch(() => {});
  }, PING_EVERY_MS);

  const openMs = [];
  const delays = [];
  const refused = new Map();
  let opened = 0;
  let droppedEarly = 0;
  let events = 0;
  let limitRefused = 0;
  let otherFail = 0;

  const TOKEN_REFRESH_SEC = Math.max(60, parseInt(process.env.RT_TOKEN_REFRESH_SEC || '240', 10));
  const longHold = HOLD_SEC > TOKEN_REFRESH_SEC;

  async function holdOne(slot, delayMs) {
    await new Promise((r) => setTimeout(r, delayMs));
    const endAt = Date.now() + HOLD_SEC * 1000;
    const agg = {
      opened: false,
      refused: null,
      droppedEarly: 0,
      events: 0,
      openMs: null,
      delays: [],
    };
    while (Date.now() < endAt) {
      const sess = sessions.get(slot.email);
      sess.bearer = await appToken(sess);
      const sliceSec = Math.min(
        TOKEN_REFRESH_SEC - 15,
        Math.max(1, Math.ceil((endAt - Date.now()) / 1000)),
      );
      const st = await openStream(slot.org, sess.bearer, sliceSec);
      if (st.refused) {
        agg.refused = st.refused;
        return agg;
      }
      if (st.opened) {
        agg.opened = true;
        if (agg.openMs == null && st.openMs != null) agg.openMs = st.openMs;
        agg.events += st.events;
        agg.delays.push(...(st.delays || []));
      }
      if (st.droppedEarly) {
        agg.droppedEarly++;
        await new Promise((r) => setTimeout(r, 1000));
      }
    }
    return agg;
  }

  const opens = slots.map((slot, i) => {
    const delay = RAMP_SEC > 0 ? (i / N) * RAMP_SEC * 1000 : 0;
    if (longHold) return holdOne(slot, delay);
    const { bearer } = sessions.get(slot.email);
    return new Promise((resolve) => {
      setTimeout(() => openStream(slot.org, bearer).then(resolve), delay);
    });
  });

  let dead = false;
  for (const p of opens) {
    if (dead) break;
    const st = await p;
    if (st.refused) {
      const key = String(st.refused.status);
      refused.set(key, (refused.get(key) || 0) + 1);
      const body = st.refused.body || '';
      if (st.refused.status === 429 && body.includes(LIMIT_MSG)) {
        limitRefused++;
      } else {
        otherFail++;
        if (st.refused.status === 0 || st.refused.status >= 500) {
          dead = true;
        }
      }
    }
    if (st.opened) {
      opened++;
      if (st.openMs != null) openMs.push(st.openMs);
      events += st.events;
      delays.push(...(st.delays || []));
    } else if (!st.refused) otherFail++;
    if (typeof st.droppedEarly === 'number') droppedEarly += st.droppedEarly;
    else if (st.droppedEarly) droppedEarly++;
  }

  clearInterval(pingTimer);

  openMs.sort((a, b) => a - b);
  delays.sort((a, b) => a - b);

  console.log('== realtime clients summary ==');
  console.log(`connections=${N} hold_s=${HOLD_SEC} ramp_s=${RAMP_SEC} app=${APP} channel=${CHANNEL}`);
  console.log(`opened=${opened} refused=${[...refused.entries()].map(([k, v]) => `${k}:${v}`).join(' ') || '0'} dropped_early=${droppedEarly} events=${events}`);
  console.log(`limit_429=${limitRefused} other_fail=${otherFail}`);
  console.log(
    `open_ms p50=${pct(openMs, 50)} p95=${pct(openMs, 95)} event_delay_ms p50=${pct(delays, 50)} p95=${pct(delays, 95)}`,
  );

  if (otherFail > 0) {
    console.error(`realtime-clients: ${otherFail} non-limit failures`);
    process.exit(1);
  }
}

main().catch((e) => {
  console.error(e);
  process.exit(1);
});
