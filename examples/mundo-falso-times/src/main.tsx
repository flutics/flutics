import { useEffect, useRef } from 'react';
import { getShellOrigin, navigateApp, shellHref, useAppRoute } from '@meadow/sdk';
import css from './times.css';
import body from './body';
import { run } from './legacy.js';

const TABS = ['campaign', 'night', 'president', 'governors', 'house', 'countries', 'issues', 'scenario'];
const tabFromPath = (p: string) => { const t = p.replace(/^\/+/, '').split('/')[0]; return TABS.includes(t) ? t : 'campaign'; };
const pathFor = (t: string) => (t === 'campaign' ? '/' : '/' + t);

declare global { interface Window { __mfNav?: (t: string) => void; __mfOpen?: (t: string) => void; __mfOpenTab?: (t: string) => void } }

export default function MundoFalsoTimes() {
  const route = useAppRoute();
  const root = useRef<HTMLDivElement>(null);
  const started = useRef(false);

  useEffect(() => {
    if (started.current || !root.current) return;
    started.current = true;
    root.current.innerHTML = body;
    root.current.querySelectorAll<HTMLAnchorElement>('#nav a[data-tab]').forEach(a => { a.href = shellHref(pathFor(a.dataset.tab!)); });
    window.__mfNav = t => navigateApp(pathFor(t));
    window.__mfOpen = t => window.parent.postMessage({ type: 'meadow:open', url: shellHref(pathFor(t)) }, getShellOrigin() || '*');
    run();
    const t = tabFromPath(route.path);
    if (t !== 'campaign') window.__mfOpenTab?.(t);
  }, []);

  useEffect(() => {
    const t = tabFromPath(route.path);
    const active = root.current?.querySelector('.page.active');
    if (started.current && active && active.id !== 'page-' + t) {
      const nav = window.__mfNav; window.__mfNav = undefined; window.__mfOpenTab?.(t); window.__mfNav = nav;
    }
  }, [route.path]);

  return (
    <>
      <style>{css}</style>
      <div ref={root} className="mf-times" />
    </>
  );
}
