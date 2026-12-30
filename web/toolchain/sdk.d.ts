import type { ComponentType, ReactNode } from 'react';

/** Plain JS SDK components (see toolchain/sdk.js). */
export const ChartView: ComponentType<Record<string, unknown>>;
export const MetricView: ComponentType<Record<string, unknown>>;
export const DownloadPdf: ComponentType<
  { document?: string; record?: string; args?: unknown; children?: ReactNode } & Record<string, unknown>
>;

/** Active app locale from the shell (explicit user setting, then browser, then en). */
export type Locale = 'en' | 'pt-BR';
export function getLocale(): Locale;
export function useLocale(): Locale;
export function formatDate(value: string | number | Date | null | undefined, opts?: Intl.DateTimeFormatOptions, locale?: Locale): string;
export function formatNumber(value: number, opts?: Intl.NumberFormatOptions, locale?: Locale): string;
export function formatCurrency(value: number, currency: string, opts?: Intl.NumberFormatOptions, locale?: Locale): string;
