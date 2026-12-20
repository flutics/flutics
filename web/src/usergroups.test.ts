import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { groupMemberChanges } from './usergroups.ts';

const userId = 'u1';

describe('groupMemberChanges', () => {
  it('adds user to a group they were not in', () => {
    const groups = [{ id: 'g1', members: [{ id: 'u2' }] }];
    assert.deepEqual(groupMemberChanges(groups, userId, ['g1']), [{ id: 'g1', members: ['u2', userId] }]);
  });

  it('removes user from a group they were in', () => {
    const groups = [{ id: 'g1', members: [{ id: userId }, { id: 'u2' }] }];
    assert.deepEqual(groupMemberChanges(groups, userId, []), [{ id: 'g1', members: ['u2'] }]);
  });

  it('returns nothing when selection matches current membership', () => {
    const groups = [
      { id: 'g1', members: [{ id: userId }] },
      { id: 'g2', members: [{ id: 'u2' }] },
    ];
    assert.deepEqual(groupMemberChanges(groups, userId, ['g1']), []);
  });

  it('ignores SCIM groups', () => {
    const groups = [
      { id: 'g1', source: 'scim', members: [{ id: userId }] },
      { id: 'g2', members: [{ id: 'u2' }] },
    ];
    assert.deepEqual(groupMemberChanges(groups, userId, ['g2']), [{ id: 'g2', members: ['u2', userId] }]);
    assert.deepEqual(groupMemberChanges(groups, userId, []), []);
  });
});