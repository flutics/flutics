import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { I } from '../icons';
import { useShell } from '../shell';
import { AppIcon, PageH, Seg, STATUS_TAG, VIS_TAG } from '../util';

export function SharingTags({ app, max = 3 }: { app: any; max?: number }) {
  const tags: JSX.Element[] = [];
  for (const e of app.exports || []) {
    tags.push(
      <span key={'e' + e.name} className={'tg ' + (VIS_TAG[e.visibility] ?? '')} title={`Exports ${e.name} (${e.kind}, ${e.visibility})`}>
        ↗ {e.name}
      </span>,
    );
  }
  for (const i of app.imports || []) {
    tags.push(
      <span key={'i' + i.ref} className={'tg ' + (i.status === 'approved' ? 'b' : STATUS_TAG[i.status] ?? '')} title={`Imports ${i.ref} (${i.status})`}>
        ↙ {i.ref}
      </span>,
    );
  }
  if (!tags.length) return null;
  return (
    <div className="tags">
      {tags.slice(0, max)}
      {tags.length > max && <span className="tg">+{tags.length - max}</span>}
    </div>
  );
}

export function AppCard({ app }: { app: any }) {
  const { isFavorite, toggleFavorite, openApp, path } = useShell();
  const nav = useNavigate();
  const fav = isFavorite('app', app.slug);
  const detail = () => nav(path('catalog/' + app.slug));
  return (
    <div className="ac">
      <div className="row1">
        <AppIcon app={app} />
        <div style={{ minWidth: 0 }}>
          <div className="t">
            <a onClick={detail} style={{ cursor: 'pointer' }}>
              {app.name}
            </a>
          </div>
          <div className="o">
            {app.category || app.owner_name} · {app.kind === 'dataset' ? 'Dataset' : 'Postgres'}
          </div>
        </div>
      </div>
      <div className="d">{app.description}</div>
      <SharingTags app={app} />
      <div className="f">
        <span className="v">v{app.version}</span>
        <button className="btn sm gh" onClick={() => toggleFavorite('app', app.slug)} title={fav ? 'Unpin from sidebar' : 'Pin to sidebar'}>
          <I n="pin" />
          {fav ? 'Pinned' : 'Pin'}
        </button>
        {app.kind === 'app' ? (
          <button className="btn sm" onClick={() => openApp(app.slug)}>
            Open
          </button>
        ) : (
          <button className="btn sm" onClick={detail}>
            View
          </button>
        )}
      </div>
    </div>
  );
}

export function Catalog() {
  const { ws, apps, isFavorite, me, can, newApp } = useShell();
  const [seg, setSeg] = useState<'all' | 'pinned' | 'mine' | 'datasets'>('all');
  const [q, setQ] = useState('');
  const ql = q.toLowerCase();
  const list = apps.filter(
    (a) =>
      (seg === 'all' ? true : seg === 'pinned' ? isFavorite('app', a.slug) : seg === 'mine' ? a.created_by === me.user.id : a.kind === 'dataset') &&
      (!ql || `${a.name} ${a.category} ${a.description} ${a.owner_name}`.toLowerCase().includes(ql)),
  );
  return (
    <div className="pg">
      <PageH
        title="Catalog"
        sub={`Apps published in ${ws.name}`}
        right={
          can('apps:create') && (
            <button className="btn p" onClick={newApp}>
              <I n="plus" />
              New app
            </button>
          )
        }
      />
      <div className="toolbar">
        <input className="inp" placeholder="Search apps" value={q} onChange={(e) => setQ(e.target.value)} />
        <Seg
          value={seg}
          onChange={(v) => setSeg(v as typeof seg)}
          options={[
            ['all', 'All'],
            ['pinned', 'Pinned'],
            ['mine', 'Mine'],
            ['datasets', 'Datasets'],
          ]}
        />
      </div>
      <div className="cards">
        {list.length ? (
          list.map((a) => <AppCard key={a.slug} app={a} />)
        ) : (
          <div className="empty" style={{ gridColumn: '1/-1' }}>
            {q ? `No apps match “${q}”` : 'Nothing here yet'}
          </div>
        )}
      </div>
    </div>
  );
}
