// Deployment-specific links. Set them at build time (see .env.example).
const env = import.meta.env;
const trim = (v: string | undefined, d: string) => (v && v.trim() ? v.trim().replace(/\/$/, '') : d);

export const SITE_URL = trim(env.VITE_SITE_URL, 'https://meadow.allanbr.net');
export const APP_URL = trim(env.VITE_APP_URL, 'https://app.allanbr.net');
export const CONTACT_URL = trim(env.VITE_CONTACT_URL, 'mailto:hello@allanbr.net');
export const REPO_URL = trim(env.VITE_REPO_URL, '');
export const SELF_HOST_URL = REPO_URL || '#self-host';
