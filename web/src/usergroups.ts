export type GroupWithMembers = {
  id: string;
  source?: string;
  members: { id: string }[];
};

export type UserForFilter = {
  name: string;
  email: string;
  groups: { id: string }[];
};

export function filterUsers<T extends UserForFilter>(users: T[], query: string, groupId: string): T[] {
  const q = query.trim().toLowerCase();
  return users.filter((u) => {
    if (q && !u.name.toLowerCase().includes(q) && !u.email.toLowerCase().includes(q)) return false;
    if (groupId === '') return true;
    if (groupId === '__none') return u.groups.length === 0;
    return u.groups.some((g) => g.id === groupId);
  });
}

export function groupMemberChanges(
  groups: GroupWithMembers[],
  userId: string,
  selectedIds: string[],
): { id: string; members: string[] }[] {
  const selected = new Set(selectedIds);
  const changes: { id: string; members: string[] }[] = [];
  for (const g of groups) {
    if (g.source === 'scim') continue;
    const memberIds = g.members.map((m) => m.id);
    const had = memberIds.includes(userId);
    const wants = selected.has(g.id);
    if (had === wants) continue;
    const members = wants ? [...memberIds, userId] : memberIds.filter((id) => id !== userId);
    changes.push({ id: g.id, members });
  }
  return changes;
}