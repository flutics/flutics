export type PermSummary = {
  permissions?: string[];
  table_count?: number;
  tables?: string[];
  connections?: string[];
  secrets?: string[];
  access_external?: boolean;
  access_public?: boolean;
  query_count?: number;
  action_count?: number;
};

export type BundleMember = {
  publisher: string;
  slug: string;
  version: string;
  name?: string;
  permissions?: PermSummary;
};

export type WorkspacePerm = { slug: string; permissions?: string[] };

export function wsCan(workspaces: WorkspacePerm[], slug: string, perm: string): boolean {
  return (workspaces.find((w) => w.slug === slug)?.permissions || []).includes(perm);
}

export function wsCanInstall(workspaces: WorkspacePerm[], slug: string): boolean {
  return wsCan(workspaces, slug, 'apps:create') || wsCan(workspaces, slug, 'apps:update');
}

/** The server also requires workspaces:update (or app ownership, unknown here) to delete an app. */
export function wsCanUninstall(workspaces: WorkspacePerm[], slug: string): boolean {
  return wsCan(workspaces, slug, 'apps:delete') && wsCan(workspaces, slug, 'workspaces:update');
}

/** Prefer the active workspace when install is allowed; else the first workspace that allows install. */
export function defaultInstallWorkspace(workspaces: WorkspacePerm[], activeSlug?: string): string | undefined {
  if (activeSlug && wsCanInstall(workspaces, activeSlug)) return activeSlug;
  return workspaces.find((w) => wsCanInstall(workspaces, w.slug))?.slug;
}

export function bundleMembers(
  listing: { versions: { version: string; apps?: BundleMember[] }[] } | undefined,
  version?: string,
): BundleMember[] {
  // No fallback to the latest members: the user confirms this version's permissions.
  return listing?.versions.find((x) => x.version === version)?.apps || [];
}

export type BundleInstalledApp = { publisher: string; slug: string; version: string };

export type BundleOutdatedEntry = BundleInstalledApp & { latest: string };

/** Installed bundle member apps that trail the latest listing members (by publisher/slug). */
export function bundleOutdated(
  installedApps: BundleInstalledApp[],
  latestMembers: BundleMember[],
): BundleOutdatedEntry[] {
  const latestByKey = new Map(latestMembers.map((m) => [`${m.publisher}/${m.slug}`, m.version]));
  const out: BundleOutdatedEntry[] = [];
  // Members the latest listing added show as not installed (version '').
  const have = new Set(installedApps.map((a) => `${a.publisher}/${a.slug}`));
  for (const m of latestMembers) {
    if (!have.has(`${m.publisher}/${m.slug}`)) out.push({ publisher: m.publisher, slug: m.slug, version: '', latest: m.version });
  }
  for (const a of installedApps) {
    const latest = latestByKey.get(`${a.publisher}/${a.slug}`);
    if (latest && semverLessMP(a.version || '', latest)) {
      out.push({ ...a, latest });
    }
  }
  return out;
}

export function semverLessMP(a: string, b: string): boolean {
  const pa = semverPartsMP(a);
  const pb = semverPartsMP(b);
  for (let i = 0; i < 3; i++) {
    if (pa[i] !== pb[i]) return pa[i] < pb[i];
  }
  return false;
}

function semverPartsMP(v: string): [number, number, number] {
  const m = /^(\d+)(?:\.(\d+))?(?:\.(\d+))?/.exec(v.trim());
  return [Number(m?.[1] ?? 0), Number(m?.[2] ?? 0), Number(m?.[3] ?? 0)];
}

/** Returns a safe https? URL for untrusted publisher website_url, or null. */
export function safePublisherWebsite(raw: string | undefined): string | null {
  const s = (raw || '').trim();
  if (!s) return null;
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return null;
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') return null;
  return u.href;
}

/** Returns a plain email for mailto, or null (rejects query strings and odd chars). */
const publisherEmailRe = /^[A-Za-z0-9._+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$/;

export function safePublisherEmail(raw: string | undefined): string | null {
  const s = (raw || '').trim();
  if (!s || !publisherEmailRe.test(s)) return null;
  return s;
}

export function permLines(p?: PermSummary): string[] {
  if (!p) return ['No permission summary'];
  const lines: string[] = [];
  if (p.permissions?.length) lines.push(`Device / APIs: ${p.permissions.join(', ')}`);
  if (p.table_count) lines.push(`Tables (${p.table_count}): ${(p.tables || []).join(', ') || '—'}`);
  if (p.connections?.length) lines.push(`Connections: ${p.connections.join(', ')}`);
  if (p.secrets?.length) lines.push(`Secrets: ${p.secrets.join(', ')}`);
  if (p.access_external) lines.push('External network access');
  if (p.access_public) lines.push('Public (unauthenticated) access');
  lines.push(`Queries: ${p.query_count ?? 0}, actions: ${p.action_count ?? 0}`);
  return lines.length ? lines : ['No elevated permissions'];
}