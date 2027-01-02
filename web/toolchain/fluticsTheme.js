// Shared Ant Design theme tokens for the shell and the app iframe host (one source of truth).
import { theme as antTheme } from 'antd';

export const FONT =
  'ui-sans-serif, -apple-system, BlinkMacSystemFont, "Segoe UI", Inter, Roboto, "Helvetica Neue", Arial, sans-serif';

/** Default accent — dark enough for 4.5:1 white label text (was #059669 at 3.77:1). */
export const FLUTICS_PRIMARY_LIGHT = '#047857';
export const FLUTICS_PRIMARY_DARK = '#34d399';

/** Calm blue for info / processing — not the workspace accent. */
export const FLUTICS_INFO_LIGHT = '#2563eb';
export const FLUTICS_INFO_DARK = '#60a5fa';

export const lightTokens = {
  colorPrimary: FLUTICS_PRIMARY_LIGHT,
  colorInfo: FLUTICS_INFO_LIGHT,
  colorLink: FLUTICS_PRIMARY_LIGHT,
  colorSuccess: '#047857',
  colorWarning: '#b45309',
  colorError: '#b91c1c',
  colorSuccessBg: '#ecfdf5',
  colorSuccessBorder: '#6ee7b7',
  colorSuccessText: '#065f46',
  colorWarningBg: '#fffbeb',
  colorWarningBorder: '#fcd34d',
  colorWarningText: '#92400e',
  colorErrorBg: '#fef2f2',
  colorErrorBorder: '#fca5a5',
  colorErrorText: '#991b1b',
  colorInfoBg: '#eff6ff',
  colorInfoBorder: '#93c5fd',
  colorInfoText: '#1e40af',
  colorBgContainer: '#ffffff',
  colorBgLayout: '#ffffff',
  colorBgElevated: '#ffffff',
  colorBorder: '#e6e8eb',
  colorBorderSecondary: '#eef0f2',
  colorText: '#111827',
  colorTextSecondary: '#4b5563',
  colorTextTertiary: '#6b7280',
  colorFillAlter: '#f7f8fa',
  colorTextLightSolid: '#ffffff',
};

export const darkTokens = {
  colorPrimary: FLUTICS_PRIMARY_DARK,
  colorInfo: FLUTICS_INFO_DARK,
  colorLink: FLUTICS_PRIMARY_DARK,
  colorSuccess: '#34d399',
  colorWarning: '#fbbf24',
  colorError: '#fc9090',
  colorSuccessBg: '#052e23',
  colorSuccessBorder: '#065f46',
  colorSuccessText: '#6ee7b7',
  colorWarningBg: '#422006',
  colorWarningBorder: '#92400e',
  colorWarningText: '#fcd34d',
  colorErrorBg: '#450a0a',
  colorErrorBorder: '#991b1b',
  colorErrorText: '#fca5a5',
  colorInfoBg: '#172554',
  colorInfoBorder: '#1e40af',
  colorInfoText: '#93c5fd',
  colorBgContainer: '#14171b',
  colorBgLayout: '#14171b',
  colorBgElevated: '#181b20',
  colorBorder: '#23272e',
  colorBorderSecondary: '#1c1f25',
  colorText: '#e7e9ec',
  colorTextSecondary: '#a3a9b3',
  colorTextTertiary: '#9ca3af',
  colorFillAlter: '#121418',
  colorTextLightSolid: '#04140e',
};

const tableHeaderBg = { light: '#f7f8fa', dark: '#121418' };

function expandHex(hex) {
  const h = hex.replace('#', '');
  if (h.length === 3) return `#${h[0]}${h[0]}${h[1]}${h[1]}${h[2]}${h[2]}`;
  return hex;
}

/** The accent mixed into the surface colour: a solid, calm tint for selected and hovered rows. */
function tint(hex, surface, share) {
  const part = (h, i) => parseInt(expandHex(h).slice(1 + i * 2, 3 + i * 2), 16);
  return '#' + [0, 1, 2].map((i) => Math.round(part(hex, i) * share + part(surface, i) * (1 - share)).toString(16).padStart(2, '0')).join('');
}

/** Map legacy stored instance green to the current default accent. */
export function normalizeAppPrimary(primary, dark) {
  const base = dark ? FLUTICS_PRIMARY_DARK : FLUTICS_PRIMARY_LIGHT;
  const p = (primary && /^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.test(primary) ? primary : null) || base;
  if (!dark && expandHex(p).toLowerCase() === '#059669') return FLUTICS_PRIMARY_LIGHT;
  return p;
}

/** @param {{ dark?: boolean; primary?: string | null }} opts */
export function fluticsThemeConfig({ dark = false, primary = null } = {}) {
  const base = dark ? darkTokens : lightTokens;
  const colorPrimary = normalizeAppPrimary(primary, dark) || base.colorPrimary;
  const tokens = {
    ...base,
    colorPrimary,
    colorLink: colorPrimary,
    // antd derives a murky grey-green from a dark accent, so the tints are set here.
    colorPrimaryBg: tint(colorPrimary, base.colorBgContainer, dark ? 0.2 : 0.1),
    colorPrimaryBgHover: tint(colorPrimary, base.colorBgContainer, dark ? 0.26 : 0.16),
    fontFamily: FONT,
    fontSize: 13,
    borderRadius: 7,
    controlHeight: 30,
    controlHeightLG: 40,
  };
  return {
    algorithm: dark ? antTheme.darkAlgorithm : antTheme.defaultAlgorithm,
    token: tokens,
    components: {
      Table: {
        headerBg: tableHeaderBg[dark ? 'dark' : 'light'],
        headerColor: tokens.colorTextTertiary,
        cellPaddingBlock: 9,
        cellPaddingInline: 12,
        headerSplitColor: 'transparent',
        rowHoverBg: tint(colorPrimary, base.colorBgContainer, dark ? 0.1 : 0.05),
        rowSelectedBg: tokens.colorPrimaryBg,
        rowSelectedHoverBg: tokens.colorPrimaryBgHover,
      },
      Button: { primaryShadow: 'none', defaultShadow: 'none', dangerShadow: 'none' },
      Tag: { fontSize: 12, lineHeight: 1.5 },
      Segmented: { controlHeightLG: 40, itemSelectedBg: dark ? '#1f2329' : '#ffffff', trackBg: dark ? '#121418' : '#f7f8fa' },
      Select: { controlHeightLG: 40 },
      DatePicker: { controlHeightLG: 40 },
      Pagination: { controlHeightLG: 40 },
      Drawer: { colorBgElevated: dark ? '#14171b' : '#ffffff' },
    },
  };
}
