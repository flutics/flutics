import type { SettingsCtx } from './registry';
import { findSettingsPage, firstSettingsPath, resolveLegacyTab } from './registry';

/** Build an absolute in-workspace path to a settings page (section/page segments only). */
export function settingsPagePath(workspacePath: (segment: string) => string, sectionAndPage: string): string {
  return workspacePath(`settings/${sectionAndPage}`);
}

export type WorkspacePathFn = (segment: string) => string;

/** @internal Pure redirect targets used by settings layout routes. */
export function settingsLegacyTabRedirect(ctx: SettingsCtx, tab: string, path: WorkspacePathFn): string | null {
  const mapped = resolveLegacyTab(tab);
  if (mapped) {
    return settingsPagePath(path, `${mapped.section}/${mapped.key}`);
  }
  const dest = firstSettingsPath(ctx);
  return dest ? settingsPagePath(path, dest) : null;
}

export function settingsUnknownPageRedirect(ctx: SettingsCtx, section: string, page: string, path: WorkspacePathFn): string | null {
  if (findSettingsPage(ctx, section, page)) {
    return null;
  }
  const dest = firstSettingsPath(ctx);
  return dest ? settingsPagePath(path, dest) : null;
}
