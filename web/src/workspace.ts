import type { Me, Workspace } from './shell';

/** First workspace the user can open (prefs, then Default slug, then any). */
export function pickWorkspace(me: Me): Workspace | undefined {
  const pref = me.prefs?.default_workspace;
  if (pref) {
    const hit = me.workspaces.find((w) => w.slug === pref);
    if (hit) return hit;
  }
  return me.workspaces.find((w) => w.slug === 'default') || me.workspaces[0];
}

export function canAccessWorkspace(me: Me, slug: string): boolean {
  return me.workspaces.some((w) => w.slug === slug);
}