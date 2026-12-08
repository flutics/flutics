import { buildAppShellPath } from './approute.ts';

export type SearchHit = { app: string; app_name: string; type: string; id: string; title: string; subtitle?: string; path?: string };

// Shell URL of a hit from its manifest `links:` path; hits of a type without a link have no path and are dropped.
export function recordItems(ws: string, hits: SearchHit[]) {
  const seen = new Set<string>();
  return hits
    // an app can't point a link outside its own routes with dot segments (same rule as flutics:open-app)
    .filter((h) => h.path && !h.path.split('/').some((x) => x === '.' || x === '..'))
    .filter((h) => !seen.has(`${h.app}/${h.type}/${h.id}`) && !!seen.add(`${h.app}/${h.type}/${h.id}`))
    .map((h) => ({ key: `${h.app}/${h.type}/${h.id}`, title: h.title, subtitle: h.subtitle, label: `${h.app_name} · ${h.type}`, to: buildAppShellPath(ws, h.app, h.path!) }));
}
