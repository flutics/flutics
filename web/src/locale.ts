export type Locale = 'en' | 'pt-BR';

export const LOCALES: Locale[] = ['en', 'pt-BR'];
export const LOCALE_LABELS: Record<Locale, string> = { en: 'English', 'pt-BR': 'Português (Brasil)' };

export function pickLocale(languages?: readonly string[] | null): Locale {
  for (const raw of languages || []) {
    const tag = String(raw || '').toLowerCase();
    if (tag === 'pt' || tag.startsWith('pt-') || tag.startsWith('pt_')) return 'pt-BR';
    if (tag === 'en' || tag.startsWith('en-') || tag.startsWith('en_')) return 'en';
  }
  return 'en';
}

export function browserLanguages(): readonly string[] {
  if (typeof navigator === 'undefined') return [];
  return navigator.languages && navigator.languages.length ? navigator.languages : navigator.language ? [navigator.language] : [];
}

export function resolveLocale(pref?: string | null, languages: readonly string[] | null = browserLanguages()): Locale {
  if (pref === 'en' || pref === 'pt-BR') return pref;
  return pickLocale(languages);
}

export function intlLocale(locale: Locale): string {
  return locale === 'pt-BR' ? 'pt-BR' : 'en-US';
}

export function formatDate(value: string | number | Date, locale: Locale, opts: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric', year: 'numeric' }): string {
  if (value === '' || value == null) return '—';
  const dateOnly = typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value);
  const o = dateOnly ? { ...opts, timeZone: 'UTC' } : opts;
  // toLocaleDateString throws on timeStyle.
  return o.timeStyle ? new Date(value).toLocaleString(intlLocale(locale), o) : new Date(value).toLocaleDateString(intlLocale(locale), o);
}

export function formatNumber(value: number, locale: Locale, opts?: Intl.NumberFormatOptions): string {
  if (!Number.isFinite(value)) return '—';
  return new Intl.NumberFormat(intlLocale(locale), opts).format(value);
}

export function formatCurrency(value: number, currency: string, locale: Locale, opts?: Intl.NumberFormatOptions): string {
  if (!Number.isFinite(value)) return '—';
  try {
    return new Intl.NumberFormat(intlLocale(locale), { style: 'currency', currency, ...opts }).format(value);
  } catch {
    return String(value);
  }
}

export function localizeApp<T extends { labels?: Record<string, { name?: string; description?: string }> }>(app: T, locale: Locale): T {
  const label = app.labels?.[locale];
  if (!label) return app;
  return { ...app, name: label.name || (app as any).name, description: label.description ?? (app as any).description };
}
