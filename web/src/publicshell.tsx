import { useCallback, useEffect, useRef, useState } from 'react';
import { useParams } from 'react-router-dom';

type PublicToken = {
  token: string;
  expires_at: string;
  version?: string;
  api_url?: string;
};

export function PublicShell() {
  const { ws = '', app: appSlug = '' } = useParams();
  const frame = useRef<HTMLIFrameElement>(null);
  const [src, setSrc] = useState('');
  const [err, setErr] = useState('');
  const contentOrigin = useRef('');
  const send = useCallback((msg: unknown) => {
    frame.current?.contentWindow?.postMessage(msg, contentOrigin.current);
  }, []);

  const fetchToken = useCallback(async (): Promise<PublicToken> => {
    const r = await fetch(`/api/v1/public/workspaces/${ws}/apps/${appSlug}/token`, { method: 'POST' });
    const body = await r.json().catch(() => ({}));
    if (!r.ok) {
      const e = body?.error;
      const msg = typeof e === 'string' ? e : e?.message || 'Could not open this app';
      throw new Error(msg);
    }
    return body as PublicToken;
  }, [ws, appSlug]);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const cfg = await fetch('/api/v1/public/shell-config').then((r) => {
          if (!r.ok) throw new Error('Could not load shell configuration');
          return r.json();
        });
        const base = String(cfg.content_url || '').replace(/\/$/, '');
        if (!base) throw new Error('content URL is not configured');
        contentOrigin.current = new URL(base).origin;
        const t = await fetchToken();
        if (cancelled) return;
        const ver = t.version ? `?v=${encodeURIComponent(t.version)}` : '';
        setSrc(`${base}/apps/${appSlug}/${ver}`);
      } catch (e: any) {
        if (!cancelled) setErr(e.message || 'Could not load app');
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [appSlug, fetchToken]);

  useEffect(() => {
    const onMsg = async (ev: MessageEvent) => {
      if (ev.source !== frame.current?.contentWindow || ev.origin !== contentOrigin.current) return;
      const m = ev.data;
      if (!m || typeof m.type !== 'string') return;
      try {
        if (m.type === 'meadow:ready') {
          const t = await fetchToken();
          send({
            type: 'meadow:init',
            token: t.token,
            expires_at: t.expires_at,
            api_url: t.api_url,
            theme: 'light',
            workspace: { slug: ws },
            shell_origin: window.location.origin,
            shell_app_path: `/p/${ws}/${appSlug}`,
            route: { path: '/', search: '' },
          });
        }
        if (m.type === 'meadow:token-request') {
          const t = await fetchToken();
          send({ type: 'meadow:token', token: t.token, expires_at: t.expires_at, api_url: t.api_url });
        }
      } catch (e: any) {
        setErr(e.message || 'Session error');
      }
    };
    window.addEventListener('message', onMsg);
    return () => window.removeEventListener('message', onMsg);
  }, [ws, appSlug, send, fetchToken]);

  return (
    <div className="mk pub-shell" data-theme="light">
      {err && <div className="err" style={{ padding: 16 }}>{err}</div>}
      {src && (
        <iframe
          ref={frame}
          title={appSlug}
          src={src}
          style={{ border: 0, width: '100%', height: '100vh', maxWidth: '100vw' }}
          sandbox="allow-scripts allow-same-origin allow-forms allow-downloads allow-popups"
          referrerPolicy="no-referrer"
        />
      )}
    </div>
  );
}
