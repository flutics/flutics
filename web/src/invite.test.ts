import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { inviteExpiryStatus, inviteLink } from './invite.ts';

describe('inviteLink', () => {
  it('builds accept-invite URL with encoded token', () => {
    assert.equal(inviteLink('https://app.example.com', 'abc-123'), 'https://app.example.com/accept-invite?token=abc-123');
  });

  it('encodes characters that need escaping', () => {
    assert.equal(
      inviteLink('https://app.example.com', 'tok/en=1&x'),
      'https://app.example.com/accept-invite?token=tok%2Fen%3D1%26x',
    );
  });
});

describe('inviteExpiryStatus', () => {
  it('marks future expiry as pending', () => {
    assert.equal(inviteExpiryStatus('2099-01-01T00:00:00.000Z', Date.UTC(2026, 0, 1)), 'pending');
  });

  it('marks past expiry as expired', () => {
    assert.equal(inviteExpiryStatus('2020-01-01T00:00:00.000Z', Date.UTC(2026, 0, 1)), 'expired');
  });
});