export type AppScheduleTiming = { cron?: string; every?: string };

export function scheduleTimingLabel(s: AppScheduleTiming): string {
  return s.cron || s.every || '—';
}

/** Maps a schedule run status to an antd Tag color. */
export function scheduleStatusColor(status: string): string {
  switch (status) {
    case 'ok':
      return 'success';
    case 'error':
      return 'error';
    case 'running':
      return 'processing';
    case 'skipped':
      return 'warning';
    default:
      return 'default';
  }
}