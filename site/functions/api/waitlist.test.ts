import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { onRequest } from './waitlist.ts';

const realFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = realFetch;
});

type Forwarded = { url: string; init: RequestInit; body: unknown };

function stub(forwarded: Forwarded[], status = 204) {
  globalThis.fetch = (async (url: string, init: RequestInit) => {
    forwarded.push({ url, init, body: JSON.parse(String(init.body)) });
    return new Response(null, { status });
  }) as typeof fetch;
}

function call(body: unknown, env: Record<string, string> = {}, method = 'POST') {
  const request = new Request('https://site.test/api/waitlist', {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: method === 'POST' ? JSON.stringify(body) : undefined,
  });
  return onRequest({ request, env });
}

const env = { WAITLIST_PROVIDER_URL: 'https://provider.test/subscribe', WAITLIST_PROVIDER_TOKEN: 'tok' };

test('invalid email is rejected without forwarding', async () => {
  const forwarded: Forwarded[] = [];
  stub(forwarded);
  const response = await call({ email: 'nope', source: 'marketing-site' }, env);
  assert.equal(response.status, 400);
  assert.match((await response.json()).error, /email/i);
  assert.equal(forwarded.length, 0);
});

test('a filled honeypot returns 204 and forwards nothing', async () => {
  const forwarded: Forwarded[] = [];
  stub(forwarded);
  const response = await call({ email: 'ceo@example.com', website: 'bot' }, env);
  assert.equal(response.status, 204);
  assert.equal(forwarded.length, 0);
});

test('unset provider returns 503, never a fake success', async () => {
  const forwarded: Forwarded[] = [];
  stub(forwarded);
  const response = await call({ email: 'ceo@example.com' }, {});
  assert.equal(response.status, 503);
  assert.match((await response.json()).error, /not configured/i);
  assert.equal(forwarded.length, 0);
});

test('a failing provider becomes 502', async () => {
  const forwarded: Forwarded[] = [];
  stub(forwarded, 500);
  const response = await call({ email: 'ceo@example.com' }, env);
  assert.equal(response.status, 502);
  assert.equal(forwarded.length, 1);
});

test('success forwards the exact payload with the bearer token', async () => {
  const forwarded: Forwarded[] = [];
  stub(forwarded);
  const response = await call({ email: ' ceo@example.com ', source: 'exit-modal' }, env);
  assert.equal(response.status, 204);
  assert.equal(forwarded.length, 1);
  assert.equal(forwarded[0].url, 'https://provider.test/subscribe');
  assert.equal(forwarded[0].init.method, 'POST');
  assert.equal((forwarded[0].init.headers as Record<string, string>).Authorization, 'Bearer tok');
  assert.deepEqual(forwarded[0].body, { email: 'ceo@example.com', source: 'exit-modal' });
});

test('a non-POST method is 405 with Allow: POST', async () => {
  const forwarded: Forwarded[] = [];
  stub(forwarded);
  const response = await call(undefined, env, 'GET');
  assert.equal(response.status, 405);
  assert.equal(response.headers.get('Allow'), 'POST');
  assert.equal(forwarded.length, 0);
});

test('a JSON null body is a 400, not a crash', async () => {
  const forwarded: Forwarded[] = [];
  stub(forwarded);
  // `null` is valid JSON, so request.json() resolves to null rather than
  // throwing. Reading a field off it would be a 500.
  const response = await call(null, env);
  assert.equal(response.status, 400);
  assert.equal(forwarded.length, 0);
});

test('malformed JSON is a 400', async () => {
  const forwarded: Forwarded[] = [];
  stub(forwarded);
  const request = new Request('https://site.test/api/waitlist', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: '{not json',
  });
  const response = await onRequest({ request, env });
  assert.equal(response.status, 400);
  assert.equal(forwarded.length, 0);
});

test('refuses a plain-http provider rather than send the token in cleartext', async () => {
  const forwarded: Forwarded[] = [];
  stub(forwarded);
  const response = await call({ email: 'ceo@example.com' }, {
    WAITLIST_PROVIDER_URL: 'http://provider.test/subscribe',
    WAITLIST_PROVIDER_TOKEN: 'tok',
  });
  assert.equal(response.status, 500);
  assert.equal(forwarded.length, 0);
});

test('a provider that cannot be reached is a 502', async () => {
  globalThis.fetch = (async () => {
    throw new Error('ECONNREFUSED');
  }) as typeof fetch;
  const response = await call({ email: 'ceo@example.com' }, env);
  assert.equal(response.status, 502);
});

test('a missing source defaults and the token never reaches the response', async () => {
  const forwarded: Forwarded[] = [];
  stub(forwarded);
  const response = await call({ email: 'ceo@example.com' }, env);
  assert.equal(response.status, 204);
  assert.equal(forwarded[0].body.source, 'marketing-site');
  // The bearer token is outbound only: it must not appear in any response.
  const body = await response.text();
  assert.equal(body.includes('tok'), false);
});
