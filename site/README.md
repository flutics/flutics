# Flutics marketing site

The public landing page for Flutics, a static Vite + React build with no runtime
dependencies beyond React. It lives next to the product (`../web`) but deploys
on its own, for example to `flutics.example.com`, while the product runs at
`app.flutics.example.com`.

```bash
npm ci
npm run dev        # http://localhost:5180
npm run build      # → dist/ (static files, deploy anywhere)
npm run preview    # serve dist/ on http://localhost:5181
```

## Configuration

Links that depend on the deployment are read at build time from `VITE_*`
variables (`.env.production` holds the defaults; `.env.example` documents them):

| Variable | Default | Used for |
|---|---|---|
| `VITE_SITE_URL` | `https://flutics.example.com` | canonical and Open Graph URLs |
| `VITE_APP_URL` | `https://app.flutics.example.com` | MCP and CLI examples only; never a call to action, because every instance has its own hostname |
| `VITE_CONTACT_URL` | empty | optional external contact destination; when set, "Book a demo" and "Talk to us" point here instead of the on-page form |
| `VITE_CONTACT_ENDPOINT` | empty | URL that receives the demo request as JSON |
| `VITE_CONTACT_EMAIL` | empty | address the form falls back to (`mailto:`) when no endpoint is set |
| `VITE_REPO_URL` | empty | footer "Source" link and the self-host buttons; empty points them at the self-host FAQ |
| `VITE_WAITLIST_ENDPOINT` | empty | URL that receives a waitlist signup as `{"email":…,"source":"marketing-site"}` |
| `WAITLIST_PROVIDER_URL` | unset | Pages Function only (not built into the JS): provider that receives the signup as JSON |
| `WAITLIST_PROVIDER_TOKEN` | unset | optional bearer token sent to the provider |

The demo request form is always present. With neither `VITE_CONTACT_ENDPOINT`
nor `VITE_CONTACT_EMAIL` set it says sending is not configured rather than
pretending the request was delivered.

The waitlist band above the demo form asks for one address and nothing else:
it is for people who are not ready for a call. With `VITE_WAITLIST_ENDPOINT`
unset it renders its "not connected yet" state and sends nothing, so a
half-configured deploy never swallows an address. The same rule governs the
exit-intent modal (below): no endpoint, no modal.

### Waitlist function (`functions/api/waitlist.ts`)

`POST /api/waitlist` is the destination both signup forms post to. It has no
dependencies and runs as a Cloudflare Pages Function (a `site/functions/`
directory is picked up by the build automatically).

- `POST` only; other methods get `405` with `Allow: POST`.
- Invalid email: `400`. A non-empty `website` honeypot field: `204` and nothing
  is forwarded.
- Forwards `{email, source}` to `WAITLIST_PROVIDER_URL`; with
  `WAITLIST_PROVIDER_TOKEN` set it adds `Authorization: Bearer <token>`.
- Provider not configured: `503` `{error}`. Provider failure: `502`. Success:
  `204`. It never reports success for an address it did not forward.

Set `WAITLIST_PROVIDER_URL` (and optionally `WAITLIST_PROVIDER_TOKEN`) in the
Cloudflare Pages project under Settings → Environment variables. These are
runtime secrets for the function, not `VITE_*` build variables. Until the URL
is set the deployed `/api/waitlist` answers `503`, so pointing
`VITE_WAITLIST_ENDPOINT` at it accepts nothing.

Tests run the handler directly with a stubbed `fetch`:

```bash
node --test --experimental-strip-types functions/api/waitlist.test.ts
```

### Exit-intent modal

`src/sections/ExitModal.tsx` offers news and the odd offer to a visitor who
moves the pointer out through the top edge, with a one-time 60s fallback. It
opens at most once per session, and never when the visitor has already signed
up (the inline form records that) or dismissed it in the last 30 days. With
`VITE_WAITLIST_ENDPOINT` unset it renders nothing.

```bash
VITE_SITE_URL=https://flutics.example.com VITE_APP_URL=https://apps.example.com npm run build
```

## Editing content

| What | Where |
|---|---|
| Pricing plans and prices | `src/data/pricing.ts` (one file; `placeholder: true` shows the "indicative prices" note) |
| Comparison table | `src/data/comparison.ts` (update `asOf` with every change; factual, sourced claims only) |
| FAQ | `src/data/faq.ts` |
| Sections | `src/sections/*.tsx`, in page order in `src/App.tsx` |
| Styles, light and dark tokens | `src/styles.css` (`:root` and `[data-theme='dark']`) |

Productivity numbers on the page are labelled as design targets, not measured
results. Do not add statistics, testimonials or customer logos without a source
and permission.

## Images

- **No product screenshots.** The hero and the gallery render a live demo
  instead (`src/demo/`). It is real DOM driven by the rows in
  `src/demo/data.ts`: switching the signed-in person narrows the table the way
  row-level security does, advancing a deal recalculates the Revenue Report, and
  "View manifest" shows the YAML behind the current app. Nothing is fetched, so
  it works on a static host and costs no image bytes. Change the demo by editing
  `data.ts`, not by re-capturing pictures.
- Photos: `public/images/*.webp`, downloaded from Unsplash and served from this
  site (never hotlinked). Sources and photographer credits: [`CREDITS.md`](CREDITS.md).
  Add new photos the same way and record them there.

Refresh the public-page screenshots (hero, product section and the full page)
after a design change:

```bash
cd ../web && npm run test:site
```

It builds this site, serves `dist/` with `vite preview` on `:5181`, and writes
`../docs/screenshots/23-public-site.png`, `24-public-site-product.png` and
`25-public-site-hero.png`.

## Behaviour

- Theme follows the OS on first visit; the toggle stores `flutics-site-theme` in
  localStorage. An inline script in `index.html` sets it before paint.
- Entrance animations use IntersectionObserver and CSS transitions. With
  `prefers-reduced-motion: reduce`, all content is visible immediately and the
  "How it works" walkthrough does not auto-advance.
- No analytics, cookies or third-party requests.

## Deploying

`dist/` is plain static files. Any static host works (Cloudflare Pages, S3 +
CloudFront, Netlify, nginx). Build command `npm run build`, output directory
`dist`. Long-cache `dist/assets/*` (hashed names); keep `index.html` short-cached.

Production is Cloudflare Pages, driven by
[`.github/workflows/site.yml`](../.github/workflows/site.yml):

- `main` deploys to the project's production branch.
- A pull request that touches `site/` deploys to a `pr-<number>` branch and the
  preview URL is commented on the PR.
- Set `CLOUDFLARE_API_TOKEN` (Pages: Edit) and `CLOUDFLARE_ACCOUNT_ID` as
  repository secrets. `CLOUDFLARE_PAGES_PROJECT` (repository variable) defaults
  to `flutics-site`. Without the secrets the workflow builds and skips the deploy.

To deploy by hand: `npx wrangler pages deploy dist --project-name flutics-site`.
