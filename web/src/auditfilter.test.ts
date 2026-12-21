import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import dayjs from 'dayjs';
import { auditSearchParams } from './auditfilter.ts';

describe('auditSearchParams', () => {
  it('omits empty filters and sets default limit', () => {
    const p = auditSearchParams({});
    assert.equal(p.get('limit'), '50');
    assert.equal(p.get('event'), null);
    assert.equal(p.get('actor'), null);
    assert.equal(p.get('from'), null);
    assert.equal(p.get('to'), null);
  });

  it('trims actor and client', () => {
    const p = auditSearchParams({ actor: '  Alice  ', client: '  cli  ' });
    assert.equal(p.get('actor'), 'Alice');
    assert.equal(p.get('client'), 'cli');
  });

  it('uses start of day for from and end of day for to', () => {
    const start = dayjs('2025-06-15T14:30:00');
    const end = dayjs('2025-06-20T09:00:00');
    const p = auditSearchParams({ range: [start, end] });
    assert.equal(p.get('from'), start.startOf('day').toISOString());
    assert.equal(p.get('to'), end.endOf('day').toISOString());
  });

  it('sets agent and event when present', () => {
    const p = auditSearchParams({ event: 'auth.login', agentOnly: true });
    assert.equal(p.get('event'), 'auth.login');
    assert.equal(p.get('agent'), '1');
  });
});