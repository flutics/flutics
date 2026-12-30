import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router-dom';
import { get, post } from '../api';
import type { Me } from '../shell';
import { PageH, useToast } from '../util';
type Info = {
  client: { id: string; name: string };
  redirect_host: string;
  scopes: { scope: string; label: string }[];
};

export function OAuthConsent({ me }: { me: Me }) {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const qs = params.toString();
  const toast = useToast();
  const [info, setInfo] = useState<Info | null>(null);
  useEffect(() => {
    get('/oauth/consent-info?' + qs).then((r: Info) => {
      setInfo(r);
    });
  }, [qs]);
  const act = async (action: 'allow' | 'deny') => {
    try {
      const r = await post('/oauth/consent?' + qs, { action });
      location.href = r.redirect;
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  if (!info) return null;
  return (
    <div className="pg oauth-consent" style={{ maxWidth: 520, margin: '48px auto' }}>
      <PageH title={t('Allow access')} sub={t('{{client}} wants to connect to Flutics', { client: info.client.name })} />
      <div className="panel">
        <p className="ds">{t('Redirect:')} <span className="mono">{info.redirect_host}</span></p>
        <p className="ds" style={{ marginTop: 12 }}>{t('Permissions:')}</p>
        <ul style={{ margin: '8px 0 16px', paddingLeft: 20 }}>
          {info.scopes.map((s) => (
            <li key={s.scope}>{s.label}</li>
          ))}
        </ul>
        <p className="ds">{t('Access applies to every workspace you belong to. The client chooses the workspace per request (for example the workspace argument on MCP tools).')}</p>
        <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end', marginTop: 16 }}>
          <button type="button" className="btn" onClick={() => act('deny')}>{t('Deny')}</button>
          <button type="button" className="btn p" onClick={() => act('allow')}>
            {t('Allow')}
          </button>
        </div>
        <p className="mini" style={{ marginTop: 16 }}>{t('Signed in as {{email}}', { email: me.user.email })}</p>
      </div>
    </div>
  );
}
