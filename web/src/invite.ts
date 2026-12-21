export function inviteLink(origin: string, token: string): string {
  return `${origin}/accept-invite?token=${encodeURIComponent(token)}`;
}

export type InviteExpiryStatus = 'pending' | 'expired';

export function inviteExpiryStatus(expiresAt: string, now = Date.now()): InviteExpiryStatus {
  return new Date(expiresAt).getTime() <= now ? 'expired' : 'pending';
}