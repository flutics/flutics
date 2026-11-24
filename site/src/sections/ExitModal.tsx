import { useEffect, useId, useRef, useState } from 'react';
import { WAITLIST_ENDPOINT } from '../config';
import { alreadySignedUp, markSignedUp } from '../waitlistState';

const DISMISS_KEY = 'flutics-site-exit-dismissed';
const SESSION_KEY = 'flutics-site-exit-shown';
const DISMISS_MS = 30 * 24 * 60 * 60 * 1000;
const FALLBACK_MS = 60_000;
const EMAIL = /^[^@\s]+@[^@\s]+\.[^@\s]+$/;

const read = (key: string) => {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
};

function recentlyDismissed() {
  const raw = Number(read(DISMISS_KEY) ?? 0);
  return Number.isFinite(raw) && Date.now() - raw < DISMISS_MS;
}

// Offers news and the occasional offer to someone who is leaving anyway: a
// single address, no qualifications. The inline section is the intended path;
// this is the second chance, so it opens at most once a session.
//
// Mounted only when a destination exists, so an unconfigured deploy renders
// nothing and cannot collect an address into nothing.
export function ExitModal() {
  const uid = useId();
  const [open, setOpen] = useState(false);
  const [email, setEmail] = useState('');
  const [error, setError] = useState('');
  const [status, setStatus] = useState<'idle' | 'sending' | 'ok' | 'error' | 'unavailable'>('idle');
  const panel = useRef<HTMLDivElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const returnTo = useRef<Element | null>(null);
  const titleId = `${uid}-title`;
  const emailId = `${uid}-email`;
  const errorId = `${uid}-error`;
  // No destination means no modal at all: an address must never be accepted
  // into nothing, and there is nothing to offer.
  const ready = Boolean(WAITLIST_ENDPOINT);

  // Arm on mount: exit intent for mice, plus one timer for people who never
  // move the pointer out. Either fires once, then every listener goes away.
  useEffect(() => {
    if (!ready || alreadySignedUp() || recentlyDismissed()) return;
    try {
      if (sessionStorage.getItem(SESSION_KEY)) return;
    } catch {
      // No session storage: still guard with the dismissal record.
    }
    let armed = true;
    const fire = () => {
      if (!armed) return;
      // Re-check at fire time, not just at mount: the visitor may have signed
      // up in the inline form, or dismissed, after this effect was set up.
      // Asking someone who just subscribed to subscribe again is the failure
      // this guard exists to prevent.
      if (alreadySignedUp() || recentlyDismissed()) {
        armed = false;
        return;
      }
      armed = false;
      try {
        sessionStorage.setItem(SESSION_KEY, '1');
      } catch {
        // Non-fatal.
      }
      setOpen(true);
    };
    const timer = window.setTimeout(fire, FALLBACK_MS);
    const onOut = (event: MouseEvent) => {
      // Leaving through the top edge, not into a child element.
      if (event.relatedTarget === null && event.clientY <= 0) fire();
    };
    const fine = window.matchMedia('(pointer: fine)');
    if (fine.matches) document.addEventListener('mouseout', onOut);
    return () => {
      armed = false;
      window.clearTimeout(timer);
      document.removeEventListener('mouseout', onOut);
    };
  }, [ready]);

  // Focus in on open, restore on close, and keep Tab inside the dialog.
  useEffect(() => {
    if (!open) return;
    returnTo.current = document.activeElement;
    field.current?.focus();

    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        close();
        return;
      }
      if (event.key !== 'Tab') return;
      const items = panel.current?.querySelectorAll<HTMLElement>(
        'a[href], button:not([disabled]), input:not([disabled]), [tabindex]:not([tabindex="-1"])',
      );
      if (!items || items.length === 0) return;
      const first = items[0];
      const last = items[items.length - 1];
      // Focus can end up outside the panel when the focused control unmounts,
      // which is exactly what happens after a successful submit: the button is
      // replaced by the confirmation. Pull focus back in rather than letting
      // Tab walk into the page behind the dialog.
      if (!panel.current?.contains(document.activeElement)) {
        event.preventDefault();
        first.focus();
        return;
      }
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    };
    document.addEventListener('keydown', onKey);
    const overflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.removeEventListener('keydown', onKey);
      document.body.style.overflow = overflow;
      if (returnTo.current instanceof HTMLElement) returnTo.current.focus();
    };
  }, [open]);

  // On success the submit button unmounts, so move focus somewhere real before
  // the browser drops it to <body> and the trap above has to rescue it.
  useEffect(() => {
    if (!open || status !== 'ok') return;
    panel.current?.querySelector<HTMLElement>('button')?.focus();
  }, [open, status]);

  function close() {
    try {
      localStorage.setItem(DISMISS_KEY, String(Date.now()));
    } catch {
      // Non-fatal: the session flag still prevents a repeat.
    }
    setOpen(false);
  }

  async function onSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!EMAIL.test(email.trim())) {
      setError('Enter an email address we can reach you at.');
      field.current?.focus();
      return;
    }
    setError('');
    setStatus('sending');
    try {
      const response = await fetch(WAITLIST_ENDPOINT, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email: email.trim(), source: 'marketing-site' }),
      });
      if (!response.ok) {
        // 503 means the deploy has no provider wired up yet. Saying "that did
        // not go through" would invite a retry that cannot work.
        if (response.status === 503) {
          setStatus('unavailable');
          return;
        }
        setStatus('error');
        return;
      }
      markSignedUp();
      setStatus('ok');
    } catch {
      setStatus('error');
    }
  }

  if (!ready || !open) return null;

  return (
    <div className="exit-backdrop" onMouseDown={(event) => event.target === event.currentTarget && close()}>
      <div
        className="exit-modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        ref={panel}
        data-status={status}
      >
        <button className="exit-close" type="button" onClick={close} aria-label="Close">
          ×
        </button>
        <div className="eyebrow">Flutics news</div>
        <h2 id={titleId}>Before you go — want the news and the odd offer?</h2>
        <p className="lead">
          One short email when something ships, plus early access and launch pricing. No newsletter treadmill.
        </p>
        {status === 'ok' ? (
          <>
            <p className="form-status" role="status">
              You are on the list. We will email when there is something worth sending.
            </p>
            <button className="btn primary" type="button" onClick={close}>
              Close
            </button>
          </>
        ) : (
          <form className="signup-form" onSubmit={onSubmit} noValidate>
            <label className="sr-only" htmlFor={emailId}>
              Work email
            </label>
            <input
              id={emailId}
              ref={field}
              name="email"
              type="email"
              autoComplete="email"
              placeholder="you@company.com"
              value={email}
              onChange={(event) => setEmail(event.target.value)}
              aria-invalid={Boolean(error) || status === 'error' || undefined}
              aria-describedby={error ? errorId : undefined}
            />
            <button className="btn primary" type="submit" disabled={status === 'sending'}>
              {status === 'sending' ? 'Signing up…' : 'Keep me posted'}
            </button>
          </form>
        )}
        {error && (
          <p className="field-error" id={errorId}>
            {error}
          </p>
        )}
        {status === 'error' && (
          <p className="form-status" role="status" data-tone="error">
            That did not go through. Please try again.
          </p>
        )}
        {status === 'unavailable' && (
          <p className="form-status" role="status" data-tone="error">
            Signup is not connected in this deployment yet, so no address was collected.
          </p>
        )}
      </div>
    </div>
  );
}
