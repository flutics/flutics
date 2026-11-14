// Pages Function: POST /api/waitlist — the destination the site's two signup
// forms post {"email","source"} to. It forwards the address to the provider in
// WAITLIST_PROVIDER_URL; without one it answers 503 rather than pretending.
type Env = {
  WAITLIST_PROVIDER_URL?: string;
  WAITLIST_PROVIDER_TOKEN?: string;
};
type Context<E> = { request: Request; env: E };
type PagesFunction<E> = (context: Context<E>) => Promise<Response>;

const EMAIL = /^[^@\s]+@[^@\s]+\.[^@\s]+$/;
const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

export const onRequest: PagesFunction<Env> = async ({ request, env }) => {
  if (request.method !== 'POST') {
    const response = json(405, { error: 'Method not allowed' });
    response.headers.set('Allow', 'POST');
    return response;
  }

  let body: Record<string, unknown>;
  try {
    body = (await request.json()) as Record<string, unknown>;
  } catch {
    return json(400, { error: 'Expected a JSON body' });
  }
  // `request.json()` also parses the literal `null`, and a JSON scalar is
  // valid JSON too. Reading a field off either would throw a 500.
  if (body === null || typeof body !== 'object') {
    return json(400, { error: 'Expected a JSON object' });
  }

  // Honeypot: a person never fills this. A bot gets a plain success and no
  // forward, so it cannot tell the field is a trap.
  if (typeof body.website === 'string' && body.website.trim() !== '') return new Response(null, { status: 204 });

  const email = typeof body.email === 'string' ? body.email.trim() : '';
  if (!EMAIL.test(email)) return json(400, { error: 'A valid email address is required' });

  const url = env.WAITLIST_PROVIDER_URL?.trim();
  if (!url) return json(503, { error: 'Waitlist signup is not configured' });

  // A bearer token in cleartext is a leaked token. Refuse rather than forward:
  // the provider URL is configuration, so a typo must fail loudly here, not
  // silently ship the key over the wire.
  if (env.WAITLIST_PROVIDER_TOKEN && !url.startsWith('https://')) {
    return json(500, { error: 'Waitlist is misconfigured' });
  }

  const source = typeof body.source === 'string' && body.source ? body.source : 'marketing-site';
  const headers: Record<string, string> = { 'Content-Type': 'application/json' };
  if (env.WAITLIST_PROVIDER_TOKEN) headers.Authorization = `Bearer ${env.WAITLIST_PROVIDER_TOKEN}`;

  try {
    const upstream = await fetch(url, { method: 'POST', headers, body: JSON.stringify({ email, source }) });
    if (!upstream.ok) return json(502, { error: 'The waitlist provider rejected the signup' });
  } catch {
    return json(502, { error: 'The waitlist provider could not be reached' });
  }

  return new Response(null, { status: 204 });
};
