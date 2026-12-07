# PDF documents

Apps can render branded PDFs (quotes, invoices, receipts, orders) server-side
instead of shipping their own PDF code. A document is an HTML template bound to
a declared query.

- **Template**: a restricted HTML subset: `h1`-`h3`, `p`, `div`, `b`/`strong`,
  `br`, `hr`, `table`/`tr`/`th`/`td` (max 12 columns), `<img data-logo>`, and
  `align="right|center"` on cells and blocks. Everything else is ignored.
- **Placeholders**: `{{column}}` reads the first row of the query; a
  `<tr data-each>` row repeats once per row. `{{brand.name}}` and
  `{{brand.color}}` come from instance and workspace branding; the instance
  logo is drawn where `<img data-logo>` appears. Missing fields render empty.
- **Escaping**: every value is HTML-escaped before layout, so data is always
  literal text and cannot add markup or expand other placeholders.
- **RLS**: the query runs as the caller under the app's restricted role, so the
  PDF contains only rows that user may see. A truncated result is refused.
- **Output**: staged as a signed, 10-minute download (same store, quotas and MIME
  checks as SDK file deliveries).
- **Caps**: template 256 KiB, 2000 rows, 100 pages, 10 MiB PDF; nesting depth 64.

## API

All routes are workspace scoped (`/api/v1/w/{ws}/apps/{slug}/documents...`).

| Route | Who | Does |
| --- | --- | --- |
| `PUT /documents/{id}` body `{template, query, filename?}` | `apps:update` and the app's creator or a workspace admin | declare or replace a document; `query` must be declared in the manifest; audited as `app.document.set` |
| `GET /documents` | `apps:read` | list `{id, query, filename, updated_at}` (no templates) |
| `POST /documents/{id}/render` body `{args}` | same access as running a query (users, app tokens, external users) | runs the query as the caller and returns `{url, expires_at, filename}`; 30 renders per minute per user and app |

Each render stages a 10-minute file, and the delivery store allows 20 unexpired
files per user (anonymous visitors of a public app share one pool), so a burst
of renders can hit `429 too many pending file deliveries`.

`args` go to the document's query, so a per-record document is a query with an
`id` parameter. Unknown documents return 404; a truncated result returns 422.

## MCP

- `set_document` (`app`, `id`, `template`, `query`, `filename?`): same rules as `PUT`.
- `render_document` (`app`, `id`, `args?`): returns the signed `url` and `filename`.

## SDK

```jsx
import { DownloadPdf, renderDocument } from '@flutics/sdk';
<DownloadPdf document="quote" record={deal.id} />   // query arg id = record
<DownloadPdf document="report" args={{ month: '2026-01' }}>Monthly PDF</DownloadPdf>
```

`DownloadPdf` is a button like `ExportButton`: it renders the document as the
signed-in user and saves it through the shell; errors show as a toast. Extra
props go to the antd `Button`. `renderDocument(id, args)` returns the same
`{url, expires_at, filename}` as the API.

CLI support is tracked in the roadmap.
