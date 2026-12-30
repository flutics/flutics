import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { get, post } from '../api';
import { Logo } from '../icons';
import { applyInstanceBranding, displayCompanyName, type InstanceBranding } from '../branding';

export function ForgotPassword({ mode }: { mode: 'light' | 'dark' }) {
  const { t } = useTranslation();
  const [email, setEmail] = useState(new URLSearchParams(location.search).get('email') || '');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);
  const [branding, setBranding] = useState<InstanceBranding | undefined>();

  useEffect(() => {
    get('/public/branding')
      .then((b: InstanceBranding) => {
        setBranding(b);
        applyInstanceBranding(b, t('Forgot password'), mode === 'dark');
      })
      .catch(() => applyInstanceBranding(undefined, t('Forgot password'), mode === 'dark'));
  }, [mode, t]);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr('');
    try {
      await post('/auth/password-reset/request', { email });
      setSent(true);
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="mk login" data-theme={mode} style={{ display: 'grid', gridTemplateColumns: '1fr' }}>
      <form className="login-card" onSubmit={submit}>
        <div className="brand">
          {branding?.logo_url ? <img src={branding.logo_url} alt="" width={22} height={22} style={{ borderRadius: 5, objectFit: 'cover' }} /> : <Logo size={22} />}
          {displayCompanyName(branding)}
        </div>
        <h1>{t('Forgot password')}</h1>
        {sent ? (
          <div className="ok">{t('If that address can sign in with a password and email is set up, a reset link is on its way. It expires in an hour.')}</div>
        ) : (
          <>
            {err && <div className="err">{err}</div>}
            <div className="fld">
              <label htmlFor="email">{t('Email')}</label>
              <input id="email" className="inp" type="email" autoComplete="username" autoFocus value={email} onChange={(e) => setEmail(e.target.value)} required />
            </div>
            <button className="btn p" type="submit" disabled={busy} style={{ marginTop: 6 }}>
              {busy ? t('Sending…') : t('Send reset link')}
            </button>
          </>
        )}
        <a className="btn" href="/login" style={{ marginTop: 10, fontSize: 13 }}>
          {t('Back to sign in')}
        </a>
      </form>
    </div>
  );
}
