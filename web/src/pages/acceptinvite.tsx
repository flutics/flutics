import { useEffect, useState } from 'react';
import { get, post } from '../api';
import { Logo } from '../icons';
import { applyInstanceBranding, displayCompanyName, type InstanceBranding } from '../branding';

export function AcceptInvite({ mode }: { mode: 'light' | 'dark' }) {
  const token = new URLSearchParams(location.search).get('token') || '';
  const [password, setPassword] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const [branding, setBranding] = useState<InstanceBranding | undefined>();

  useEffect(() => {
    get('/public/branding')
      .then((b: InstanceBranding) => {
        setBranding(b);
        applyInstanceBranding(b, 'Accept invite', mode === 'dark');
      })
      .catch(() => applyInstanceBranding(undefined, 'Accept invite', mode === 'dark'));
  }, [mode]);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr('');
    if (password.length > 0 && password.length < 8) {
      setErr('Password must be at least 8 characters.');
      return;
    }
    setBusy(true);
    try {
      await post('/auth/accept-invite', password ? { token, password } : { token });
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
          {displayCompanyName(branding)}
        </div>
        <h1>Accept invite</h1>
        {!token ? (
          <>
            <div className="err">This invite link is missing or invalid.</div>
            <a className="btn" href="/login">
              Back to sign in
            </a>
          </>
        ) : (
          <>
            {err && <div className="err">{err}</div>}
            <div className="fld">
              <label htmlFor="password">Set a password</label>
              <input
                id="password"
                className="inp"
                type="password"
                autoComplete="new-password"
                autoFocus
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
            </div>
            <button className="btn p" type="submit" disabled={busy} style={{ marginTop: 6 }}>
              {busy ? 'Accepting…' : 'Accept invite'}
            </button>
            <p style={{ marginTop: 12 }}>
              <a href="/login">Back to sign in</a>
            </p>
          </>
        )}
      </form>
    </div>
  );
}