// Package pdfdoc renders a small HTML subset to PDF in pure Go. Templates use
// {{field}} placeholders; every substituted value is HTML-escaped, so data can
// never add markup, and the renderer only draws text it understands.
package pdfdoc

import (
	"errors"
	"html"
	"regexp"
	"strings"
)

// Limits protect the server from oversized templates, data and output.
const (
	MaxTemplateBytes = 256 << 10
	MaxRows          = 2000
	MaxPages         = 100
	MaxPDFBytes      = 10 << 20
)

var (
	ErrTooLarge = errors.New("document exceeds size limits")
	placeholder = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.:-]+)\s*\}\}`)
	eachRow     = regexp.MustCompile(`(?is)<tr\b[^>]*\bdata-each\b[^>]*>.*?</tr>`)
)

// Fill substitutes placeholders. Rows repeat every <tr data-each> row; all
// other placeholders read scalars (and, when absent there, the first row).
// A field that does not exist renders as empty text, never as the placeholder.
func Fill(tmpl string, scalars map[string]string, rows []map[string]string) (string, error) {
	if len(tmpl) > MaxTemplateBytes || len(rows) > MaxRows {
		return "", ErrTooLarge
	}
	var first map[string]string
	if len(rows) > 0 {
		first = rows[0]
	}
	sub := func(s string, row map[string]string) string {
		return placeholder.ReplaceAllStringFunc(s, func(m string) string {
			k := placeholder.FindStringSubmatch(m)[1]
			v, ok := row[k]
			if !ok {
				v = scalars[k]
			}
			return html.EscapeString(v)
		})
	}
	var b strings.Builder
	last := 0
	for _, loc := range eachRow.FindAllStringIndex(tmpl, -1) {
		b.WriteString(sub(tmpl[last:loc[0]], first))
		for _, r := range rows {
			b.WriteString(sub(tmpl[loc[0]:loc[1]], r))
			if b.Len() > MaxTemplateBytes*8 {
				return "", ErrTooLarge
			}
		}
		last = loc[1]
	}
	b.WriteString(sub(tmpl[last:], first))
	return b.String(), nil
}
