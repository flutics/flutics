import { useCallback, useEffect, useRef, useState } from 'react';
import { useParams } from 'react-router-dom';

export function PublicShell() {
  const { ws = '', app: appSlug = '' } = useParams();
  const frame = useRef<HTMLIFrameElement>(null);
  const [src, setSrc] = useState('');
  const contentOrigin = useRef('');

  const send = useCallback((msg: any) => {
    frame.current?.contentWindow?.postMessage(msg, contentOrigin.current);
  }, []);

  useEffect(() => {
    fetch('/api/v1/me').then((r) => r.json()).then((m) => {
      const base = m.content_url || '';
      contentOrigin.current = new URL(base).origin;
      setSrc(`${base}/apps/${appSlug}/`);
    });
  }, [appSlug]);

  useEffect(() => {
    const onMsg = async (ev: MessageEvent) => {
      if (ev.source !== frame.current?.contentWindow || ev.origin !== contentOrigin.current) return;
      if (ev.data?.type === 'meadow:ready' || ev.data?.type === 'meadow:token-request') {
        const t = await fetch(`/api/v1/public/workspaces/${ws}/apps/${appSlug}/token`, { method: 'POST' }).then((r) => r.json());
        send({ type: ev.data.type === 'meadow:ready' ? 'meadow:init' : 'meadow:token', token: t.token, expires_at: t.expires_at, theme: 'light', workspace: { slug: ws } });
      }
    };
    window.addEventListener('message', onMsg);
    return () => window.removeEventListener('message', onMsg);
  }, [ws, appSlug, send]);

  return (
    <div className="mk pub-shell" data-theme="light">
      {src && <iframe ref={frame} title={appSlug} src={src} style={{ border: 0, width: '100%', height: '100vh', maxWidth: '100vw' }} sandbox="allow-scripts allow-same-origin" />}
    </div>
  );
}
