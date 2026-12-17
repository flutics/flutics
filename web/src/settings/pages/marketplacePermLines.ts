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

export function bundleMembers(
  listing: { versions: { version: string; apps?: BundleMember[] }[] } | undefined,
  version?: string,
): BundleMember[] {
  // No fallback to the latest members: the user confirms this version's permissions.
  return listing?.versions.find((x) => x.version === version)?.apps || [];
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