export type MarketplaceGroupRow = {
  name: string;
  description?: string;
  exists: boolean;
};

export type MarketplaceGroupsResponse = {
  groups?: MarketplaceGroupRow[];
};

/** Names of groups that would be created on install (not already on the org). */
export function marketplaceNewGroupNames(groups: MarketplaceGroupRow[] | undefined): string[] {
  return (groups || []).filter((g) => !g.exists).map((g) => g.name);
}

export function marketplaceInstallBlockedByGroups(
  groups: MarketplaceGroupRow[] | undefined,
  canCreateGroups: boolean,
): { blocked: boolean; message: string } {
  const names = marketplaceNewGroupNames(groups);
  if (names.length === 0 || canCreateGroups) {
    return { blocked: false, message: '' };
  }
  return {
    blocked: true,
    message: `Requires groups:create to create: ${names.join(', ')}`,
  };
}