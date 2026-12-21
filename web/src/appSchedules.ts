import { get, patch, post } from './api';

export type AppSchedule = {
  name: string;
  cron?: string;
  every?: string;
  action: string;
  enabled: boolean;
  last_run_at: string;
  last_status: string;
  last_error: string;
  last_duration_ms: number;
};

export { scheduleStatusColor, scheduleTimingLabel } from './appScheduleFormat';

export const listAppSchedules = (ws: string, slug: string) =>
  get<{ schedules: AppSchedule[] }>(`/w/${ws}/apps/${slug}/schedules`).then((r) => r.schedules);

export const setAppScheduleEnabled = (ws: string, slug: string, name: string, enabled: boolean) =>
  patch(`/w/${ws}/apps/${slug}/schedules/${encodeURIComponent(name)}`, { enabled });

export const runAppScheduleNow = (ws: string, slug: string, name: string) =>
  post<AppSchedule>(`/w/${ws}/apps/${slug}/schedules/${encodeURIComponent(name)}/run`);