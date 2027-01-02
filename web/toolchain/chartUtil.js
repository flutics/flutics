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
 * Y domain includes 0; 3–5 whole-number ticks with 1/2/5 stepping.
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
  const range = max - min;
  const raw = range / 4;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const norm = raw / mag;
  const step = (norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 5 ? 5 : 10) * mag;
  let tMin = Math.floor(min / step) * step;
  let tMax = Math.ceil(max / step) * step;
  if (tMin > min) tMin -= step;
  if (tMax < max) tMax += step;
  if (tMin > 0) tMin = 0;
  const ticks = [];
  for (let t = tMin; t <= tMax + step * 0.001; t += step) {
    ticks.push(Math.round(t) === t ? Math.round(t) : Number(t.toFixed(6)));
    if (ticks.length > 6) break;
  }
  while (ticks.length < 3 && step > 0) {
    tMax += step;
    ticks.push(Math.round(tMax) === tMax ? Math.round(tMax) : tMax);
  }
  return { min: tMin, max: tMax, ticks: ticks.slice(0, 5) };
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
  for (let i = 0; i < count; i += step) out.push(i);
  if (out[out.length - 1] !== count - 1) out.push(count - 1);
  return out;
}

export const CHART_AXIS_PX = 11;
export const CHART_MAX_BAR_WIDTH = 40;