import type { SettingsCtx } from '../registry.ts';

export function orgBillingTabVisible(c: SettingsCtx): boolean {
  return c.canOrg('billing:view') && !!c.me.cell_mode && c.me.managed_policy === 'operator';
}