import { useId, useState } from 'react';
import { CONTACT_EMAIL, CONTACT_ENDPOINT } from '../config';
import { Icon, Reveal, SectionHead } from '../ui';

type Status =
  | { kind: 'idle' }
  | { kind: 'sending' }
  | { kind: 'ok' }
  | { kind: 'mailto' }
  | { kind: 'error'; message: string };

const TEAM_SIZES = ['1–10', '11–50', '51–200', '201–1,000', 'More than 1,000'];

export function Contact() {
  const uid = useId();
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [status, setStatus] = useState<Status>({ kind: 'idle' });

  const field = (name: string) => `${uid}-${name}`;
  const errorId = (name: string) => `${uid}-${name}-error`;

  async function onSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    const values = {
      name: String(data.get('name') ?? '').trim(),
      email: String(data.get('email') ?? '').trim(),
      company: String(data.get('company') ?? '').trim(),
      team_size: String(data.get('team_size') ?? ''),
      message: String(data.get('message') ?? '').trim(),
      website: String(data.get('website') ?? ''),
    };

    // Honeypot: a person never sees this field. A bot that fills it gets the
    // success screen and nothing is sent.
    if (values.website) {
      setStatus({ kind: 'ok' });
      return;
    }

    const found: Record<string, string> = {};
    if (!values.name) found.name = 'Enter your name.';
    if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(values.email)) found.email = 'Enter an email address we can reply to.';
    if (!values.company) found.company = 'Enter your company name.';
    if (!values.message) found.message = 'Tell us what you are trying to build.';
    setErrors(found);
    if (Object.keys(found).length > 0) {
      setStatus({ kind: 'idle' });
      const first = Object.keys(found)[0];
      form.querySelector<HTMLElement>(`[name="${first}"]`)?.focus();
      return;
    }

    setStatus({ kind: 'sending' });

    if (!CONTACT_ENDPOINT) {
      const body = `Name: ${values.name}\nCompany: ${values.company}\nTeam size: ${values.team_size}\nEmail: ${values.email}\n\n${values.message}`;
      if (CONTACT_EMAIL) {
        // A mailto: only *opens* a draft. Say that, rather than claiming the
        // message was sent, and show the address in case nothing happened.
        window.location.href = `mailto:${CONTACT_EMAIL}?subject=${encodeURIComponent(
          `Demo request — ${values.company}`,
        )}&body=${encodeURIComponent(body)}`;
        setStatus({ kind: 'mailto' });
      } else {
        setStatus({ kind: 'error', message: 'Sending is not configured yet. Please try again later.' });
      }
      return;
    }

    try {
      const response = await fetch(CONTACT_ENDPOINT, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(values),
      });
      if (!response.ok) {
        setStatus({
          kind: 'error',
          message:
            response.status === 503
              ? 'We could not send that right now. Please try again later.'
              : 'That did not go through. Please check your details and try again.',
        });
        return;
      }
      form.reset();
      setStatus({ kind: 'ok' });
    } catch {
      setStatus({ kind: 'error', message: 'We could not reach the server. Please try again.' });
    }
  }

  return (
    <section className="alt" id="demo" aria-labelledby="demo-title">
      <div className="wrap">
        <SectionHead
          center
          eyebrow="Talk to us"
          title={<span id="demo-title">See Flutics on your own data</span>}
          lead="Tell us what your teams keep asking IT for. We will walk through a working instance with your use case, not a slide deck."
        />
        <div className="contact-grid">
          <Reveal className="card contact-form-card">
            <form onSubmit={onSubmit} noValidate>
              <div className="field-row">
                <div className="field">
                  <label htmlFor={field('name')}>Name</label>
                  <input
                    id={field('name')}
                    name="name"
                    type="text"
                    autoComplete="name"
                    aria-invalid={Boolean(errors.name) || undefined}
                    aria-describedby={errors.name ? errorId('name') : undefined}
                  />
                  {errors.name && <p className="field-error" id={errorId('name')}>{errors.name}</p>}
                </div>
                <div className="field">
                  <label htmlFor={field('email')}>Work email</label>
                  <input
                    id={field('email')}
                    name="email"
                    type="email"
                    autoComplete="email"
                    aria-invalid={Boolean(errors.email) || undefined}
                    aria-describedby={errors.email ? errorId('email') : undefined}
                  />
                  {errors.email && <p className="field-error" id={errorId('email')}>{errors.email}</p>}
                </div>
              </div>

              <div className="field-row">
                <div className="field">
                  <label htmlFor={field('company')}>Company</label>
                  <input
                    id={field('company')}
                    name="company"
                    type="text"
                    autoComplete="organization"
                    aria-invalid={Boolean(errors.company) || undefined}
                    aria-describedby={errors.company ? errorId('company') : undefined}
                  />
                  {errors.company && <p className="field-error" id={errorId('company')}>{errors.company}</p>}
                </div>
                <div className="field">
                  <label htmlFor={field('team_size')}>People who would use it</label>
                  <select id={field('team_size')} name="team_size" defaultValue={TEAM_SIZES[1]}>
                    {TEAM_SIZES.map((size) => (
                      <option key={size} value={size}>
                        {size}
                      </option>
                    ))}
                  </select>
                </div>
              </div>

              <div className="field">
                <label htmlFor={field('message')}>What do you need built?</label>
                <textarea
                  id={field('message')}
                  name="message"
                  rows={4}
                  aria-invalid={Boolean(errors.message) || undefined}
                  aria-describedby={errors.message ? errorId('message') : undefined}
                />
                {errors.message && <p className="field-error" id={errorId('message')}>{errors.message}</p>}
              </div>

              {/* Honeypot: hidden from people, filled by bots. */}
              <div className="hp" aria-hidden="true">
                <label htmlFor={field('website')}>Website</label>
                <input id={field('website')} name="website" type="text" tabIndex={-1} autoComplete="off" />
              </div>

              <button className="btn primary" type="submit" disabled={status.kind === 'sending'}>
                {status.kind === 'sending' ? 'Sending…' : 'Request a demo'}
                {status.kind !== 'sending' && <Icon name="arrow" size={18} />}
              </button>

              <p className="form-status" role="status" aria-live="polite" data-tone={status.kind === 'error' ? 'error' : undefined}>
                {status.kind === 'ok' && 'Thanks — we will reply within one working day.'}
                {status.kind === 'mailto' &&
                  `Your email app should have opened with the request ready to send. If it did not, write to ${CONTACT_EMAIL}.`}
                {status.kind === 'error' && status.message}
              </p>
            </form>
          </Reveal>

          <Reveal className="card contact-aside">
            <h3>What happens next</h3>
            <ol className="contact-steps">
              <li>A short call to understand the tools your teams keep requesting.</li>
              <li>We stand up an instance with one of your real use cases.</li>
              <li>You get a written plan: what to build first, and what it costs.</li>
            </ol>
            <p className="muted small">
              For self-hosting, the platform runs on your own infrastructure and your data stays in your Postgres.
            </p>
          </Reveal>
        </div>
      </div>
    </section>
  );
}
