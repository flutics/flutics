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

Core entry points: `Service.SetDocument` and `Service.RenderDocument`. HTTP, MCP,
CLI and the SDK `DownloadPdf` button are tracked in the roadmap.
