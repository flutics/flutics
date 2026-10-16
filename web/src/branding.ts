export type Branding = {
  brand_name?: string;
  logo_url?: string;
  primary_color?: string;
  favicon_url?: string;
};

export const MEADOW_NAME = 'Meadow';
export const MEADOW_PRIMARY_LIGHT = '#059669';
export const MEADOW_PRIMARY_DARK = '#34d399';

export function displayBrandName(b: Branding | undefined, workspaceName?: string) {
  return (b?.brand_name || '').trim() || workspaceName || MEADOW_NAME;
}

export function resolvedPrimary(b: Branding | undefined, dark: boolean) {
  const c = (b?.primary_color || '').trim();
  if (/^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.test(c)) return c;
  return dark ? MEADOW_PRIMARY_DARK : MEADOW_PRIMARY_LIGHT;
}

export function applyDocumentBranding(b: Branding | undefined, workspaceName: string, dark: boolean) {
  document.title = displayBrandName(b, workspaceName);
  const href = (b?.favicon_url || '').trim();
  let link = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
  if (!link) {
    link = document.createElement('link');
    link.rel = 'icon';
    document.head.appendChild(link);
  }
  if (href) link.href = href;
  else link.remove();
  document.documentElement.style.setProperty('--brand-primary', resolvedPrimary(b, dark));
}
