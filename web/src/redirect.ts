/** Same-origin relative path safe for post-login redirect, or null. */
export function safeRedirectPath(raw: string | null | undefined): string | null {
  const next = (raw || '').trim();
  if (!next || !next.startsWith('/')) return null;
  if (next.startsWith('//')) return null;
  if (next.includes('\\') || next.includes(':') || /[\r\n\t]/.test(next)) return null;
  if (next.startsWith('/login')) return null;
  return next;
}

export type CentralLoginConfig = {
  central_login_url?: string;
  org_slug?: string;
};

let centralLogin: CentralLoginConfig | null = null;

export function setCentralLoginConfig(cfg: CentralLoginConfig | null) {
  centralLogin = cfg?.central_login_url ? cfg : null;
}

export function centralLoginActive(): boolean {
  return Boolean(centralLogin?.central_login_url);
}

export async function loadCentralLoginConfig(): Promise<void> {
  try {
    const res = await fetch('/api/v1/public/shell-config', { credentials: 'same-origin' });
    if (!res.ok) return;
    const cfg = (await res.json()) as CentralLoginConfig;
    setCentralLoginConfig(cfg);
  } catch {
    /* ignore */
  }
}

function centralLoginHref(fromPathAndQuery: string): string {
  const base = centralLogin!.central_login_url!.replace(/\/$/, '');
  const u = new URL(base);
  if (centralLogin!.org_slug) u.searchParams.set('org', centralLogin!.org_slug);
  const next = safeRedirectPath(fromPathAndQuery);
  if (next) u.searchParams.set('return', next);
  return u.toString();
}

export function loginHref(fromPathAndQuery: string): string {
  if (centralLogin?.central_login_url) {
    return centralLoginHref(fromPathAndQuery);
  }
  const next = safeRedirectPath(fromPathAndQuery);
  if (!next) return '/login';
  return `/login?next=${encodeURIComponent(next)}`;
}

export function postLoginDestination(search: string): string {
  const next = safeRedirectPath(new URLSearchParams(search).get('next'));
  return next || '/';
}