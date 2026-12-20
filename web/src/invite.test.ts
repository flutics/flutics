import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { inviteLink } from './invite.ts';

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