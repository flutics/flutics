// Deployment-specific links. Set them at build time (see .env.example).
const env = import.meta.env;
const trim = (v: string | undefined, d: string) => (v && v.trim() ? v.trim().replace(/\/$/, '') : d);

export const SITE_URL = trim(env.VITE_SITE_URL, 'https://meadow.example.com');
export const APP_URL = trim(env.VITE_APP_URL, 'https://app.meadow.example.com');
// Optional: contact links ("Talk to us", footer "Contact") are hidden when unset.
export const CONTACT_URL = trim(env.VITE_CONTACT_URL, '');
export const REPO_URL = trim(env.VITE_REPO_URL, '');
export const SELF_HOST_URL = REPO_URL || '#self-host';
// Host shown in the fake browser frames around product screenshots.
export const FRAME_HOST = 'meadow.app';
