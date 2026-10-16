import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';

function iframeAllow(perms?: string[]) {
  const base = ['clipboard-write'];
  if (perms?.includes('microphone')) base.push('microphone');
  return base.join('; ');
}

export function PublicShell() {
  const { ws = '', app: appSlug = '', token: pathToken } = useParams();
  const [search] = useSearchParams();
  const linkToken = pathToken || search.get('t') || '';
  const frame = useRef<HTMLIFrameElement>(null);
  const [src, setSrc] = useState('');
  const [allow, setAllow] = useState('clipboard-write');
  const contentOrigin = useRef('');

  const send = useCallback((msg: any) => {
    frame.current?.contentWindow?.postMessage(msg, contentOrigin.current);
  }, []);

  const tokenBody = useMemo(() => (linkToken ? { link_token: linkToken } : {}), [linkToken]);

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
        const res = await fetch(`/api/v1/public/workspaces/${ws}/apps/${appSlug}/token`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(tokenBody),
        });
        const t = await res.json();
        if (!res.ok) {
          send({ type: ev.data.type === 'meadow:ready' ? 'meadow:init' : 'meadow:token', error: t.error?.message || 'Link not found' });
          return;
        }
        if (t.permissions) setAllow(iframeAllow(t.permissions));
        send({
          type: ev.data.type === 'meadow:ready' ? 'meadow:init' : 'meadow:token',
          token: t.token,
          expires_at: t.expires_at,
          theme: 'light',
          workspace: { slug: ws },
          link_token: linkToken || undefined,
        });
      }
    };
    window.addEventListener('message', onMsg);
    return () => window.removeEventListener('message', onMsg);
  }, [ws, appSlug, send, tokenBody, linkToken]);

  return (
    <div className="mk pub-shell" data-theme="light">
      {src && (
        <iframe
          ref={frame}
          title={appSlug}
          src={src}
          style={{ border: 0, width: '100%', height: '100vh', maxWidth: '100vw' }}
          sandbox="allow-scripts allow-same-origin allow-forms"
          allow={allow}
        />
      )}
    </div>
  );
}
