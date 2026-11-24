// Deployment-specific links. Set them at build time (see .env.example).
const env = import.meta.env;
const trim = (v: string | undefined, d: string) => (v && v.trim() ? v.trim().replace(/\/$/, '') : d);

export const SITE_URL = trim(env.VITE_SITE_URL, 'https://flutics.example.com');
export const APP_URL = trim(env.VITE_APP_URL, 'https://app.flutics.example.com');
// Optional: contact links ("Talk to us", footer "Contact") are hidden when unset.
export const CONTACT_URL = trim(env.VITE_CONTACT_URL, '');
// Demo requests. `VITE_CONTACT_ENDPOINT` receives the form as JSON; when it is
// unset the form falls back to a mailto: to `VITE_CONTACT_EMAIL`.
export const CONTACT_ENDPOINT = trim(env.VITE_CONTACT_ENDPOINT, '');
export const CONTACT_EMAIL = trim(env.VITE_CONTACT_EMAIL, '');
export const REPO_URL = trim(env.VITE_REPO_URL, '');
// Waitlist / product updates. Receives {"email":…, "source":"marketing-site"}.
// Empty means no form is rendered at all: the section says signup is not open
// in this deployment, so no address is ever accepted into nothing.
export const WAITLIST_ENDPOINT = trim(env.VITE_WAITLIST_ENDPOINT, '');
// The demo form is on the page, so CTAs point at the section, not a build-time URL.
export const DEMO_URL = CONTACT_URL || '#demo';
export const SELF_HOST_URL = REPO_URL || '#self-host';
// Host shown in the fake browser frames around product screenshots.
export const FRAME_HOST = 'flutics.app';
