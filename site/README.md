# Meadow marketing site

The public landing page for Meadow, a static Vite + React build with no runtime
dependencies beyond React. It lives next to the product (`../web`) but deploys
on its own, for example to `meadow.example.com`, while the product runs at
`app.meadow.example.com`.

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
| `VITE_SITE_URL` | `https://meadow.example.com` | canonical and Open Graph URLs |
| `VITE_APP_URL` | `https://app.meadow.example.com` | "Open Meadow", "Sign in", MCP and CLI examples |
| `VITE_CONTACT_URL` | empty | "Talk to us" and footer "Contact" (a `mailto:` or form URL); empty hides both |
| `VITE_REPO_URL` | empty | footer "Source" link and the self-host buttons; empty points them at the self-host FAQ |

```bash
VITE_SITE_URL=https://meadow.example.com VITE_APP_URL=https://apps.example.com npm run build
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

- Product screenshots: the gallery and hero images in `public/screens/`
  (`01`-`10`), cropped from `../docs/screenshots/` (seeded demo data). Each of
  those is a 2224x1390 export of an **800x500 region** of the 1600x1000 capture.
  The gallery stage is 1112 CSS px wide (`--max` 1160 minus 24px padding each
  side), so 2224 is exactly 2x for a DPR-2 display. Showing an 800px-wide region
  at that width puts the UI at about 1.4x instead of the old 0.65x squeeze that
  turned 13px interface text into about 8px. The zoom is an upscale: the captures
  are 1600px wide, so genuinely crisp samples need 2x captures, not a larger
  export. `16-telemetry-payload.webp` is still 1040x650 and is not shown in the
  gallery. Refresh them when the UI changes.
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

- Theme follows the OS on first visit; the toggle stores `meadow-site-theme` in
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
  to `meadow-site`. Without the secrets the workflow builds and skips the deploy.

To deploy by hand: `npx wrangler pages deploy dist --project-name meadow-site`.
