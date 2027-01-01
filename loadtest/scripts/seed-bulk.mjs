#!/usr/bin/env node
/**
 * Seeds synthetic Business Suite data via app actions (no personal names).
 */
import { randomUUID } from 'node:crypto';
import { parseArgs } from 'node:util';

const { values: opt } = parseArgs({
  options: {
    org: { type: 'string' },
    url: { type: 'string' },
    workspace: { type: 'string', default: 'default' },
    contacts: { type: 'string', default: '600' },
    accounts: { type: 'string', default: '120' },
    products: { type: 'string', default: '80' },
    orders: { type: 'string', default: '200' },
    passwordFile: { type: 'string' },
  },
});
const base = (opt.url || '').replace(/\/$/, '');
const ws = opt.workspace || 'default';
const host = new URL(base).host;
const shellOrigin = process.env.FLUTICS_PUBLIC_URL || `http://cells.test:${new URL(base).port || '8080'}`;
const password = opt.passwordFile
  ? (await import('node:fs')).readFileSync(opt.passwordFile, 'utf8').trim()
  : process.env.LOADTEST_PASSWORD;
if (!password) {
  console.error('set LOADTEST_PASSWORD or run provision.sh first');
  process.exit(1);
}

if (!opt.org || !base) {
  console.error('usage: seed-bulk.mjs --org org1 --url http://org1.cells.test:18080');
  process.exit(2);
}

const runTag = String(Math.floor(Date.now() / 1000));
const counts = {
  contacts: Number(opt.contacts),
  accounts: Number(opt.accounts),
  products: Number(opt.products),
  orders: Number(opt.orders),
};

let csrf = '';
let cookieJar = '';

async function login() {
  const email = `${opt.org}-admin@load.test`;
  const res = await fetch(`${base}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Host: host, Origin: shellOrigin },
    body: JSON.stringify({ email, password }),
  });
  if (!res.ok) throw new Error(`login ${res.status}`);
  const setCookie = res.headers.getSetCookie?.() || [];
  cookieJar = setCookie.map((c) => c.split(';')[0]).join('; ');
  const body = await res.json();
  csrf = body.csrf_token;
}

async function api(method, path, json) {
  const res = await fetch(`${base}${path}`, {
    method,
    headers: {
      'Content-Type': 'application/json',
      Host: host,
      Origin: shellOrigin,
      Cookie: cookieJar,
      'X-CSRF-Token': csrf,
    },
    body: json ? JSON.stringify(json) : undefined,
  });
  if (!res.ok) {
    const t = await res.text();
    throw new Error(`${method} ${path} ${res.status}: ${t.slice(0, 200)}`);
  }
  return res.headers.get('content-type')?.includes('json') ? res.json() : null;
}

const action = (app, id, args) => api('POST', `/api/v1/w/${ws}/apps/${app}/actions/${id}`, { args });
const query = (app, id, args = {}) => api('POST', `/api/v1/w/${ws}/apps/${app}/queries/${id}`, { args });

async function batch(label, n, concurrency, fn) {
  let i = 0;
  const workers = Array.from({ length: concurrency }, async () => {
    while (i < n) {
      const idx = i++;
      await fn(idx);
    }
  });
  await Promise.all(workers);
  console.log(`[seed] ${label}: ${n}`);
}

await login();

const accountIds = [];
await batch('accounts', counts.accounts, 8, async (n) => {
  const id = randomUUID();
  await action('sales', 'save_account', {
    id,
    legal_name: `Synthetic Account ${String(n + 1).padStart(5, '0')}`,
    allow_duplicate: true,
  });
  accountIds.push(id);
});

await batch('contacts', counts.contacts, 12, async (n) => {
  const id = randomUUID();
  await action('sales', 'save_contact', {
    id,
    full_name: `Synthetic Contact ${String(n + 1).padStart(5, '0')}`,
    email: `c${n + 1}-${runTag}@${opt.org}.load.test`,
    allow_duplicate: true,
  });
  if (n % 5 === 0 && accountIds.length) {
    await action('sales', 'link_contact', {
      id: randomUUID(),
      account_id: accountIds[n % accountIds.length],
      contact_id: id,
      role: 'buyer',
    });
  }
});

const warehouse = (await query('inventory', 'locations_list', {}))?.rows?.[0];
if (!warehouse) {
  await action('inventory', 'save_location', {
    code: 'WH-MAIN',
    name: 'Main Warehouse',
    kind: 'warehouse',
  });
}

const productIds = [];
for (let n = 0; n < counts.products; n++) {
  const code = `${opt.org}-SKU-${String(n + 1).padStart(5, '0')}`;
  await action('inventory', 'save_item', {
    sku: code,
    name: `Synthetic Item ${code}`,
    uom: 'ea',
    std_cost_minor: 1000 + n,
  });
  const row = (await query('inventory', 'stock_list', { q: code, limit: 5 }))?.rows?.find((r) => r.sku === code);
  if (!row?.id) throw new Error(`inventory item missing for ${code}`);
  const prodId = randomUUID();
  await action('sales', 'save_product', {
    id: prodId,
    code,
    name: `Synthetic Product ${code}`,
    inventory_item_id: row.id,
    list_price_minor: 2500 + n * 10,
  });
  productIds.push({ prodId, itemId: row.id, code });
}
console.log(`[seed] products: ${productIds.length}`);

const locRows = (await query('inventory', 'locations_list', {}))?.rows || [];
const locId = locRows[0]?.id;
if (locId) {
  for (const p of productIds) {
    await action('inventory', 'post_movement', {
      kind: 'receipt',
      item_id: p.itemId,
      to_location_id: locId,
      qty: 500,
      unit_cost_minor: 1000,
      reason: 'loadtest seed',
      client_ref: randomUUID(),
    }).catch((e) => console.warn(`[seed] stock for ${p.code}: ${e.message}`));
  }
}

await batch('orders', counts.orders, 6, async (n) => {
  const acc = accountIds[n % accountIds.length];
  const prod = productIds[n % productIds.length];
  const orderId = randomUUID();
  await action('sales', 'save_order', {
    id: orderId,
    account_id: acc,
    client_ref: randomUUID(),
  });
  await action('sales', 'save_order_line', {
    id: randomUUID(),
    order_id: orderId,
    line_no: 1,
    product_id: prod.prodId,
    qty: 1 + (n % 5),
    unit_price_minor: 2500,
  });
  if (n % 3 === 0) {
    await action('sales', 'confirm_order', { order_id: orderId }).catch((e) => console.warn(`[seed] confirm order ${n}: ${e.message}`));
  }
});

console.log(`[seed] ${opt.org} done`, counts);
