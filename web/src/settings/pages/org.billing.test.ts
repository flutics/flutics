import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { type SettingsCtx } from '../registry.ts';
import { orgBillingTabVisible } from './orgBillingVisible.ts';

const ws = { id: '1', slug: 'w', name: 'W', org: 'O', members: 1, groups: 0, apps: 0 };
const meBase = {
  user: {},
  workspaces: [],
  prefs: {},
  can_create_workspace: false,
  instance_admin: false,
  content_url: '',
  toolchain: '',
  cell_mode: true,
};

function billingCtx(managed_policy: string): SettingsCtx {
  return {
    can: () => false,
    canOrg: (p) => p === 'billing:view',
    me: { ...meBase, managed_policy },
    ws,
  };
}

describe('org billing settings tab', () => {
  it('visible only on managed operator cells', () => {
    assert.equal(orgBillingTabVisible(billingCtx('operator')), true);
    assert.equal(orgBillingTabVisible(billingCtx('self')), false);
  });
});