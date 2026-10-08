import { useEffect, useState } from 'react';
import { get, post, setCSRF } from '../api';
import { Logo } from '../icons';

export function Login({ mode }: { mode: 'light' | 'dark' }) {
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [err, setErr] = useState(new URLSearchParams(location.search).get('error') || '');
  const [busy, setBusy] = useState(false);
  const [sso, setSso] = useState<{ workspace: string; name: string; url: string }[]>([]);
  useEffect(() => {
    get('/auth/providers').then((p) => setSso(p.sso || [])).catch(() => {});
  }, []);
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
          <Logo size={22} />
          Meadow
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
