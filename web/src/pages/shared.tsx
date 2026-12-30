import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useShell } from '../shell';
import { localizeApp } from '../locale';
import { get } from '../api';
import { I } from '../icons';
import { PageH, ago } from '../util';

type SharedApp = {
  app_id: string;
  slug: string;
  name: string;
  labels?: Record<string, { name?: string; description?: string }>;
  kind: string;
  color?: string;
  version?: string;
  folder_path?: string;
  level: string;
  can_execute?: boolean;
  via_name: string;
  workspace: string;
  url: string;
};

export function Shared() {
  const { t } = useTranslation();
  const { locale } = useShell();
  const [items, setItems] = useState<SharedApp[]>([]);
  const [error, setError] = useState('');
  useEffect(() => {
    get('/me/shared')
      .then((x) => setItems(x || []))
      .catch((e) => setError(e.message));
  }, []);
  return (
    <div className="pg">
      <PageH title={t('Shared with me')} sub={t('Apps other people shared with you')} />
      {error && <div className="mini">{error}</div>}
      <div className="cards">
        {items.map((s) => {
          const shown = localizeApp(s, locale);
          return (
          <div className="ac" key={s.app_id}>
            <div className="row1">
              <span className="ai" style={{ background: s.color || '#64748b' }}>
                {shown.name?.[0]?.toUpperCase()}
              </span>
              <div style={{ minWidth: 0 }}>
                <div className="t">{shown.name}</div>
                <div className="o">
                  {s.workspace} · {t('shared by {{name}}', { name: s.via_name })}
                  {s.folder_path ? ` · ${s.folder_path}` : ''}
                </div>
              </div>
            </div>
            <div className="d">
              <span className="tg b">{s.level === 'viewer' ? t('Viewer') : s.level}</span>{' '}
              {s.can_execute ? t('Read-only queries plus opted-in actions.') : t('Read-only queries only.')} {t('No publish, delete, move or share management.')}
            </div>
            <div className="f">
              <span className="v">v{s.version || ''}</span>
              {s.url ? (
                <a className="btn sm" href={s.url}>
                  <I n="ext" />
                  {t('Open')}
                </a>
              ) : null}
            </div>
          </div>
          );
        })}
        {!items.length && !error && <div className="empty" style={{ gridColumn: '1/-1' }}>{t('Nothing has been shared with you yet.')}</div>}
      </div>
      {items.length > 0 && (
        <div className="mini" style={{ marginTop: 12 }}>
          {t('Last checked')} {ago(new Date().toISOString())}
        </div>
      )}
    </div>
  );
}
