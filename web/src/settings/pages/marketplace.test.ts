import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  bundleMembers,
  permLines,
  safePublisherEmail,
  safePublisherWebsite,
  semverLessMP,
} from './marketplacePermLines.ts';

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

  it('prefers version-specific bundle members', () => {
    const apps = bundleMembers({
      versions: [{ version: '1.0.0', apps: [{ publisher: 'p', slug: 'new', version: '1.0.0' }] }],
    }, '1.0.0');
    assert.equal(apps[0]?.slug, 'new');
    assert.deepEqual(bundleMembers({ versions: [{ version: '1.0.0' }] }, '1.0.0'), []);
  });
});
