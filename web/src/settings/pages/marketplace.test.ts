import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  bundleMembers,
  bundleOutdated,
  defaultInstallWorkspace,
  permLines,
  safePublisherEmail,
  safePublisherWebsite,
  semverLessMP,
  wsCan,
  wsCanInstall,
  wsCanUninstall,
} from './marketplacePermLines.ts';
import { marketplaceInstallBlockedByGroups, marketplaceNewGroupNames } from './marketplaceGroups.ts';

describe('marketplace install form helpers', () => {
  it('summarizes permissions for confirmation', () => {
    const lines = permLines({
      permissions: ['microphone'],
      table_count: 2,
      tables: ['orders', 'items'],
      query_count: 3,
      action_count: 1,
    });
    assert.ok(lines.some((l) => l.includes('microphone')));
    assert.ok(lines.some((l) => l.includes('orders')));
  });

  it('compares marketplace semver tuples', () => {
    assert.equal(semverLessMP('1.0.0', '2.0.0'), true);
    assert.equal(semverLessMP('2.0.0', '2.0.0'), false);
  });

  it('sanitizes publisher website and support email', () => {
    assert.equal(safePublisherWebsite('https://example.com/path'), 'https://example.com/path');
    assert.equal(safePublisherWebsite('javascript:alert(1)'), null);
    assert.equal(safePublisherEmail('help@example.com'), 'help@example.com');
    assert.equal(safePublisherEmail('help@example.com?x=1'), null);
    assert.equal(safePublisherEmail('evil%0d%0aBcc:you@example.com'), null);
    assert.equal(safePublisherEmail('user#frag@example.com'), null);
  });

  it('gates install actions per workspace permissions', () => {
    const workspaces = [
      { slug: 'a', permissions: ['apps:delete', 'apps:update'] },
      { slug: 'b', permissions: ['apps:read'] },
    ];
    assert.equal(wsCan(workspaces, 'a', 'apps:delete'), true);
    assert.equal(wsCan(workspaces, 'b', 'apps:delete'), false);
    assert.equal(wsCanUninstall(workspaces, 'a'), false); // needs workspaces:update too
    assert.equal(wsCanUninstall([{ slug: 'a', permissions: ['apps:delete', 'workspaces:update'] }], 'a'), true);
    assert.equal(wsCanInstall(workspaces, 'a'), true);
    assert.equal(wsCanInstall(workspaces, 'b'), false);
    assert.equal(defaultInstallWorkspace(workspaces, 'b'), 'a');
    assert.equal(defaultInstallWorkspace(workspaces, 'a'), 'a');
  });

  it('lists new marketplace groups and blocks install without groups:create', () => {
    const groups = [
      { name: 'Finance', exists: true },
      { name: 'Legal', exists: false },
    ];
    assert.deepEqual(marketplaceNewGroupNames(groups), ['Legal']);
    const blocked = marketplaceInstallBlockedByGroups(groups, false);
    assert.equal(blocked.blocked, true);
    assert.match(blocked.message, /Legal/);
    assert.equal(marketplaceInstallBlockedByGroups(groups, true).blocked, false);
  });

  it('lists bundle member apps behind the latest listing', () => {
    const latest = [
      { publisher: 'p', slug: 'a', version: '2.0.0' },
      { publisher: 'p', slug: 'b', version: '1.1.0' },
    ];
    const installed = [
      { publisher: 'p', slug: 'a', version: '1.0.0' },
      { publisher: 'p', slug: 'b', version: '1.1.0' },
    ];
    const outdated = bundleOutdated(installed, latest);
    assert.equal(outdated.length, 1);
    assert.equal(outdated[0]?.slug, 'a');
    assert.equal(outdated[0]?.latest, '2.0.0');
  });

  it('flags members the latest bundle adds', () => {
    const out = bundleOutdated([{ publisher: 'p', slug: 'a', version: '1.0.0' }], [
      { publisher: 'p', slug: 'a', version: '1.0.0' },
      { publisher: 'p', slug: 'b', version: '1.0.0' },
    ]);
    assert.deepEqual(out.map((o) => o.slug), ['b']);
  });

  it('prefers version-specific bundle members', () => {
    const apps = bundleMembers({
      versions: [{ version: '1.0.0', apps: [{ publisher: 'p', slug: 'new', version: '1.0.0' }] }],
    }, '1.0.0');
    assert.equal(apps[0]?.slug, 'new');
    assert.deepEqual(bundleMembers({ versions: [{ version: '1.0.0' }] }, '1.0.0'), []);
  });
});
