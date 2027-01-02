export type InstanceBranding = {
  company_name?: string;
  logo_url?: string;
  favicon_url?: string;
  primary_color?: string;
  primary_color_dark?: string;
};

/** Workspace accent/icon plus optional legacy fields from older API responses. */
export type Branding = InstanceBranding & {
  icon_url?: string;
  accent_color?: string;
  brand_name?: string;
  primary_color?: string;
};

import { FLUTICS_PRIMARY_DARK, FLUTICS_PRIMARY_LIGHT } from '../toolchain/fluticsTheme.js';

export { FLUTICS_PRIMARY_LIGHT, FLUTICS_PRIMARY_DARK };
export const FLUTICS_NAME = 'Flutics';

export function displayCompanyName(b: InstanceBranding | undefined) {
  return (b?.company_name || '').trim() || FLUTICS_NAME;
}

function normHexColor(c: string) {
  const t = c.trim();
  if (/^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.test(t)) return t.length === 4 ? `#${t[1]}${t[1]}${t[2]}${t[2]}${t[3]}${t[3]}` : t;
  return '';
}

/** Stored instance default before the darker green fix; treat as the current default. */
const LEGACY_INSTANCE_PRIMARY_LIGHT = '#059669';

export function resolvedInstancePrimary(b: InstanceBranding | undefined, dark: boolean) {
  const key = dark ? 'primary_color_dark' : 'primary_color';
  const c = ((b as Branding)?.[key] || (b as Branding)?.primary_color || '').trim();
  const hex = normHexColor(c);
  if (hex) {
    if (!dark && hex.toLowerCase() === LEGACY_INSTANCE_PRIMARY_LIGHT) return FLUTICS_PRIMARY_LIGHT;
    return hex;
  }
  return dark ? FLUTICS_PRIMARY_DARK : FLUTICS_PRIMARY_LIGHT;
}

export function resolvedPrimary(b: Branding | undefined, dark: boolean) {
  const accent = (b?.accent_color || '').trim();
  if (/^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.test(accent)) return accent;
  return resolvedInstancePrimary(b, dark);
}

export function applyInstanceBranding(b: InstanceBranding | undefined, pageTitle: string | undefined, dark: boolean) {
  const company = displayCompanyName(b);
  const page = (pageTitle || '').trim();
  document.title = page ? `${page} · ${company}` : company;
  const href = (b?.favicon_url || '').trim();
  let link = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
  if (!link) {
    link = document.createElement('link');
    link.rel = 'icon';
    document.head.appendChild(link);
  }
  if (href) link.href = href;
  else link.remove();
  document.documentElement.style.setProperty('--brand-primary', resolvedInstancePrimary(b, dark));
}
