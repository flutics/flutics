// Types for the toolchain SDK; the runtime comes from the import map.
declare module '@flutics/sdk' {
  export type Theme = 'light' | 'dark';
  export type User = { id: string; name: string; email: string };
  export type Result<T> = {
    columns: { name: string; type: string }[];
    rows: T[];
    row_count: number;
    truncated?: boolean;
    reason?: 'rows' | 'bytes';
    ms: number;
  };
  export class FluticsError extends Error {
    status: number;
    detail?: unknown;
  }
  export function query<T = any>(id: string, args?: Record<string, unknown>): Promise<Result<T>>;
  export function action<T = any>(id: string, args?: Record<string, unknown>): Promise<Result<T>>;
  export function toast(text: string, kind?: 'success' | 'error'): void;
  export const cache: { get<T = any>(namespace: string, key: string): Promise<T | null> };
  export const realtime: { subscribe<T = any>(channel: string, opts?: { key?: string; onMessage?: (m: { id: number; data: T }) => void; onResync?: () => void; onError?: (error: FluticsError) => void }): () => void };
  export const queue: { send(action: string, args?: Record<string, unknown>, opts?: { dedupeKey?: string }): Promise<void> };
  export function ready(): Promise<void>;
  export function getUser(): User | null;
  export function getTheme(): Theme;
  export function useTheme(): Theme;
  export function useUser(): User | null;
  export function useQuery<T = any>(
    id: string,
    args?: Record<string, unknown>,
    opts?: { enabled?: boolean },
  ): {
    data: Result<T> | null;
    rows: T[];
    loading: boolean;
    error: FluticsError | null;
    refetch: () => Promise<Result<T> | null>;
  };
  export function useAction<T = any>(id: string): {
    run: (args?: Record<string, unknown>) => Promise<Result<T>>;
    loading: boolean;
    error: FluticsError | null;
  };
  export const config: { app: string; app_id: string; name: string; version: string; toolchain: string };
  export function useAppRoute(): { path: string; search: string };
  export function navigateApp(appPath?: string, search?: string, replace?: boolean): void;
  export function shellHref(appPath?: string, search?: string): string;
  export function Link(props: {
    to?: string;
    search?: string;
    replace?: boolean;
    children: React.ReactNode;
    className?: string;
    style?: React.CSSProperties;
    onClick?: (event: React.MouseEvent) => void;
  }): JSX.Element;
}
