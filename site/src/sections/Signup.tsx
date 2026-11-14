import { useId, useState } from 'react';
import { WAITLIST_ENDPOINT } from '../config';
import { markSignedUp } from '../waitlistState';
import { Icon, Reveal } from '../ui';

type Status = { kind: 'idle' } | { kind: 'sending' } | { kind: 'ok' } | { kind: 'error'; message: string };

const EMAIL = /^[^@\s]+@[^@\s]+\.[^@\s]+$/;

// One address, no qualifications: this is the list for people who are not
// ready for a call yet, so asking them to justify themselves would defeat it.
//
// The destination is build configuration, like the demo form. With no endpoint
// configured it says so, rather than accepting an address into nothing.
export function Signup() {
  const uid = useId();
  const [error, setError] = useState('');
  const [status, setStatus] = useState<Status>({ kind: 'idle' });
  const emailId = `${uid}-email`;
  const errorId = `${uid}-email-error`;

  // A form that cannot store an address is not offered at all: accepting one
  // into nothing is worse than saying signup is not open here yet.
  const ready = Boolean(WAITLIST_ENDPOINT);

  async function onSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    const email = String(data.get('email') ?? '').trim();

    // Honeypot: a person never sees this field. A bot that fills it gets the
    // success screen and nothing is sent.
    if (String(data.get('website') ?? '')) {
      setError('');
      setStatus({ kind: 'ok' });
      return;
    }

    if (!EMAIL.test(email)) {
      setError('Enter an email address we can reach you at.');
      setStatus({ kind: 'idle' });
      form.querySelector<HTMLElement>('[name="email"]')?.focus();
      return;
    }

    setError('');
    setStatus({ kind: 'sending' });

    try {
      const response = await fetch(WAITLIST_ENDPOINT, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email, source: 'marketing-site' }),
      });
      if (!response.ok) {
        setStatus({
          kind: 'error',
          message:
            response.status === 503
              ? 'Signup is not available right now. Please try again later.'
              : 'That did not go through. Please try again.',
        });
        return;
      }
      form.reset();
      markSignedUp();
      setStatus({ kind: 'ok' });
    } catch {
      setStatus({ kind: 'error', message: 'We could not reach the server. Please try again.' });
    }
  }

  return (
    <section id="waitlist" aria-labelledby={`${uid}-title`}>
      <div className="wrap">
        <Reveal className="signup-card">
          <div>
            <div className="eyebrow">Updates</div>
            <h2 id={`${uid}-title`}>Join the waiting list for self-serve</h2>
            <p className="lead">
              {ready
                ? 'Managed Cloud is set up by hand for early customers today. Leave an address and we will tell you when you can sign up on your own.'
                : 'Managed Cloud is set up by hand for early customers today. Self-serve signup is not open in this deployment yet.'}
            </p>
          </div>
          <div>
            {ready ? (
              <>
                <form className="signup-form" onSubmit={onSubmit} noValidate>
                  <label className="sr-only" htmlFor={emailId}>
                    Work email
                  </label>
                  <input
                    id={emailId}
                    name="email"
                    type="email"
                    autoComplete="email"
                    placeholder="you@company.com"
                    aria-invalid={Boolean(error) || undefined}
                    aria-describedby={error ? errorId : undefined}
                  />
                  <button className="btn primary" type="submit" disabled={status.kind === 'sending'}>
                    {status.kind === 'sending' ? 'Signing up…' : 'Join the list'}
                    {status.kind !== 'sending' && <Icon name="arrow" size={18} />}
                  </button>
                  {/* Honeypot: hidden from people, filled by bots. */}
                  <div className="hp" aria-hidden="true">
                    <label htmlFor={`${uid}-website`}>Website</label>
                    <input id={`${uid}-website`} name="website" type="text" tabIndex={-1} autoComplete="off" />
                  </div>
                </form>
                {error && (
                  <p className="field-error" id={errorId}>
                    {error}
                  </p>
                )}
                <p
                  className="form-status"
                  role="status"
                  aria-live="polite"
                  data-tone={status.kind === 'error' ? 'error' : undefined}
                >
                  {status.kind === 'ok' && 'Thanks — we will email when there is something worth sending.'}
                  {status.kind === 'error' && status.message}
                </p>
              </>
            ) : (
              <p className="form-status">
                Signup is not connected in this deployment yet, so no address is collected.
              </p>
            )}
          </div>
        </Reveal>
      </div>
    </section>
  );
}
