import { I } from '../icons';
import { useShell } from '../shell';
import { PageH } from '../util';

export function Connections() {
  const { ws, apps } = useShell();
  const schemas = apps.length;
  return (
    <div className="pg">
      <PageH title="Connections" sub={`Data sources available to apps in ${ws.name}`} />
      <div className="conn">
        <div className="panel">
          <div style={{ display: 'flex', gap: 10, alignItems: 'center', marginBottom: 12 }}>
            <span className="cico">
              <I n="db" style={{ color: '#336791' }} />
            </span>
            <div>
              <h3>Internal Postgres</h3>
              <div style={{ fontSize: 12, color: 'var(--tx3)' }}>Managed · transactional data</div>
            </div>
            <span className="tg g" style={{ marginLeft: 'auto' }}>
              Healthy
            </span>
          </div>
          <dl className="kv">
            <dt>Engine</dt>
            <dd>PostgreSQL</dd>
            <dt>App schemas</dt>
            <dd>{schemas} (app_*)</dd>
            <dt>Access</dt>
            <dd>Declared queries only · RLS enforced</dd>
            <dt>Sharing</dt>
            <dd>Versioned export views (exports_app_*)</dd>
          </dl>
        </div>
        <div className="panel">
          <div style={{ display: 'flex', gap: 10, alignItems: 'center', marginBottom: 12 }}>
            <span className="cico">
              <I n="snow" style={{ color: '#29b5e8' }} />
            </span>
            <div>
              <h3>Snowflake</h3>
              <div style={{ fontSize: 12, color: 'var(--tx3)' }}>Read-only · SSO / OAuth per workspace</div>
            </div>
            <span className="tg" style={{ marginLeft: 'auto' }}>
              Not connected
            </span>
          </div>
          <dl className="kv">
            <dt>Authentication</dt>
            <dd>OAuth client id + secret per workspace</dd>
            <dt>Identity</dt>
            <dd>Queries run as the signed-in user</dd>
            <dt>Status</dt>
            <dd>Not available in this version</dd>
          </dl>
        </div>
      </div>
    </div>
  );
}
