import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router-dom';
import { post } from './api';
import { I } from './icons';
import { PAGES, useShell } from './shell';
import { AppIcon } from './util';
import { isModifiedClick } from './navclick';
import { recordItems, type SearchHit } from './palettesearch';

type Item = { g: string; l: string; h: string; ico: any; to?: string; run?: () => void; sub?: string; k?: string };

export function Palette({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useTranslation();
  const { apps, me, ws, can, theme, setThemePref, path, isFavorite, toggleFavorite, newApp, appChrome } = useShell();
  const nav = useNavigate();
  const [q, setQ] = useState('');
  const [sel, setSel] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const cur = location.pathname.split('/');
  const currentApp = cur[3] === 'apps' ? apps.find((a) => a.slug === cur[4]) : null;
  const inFocus = cur.includes('focus');
  const chrome = currentApp && appChrome?.slug === currentApp.slug ? appChrome : null;

  useEffect(() => {
    if (open) {
      setQ('');
      setSel(0);
      setTimeout(() => input.current?.focus(), 0);
    }
  }, [open]);

  // Records from every app's `search:` query (server-ranked, so not filtered again below); debounced, stale replies dropped.
  const [hits, setHits] = useState<SearchHit[]>([]);
  useEffect(() => {
    const term = q.trim();
    setHits([]); // drop the previous term's rows so Enter never opens a stale record
    if (!open || !term || !can('apps:read')) return;
    let stale = false;
    const t = setTimeout(() => {
      post(`/w/${ws.slug}/search`, { q: term })
        .then((r) => !stale && setHits(r.results || []))
        .catch(() => !stale && setHits([]));
    }, 200);
    return () => {
      stale = true;
      clearTimeout(t);
    };
  }, [q, open, ws.slug, can]);

  const items = useMemo<Item[]>(() => {
    const it: Item[] = [];
    apps.forEach((a) =>
      it.push({
        g: t('Apps'),
        l: a.name,
        h: a.kind === 'dataset' ? t('Dataset') : a.category || a.owner_name,
        ico: <AppIcon app={a} size={20} radius={6} font={9.5} />,
        to: a.kind === 'app' ? path('apps/' + a.slug) : path('catalog/' + a.slug),
      }),
    );
    const pages: [string, string][] = [['home', t('Home')], ['catalog', t('Catalog')], ['data', t('Data')], ['users', t('Users')], ['groups', t('Groups')], ['roles', t('Roles & permissions')], ['settings', t('Settings')]];
    pages.forEach(([k, l]) => {
      const p = PAGES[k];
      if (!p.perm || can(p.perm)) it.push({ g: t('Pages'), l, h: t('Go to'), ico: <I n={p.icon} />, to: path(k) });
    });
    it.push({ g: t('Actions'), l: theme === 'dark' ? t('Switch to light mode') : t('Switch to dark mode'), h: t('Theme'), ico: <I n={theme === 'dark' ? 'sun' : 'moon'} />, run: () => setThemePref(theme === 'dark' ? 'light' : 'dark') });
    if (currentApp)
      it.push({
        g: t('Actions'), l: (isFavorite('app', currentApp.slug) ? t('Unpin') : t('Pin')) + ' ' + currentApp.name, h: t('Sidebar'), ico: <I n="pin" />,
        run: () => toggleFavorite('app', currentApp.slug),
      });
    if (chrome) {
      it.push({ g: t('Actions'), l: t('Reload {{name}}', { name: chrome.name }), h: `v${chrome.version}`, ico: <I n="sync" />, run: () => chrome.reload() });
      it.push({ g: t('Actions'), l: t('Manifest · {{name}}', { name: chrome.name }), h: t('App'), ico: <I n="code" />, run: () => chrome.openManifest() });
      if (inFocus)
        it.push({ g: t('Actions'), l: t('Exit focus mode'), h: chrome.name, ico: <I n="arrow" />, to: chrome.shellHref });
      else
        it.push({ g: t('Actions'), l: t('Open {{name}} in focus mode', { name: chrome.name }), h: t('New tab'), ico: <I n="ext" />, to: chrome.focusHref });
    }
    if (can('apps:create')) it.push({ g: t('Actions'), l: t('New app'), h: t('Create'), ico: <I n="plus" />, run: newApp });
    it.push({ g: t('Actions'), l: t('Create API token'), h: t('Settings'), ico: <I n="key" />, to: path('settings/account/api-tokens') });
    if (can('workspaces:update')) it.push({ g: t('Actions'), l: t('Configure SSO & SCIM'), h: t('Settings'), ico: <I n="shield" />, to: path('settings/workspace/sso-scim') });
    me.workspaces
      .filter((w) => w.slug !== ws.slug)
      .forEach((w) => it.push({ g: t('Actions'), l: t('Switch to {{name}}', { name: w.name }), h: t('Workspace'), ico: <I n="updown" />, to: `/w/${w.slug}/home` }));
    it.push({
      g: t('Actions'), l: t('Sign out'), h: t('Account'), ico: <I n="logout" />,
      run: async () => {
        await post('/auth/logout').catch(() => {});
        location.href = '/login';
      },
    });
    return it;
  }, [apps, me, ws, can, theme, setThemePref, path, currentApp, inFocus, chrome, isFavorite, toggleFavorite, newApp, t]);

  const words = q.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const shown = items.filter((x) => words.every((w) => (x.l + ' ' + x.g + ' ' + x.h).toLowerCase().includes(w)));
  const records: Item[] = recordItems(ws.slug, hits).map((r) => ({ g: t('Records'), l: r.title, sub: r.subtitle, h: r.label, k: r.key, ico: <I n="search" />, to: r.to }));
  const all = q.trim() ? [...shown, ...records] : shown;
  const s = Math.min(sel, Math.max(0, all.length - 1));
  const activeOptionId = all.length > 0 ? `pal-opt-${s}` : undefined;

  useEffect(() => {
    list.current?.querySelector('.pal-it.on')?.scrollIntoView({ block: 'nearest' });
  }, [s, q]);

  const activate = (x?: Item, newTab = false) => {
    if (!x) return;
    onClose();
    if (x.to) {
      if (newTab) window.open(x.to, '_blank', 'noopener');
      else nav(x.to);
    } else x.run?.();
  };

  const openSelected = (newTab: boolean) => {
    const x = all[s];
    if (!x) return;
    if (newTab && x.to) {
      onClose();
      window.open(x.to, '_blank', 'noopener');
      return;
    }
    if (x.to && !newTab) {
      activate(x, false);
      return;
    }
    activate(x, false);
  };

  let g = '';
  return (
    <div className={'ov' + (open ? ' open' : '')} onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className="pal" role="dialog" aria-label={t('Command palette')}>
        <div className="pal-in">
          <I n="search" />
          <input
            ref={input}
            role="combobox"
            aria-expanded={all.length > 0}
            aria-controls="pal-listbox"
            aria-activedescendant={activeOptionId}
            aria-autocomplete="list"
            placeholder={t('Search apps, records, pages and actions…')}
            autoComplete="off"
            value={q}
            onChange={(e) => {
              setQ(e.target.value);
              setSel(0);
            }}
            onKeyDown={(e) => {
              if (e.key === 'ArrowDown') {
                e.preventDefault();
                setSel(Math.max(0, Math.min(s + 1, all.length - 1)));
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                setSel(Math.max(s - 1, 0));
              } else if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                openSelected(true);
              } else if (e.key === 'Enter') {
                e.preventDefault();
                openSelected(false);
              } else if (e.key === 'Escape') {
                onClose();
              }
            }}
          />
          <kbd>Esc</kbd>
        </div>
        <div className="pal-l" id="pal-listbox" ref={list} role="listbox">
          {all.length === 0 ? (
            <div className="pal-empty">{t('No results for “{{q}}”', { q })}</div>
          ) : (
            all.map((x, i) => {
              const head = x.g !== g ? (g = x.g) : null;
              const inner = (
                <>
                  {x.ico}
                  <span>{x.l}</span>
                  {x.sub && <span className="sub">{x.sub}</span>}
                  <span className="hint">{x.h}</span>
                </>
              );
              return (
                <div key={x.k || x.g + x.l}>
                  {head && <div className="pal-g">{head}</div>}
                  {x.to ? (
                    <a
                      id={`pal-opt-${i}`}
                      href={x.to}
                      role="option"
                      aria-selected={i === s}
                      className={'pal-it' + (i === s ? ' on' : '')}
                      onMouseMove={() => i !== s && setSel(i)}
                      onClick={(e) => {
                        if (isModifiedClick(e)) return;
                        e.preventDefault();
                        activate(x, false);
                      }}
                    >
                      {inner}
                    </a>
                  ) : (
                    <div
                      id={`pal-opt-${i}`}
                      role="option"
                      aria-selected={i === s}
                      className={'pal-it' + (i === s ? ' on' : '')}
                      onMouseMove={() => i !== s && setSel(i)}
                      onClick={() => activate(x, false)}
                    >
                      {inner}
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>
        <div className="pal-f">
          <span>
            <kbd>↑</kbd> <kbd>↓</kbd> {t('navigate')}
          </span>
          <span>
            <kbd>↵</kbd> {t('open')}
          </span>
          <span>
            <kbd>{navigator.platform.includes('Mac') ? '⌘' : 'Ctrl'}</kbd> <kbd>↵</kbd> {t('new tab')}
          </span>
          <span>
            <kbd>Esc</kbd> {t('close')}
          </span>
        </div>
      </div>
    </div>
  );
}
