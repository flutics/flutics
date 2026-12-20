import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { filterUsers, groupMemberChanges } from './usergroups.ts';

const userId = 'u1';

const sampleUsers = [
  { name: 'Alice', email: 'alice@example.com', groups: [{ id: 'g1' }] },
  { name: 'Bob', email: 'bob@example.com', groups: [{ id: 'g2' }] },
  { name: 'Carol', email: 'carol@example.com', groups: [] },
];

describe('filterUsers', () => {
  it('returns all users when query and group are empty', () => {
    assert.deepEqual(filterUsers(sampleUsers, '', ''), sampleUsers);
  });

  it('filters by name or email query', () => {
    assert.deepEqual(filterUsers(sampleUsers, 'bob', ''), [sampleUsers[1]]);
    assert.deepEqual(filterUsers(sampleUsers, '  ALICE  ', ''), [sampleUsers[0]]);
  });

  it('filters by group id', () => {
    assert.deepEqual(filterUsers(sampleUsers, '', 'g1'), [sampleUsers[0]]);
  });

  it('filters users with no groups', () => {
    assert.deepEqual(filterUsers(sampleUsers, '', '__none'), [sampleUsers[2]]);
  });

  it('combines query and group filter', () => {
    assert.deepEqual(filterUsers(sampleUsers, 'alice', 'g1'), [sampleUsers[0]]);
    assert.deepEqual(filterUsers(sampleUsers, 'alice', 'g2'), []);
  });
});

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