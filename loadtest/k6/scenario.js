import http from 'k6/http';
import { check, sleep } from 'k6';
import { Trend, Rate, Counter } from 'k6/metrics';
import { randomItem, randomIntBetween, uuidv4 } from 'https://jslib.k6.io/k6-utils/1.4.0/index.js';

const errRate = new Rate('errors');
const loginTime = new Trend('login_duration', true);
const queryTime = new Trend('query_duration', true);
const writes = new Counter('write_ops');

const BASE_PORT = __ENV.FLUTICS_PORT || '8080';
const PASSWORD = __ENV.LOADTEST_PASSWORD;
if (!PASSWORD) {
  throw new Error('LOADTEST_PASSWORD is required (run loadtest/scripts/load-password.sh via run-benchmark.sh or export it)');
}
const SHELL_ORIGIN = __ENV.FLUTICS_PUBLIC_URL || 'http://cells.test:8080';
const ORGS = [1, 2, 3, 4, 5].map((n) => ({
  slug: `org${n}`,
  host: `org${n}.cells.test`,
  base: `http://org${n}.cells.test:${BASE_PORT}`,
  users: [1, 2, 3, 4].map((u) => `org${n}-user${u}@load.test`),
}));

const minute = __ENV.K6_PROFILE === 'minute';

export const options = minute
  ? {
      scenarios: {
        steady: {
          executor: 'constant-vus',
          vus: Number(__ENV.K6_VUS || 25),
          duration: __ENV.K6_DURATION || '60s',
          gracefulStop: '5s',
        },
      },
      thresholds: {
        errors: ['rate<0.15'],
        http_req_failed: ['rate<0.20'],
        http_req_duration: ['p(95)<2000'],
      },
    }
  : {
      scenarios: {
        ramp: {
          executor: 'ramping-vus',
          startVUs: 0,
          stages: [
            { duration: '30s', target: 5 },
            { duration: '60s', target: 15 },
            { duration: '60s', target: 30 },
            { duration: '60s', target: 50 },
            { duration: '60s', target: 75 },
            { duration: '120s', target: 100 },
            { duration: '120s', target: 125 },
          ],
          gracefulRampDown: '20s',
        },
      },
      thresholds: {
        errors: ['rate<0.05'],
        http_req_failed: ['rate<0.10'],
        http_req_duration: ['p(95)<1000'],
      },
    };

function jarHeaders(jar, host, csrf, extra) {
  const cookies = jar.cookiesForURL(`http://${host}:${BASE_PORT}/`);
  const cookie = Object.entries(cookies)
    .map(([k, v]) => `${k}=${v[0]}`)
    .join('; ');
  const h = {
    Host: host,
    Origin: SHELL_ORIGIN,
    Cookie: cookie,
    'X-CSRF-Token': csrf || '',
    'Content-Type': 'application/json',
  };
  if (extra) Object.assign(h, extra);
  return h;
}

// ponytail: per-VU session cache — login once per virtual user, not every iteration.
const vuSession = {};

function login(jar, org) {
  const user = randomItem(org.users);
  const start = Date.now();
  const res = http.post(
    `${org.base}/api/v1/auth/login`,
    JSON.stringify({ email: user, password: PASSWORD }),
    { jar, headers: { Host: org.host, Origin: SHELL_ORIGIN, 'Content-Type': 'application/json' }, tags: { name: 'login' } },
  );
  loginTime.add(Date.now() - start);
  const ok = check(res, { 'login 200': (r) => r.status === 200 });
  errRate.add(!ok);
  if (!ok) return null;
  return res.json('csrf_token');
}

function appQuery(jar, org, csrf, app, qid, args, tag) {
  const res = http.post(
    `${org.base}/api/v1/w/default/apps/${app}/queries/${qid}`,
    JSON.stringify({ args: args || {} }),
    { jar, headers: jarHeaders(jar, org.host, csrf), tags: { name: tag || qid } },
  );
  queryTime.add(res.timings.duration);
  const ok = check(res, { [`${qid} 200`]: (r) => r.status === 200 });
  errRate.add(!ok);
  return ok ? res.json() : null;
}

function appAction(jar, org, csrf, app, aid, args, tag) {
  const res = http.post(
    `${org.base}/api/v1/w/default/apps/${app}/actions/${aid}`,
    JSON.stringify({ args: args || {} }),
    { jar, headers: jarHeaders(jar, org.host, csrf), tags: { name: tag || aid } },
  );
  const ok = check(res, { [`${aid} 2xx`]: (r) => r.status >= 200 && r.status < 300 });
  errRate.add(!ok);
  writes.add(1);
  return ok;
}

function mcpToolsList(jar, org, csrf) {
  const res = http.post(
    `${org.base}/mcp?workspace=default`,
  JSON.stringify({
      jsonrpc: '2.0',
      id: 1,
      method: 'tools/list',
      params: {},
    }),
    {
      jar,
      headers: jarHeaders(jar, org.host, csrf, {
        Accept: 'application/json, text/event-stream',
      }),
      tags: { name: 'mcp_tools_list' },
    },
  );
  const ok = check(res, { 'mcp 200': (r) => r.status === 200 });
  errRate.add(!ok);
}

function ensureSession() {
  if (vuSession[__VU] && Math.random() > 0.02) {
    return vuSession[__VU];
  }
  const org = randomItem(ORGS);
  const jar = http.cookieJar();
  const csrf = login(jar, org);
  if (!csrf) return null;
  const s = { org, jar, csrf };
  vuSession[__VU] = s;
  return s;
}

export default function () {
  const sess = ensureSession();
  if (!sess) {
    sleep(1);
    return;
  }
  const { org, jar, csrf } = sess;

  http.get(`${org.base}/api/v1/me`, { jar, headers: jarHeaders(jar, org.host, csrf), tags: { name: 'me' } });
  http.get(`${org.base}/api/v1/workspaces`, { jar, headers: jarHeaders(jar, org.host, csrf), tags: { name: 'workspaces' } });

  const q = randomItem(['a', 'e', 'syn', 'contact', '']);
  appQuery(jar, org, csrf, 'sales', 'contacts_list', { q, limit: 100 }, 'contacts_list');
  appQuery(jar, org, csrf, 'sales', 'accounts_list', { limit: 100 }, 'accounts_list');
  appQuery(jar, org, csrf, 'sales', 'orders_list', { limit: 50 }, 'orders_list');
  appQuery(jar, org, csrf, 'sales', 'products_list', { limit: 50 }, 'products_list');
  appQuery(jar, org, csrf, 'inventory', 'stock_list', { limit: 50 }, 'stock_list');
  appQuery(jar, org, csrf, 'billing', 'invoices_list', { limit: 50 }, 'invoices_list');

  const contacts = appQuery(jar, org, csrf, 'sales', 'contacts_list', { limit: 5 }, 'contacts_pick');
  const contactId = contacts?.rows?.[0]?.id;
  if (contactId && Math.random() < 0.15) {
    appQuery(jar, org, csrf, 'sales', 'contact_detail', { contact_id: contactId }, 'contact_detail');
  }

  if (Math.random() < 0.08) {
    const n = randomIntBetween(1, 99999);
    appAction(
      jar,
      org,
      csrf,
      'sales',
      'save_contact',
      {
        id: uuidv4(),
        full_name: `Load Contact ${n}`,
        email: `load-${n}@${org.slug}.load.test`,
        allow_duplicate: true,
      },
      'write_contact',
    );
  }

  if (Math.random() < 0.03) {
    mcpToolsList(jar, org, csrf);
  }

  sleep(randomIntBetween(1, 3) / 10);
}
