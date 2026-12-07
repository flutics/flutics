import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';

(globalThis as any).window = { addEventListener() {}, parent: { postMessage() {} }, location: { href: '' } };
// @ts-ignore plain JS module
const { MetricView } = await import('../toolchain/sdk.js');

describe('SDK MetricView', () => {
  it('shows a certified metric as a number without a badge', () => {
    const html = renderToStaticMarkup(createElement(MetricView, { metric: 'revenue', rows: [{ revenue: '1200' }], status: 'certified', label: 'Revenue' }));
    assert.match(html, /Revenue/);
    assert.match(html, />1,200</);
    assert.doesNotMatch(html, /certified|draft/);
  });
  it('flags a draft metric', () => {
    const html = renderToStaticMarkup(createElement(MetricView, { metric: 'profit', rows: [{ profit: 5 }], status: 'draft' }));
    assert.match(html, />draft</);
  });
  it('shows cost coverage warnings but not the draft notice twice', () => {
    const warnings = ['metric "cost" is draft, not certified', 'cost rule "r1", 2026-12: unallocated (no cost run)'];
    const html = renderToStaticMarkup(createElement(MetricView, { metric: 'cost', rows: [{ cost: 5 }], status: 'draft', warnings }));
    assert.match(html, /2026-12: unallocated/);
    assert.equal((html.match(/not certified/g) || []).length, 0);
    assert.doesNotMatch(renderToStaticMarkup(createElement(MetricView, { metric: 'cost', rows: [{ cost: 5 }] })), /role="note"/);
  });
  it('caps the warning list and tolerates a non-array', () => {
    const many = Array.from({ length: 9 }, (_, i) => `gap ${i}`);
    const html = renderToStaticMarkup(createElement(MetricView, { metric: 'cost', rows: [{ cost: 5 }], warnings: many }));
    assert.equal((html.match(/role="note"/g) || []).length, 6);
    assert.match(html, /\+4 more warnings/);
    renderToStaticMarkup(createElement(MetricView, { metric: 'cost', rows: [{ cost: 5 }], warnings: null }));
  });
  it('draws one bar per group', () => {
    const rows = [{ state: 'SP', revenue: 10 }, { state: 'RJ', revenue: 4 }];
    const html = renderToStaticMarkup(createElement(MetricView, { metric: 'revenue', rows, by: ['state'] }));
    assert.equal((html.match(/<rect/g) || []).length, 2);
    assert.match(html, /SP: 10/);
  });
});
