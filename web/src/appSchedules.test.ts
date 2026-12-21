import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { scheduleStatusColor, scheduleTimingLabel } from './appScheduleFormat.ts';

describe('app schedule UI helpers', () => {
  it('formats timing from cron or every', () => {
    assert.equal(scheduleTimingLabel({ cron: '0 7 * * *' }), '0 7 * * *');
    assert.equal(scheduleTimingLabel({ every: '15m' }), '15m');
    assert.equal(scheduleTimingLabel({}), '—');
  });

  it('maps status to tag colors', () => {
    assert.equal(scheduleStatusColor('ok'), 'success');
    assert.equal(scheduleStatusColor('error'), 'error');
    assert.equal(scheduleStatusColor('running'), 'processing');
    assert.equal(scheduleStatusColor('skipped'), 'warning');
    assert.equal(scheduleStatusColor(''), 'default');
  });
});