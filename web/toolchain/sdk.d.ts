import type { ComponentType, ReactNode } from 'react';

/** Plain JS SDK components (see toolchain/sdk.js). */
export const ChartView: ComponentType<Record<string, unknown>>;
export const MetricView: ComponentType<Record<string, unknown>>;
export const DownloadPdf: ComponentType<
  { document?: string; record?: string; args?: unknown; children?: ReactNode } & Record<string, unknown>
>;