import { useEffect, useState } from 'react';
import { get, post, setCSRF } from '../api';
import { Logo } from '../icons';
import { applyDocumentBranding, displayBrandName, type Branding } from '../branding';

export function Login({ mode }: { mode: 'light' | 'dark' }) {
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [err, setErr] = useState(new URLSearchParams(location.search).get('error') || '');
  const [busy, setBusy] = useState(false);
  const [sso, setSso] = useState<{ workspace: string; name: string; url: string }[]>([]);
  const [branding, setBranding] = useState<Branding | undefined>();
  const wsSlug = new URLSearchParams(location.search).get('workspace') || '';
  useEffect(() => {
    get('/auth/providers').then((p) => setSso(p.sso || [])).catch(() => {});
  }, []);
  useEffect(() => {
    const slug = wsSlug || sso[0]?.workspace;
    if (!slug) {
      applyDocumentBranding(undefined, '', mode === 'dark');
      setBranding(undefined);
      return;
    }
    get(`/public/workspaces/${slug}/branding`)
      .then((b: Branding) => {
        setBranding(b);
        applyDocumentBranding(b, b.brand_name || '', mode === 'dark');
      })
      .catch(() => applyDocumentBranding(undefined, '', mode === 'dark'));
  }, [wsSlug, sso, mode]);
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr('');
    try {
      const r = await post('/auth/login', { email, password });
      setCSRF(r.csrf_token);
      location.href = '/';
    } catch (e: any) {
      setErr(e.message);
      setBusy(false);
    }
  };
  return (
    <div className="mk login" data-theme={mode} style={{ display: 'grid', gridTemplateColumns: '1fr' }}>
      <form className="login-card" onSubmit={submit}>
        <div className="brand">
          {branding?.logo_url ? <img src={branding.logo_url} alt="" width={22} height={22} style={{ borderRadius: 5, objectFit: 'cover' }} /> : <Logo size={22} />}
          {displayBrandName(branding)}
        </div>
        <h1>Sign in</h1>
        {err && <div className="err">{err}</div>}
        <div className="fld">
          <label htmlFor="email">Email</label>
          <input id="email" className="inp" type="email" autoComplete="username" autoFocus value={email} onChange={(e) => setEmail(e.target.value)} required />
        </div>
        <div className="fld">
          <label htmlFor="password">Password</label>
          <input id="password" className="inp" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required />
        </div>
        <button className="btn p" type="submit" disabled={busy} style={{ marginTop: 6 }}>
          {busy ? 'Signing in…' : 'Sign in'}
        </button>
        {sso.length > 0 && <div className="or">or</div>}
        {sso.map((s) => (
          <a key={s.url} className="btn" href={s.url} style={{ marginBottom: 8 }}>
            Continue with SSO{s.workspace ? ` · ${s.name}` : ''}
          </a>
        ))}
      </form>
    </div>
  );
}
