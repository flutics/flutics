import { buildAppShellPath } from './approute.ts';

export type SearchHit = { app: string; app_name: string; type: string; id: string; title: string; subtitle?: string; path?: string };

// Shell URL of a hit from its manifest `links:` path; hits of a type without a link have no path and are dropped.
export function recordItems(ws: string, hits: SearchHit[]) {
  return hits
    .filter((h) => h.path)
    .map((h) => ({ key: `${h.app}/${h.type}/${h.id}`, title: h.title, subtitle: h.subtitle, label: `${h.app_name} · ${h.type}`, to: buildAppShellPath(ws, h.app, h.path!) }));
}
