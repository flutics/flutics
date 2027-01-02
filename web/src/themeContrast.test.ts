import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  darkTokens,
  FLUTICS_INFO_DARK,
  FLUTICS_INFO_LIGHT,
  FLUTICS_PRIMARY_DARK,
  FLUTICS_PRIMARY_LIGHT,
  fluticsThemeConfig,
  lightTokens,
} from '../toolchain/fluticsTheme.js';

function hexRgb(hex: string): [number, number, number] {
  const h = hex.replace('#', '');
  const full = h.length === 3 ? h.split('').map((c) => c + c).join('') : h;
  return [parseInt(full.slice(0, 2), 16), parseInt(full.slice(2, 4), 16), parseInt(full.slice(4, 6), 16)];
}

function relLuminance([r, g, b]: [number, number, number]) {
  const lin = (c: number) => {
    const x = c / 255;
    return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

function contrast(a: string, b: string) {
  const l1 = relLuminance(hexRgb(a));
  const l2 = relLuminance(hexRgb(b));
  const hi = Math.max(l1, l2);
  const lo = Math.min(l1, l2);
  return (hi + 0.05) / (lo + 0.05);
}

describe('flutics theme contrast (WCAG AA 4.5:1)', () => {
  for (const dark of [false, true]) {
    const { token: t, components } = fluticsThemeConfig({ dark });
    it(`${dark ? 'dark' : 'light'}: status tags use colorX on colorXBg`, () => {
      for (const [fg, bg] of [
        [t.colorSuccess, t.colorSuccessBg],
        [t.colorWarning, t.colorWarningBg],
        [t.colorError, t.colorErrorBg],
        [t.colorInfo, t.colorInfoBg],
      ]) assert.ok(contrast(fg, bg) >= 4.5, `${fg} on ${bg}`);
    });
    it(`${dark ? 'dark' : 'light'}: overdue text on plain, hovered and selected rows`, () => {
      const { rowHoverBg, rowSelectedBg, rowSelectedHoverBg } = components.Table;
      for (const bg of [t.colorBgContainer, rowHoverBg, rowSelectedBg, rowSelectedHoverBg]) {
        assert.ok(contrast(t.colorError, bg) >= 4.5, `${t.colorError} on ${bg}`);
      }
    });
  }

  it('light: text, tertiary, table header, tags, primary button', () => {
    const t = lightTokens;
    const headerBg = '#f7f8fa';
    assert.ok(contrast(t.colorText, t.colorBgContainer) >= 4.5);
    assert.ok(contrast(t.colorTextTertiary, t.colorBgContainer) >= 4.5);
    assert.ok(contrast(t.colorTextTertiary, headerBg) >= 4.5);
    assert.ok(contrast(t.colorSuccessText, t.colorSuccessBg) >= 4.5);
    assert.ok(contrast(t.colorWarningText, t.colorWarningBg) >= 4.5);
    assert.ok(contrast(t.colorErrorText, t.colorErrorBg) >= 4.5);
    assert.ok(contrast(t.colorInfoText, t.colorInfoBg) >= 4.5);
    assert.ok(contrast(t.colorTextLightSolid, FLUTICS_PRIMARY_LIGHT) >= 4.5);
    assert.notEqual(FLUTICS_INFO_LIGHT, FLUTICS_PRIMARY_LIGHT);
  });

  it('dark: text, tertiary, table header, tags, primary button', () => {
    const t = darkTokens;
    const headerBg = '#121418';
    assert.ok(contrast(t.colorText, t.colorBgContainer) >= 4.5);
    assert.ok(contrast(t.colorTextTertiary, t.colorBgContainer) >= 4.5);
    assert.ok(contrast(t.colorTextTertiary, headerBg) >= 4.5);
    assert.ok(contrast(t.colorSuccessText, t.colorSuccessBg) >= 4.5);
    assert.ok(contrast(t.colorWarningText, t.colorWarningBg) >= 4.5);
    assert.ok(contrast(t.colorErrorText, t.colorErrorBg) >= 4.5);
    assert.ok(contrast(t.colorInfoText, t.colorInfoBg) >= 4.5);
    assert.ok(contrast(t.colorTextLightSolid, FLUTICS_PRIMARY_DARK) >= 4.5);
    assert.notEqual(FLUTICS_INFO_DARK, FLUTICS_PRIMARY_DARK);
  });
});