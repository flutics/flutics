import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { get } from '../api';
import { I } from '../icons';
import { useShell } from '../shell';
import { PageH } from '../util';
import type { Connection } from './settings';

export function Connections() {
  const { ws, apps, can, path } = useShell();
  const nav = useNavigate();
  const [list, setList] = useState<Connection[]>([]);
  useEffect(() => {
    get(`/workspaces/${ws.slug}/connections`).then(setList, () => setList([]));
  }, [ws.slug]);
  const admin = can('workspaces:update');
  return (
    <div className="pg">
      <PageH
        title="Connections"
        sub={`Data sources available to apps in ${ws.name}`}
        right={
          admin && (
            <button className="btn" onClick={() => nav(path('settings/connections'))}>
              <I n="sliders" />
              Manage
            </button>
          )
        }
      />
      <div className="conn">
        <div className="panel">
          <div style={{ display: 'flex', gap: 10, alignItems: 'center', marginBottom: 12 }}>
            <span className="cico">
              <I n="db" style={{ color: '#336791' }} />
            </span>
            <div>
              <h3>Meadow Postgres</h3>
              <div style={{ fontSize: 12, color: 'var(--tx3)' }}>Default · read-write</div>
            </div>
            <span className="tg g" style={{ marginLeft: 'auto' }}>
              Healthy
            </span>
          </div>
          <dl className="kv">
            <dt>Engine</dt>
            <dd>PostgreSQL</dd>
            <dt>App schemas</dt>
            <dd>{apps.length} (app_*)</dd>
            <dt>Access</dt>
            <dd>Declared queries only · RLS enforced</dd>
            <dt>Sharing</dt>
            <dd>Versioned export views (exports_app_*)</dd>
          </dl>
        </div>
        {list.map((c) => (
          <div className="panel" key={c.id}>
            <div style={{ display: 'flex', gap: 10, alignItems: 'center', marginBottom: 12 }}>
              <span className="cico">
                <I n="snow" style={{ color: '#29b5e8' }} />
              </span>
              <div>
                <h3 className="mono" style={{ fontSize: 13.5 }}>
                  {c.name}
                </h3>
                <div style={{ fontSize: 12, color: 'var(--tx3)' }}>Snowflake · read-only</div>
              </div>
              <span className="tg a" style={{ marginLeft: 'auto' }}>
                Execution pending
              </span>
            </div>
            {admin ? (
              <dl className="kv">
                <dt>Account</dt>
                <dd className="mono">{c.account}</dd>
                <dt>Identity</dt>
                <dd>Signed-in user · OAuth</dd>
                <dt>Default role</dt>
                <dd className="mono">{c.default_role || 'User default'}</dd>
                <dt>Warehouses</dt>
                <dd className="mono">{c.warehouses?.length ? c.warehouses.join(', ') : c.default_warehouse || 'Any'}</dd>
                <dt>Used by</dt>
                <dd>{c.used_by?.length ? c.used_by.map((a) => a.name).join(', ') : '—'}</dd>
              </dl>
            ) : null}
          </div>
        ))}
      </div>
    </div>
  );
}
