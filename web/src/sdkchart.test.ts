import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';

// The SDK registers window listeners at import; stub them for node.
(globalThis as any).window = { addEventListener() {}, parent: { postMessage() {} }, location: { href: '' } };
// @ts-ignore plain JS module
const { ChartView } = await import('../toolchain/sdk.js');

const rows = [
  { month: '2026-01-01T00:00:00Z', revenue: '40' },
  { month: '2026-02-01T00:00:00Z', revenue: 10 },
];

describe('SDK ChartView', () => {
  it('draws one bar per row', () => {
    const html = renderToStaticMarkup(createElement(ChartView, { rows, type: 'bar', x: 'month', y: 'revenue' }));
    assert.equal((html.match(/<rect/g) || []).length, 2);
    assert.match(html, /2026-01-01: 40/);
  });
  it('draws a line with points', () => {
    const html = renderToStaticMarkup(createElement(ChartView, { rows, type: 'line', x: 'month', y: 'revenue' }));
    assert.match(html, /<polyline/);
    assert.equal((html.match(/<circle/g) || []).length, 2);
  });
  it('shows the first row as a KPI number', () => {
    const html = renderToStaticMarkup(createElement(ChartView, { rows, type: 'number', y: 'revenue', label: 'Revenue' }));
    assert.match(html, /Revenue/);
    assert.match(html, />40</);
  });
  it('treats null as missing, not zero', () => {
    assert.match(renderToStaticMarkup(createElement(ChartView, { rows: [{ r: null }], type: 'number', y: 'r' })), />–</);
    assert.match(renderToStaticMarkup(createElement(ChartView, { rows: [{ a: 1, b: null }], type: 'bar', x: 'a', y: 'b' })), /No data/);
  });
  it('shows an empty state instead of throwing', () => {
    assert.match(renderToStaticMarkup(createElement(ChartView, { rows: [], type: 'bar', x: 'a', y: 'b' })), /No data/);
    assert.match(renderToStaticMarkup(createElement(ChartView, { rows: [{ a: 1, b: 'x' }], type: 'bar', x: 'a', y: 'b' })), /No data/);
  });
});

describe('SDK DownloadPdf', () => {
  it('renders a button with a default label', () => {
    // @ts-ignore plain JS module
    return import('../toolchain/sdk.js').then(({ DownloadPdf }) => {
      const html = renderToStaticMarkup(createElement(DownloadPdf, { document: 'quote', record: 'r1' }));
      assert.match(html, /<button/);
      assert.match(html, /Download PDF/);
    });
  });
});
