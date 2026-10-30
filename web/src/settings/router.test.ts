import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { settingsPagePath } from './paths.ts';
import {
  _resetSettingsRegistryForTest,
  findSettingsPage,
  firstSettingsPath,
  registerSettingsPage,
  resolveLegacyTab,
  type SettingsCtx,
} from './registry.ts';

const path = (seg: string) => `/w/acme/${seg}`;

const memberCtx: SettingsCtx = {
  can: () => false,
  me: { user: {}, workspaces: [], prefs: {}, can_create_workspace: false, instance_admin: false, content_url: '', toolchain: '' },
  ws: { id: '1', slug: 'acme', name: 'Acme', org: 'O', members: 1, groups: 0, apps: 0 },
};

const wsAdminCtx: SettingsCtx = {
  ...memberCtx,
  can: (p) => p === 'workspaces:update',
};

function legacyRedirectDest(ctx: SettingsCtx, tab: string): string | null {
  const mapped = resolveLegacyTab(tab);
  if (mapped) return settingsPagePath(path, `${mapped.section}/${mapped.key}`);
  const dest = firstSettingsPath(ctx);
  return dest ? settingsPagePath(path, dest) : null;
}

function unknownPageRedirectDest(ctx: SettingsCtx, section: string, page: string): string | null {
  if (findSettingsPage(ctx, section, page)) return null;
  const dest = firstSettingsPath(ctx);
  return dest ? settingsPagePath(path, dest) : null;
}

describe('settings router redirects', () => {
  it('builds absolute workspace paths', () => {
    assert.equal(settingsPagePath(path, 'workspace/sso'), '/w/acme/settings/workspace/sso');
    assert.notEqual(settingsPagePath(path, 'workspace/sso'), 'settings/workspace/sso');
  });

  it('legacy tab sso maps to absolute workspace/sso path', () => {
    _resetSettingsRegistryForTest();
    registerSettingsPage({
      section: 'workspace',
      key: 'sso',
      label: 'SSO',
      order: 10,
      visible: () => true,
      element: () => null as any,
      legacy: ['sso'],
    });
    assert.equal(legacyRedirectDest(wsAdminCtx, 'sso'), '/w/acme/settings/workspace/sso');
  });

  it('legacy connections tab maps to workspace connections', () => {
    _resetSettingsRegistryForTest();
    registerSettingsPage({
      section: 'workspace',
      key: 'connections',
      label: 'Connections',
      order: 10,
      visible: () => true,
      element: () => null as any,
      legacy: ['connections'],
    });
    assert.equal(legacyRedirectDest(wsAdminCtx, 'connections'), '/w/acme/settings/workspace/connections');
  });

  it('unknown workspace page redirects to first allowed settings page', () => {
    _resetSettingsRegistryForTest();
    registerSettingsPage({
      section: 'account',
      key: 'profile',
      label: 'Profile',
      order: 10,
      visible: () => true,
      element: () => null as any,
    });
    registerSettingsPage({
      section: 'workspace',
      key: 'general',
      label: 'General',
      order: 10,
      visible: () => true,
      element: () => null as any,
    });
    const dest = unknownPageRedirectDest(wsAdminCtx, 'workspace', 'nope');
    assert.equal(dest, '/w/acme/settings/account/profile');
  });

  it('forbidden instance page redirects away for workspace admin', () => {
    _resetSettingsRegistryForTest();
    registerSettingsPage({
      section: 'account',
      key: 'profile',
      label: 'Profile',
      order: 10,
      visible: () => true,
      element: () => null as any,
    });
    registerSettingsPage({
      section: 'instance',
      key: 'secrets',
      label: 'Secrets',
      order: 10,
      visible: () => true,
      element: () => null as any,
    });
    assert.equal(findSettingsPage(wsAdminCtx, 'instance', 'secrets'), undefined);
    assert.equal(unknownPageRedirectDest(wsAdminCtx, 'instance', 'secrets'), '/w/acme/settings/account/profile');
  });
});
