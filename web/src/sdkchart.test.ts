import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';

// The SDK registers window listeners at import; stub them for node.
(globalThis as any).window = { addEventListener() {}, parent: { postMessage() {} }, location: { href: '' } };
const { ChartView } = await import('../toolchain/sdk.js');
const { formatChartXLabel, xLabelIndices, yAxisTicks } = await import('../toolchain/chartUtil.js');

const rows = [
  { month: '2026-01-01T00:00:00Z', revenue: '40' },
  { month: '2026-02-01T00:00:00Z', revenue: 10 },
];

describe('chartUtil', () => {
  it('formats ISO dates without UTC day shift', () => {
    const year = new Date().getUTCFullYear();
    assert.equal(formatChartXLabel(`${year}-12-27`), 'Dec 27');
    assert.equal(formatChartXLabel(`${year}-01-15T23:00:00Z`), 'Jan 15');
    assert.equal(formatChartXLabel('2020-12-01'), 'Dec 1, 2020');
  });
  it('formats ISO months', () => {
    assert.match(formatChartXLabel('2026-12'), /Dec.*2026/);
  });
  it('y axis ticks include zero and use whole steps', () => {
    const { min, ticks } = yAxisTicks([4, 40, 10]);
    assert.ok(min <= 0);
    assert.ok(ticks.includes(0));
    assert.equal(ticks.length >= 3 && ticks.length <= 6, true);
    ticks.forEach((t) => assert.equal(Number.isInteger(t), true));
  });
  it('y axis of a count has no fractions', () => {
    assert.deepEqual(yAxisTicks([1, 2, 0]).ticks, [0, 1, 2]);
    assert.deepEqual(yAxisTicks([0.5, 1]).ticks, [0, 0.5, 1]);
  });
  it('y axis reaches the largest and the smallest value', () => {
    for (const vals of [[1], [13], [0.4, 0.1], [999, 20], [-5, 12], [51, 3]]) {
      const { min, max, ticks } = yAxisTicks(vals);
      assert.ok(min <= Math.min(0, ...vals) && max >= Math.max(...vals), String(vals));
      assert.ok(ticks[0] === min && ticks[ticks.length - 1] === max && ticks.length <= 6, String(ticks));
    }
  });
  it('thins x labels when crowded', () => {
    const idx = xLabelIndices(24, 400, 52);
    assert.equal(idx[idx.length - 1], 23); // the newest point always has its label
    for (let i = 1; i < idx.length; i++) assert.ok((idx[i] - idx[i - 1]) * (400 / 24) >= 50, 'labels overlap');
  });
});

describe('SDK ChartView', () => {
  it('draws one bar per row', () => {
    const html = renderToStaticMarkup(createElement(ChartView, { rows, type: 'bar', x: 'month', y: 'revenue' }));
    assert.equal((html.match(/<rect/g) || []).length, 2);
    assert.match(html, /Jan 1, 2026: 40/);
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
  it('supports onSelect as focusable marks', () => {
    const html = renderToStaticMarkup(
      createElement(ChartView, { rows, type: 'bar', x: 'month', y: 'revenue', onSelect: () => {} }),
    );
    assert.match(html, /role="button"/);
  });
  it('draws negative values', () => {
    const html = renderToStaticMarkup(
      createElement(ChartView, {
        rows: [{ d: '2026-01-01', v: -5 }, { d: '2026-02-01', v: 10 }],
        type: 'bar',
        x: 'd',
        y: 'v',
      }),
    );
    assert.equal((html.match(/<rect/g) || []).length, 2);
  });
});

describe('SDK DownloadPdf', () => {
  it('renders a button with a default label', () => {
    return import('../toolchain/sdk.js').then(({ DownloadPdf }) => {
      const html = renderToStaticMarkup(createElement(DownloadPdf, { document: 'quote', record: 'r1' }));
      assert.match(html, /<button/);
      assert.match(html, /Download PDF/);
    });
  });
});