export type GroupWithMembers = {
  id: string;
  source?: string;
  members: { id: string }[];
};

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