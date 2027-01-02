/** @param {string | undefined} locale */
function intlLocale(locale) {
  const l = locale || 'en';
  return l === 'pt-BR' ? 'pt-BR' : l.startsWith('pt') ? 'pt-BR' : 'en-US';
}

/**
 * X-axis label: ISO dates → "Dec 27" (locale, UTC); ISO months YYYY-MM → "Dec 2026".
 * @param {unknown} value
 * @param {string} [locale]
 * @param {(v: unknown) => string} [formatX]
 */
export function formatChartXLabel(value, locale, formatX) {
  if (formatX) return formatX(value);
  if (typeof value !== 'string') return String(value ?? '');
  if (/^\d{4}-\d{2}$/.test(value)) {
    const [ys, ms] = value.split('-');
    const y = Number(ys);
    const m = Number(ms);
    return new Intl.DateTimeFormat(intlLocale(locale), { month: 'short', year: 'numeric', timeZone: 'UTC' }).format(
      new Date(Date.UTC(y, m - 1, 1)),
    );
  }
  const dm = value.match(/^(\d{4})-(\d{2})-(\d{2})/);
  if (dm) {
    const y = Number(dm[1]);
    const m = Number(dm[2]);
    const d = Number(dm[3]);
    const opts = { month: 'short', day: 'numeric', timeZone: 'UTC' };
    if (y !== new Date().getUTCFullYear()) opts.year = 'numeric';
    return new Intl.DateTimeFormat(intlLocale(locale), opts).format(new Date(Date.UTC(y, m - 1, d)));
  }
  return String(value);
}

/**
 * Y domain includes 0; 3 to 6 ticks with 1/2/5 stepping.
 * @param {number[]} values
 */
export function yAxisTicks(values) {
  const finite = values.filter((v) => Number.isFinite(v));
  if (!finite.length) return { min: 0, max: 1, ticks: [0, 1] };
  const dataMin = Math.min(...finite);
  const dataMax = Math.max(...finite);
  let min = Math.min(0, dataMin);
  let max = Math.max(0, dataMax);
  if (min === max) max = min + 1;
  // Whole numbers (counts) never get ticks like 0.5.
  const raw = Math.max((max - min) / 4, finite.every(Number.isInteger) ? 1 : 0);
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 5, 10].find((n) => n * mag >= raw * 0.999) * mag;
  const from = Math.floor(min / step);
  const to = Math.ceil(max / step);
  const ticks = [];
  for (let i = from; i <= to; i++) ticks.push(Number((i * step).toPrecision(12)));
  return { min: ticks[0], max: ticks[ticks.length - 1], ticks };
}

/**
 * Indices of x labels to show so labels ~minGap px apart.
 * @param {number} count
 * @param {number} chartWidth
 * @param {number} [minGap]
 */
export function xLabelIndices(count, chartWidth, minGap = 52) {
  if (count <= 0) return [];
  const maxLabels = Math.max(2, Math.floor(chartWidth / minGap));
  if (count <= maxLabels) return Array.from({ length: count }, (_, i) => i);
  const step = Math.ceil(count / maxLabels);
  const out = [];
  // Counted from the newest point, so the last label always shows and none overlap.
  for (let i = count - 1; i >= 0; i -= step) out.unshift(i);
  return out;
}

export const CHART_AXIS_PX = 11;
export const CHART_MAX_BAR_WIDTH = 40;
