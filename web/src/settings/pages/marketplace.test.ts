import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { bundleMembers, permLines } from './marketplacePermLines.ts';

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

  it('prefers version-specific bundle members', () => {
    const apps = bundleMembers({
      versions: [{ version: '1.0.0', apps: [{ publisher: 'p', slug: 'new', version: '1.0.0' }] }],
    }, '1.0.0');
    assert.equal(apps[0]?.slug, 'new');
    assert.deepEqual(bundleMembers({ versions: [{ version: '1.0.0' }] }, '1.0.0'), []);
  });
});
