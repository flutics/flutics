// @flutics/sdk: the only way an app talks to Flutics. Runs inside the sandboxed
// iframe on the content origin; gets a short-lived per-app token from the shell
// over postMessage and calls the declared queries/actions with it.
import { createElement as h, createElement, useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { Alert, Button, Modal, Select, Table } from 'antd';
import {
  CHART_AXIS_PX,
  CHART_MAX_BAR_WIDTH,
  formatChartXLabel,
  xLabelIndices,
  yAxisTicks,
} from './chartUtil.js';
import { normalizeAppPrimary } from './fluticsTheme.js';

export { formatChartXLabel, xLabelIndices, yAxisTicks } from './chartUtil.js';

const cfgEl = typeof document !== 'undefined' ? document.getElementById('flutics-config') : null;
const cfg = cfgEl ? JSON.parse(cfgEl.textContent) : { api: '', shell: '*', app: 'dev' };

const state = { token: null, exp: 0, user: null, theme: 'light', primaryColor: null, workspace: null, locale: 'en', ready: false };
const routeState = { path: '/', search: '', shellOrigin: '', shellAppPath: '' };
let routeSnapshot = { path: '/', search: '' };
const subs = new Set();
const routeSubs = new Set();
const waiting = [];
let readyResolve;
const readyPromise = new Promise((r) => (readyResolve = r));

function emit() {
  for (const fn of subs) fn();
}
function subscribe(fn) {
  subs.add(fn);
  return () => subs.delete(fn);
}
function subscribeRoute(fn) {
  routeSubs.add(fn);
  return () => routeSubs.delete(fn);
}
function emitRoute() {
  for (const fn of routeSubs) fn();
}
function normalizeAppPath(path) {
  if (!path || path === '/') return '/';
  const p = path.startsWith('/') ? path : '/' + path;
  return p.replace(/\/+/g, '/');
}
function normalizeAppSearch(search) {
  if (!search) return '';
  return search.startsWith('?') ? search : '?' + search;
}
function applyAppRoute(path, search) {
  const p = normalizeAppPath(path);
  const s = normalizeAppSearch(search);
  if (routeState.path === p && routeState.search === s) return false;
  routeState.path = p;
  routeState.search = s;
  routeSnapshot = { path: p, search: s };
  emitRoute();
  return true;
}
function post(msg) {
  if (window.parent && window.parent !== window) window.parent.postMessage(msg, cfg.shell);
}

function applyToken(m) {
  state.token = m.token;
  state.exp = Date.parse(m.expires_at) || Date.now() + 4 * 60 * 1000;
  while (waiting.length) waiting.shift()();
}

window.addEventListener('message', (ev) => {
  if (ev.source !== window.parent || ev.origin !== cfg.shell) return;
  const m = ev.data;
  if (!m || typeof m.type !== 'string') return;
  switch (m.type) {
    case 'flutics:init':
      state.user = m.user || null;
      state.workspace = m.workspace || null;
      state.theme = m.theme === 'dark' ? 'dark' : 'light';
      state.primaryColor = m.primary_color || null;
      state.locale = m.locale === 'pt-BR' ? 'pt-BR' : 'en';
      if (typeof document !== 'undefined') document.documentElement.lang = state.locale;
      if (m.api_url) cfg.api = String(m.api_url).replace(/\/$/, '');
      routeState.shellOrigin = m.shell_origin || '';
      routeState.shellAppPath = m.shell_app_path || '';
      applyAppRoute(m.route?.path || '/', m.route?.search || '');
      applyToken(m);
      state.ready = true;
      readyResolve();
      emit();
      break;
    case 'flutics:navigate':
      applyAppRoute(m.path || '/', m.search || '');
      break;
    case 'flutics:token':
      if (m.api_url) cfg.api = String(m.api_url).replace(/\/$/, '');
      applyToken(m);
      break;
    case 'flutics:theme':
      state.theme = m.theme === 'dark' ? 'dark' : 'light';
      if (m.primary_color) state.primaryColor = m.primary_color;
      emit();
      break;
    case 'flutics:locale':
      state.locale = m.locale === 'pt-BR' ? 'pt-BR' : 'en';
      if (typeof document !== 'undefined') document.documentElement.lang = state.locale;
      emit();
      break;
  }
});

post({ type: 'flutics:ready', app: cfg.app, version: cfg.version });

// Keep the shell's command palette reachable while focus is inside the app.
window.addEventListener('keydown', (e) => {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault();
    post({ type: 'flutics:palette' });
  }
});

async function token() {
  await readyPromise;
  if (state.token && Date.now() < state.exp - 30000) return state.token;
  // The shell sends no reply when its own request fails, so give up and let the caller ask again.
  const p = new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new FluticsError('No token from Flutics', 401)), 10000);
    waiting.push(() => {
      clearTimeout(timer);
      resolve();
    });
  });
  post({ type: 'flutics:token-request' });
  await p;
  return state.token;
}

export class FluticsError extends Error {
  constructor(message, status, detail) {
    super(message);
    this.name = 'FluticsError';
    this.status = status;
    this.detail = detail;
  }
}

async function call(kind, id, payload, suffix = '') {
  const t = await token();
  const started = performance.now();
  let res, body;
  try {
    res = await fetch(`${cfg.api}/${kind}/${encodeURIComponent(id)}${suffix}`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${t}`, 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
      credentials: 'omit',
    });
    body = await res.json().catch(() => ({}));
  } catch (e) {
    post({ type: 'flutics:call', kind, id, status: 0, ms: Math.round(performance.now() - started) });
    throw new FluticsError('Network error', 0);
  }
  post({ type: 'flutics:call', kind, id, status: res.status, ms: Math.round(performance.now() - started), rows: body.row_count, error: body.error?.code, detail: body.detail });
  if (!res.ok) {
    const e = body.error;
    const msg = typeof e === 'string' ? e : e && typeof e.message === 'string' ? e.message : `Request failed (${res.status})`;
    throw new FluticsError(msg, res.status, body.detail);
  }
  return body;
}

/** Run a declared query. Resolves to { rows, columns, row_count, ms }. */
export function query(id, args) {
  return call('queries', id, { args: args || {} });
}

/** Run a declared action (insert_data, merge_data, call_webhook or an imported action like "crm.create_deal"). */
export function action(id, args) {
  return call('actions', id, { args: args || {} });
}

export const cache = {
  /** Read a declared cache namespace. Resolves to the value, or null on a miss or a cache outage. */
  async get(namespace, key) {
    return (await call('cache', namespace, { key }, '/get')).value ?? null;
  },
};

export const queue = {
  /** Send a queued action to run later as this user. Resolves once stored; a repeated dedupeKey stores nothing. */
  async send(actionId, args, { dedupeKey } = {}) {
    await call('queue', actionId, { args: args || {}, dedupe_key: dedupeKey });
  },
};

async function appGet(path) {
  const t = await token();
  const res = await fetch(`${cfg.api}${path}`, {
    method: 'GET',
    headers: { Authorization: `Bearer ${t}` },
    credentials: 'omit',
  }).catch(() => {
    throw new FluticsError('Network error', 0);
  });
  const out = await res.json().catch(() => ({}));
  if (!res.ok) {
    const e = out.error;
    throw new FluticsError(typeof e === 'string' ? e : e?.message || `Request failed (${res.status})`, res.status, out.detail);
  }
  return out;
}

export const events = {
  /** This app's subscriptions and delivery counters (no payloads). */
  own() {
    return appGet('/app-events/own');
  },
  /** Recent deliveries to this app and events it published (no payloads). */
  deliveries({ status, limit } = {}) {
    const q = new URLSearchParams();
    if (status) q.set('status', status);
    if (limit != null) q.set('limit', String(limit));
    const s = q.toString();
    return appGet('/app-events/own/deliveries' + (s ? `?${s}` : ''));
  },
};

/**
 * Send an Instagram DM through the control plane's connections broker.
 * Needs `permissions: [integrations:send]` in the manifest and a connected
 * account; the app never sees the Meta token. Resolves to { message_id }.
 */
export function sendMetaMessage(accountId, recipientId, text) {
  return call('integrations/meta', 'messages', { account_id: String(accountId), recipient_id: String(recipientId), text });
}

/**
 * Start connecting an Instagram account. Resolves to { url }: open it so the
 * user can approve at Meta. The account appears in listMetaConnections() once
 * approved. Needs `permissions: [integrations:send]` and `apps:execute`.
 */
export function connectMeta() {
  return call('integrations/meta', 'connect', {});
}

/** Resolves to { connections: [{ account_id, name }] } for this workspace. */
export function listMetaConnections() {
  return call('integrations/meta', 'connections', {});
}

/** Disconnect one of this workspace's accounts. Resolves to { ok: true }. */
export function disconnectMeta(accountId) {
  return call('integrations/meta', 'disconnect', { account_id: String(accountId) });
}

async function recordCall(method, table, id, body, cid) {
  const t = await token();
  const res = await fetch(`${cfg.api}/records/${encodeURIComponent(table)}/${encodeURIComponent(id)}/comments${cid ? `/${encodeURIComponent(cid)}` : ''}`, {
    method,
    headers: { Authorization: `Bearer ${t}`, 'Content-Type': 'application/json' },
    body: body && JSON.stringify(body),
    credentials: 'omit',
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new FluticsError(data.error?.message || `Request failed (${res.status})`, res.status);
  return data;
}

export const comments = {
  /** Comments on one row, oldest first. Needs the row to be visible to the user (RLS). */
  async list(table, id) {
    return (await recordCall('GET', table, id)).comments;
  },
  /** Add a comment; "@person@example.com" notifies that workspace member. Resolves to the comment. */
  add(table, id, body) {
    return recordCall('POST', table, id, { body });
  },
  /** Change your own comment. Mentions are not sent again. */
  edit(table, id, commentId, body) {
    return recordCall('PATCH', table, id, { body }, commentId);
  },
  /** Delete your own comment. */
  async remove(table, id, commentId) {
    await recordCall('DELETE', table, id, undefined, commentId);
  },
};

// One stream per app carries every realtime topic. A change of topics, the end of
// the app token or a lost connection opens it again from the last cursors.
const topics = new Map(); // JSON [channel, key] -> { id, channel, key, cursor, listeners }
const MAX_TOPICS = 20; // the server's limit per stream
let liveRunning = false;
let liveAbort = null;
let liveTimer = 0;

function notify(fn, arg) {
  try {
    fn?.(arg);
  } catch (e) {
    reportError(e);
  }
}

function liveChanged() {
  clearTimeout(liveTimer); // subscriptions made together open one stream
  liveTimer = setTimeout(() => {
    liveAbort?.abort();
    if (!liveRunning) runLive();
  }, 20);
}

function refuse(list, error) {
  for (const t of list) {
    if (topics.get(t.id) !== t) continue;
    topics.delete(t.id);
    for (const l of t.listeners) notify(l.onError, error);
  }
}

async function runLive() {
  liveRunning = true;
  let failures = 0;
  while (topics.size) {
    const ctrl = (liveAbort = new AbortController());
    try {
      await follow(ctrl, () => (failures = 0));
    } catch {
      // network error, restart or abort: connect again
    }
    if (ctrl.signal.aborted) continue;
    const ms = Math.min(30000, 1000 * 2 ** failures++) * (0.5 + Math.random() / 2);
    await new Promise((r) => {
      setTimeout(r, ms);
      ctrl.signal.addEventListener('abort', r);
    });
  }
  liveRunning = false;
}

async function follow(ctrl, onReady) {
  const t = await token();
  const asked = new Map(topics);
  if (!asked.size) return;
  const res = await fetch(`${cfg.api}/realtime`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${t}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ subscribe: [...asked.values()].map(({ channel, key, cursor }) => ({ channel, key, cursor })) }),
    credentials: 'omit',
    signal: ctrl.signal,
  });
  if (!res.ok) {
    if (res.status === 401) state.exp = 0; // ask the shell for a new token
    if ([400, 403, 404].includes(res.status)) {
      const e = (await res.json().catch(() => ({}))).error;
      refuse(asked.values(), new FluticsError((typeof e === 'string' ? e : e?.message) || `Request failed (${res.status})`, res.status));
    }
    return;
  }
  const gaps = new Set();
  const handle = (block) => {
    const m = /^event: (\w+)\ndata: (.*)$/.exec(block);
    if (!m) return; // heartbeat
    const data = JSON.parse(m[2]);
    if (m[1] === 'ready') {
      onReady();
      const accepted = new Map(data.subscriptions.map((s) => [JSON.stringify([s.channel, s.key || '']), s.cursor]));
      for (const [id, topic] of asked) {
        if (!accepted.has(id)) {
          refuse([topic], new FluticsError(`Subscription to ${topic.channel} refused`, 403));
          continue;
        }
        if (gaps.has(id)) for (const l of topic.listeners) notify(l.onResync);
        topic.cursor = accepted.get(id);
      }
      return;
    }
    const id = JSON.stringify([data.channel, data.key || '']);
    if (m[1] === 'gap') gaps.add(id);
    const topic = asked.get(id);
    if (m[1] === 'message' && topic) {
      for (const l of topic.listeners) notify(l.onMessage, { id: data.id, data: data.data });
      topic.cursor = data.cursor;
    }
  };
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buf = '';
  let quiet;
  try {
    for (;;) {
      clearTimeout(quiet);
      quiet = setTimeout(() => ctrl.abort(), 45000); // two heartbeats missed
      const { value, done } = await reader.read();
      if (done) return;
      const blocks = (buf + value).split('\n\n');
      buf = blocks.pop();
      blocks.forEach(handle);
    }
  } finally {
    clearTimeout(quiet);
  }
}

export const realtime = {
  /**
   * Follow a declared realtime channel; returns a function that stops.
   * onMessage({ id, data }) is at least once: dedupe by id. onResync() asks for a
   * refetch, at first and after messages may have been missed. onError(error)
   * ends the subscription.
   */
  subscribe(channel, { key = '', onMessage, onResync, onError } = {}) {
    const k = String(key);
    const id = JSON.stringify([channel, k]);
    let topic = topics.get(id);
    if (!topic) {
      if (topics.size >= MAX_TOPICS) {
        queueMicrotask(() => notify(onError, new FluticsError(`At most ${MAX_TOPICS} realtime topics`, 429)));
        return () => {};
      }
      topics.set(id, (topic = { id, channel, key: k, cursor: '', listeners: new Set() }));
      liveChanged();
    }
    const listener = { onMessage, onResync, onError };
    topic.listeners.add(listener);
    // A topic that already has a position sends no gap for a newcomer.
    if (topic.cursor) queueMicrotask(() => topic.listeners.has(listener) && notify(onResync));
    return () => {
      if (!topic.listeners.delete(listener) || topic.listeners.size || topics.get(id) !== topic) return;
      topics.delete(id);
      liveChanged();
    };
  },
};

/** Upload a file for a declared file argument on an action (returns { id }). */
export async function uploadFile(actionId, field, blob, contentType) {
  const t = await token();
  const fd = new FormData();
  fd.append('action', actionId);
  fd.append('field', field);
  fd.append('file', blob, 'upload');
  const q = `?action=${encodeURIComponent(actionId)}&field=${encodeURIComponent(field)}`;
  const res = await fetch(`${cfg.api}/uploads${q}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${t}` },
    body: fd,
    credentials: 'omit',
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) {
    const e = body.error;
    const msg = typeof e === 'string' ? e : e?.message || `Upload failed (${res.status})`;
    throw new FluticsError(msg, res.status, body.detail);
  }
  return body;
}

async function toBytes(blobOrBytes) {
  if (blobOrBytes instanceof ArrayBuffer) return new Uint8Array(blobOrBytes);
  if (ArrayBuffer.isView(blobOrBytes)) return new Uint8Array(blobOrBytes.buffer, blobOrBytes.byteOffset, blobOrBytes.byteLength);
  if (blobOrBytes instanceof Blob) return new Uint8Array(await blobOrBytes.arrayBuffer());
  throw new FluticsError('Expected Blob or byte array', 400);
}

async function uploadDelivery(blobOrBytes, { filename, contentType }, disposition) {
  const t = await token();
  const body = await toBytes(blobOrBytes);
  const ct = contentType || 'application/octet-stream';
  const fn = encodeURIComponent(String(filename || 'download'));
  const res = await fetch(`${cfg.api}/deliveries?disp=${encodeURIComponent(disposition)}&filename=${fn}`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${t}`,
      'Content-Type': ct,
    },
    body,
    credentials: 'omit',
  });
  const json = await res.json().catch(() => ({}));
  if (!res.ok) {
    const e = json.error;
    const msg = typeof e === 'string' ? e : e?.message || `File upload failed (${res.status})`;
    throw new FluticsError(msg, res.status, json.detail);
  }
  return json.url;
}

function shellFileAction(type, url) {
  if (window.parent && window.parent !== window) {
    post({ type, url });
    return;
  }
  if (type === 'flutics:file-save') {
    const a = document.createElement('a');
    a.href = url;
    a.rel = 'noopener';
    a.download = '';
    a.click();
  } else {
    window.open(url, '_blank', 'noopener,noreferrer');
  }
}

/** Save a file via the shell (PDF export, CSV download, …). */
export async function saveFile(blobOrBytes, opts) {
  const url = await uploadDelivery(blobOrBytes, opts || {}, 'attachment');
  shellFileAction('flutics:file-save', url);
}

/** Open a file inline in a new tab (shell origin, signed URL). */
export async function openFile(blobOrBytes, opts) {
  const url = await uploadDelivery(blobOrBytes, opts || {}, 'inline');
  shellFileAction('flutics:file-open', url);
}

export const files = { save: saveFile, open: openFile };

/** Short-lived signed URL to play back an uploaded file id. */
export async function filePlayUrl(fileId) {
  const t = await token();
  const res = await fetch(`${cfg.api}/files/${encodeURIComponent(fileId)}/url`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${t}`, 'Content-Type': 'application/json' },
    body: '{}',
    credentials: 'omit',
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new FluticsError(body.error?.message || 'Could not get file URL', res.status);
  return body.url;
}

/** Show a toast in the Flutics shell. */
export function toast(text, kind = 'success') {
  post({ type: 'flutics:toast', text: String(text), kind });
}

export function ready() {
  return readyPromise;
}

export function getUser() {
  return state.user;
}

export function getTheme() {
  return state.theme;
}

export function getLocale() {
  return state.locale;
}

export function useLocale() {
  return useSyncExternalStore(subscribe, () => state.locale);
}

function resolveIntlLocale(locale) {
  return locale === 'pt-BR' ? 'pt-BR' : 'en-US';
}

/** Format a date with Intl for the active app locale (or an explicit locale). */
export function formatDate(value, opts = { month: 'short', day: 'numeric', year: 'numeric' }, locale = state.locale) {
  if (value == null || value === '') return '—';
  const dateOnly = typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value);
  const o = dateOnly ? { ...opts, timeZone: 'UTC' } : opts;
  // toLocaleDateString throws on timeStyle.
  return o.timeStyle ? new Date(value).toLocaleString(resolveIntlLocale(locale), o) : new Date(value).toLocaleDateString(resolveIntlLocale(locale), o);
}

/** Format a number with Intl for the active app locale. */
export function formatNumber(value, opts, locale = state.locale) {
  if (!Number.isFinite(value)) return '—';
  return new Intl.NumberFormat(resolveIntlLocale(locale), opts).format(value);
}

/** Format currency with Intl for the active app locale (major units). */
export function formatCurrency(value, currency, opts, locale = state.locale) {
  if (!Number.isFinite(value)) return '—';
  try {
    return new Intl.NumberFormat(resolveIntlLocale(locale), { style: 'currency', currency, ...(opts || {}) }).format(value);
  } catch {
    return String(value);
  }
}

export function getShellOrigin() {
  return routeState.shellOrigin || '';
}

export function getWorkspaceSlug() {
  return state.workspace?.slug || '';
}

export function useTheme() {
  return useSyncExternalStore(subscribe, () => state.theme, () => state.theme);
}

export function usePrimaryColor() {
  return useSyncExternalStore(subscribe, () => state.primaryColor, () => state.primaryColor);
}

export function useUser() {
  return useSyncExternalStore(subscribe, () => state.user);
}

/** Full shell URL for an in-app path (for href and new tabs). */
export function shellHref(appPath = '/', search = '') {
  const p = normalizeAppPath(appPath);
  const s = normalizeAppSearch(search);
  const base = (routeState.shellOrigin || '') + (routeState.shellAppPath || '');
  if (!base) return p + s;
  return (p === '/' ? base : base + p) + s;
}

/** Sync in-app navigation with the shell URL bar. */
export function navigateApp(appPath = '/', search = '', replace = false) {
  if (!applyAppRoute(appPath, search)) return;
  post({ type: 'flutics:route', path: routeState.path, search: routeState.search, replace: !!replace });
}

export function useAppRoute() {
  return useSyncExternalStore(subscribeRoute, () => routeSnapshot, () => routeSnapshot);
}

function openShellUrl(href) {
  if (href) post({ type: 'flutics:open', url: href });
}

/** In-app link with a real shell href; modifier or middle-click opens a new tab. */
export function Link({ to = '/', search = '', replace = false, children, className, style, onClick, ...rest }) {
  const href = shellHref(to, search);
  const go = (e) => {
    onClick?.(e);
    if (e.defaultPrevented) return;
    // An explicit target (other than _self) is a deliberate new-window link.
    if (rest.target && rest.target !== '_self') return;
    const mod = e.metaKey || e.ctrlKey || e.shiftKey || e.altKey;
    if (e.button === 1 || mod) {
      e.preventDefault();
      openShellUrl(href);
      return;
    }
    if (e.button !== 0) return;
    e.preventDefault();
    navigateApp(to, search, replace);
  };
  return createElement('a', { href, className, style, onClick: go, onAuxClick: go, ...rest }, children);
}

/**
 * useQuery(id, args?, { enabled? }) → { rows, data, loading, error, refetch }
 * Re-runs whenever the JSON of args changes.
 */
export function useQuery(id, args, opts = {}) {
  const key = JSON.stringify(args || {});
  const enabled = opts.enabled !== false;
  const [st, setSt] = useState({ data: null, loading: enabled, error: null });
  const seq = useRef(0);
  const run = useCallback(async () => {
    const n = ++seq.current;
    setSt((s) => ({ ...s, loading: true, error: null }));
    try {
      const data = await query(id, JSON.parse(key));
      if (n === seq.current) setSt({ data, loading: false, error: null });
      return data;
    } catch (error) {
      if (n === seq.current) setSt((s) => ({ ...s, loading: false, error }));
      return null;
    }
  }, [id, key]);
  useEffect(() => {
    if (enabled) run();
  }, [run, enabled]);
  return { data: st.data, rows: st.data ? st.data.rows : [], loading: st.loading, error: st.error, refetch: run };
}

const fmtNum = (n) => (Number.isFinite(n) ? new Intl.NumberFormat(resolveIntlLocale(state.locale), { maximumFractionDigits: 2 }).format(n) : '–');
/**
 * A value formatter for a metric format { type: 'currency'|'percent'|'number', currency, minor, decimals }.
 * Currency values are minor units (cents); percent values are fractions (0.25 is 25%).
 */
export function metricFormatter(f) {
  if (!f || !f.type) return fmtNum;
  const digits = (d, max) => (Number.isInteger(d) ? { minimumFractionDigits: d, maximumFractionDigits: d } : { maximumFractionDigits: max });
  try {
    if (f.type === 'currency') {
      const minor = Number.isInteger(f.minor) ? f.minor : 2;
      const nf = new Intl.NumberFormat(resolveIntlLocale(state.locale), { style: 'currency', currency: f.currency, minimumFractionDigits: minor, maximumFractionDigits: minor });
      return (n) => (Number.isFinite(n) ? nf.format(n / 10 ** minor) : '–');
    }
    const nf = new Intl.NumberFormat(resolveIntlLocale(state.locale), f.type === 'percent' ? { style: 'percent', ...digits(f.decimals, 1) } : digits(f.decimals, 2));
    return (n) => (Number.isFinite(n) ? nf.format(n) : '–');
  } catch {
    return fmtNum; // an unknown currency code must not break the page
  }
}
const num = (v) => (v == null || v === '' ? NaN : Number(v));

function chartSummary(pts, fmtNum, label, y, x) {
  const title = label || `${y} by ${x}`;
  if (!pts.length) return `${title}, no data`;
  const vals = pts.map((p) => p.v);
  return `${title}, ${pts.length} points, from ${fmtNum(Math.min(...vals))} to ${fmtNum(Math.max(...vals))}`;
}

/**
 * ChartView({ rows, type: 'bar'|'line'|'number', x, y, height }) draws rows as inline SVG:
 * bar/line plot numeric column `y` against column `x`; number shows the first row's `y`.
 */
export function ChartView({
  rows = [],
  type = 'bar',
  x,
  y,
  height = 200,
  color,
  label,
  theme,
  format,
  onSelect,
  formatX,
}) {
  const fmtNum = metricFormatter(format);
  const locale = state.locale;
  const shellPrimary = usePrimaryColor();
  const fill = color || normalizeAppPrimary(shellPrimary, theme === 'dark');
  const text = theme === 'dark' ? '#d9d9d9' : '#595959';
  const grid = theme === 'dark' ? 'rgba(255,255,255,0.08)' : 'rgba(0,0,0,0.06)';
  const wrapRef = useRef(null);
  const [width, setWidth] = useState(600);
  useEffect(() => {
    const el = wrapRef.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver((entries) => {
      const w = entries[0]?.contentRect?.width;
      if (w && w > 40) setWidth(Math.round(w));
    });
    ro.observe(el);
    const w = el.getBoundingClientRect().width;
    if (w > 40) setWidth(Math.round(w));
    return () => ro.disconnect();
  }, []);

  const pts = rows.map((r, i) => ({
    row: r,
    i,
    label: formatChartXLabel(r[x], locale, formatX),
    v: num(r[y]),
  }));
  const plotted = pts.filter((p) => Number.isFinite(p.v));

  if (type === 'number') {
    const v = rows[0] ? num(rows[0][y]) : NaN;
    return createElement(
      'div',
      { className: 'flutics-kpi' },
      createElement('div', { style: { color: text } }, label || y),
      createElement('div', { style: { fontSize: 28, fontWeight: 600 } }, fmtNum(v)),
    );
  }
  if (!plotted.length) return createElement('div', { style: { color: text, padding: 12 } }, 'No data');

  const W = width;
  const padR = 12;
  const padT = 12;
  const padB = 28;
  const innerH = height - padT - padB;
  const { min: yMin, max: yMax, ticks } = yAxisTicks(plotted.map((p) => p.v));
  const padL = Math.max(28, 12 + 6.5 * Math.max(...ticks.map((t) => fmtNum(t).length)));
  const span = yMax - yMin || 1;
  const py = (v) => padT + innerH * (1 - (v - yMin) / span);
  const y0 = py(0);
  const slot = (W - padL - padR) / plotted.length;
  const px = (i) => padL + slot * (i + 0.5);
  const barW = Math.min(CHART_MAX_BAR_WIDTH, Math.max(2, slot * 0.75));
  const labelIdx = new Set(xLabelIndices(plotted.length, W - padL - padR));
  const summary = chartSummary(plotted, fmtNum, label, y, x);
  const tip = (p) => `${p.label}: ${fmtNum(p.v)}`;

  const pick = (p) => {
    if (onSelect) onSelect(p.row);
  };
  const keyMark = (p, i, el) => {
    if (!onSelect) return el;
    return createElement(
      'g',
      {
        key: i,
        tabIndex: 0,
        role: 'button',
        'aria-label': tip(p),
        style: { cursor: 'pointer' },
        onClick: () => pick(p),
        onKeyDown: (e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            pick(p);
          }
        },
      },
      el,
    );
  };

  const marks = plotted.map((p, i) => {
    const cx = px(i);
    const cy = py(p.v);
    const mark =
      type === 'line'
        ? createElement('circle', { key: 'm', cx, cy, r: 4, fill }, createElement('title', null, tip(p)))
        : createElement(
            'rect',
            {
              key: 'm',
              x: cx - barW / 2,
              y: Math.min(cy, y0),
              width: barW,
              height: Math.max(1, Math.abs(cy - y0)),
              fill,
              rx: 2,
            },
            createElement('title', null, tip(p)),
          );
    return keyMark(p, i, mark);
  });

  return createElement(
    'div',
    { ref: wrapRef, style: { width: '100%' } },
    createElement(
      'svg',
      {
        width: W,
        height,
        viewBox: `0 0 ${W} ${height}`,
        style: { display: 'block', width: '100%', height },
        role: 'img',
        'aria-label': summary,
      },
      ticks.map((t) =>
        createElement('line', {
          key: 'g' + t,
          x1: padL,
          x2: W - padR,
          y1: py(t),
          y2: py(t),
          stroke: grid,
        }),
      ),
      createElement('line', { x1: padL, x2: W - padR, y1: y0, y2: y0, stroke: text, opacity: 0.35 }),
      type === 'line' &&
        createElement('polyline', {
          fill: 'none',
          stroke: fill,
          strokeWidth: 2,
          points: plotted.map((p, i) => `${px(i)},${py(p.v)}`).join(' '),
        }),
      marks,
      plotted.map(
        (p, i) =>
          labelIdx.has(i) &&
          createElement('text', {
            key: 'l' + i,
            x: px(i),
            y: height - 8,
            fontSize: CHART_AXIS_PX,
            textAnchor: 'middle',
            fill: text,
          }, p.label),
      ),
      ticks.map((t, i) =>
        createElement(
          'text',
          {
            key: 'yt' + i,
            x: padL - 6,
            y: py(t) + CHART_AXIS_PX / 3,
            fontSize: CHART_AXIS_PX,
            textAnchor: 'end',
            fill: text,
          },
          fmtNum(t),
        ),
      ),
    ),
  );
}

/** Chart({ query, args?, type, x, y, ... }): runs a declared (aggregate) query and charts its rows. */
export function Chart({ query: id, args, ...view }) {
  const { rows, loading, error } = useQuery(id, args);
  const theme = useTheme();
  useLocale();
  const primary = usePrimaryColor();
  if (error) return createElement('div', { role: 'alert', style: { color: '#cf1322' } }, error.message || 'Failed to load');
  if (loading && !rows.length) return createElement('div', { 'aria-busy': 'true', style: { opacity: 0.6, padding: 12 } }, 'Loading…');
  return createElement(ChartView, { rows, theme, color: primary, ...view });
}

/**
 * MetricView({ metric, rows, status, warnings, format, by, ... }): a governed metric as a KPI number, or a bar chart
 * when grouped by one dimension. A metric that is not certified says so, and so does any warning
 * (for a cost metric: a month with unallocated costs or missing drivers).
 */
export function MetricView({ metric, rows = [], status, warnings: warn, format, by, label, theme, color, height }) {
  const text = theme === 'dark' ? '#d9d9d9' : '#595959';
  const x = Array.isArray(by) ? by[0] : by;
  const all = (Array.isArray(warn) ? warn : []).filter((w) => !/ is (draft|deprecated), not certified$/.test(w));
  const shown = all.length > 5 ? [...all.slice(0, 5), `+${all.length - 5} more warnings`] : all;
  return createElement(
    'div',
    null,
    createElement(ChartView, { rows, theme, color, height, type: x ? 'bar' : 'number', x, y: metric, label: label || metric, format }),
    status && status !== 'certified' && createElement('div', { style: { color: text, fontSize: 12 } }, status),
    ...shown.map((w) =>
      createElement('div', { key: w, role: 'note', style: { color: theme === 'dark' ? '#faad14' : '#ad6800', fontSize: 12 } }, w)),
  );
}

/**
 * Metric({ metric, by?, time?, where?, label? }): runs a governed metric of this app (manifest `semantic:`)
 * under the signed-in user's access. `time` is { from, to, grain }; `where` maps a dimension to a value.
 */
export function Metric({ metric, by, time, where, limit, ...view }) {
  const group_by = by ? [].concat(by) : [];
  const { data, rows, loading, error } = useQuery('metrics.query', { metrics: [metric], group_by, time, where, limit });
  const theme = useTheme();
  useLocale();
  const primary = usePrimaryColor();
  if (error) return createElement('div', { role: 'alert', style: { color: '#cf1322' } }, error.message || 'Failed to load');
  if (loading && !rows.length) return createElement('div', { 'aria-busy': 'true', style: { opacity: 0.6, padding: 12 } }, 'Loading…');
  const lin = data && data.metric && data.metric.lineage;
  const status = lin && lin.metrics && lin.metrics[0] && lin.metrics[0].status;
  return createElement(MetricView, { metric, rows, status, warnings: (lin && lin.warnings) || [], format: lin && lin.metrics && lin.metrics[0] && lin.metrics[0].format, by, theme, color: primary, ...view });
}

// Cross-app: the workspace-level API sits next to this app's own prefix (.../w/{ws}/apps/{slug}).
async function wsCall(method, path, body) {
  const t = await token();
  const res = await fetch(`${cfg.api.replace(/\/apps\/[^/]+$/, '')}${path}`, {
    method,
    headers: { Authorization: `Bearer ${t}`, ...(body ? { 'Content-Type': 'application/json' } : {}) },
    body: body ? JSON.stringify(body) : undefined,
    credentials: 'omit',
  }).catch(() => {
    throw new FluticsError('Network error', 0);
  });
  const out = await res.json().catch(() => ({}));
  if (!res.ok) throw new FluticsError(typeof out.error === 'string' ? out.error : out.error?.message || `Request failed (${res.status})`, res.status);
  return out;
}

let linksCache; // the manifest `links:` of every app in the workspace; apps republish rarely, so one fetch per page load
async function recordPath(app, type, id) {
  linksCache ||= wsCall('GET', '/links').catch((e) => {
    linksCache = undefined;
    throw e;
  });
  const route = (await linksCache).links?.[app]?.[type];
  if (!route) throw new FluticsError(`App "${app}" declares no link for record type "${type}"`, 404);
  return route.replace('{id}', encodeURIComponent(String(id)));
}

/** Full shell URL of a record in another app (its manifest `links:`), for href and new tabs. */
export async function recordHref(app, type, id) {
  const path = await recordPath(app, type, id);
  const base = (routeState.shellOrigin || '') + (routeState.shellAppPath || '').replace(/\/apps\/[^/]+(\/focus)?$/, `/apps/${app}$1`);
  return base + path;
}

/** Open a record of another app (same tab). Rejects when that app declares no link for the type. */
export async function openRecord(app, type, id) {
  post({ type: 'flutics:open-app', app, path: await recordPath(app, type, id) });
}

/**
 * Search every app in the workspace that declares `search:`, as the signed-in user.
 * Resolves to { results: [{ app, app_name, type, id, title, subtitle?, path? }], errors: { app: message } }.
 */
export function search(q, limit) {
  return wsCall('POST', '/search', { q, limit });
}

/** useAction(id) → { run(args), loading, error } */
export function useAction(id) {
  const [st, setSt] = useState({ loading: false, error: null });
  const run = useCallback(
    async (args) => {
      setSt({ loading: true, error: null });
      try {
        const r = await action(id, args);
        setSt({ loading: false, error: null });
        return r;
      } catch (error) {
        setSt({ loading: false, error });
        throw error;
      }
    },
    [id],
  );
  return { run, loading: st.loading, error: st.error };
}

async function tableCall(table, path, init) {
  const t = await token();
  const res = await fetch(`${cfg.api}/tables/${encodeURIComponent(table)}/${path}`, { ...init, headers: { Authorization: `Bearer ${t}`, ...init.headers }, credentials: 'omit' });
  if (!res.ok) {
    const e = (await res.json().catch(() => ({}))).error;
    throw new FluticsError(typeof e === 'string' ? e : e?.message || `Request failed (${res.status})`, res.status);
  }
  return res;
}

/** CSV in and out of a table as the signed-in user (RLS applies). */
export const tables = {
  /** import(table, csvText, { mapping: {header: column}, key, action, dryRun }) → { rows, written, failed, errors, headers, columns, unmapped_headers } */
  async import(table, csv, { mapping, key, action, dryRun } = {}) {
    const q = new URLSearchParams();
    if (dryRun) q.set('dry_run', 'true');
    if (key) q.set('key', key);
    if (action) q.set('action', action);
    if (mapping && Object.keys(mapping).length) q.set('mapping', JSON.stringify(mapping));
    return (await tableCall(table, `import?${q}`, { method: 'POST', headers: { 'Content-Type': 'text/csv' }, body: csv })).json();
  },
  /** exportCsv(table, { columns, filter: {column: value}, q, sort, limit }) → CSV text of the view */
  async exportCsv(table, { columns, filter, q, sort, limit } = {}) {
    const p = new URLSearchParams();
    if (columns?.length) p.set('columns', columns.join(','));
    for (const [c, v] of Object.entries(filter || {})) p.set(`f.${c}`, v);
    if (q) p.set('q', q);
    if (sort) p.set('sort', sort);
    if (limit) p.set('limit', String(limit));
    return (await tableCall(table, `export.csv?${p}`, {})).text();
  },
};

/** Export button for a collection table: pass the view the table shows (columns, filter, q, sort). */
export function ExportButton({ table, view, filename, children = 'Export', ...rest }) {
  const [busy, setBusy] = useState(false);
  const go = async () => {
    setBusy(true);
    try {
      const text = await tables.exportCsv(table, view);
      await saveFile(new Blob([text], { type: 'text/csv' }), { filename: filename || `${table}.csv`, contentType: 'text/csv' });
    } catch (e) {
      toast(e.message, 'error');
    } finally {
      setBusy(false);
    }
  };
  return h(Button, { loading: busy, onClick: go, ...rest }, children);
}

/** Render a declared PDF document as the signed-in user (RLS applies) → { url, expires_at, filename }. */
export async function renderDocument(document, args = {}) {
  const t = await token();
  const res = await fetch(`${cfg.api}/documents/${encodeURIComponent(document)}/render`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${t}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ args }),
    credentials: 'omit',
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) {
    const e = body.error;
    throw new FluticsError(typeof e === 'string' ? e : e?.message || `Request failed (${res.status})`, res.status, body.detail);
  }
  return body;
}

/** PDF button: renders `document` for `record` (passed to the document's query as `id`; add more via `args`). */
export function DownloadPdf({ document, record, args, children = 'Download PDF', ...rest }) {
  const [busy, setBusy] = useState(false);
  const go = async () => {
    setBusy(true);
    try {
      const out = await renderDocument(document, { ...(record != null ? { id: record } : {}), ...args });
      shellFileAction('flutics:file-save', out.url);
    } catch (e) {
      toast(e.message, 'error');
    } finally {
      setBusy(false);
    }
  };
  return h(Button, { loading: busy, onClick: go, ...rest }, children);
}

/**
 * Import button for a collection table: pick a CSV, map its columns, review the
 * row-level errors of a dry run, then import. onDone(result) runs after a real import.
 */
export function ImportButton({ table, action, onDone, children = 'Import', ...rest }) {
  const [csv, setCsv] = useState(null);
  const [map, setMap] = useState({});
  const [key, setKey] = useState(undefined);
  const [res, setRes] = useState(null);
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState(false);
  const input = useRef(null);
  useEffect(() => {
    if (csv == null) return undefined;
    let live = true;
    setBusy(true);
    tables
      .import(table, csv, { mapping: map, key, action, dryRun: true })
      .then((r) => live && (setRes(r), setError(null)))
      .catch((e) => live && setError(e.message))
      .finally(() => live && setBusy(false));
    return () => {
      live = false;
    };
  }, [table, action, csv, map, key]);
  const close = () => {
    setCsv(null);
    setMap({});
    setKey(undefined);
    setRes(null);
    setError(null);
  };
  const run = async () => {
    setBusy(true);
    try {
      const r = await tables.import(table, csv, { mapping: map, key, action });
      toast(`${r.written} rows imported${r.failed ? `, ${r.failed} failed` : ''}`, r.failed ? 'warning' : 'success');
      close();
      onDone?.(r);
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  };
  const options = (res?.columns || []).map((c) => ({ value: c, label: c }));
  const current = (hd) => (hd in map ? map[hd] || undefined : res && !res.unmapped_headers.includes(hd) && res.columns.includes(hd) ? hd : undefined);
  return h(
    'span',
    null,
    h('input', {
      ref: input,
      type: 'file',
      accept: '.csv,text/csv',
      style: { display: 'none' },
      onChange: async (e) => {
        const f = e.target.files?.[0];
        e.target.value = '';
        if (f) setCsv(await f.text());
      },
    }),
    h(Button, { onClick: () => input.current?.click(), ...rest }, children),
    h(
      Modal,
      { open: csv != null, title: `Import into ${table}`, onCancel: close, width: 720, okText: res ? `Import ${res.written} rows` : 'Import', onOk: run, okButtonProps: { disabled: !res || !res.written || !!error || !!res.problem, loading: busy }, destroyOnClose: true },
      (error || res?.problem) && h(Alert, { type: 'error', showIcon: true, message: error || res.problem, style: { marginBottom: 12 } }),
      res &&
        h(
          'div',
          null,
          !res.problem && h('div', { style: { marginBottom: 8 } }, `${res.rows} rows: ${res.written} ready, ${res.failed} with errors. Nothing is written until you import.`),
          h(Table, {
            size: 'small',
            pagination: false,
            rowKey: 'header',
            dataSource: res.headers.map((header) => ({ header })),
            columns: [
              { title: 'CSV column', dataIndex: 'header' },
              { title: 'Imports into', render: (_, r) => h(Select, { style: { width: 220 }, allowClear: true, placeholder: 'Ignore', value: current(r.header), options, onChange: (v) => setMap({ ...map, [r.header]: v || '' }) }) },
            ],
          }),
          h('div', { style: { margin: '12px 0 4px' } }, 'Update rows that match (optional)'),
          h(Select, { style: { width: 220 }, allowClear: true, placeholder: 'Always add new rows', value: key, options, onChange: setKey }),
          res.errors.length > 0 &&
            h(Table, {
              style: { marginTop: 12 },
              size: 'small',
              pagination: { pageSize: 5, hideOnSinglePage: true },
              rowKey: 'row',
              dataSource: res.errors,
              columns: [
                { title: 'Row', dataIndex: 'row', width: 70 },
                { title: 'Error', dataIndex: 'error' },
              ],
            }),
        ),
    ),
  );
}

export const config = cfg;

const flutics = { query, action, cache, queue, events, comments, tables, realtime, toast, ready, getUser, getTheme, files, onTheme: (fn) => subscribe(() => fn(state.theme)) };
if (typeof window !== 'undefined') window.flutics = flutics;
export default flutics;
