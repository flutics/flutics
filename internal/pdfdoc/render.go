package pdfdoc

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/color"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// Options carries org branding. Logo is drawn where the template has <img data-logo>.
type Options struct {
	Logo   image.Image
	Accent string // #rgb or #rrggbb; invalid values fall back to dark gray
}

const (
	pageW, pageH, margin = 595.0, 842.0, 48.0
	bodySize             = 10.5
	maxDepth             = 64
	maxCells             = 12
)

var hexRe = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

type renderer struct {
	pages   [][]byte
	cur     bytes.Buffer
	y       float64
	accent  [3]float64
	logo    image.Image
	logoRef bool
}

// Render lays out filled HTML (see Fill) and returns a PDF.
func Render(filled string, opt Options) ([]byte, error) {
	if len(filled) > MaxTemplateBytes*8 {
		return nil, ErrTooLarge
	}
	doc, err := html.Parse(strings.NewReader(filled))
	if err != nil {
		// Parsing a string fails only on the parser's own nesting limit.
		return nil, ErrTooLarge
	}
	r := &renderer{y: pageH - margin, logo: opt.Logo, accent: [3]float64{.1, .1, .1}}
	if hexRe.MatchString(opt.Accent) {
		r.accent = parseHex(opt.Accent)
	}
	if tooDeep(doc) {
		return nil, ErrTooLarge
	}
	var fail error
	if body := find(doc, "body"); body != nil {
		fail = r.block(body)
	}
	if fail != nil {
		return nil, fail
	}
	r.endPage()
	return r.write()
}

// tooDeep walks iteratively so hostile nesting cannot overflow the recursive layout.
func tooDeep(root *html.Node) bool {
	type item struct {
		n *html.Node
		d int
	}
	stack := []item{{root, 0}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if it.d > maxDepth {
			return true
		}
		for c := it.n.FirstChild; c != nil; c = c.NextSibling {
			stack = append(stack, item{c, it.d + 1})
		}
	}
	return false
}

func parseHex(h string) [3]float64 {
	h = h[1:]
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	var v [3]float64
	for i := range v {
		var n int
		fmt.Sscanf(h[i*2:i*2+2], "%x", &n)
		v[i] = float64(n) / 255
	}
	return v
}

func find(n *html.Node, tag string) *html.Node {
	if n.Type == html.ElementNode && n.Data == tag {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := find(c, tag); f != nil {
			return f
		}
	}
	return nil
}

type word struct {
	s    string
	bold bool
}

// block walks children; inline content accumulates into one paragraph that is
// flushed at each block boundary.
func (r *renderer) block(n *html.Node) error {
	var words []word
	flush := func(size float64, bold bool, accent bool, align string) error {
		err := r.paragraph(words, size, bold, accent, align)
		words = nil
		return err
	}
	var walk func(n *html.Node, bold bool) error
	walk = func(n *html.Node, bold bool) error {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.TextNode {
				for _, w := range strings.Fields(c.Data) {
					words = append(words, word{w, bold})
				}
				continue
			}
			if c.Type != html.ElementNode {
				continue
			}
			switch c.Data {
			case "script", "style", "head":
			case "br":
				if err := flush(bodySize, false, false, ""); err != nil {
					return err
				}
			case "b", "strong":
				if err := walk(c, true); err != nil {
					return err
				}
			case "h1", "h2", "h3":
				if err := flush(bodySize, false, false, ""); err != nil {
					return err
				}
				size := map[string]float64{"h1": 20, "h2": 15, "h3": 12}[c.Data]
				for _, w := range strings.Fields(text(c)) {
					words = append(words, word{w, true})
				}
				r.y -= size * .4
				if err := flush(size, true, c.Data != "h3", ""); err != nil {
					return err
				}
			case "p", "div", "section", "header", "footer", "li", "ul", "ol", "body":
				if err := flush(bodySize, false, false, ""); err != nil {
					return err
				}
				if err := r.block(c); err != nil {
					return err
				}
				r.y -= 4
			case "hr":
				if err := flush(bodySize, false, false, ""); err != nil {
					return err
				}
				r.rule(.8)
			case "img":
				if !hasAttr(c, "data-logo") {
					continue
				}
				if err := flush(bodySize, false, false, ""); err != nil {
					return err
				}
				if err := r.drawLogo(); err != nil {
					return err
				}
			case "table":
				if err := flush(bodySize, false, false, ""); err != nil {
					return err
				}
				if err := r.table(c); err != nil {
					return err
				}
			default:
				if err := walk(c, bold); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(n, false); err != nil {
		return err
	}
	return flush(bodySize, false, false, attr(n, "align"))
}

func text(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && (c.Data == "script" || c.Data == "style") {
			continue
		}
		b.WriteString(text(c))
		b.WriteByte(' ')
	}
	return b.String()
}

func attr(n *html.Node, k string) string {
	for _, a := range n.Attr {
		if a.Key == k {
			return strings.ToLower(a.Val)
		}
	}
	return ""
}

func hasAttr(n *html.Node, k string) bool {
	for _, a := range n.Attr {
		if a.Key == k {
			return true
		}
	}
	return false
}

func strW(b []byte, size float64, bold bool) float64 {
	w := 0
	for _, c := range b {
		w += width(c, bold)
	}
	return float64(w) * size / 1000
}

// wrap breaks words into lines no wider than max; an over-long word is split.
func wrap(words []word, size, max float64) [][]word {
	var lines [][]word
	var cur []word
	curW := 0.0
	for _, w := range words {
		b := toWinAnsi(w.s)
		for strW(b, size, w.bold) > max && len(b) > 1 {
			n := 1
			for n < len(b) && strW(b[:n+1], size, w.bold) <= max {
				n++
			}
			if len(cur) > 0 {
				lines, cur, curW = append(lines, cur), nil, 0
			}
			lines = append(lines, []word{{string(b[:n]), w.bold}})
			b = b[n:]
		}
		w.s = string(b)
		ww := strW(b, size, w.bold)
		sp := size * .278
		if len(cur) > 0 && curW+sp+ww > max {
			lines, cur, curW = append(lines, cur), nil, 0
		}
		if len(cur) > 0 {
			curW += sp
		}
		cur = append(cur, w)
		curW += ww
	}
	if len(cur) > 0 {
		lines = append(lines, cur)
	}
	return lines
}

func (r *renderer) paragraph(words []word, size float64, bold, accent bool, align string) error {
	if len(words) == 0 {
		return nil
	}
	for _, ln := range wrap(words, size, pageW-2*margin) {
		if err := r.line(ln, margin, pageW-2*margin, size, bold, accent, align); err != nil {
			return err
		}
		r.y -= size * 1.35
	}
	return nil
}

// line draws one wrapped line, starting a new page when it does not fit.
func (r *renderer) line(ln []word, x, w, size float64, bold, accent bool, align string) error {
	if r.y-size < margin {
		if err := r.newPage(); err != nil {
			return err
		}
	}
	r.text(ln, x, r.y-size, w, size, bold, accent, align)
	return nil
}

func (r *renderer) text(ln []word, x, y, w, size float64, bold, accent bool, align string) {
	tw := 0.0
	for i, wd := range ln {
		tw += strW([]byte(wd.s), size, bold || wd.bold)
		if i > 0 {
			tw += size * .278
		}
	}
	if align == "right" {
		x += w - tw
	} else if align == "center" {
		x += (w - tw) / 2
	}
	c := [3]float64{.1, .1, .1}
	if accent {
		c = r.accent
	}
	fmt.Fprintf(&r.cur, "BT %.3f %.3f %.3f rg %.2f %.2f Td ", c[0], c[1], c[2], x, y)
	for i, wd := range ln {
		f := "F1"
		if bold || wd.bold {
			f = "F2"
		}
		s := wd.s
		if i > 0 {
			s = " " + s
		}
		fmt.Fprintf(&r.cur, "/%s %.1f Tf (%s) Tj ", f, size, pdfEscape([]byte(s)))
	}
	r.cur.WriteString("ET\n")
}

func pdfEscape(b []byte) string {
	var o bytes.Buffer
	for _, c := range b {
		switch c {
		case '\\', '(', ')':
			o.WriteByte('\\')
			o.WriteByte(c)
		default:
			o.WriteByte(c)
		}
	}
	return o.String()
}

func (r *renderer) rule(gray float64) {
	fmt.Fprintf(&r.cur, "%.2f G 0.5 w %.1f %.1f m %.1f %.1f l S\n", gray, margin, r.y-2, pageW-margin, r.y-2)
	r.y -= 8
}

func (r *renderer) endPage() {
	r.pages = append(r.pages, append([]byte(nil), r.cur.Bytes()...))
	r.cur.Reset()
}

func (r *renderer) newPage() error {
	if len(r.pages)+1 >= MaxPages {
		return ErrTooLarge
	}
	r.endPage()
	r.y = pageH - margin
	return nil
}

// table lays out rows with equal columns; each cell is plain wrapped text.
func (r *renderer) table(t *html.Node) error {
	var rows [][]*html.Node
	var collect func(n *html.Node)
	collect = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			if c.Data == "tr" {
				var cells []*html.Node
				for d := c.FirstChild; d != nil; d = d.NextSibling {
					if d.Type == html.ElementNode && (d.Data == "td" || d.Data == "th") {
						cells = append(cells, d)
					}
				}
				rows = append(rows, cells)
			} else {
				collect(c)
			}
		}
	}
	collect(t)
	const pad, size = 4.0, 9.5
	for _, cells := range rows {
		if len(cells) == 0 {
			continue
		}
		if len(cells) > maxCells {
			return ErrTooLarge
		}
		cw := (pageW - 2*margin) / float64(len(cells))
		wrapped := make([][][]word, len(cells))
		maxLines := 1
		for i, c := range cells {
			var ws []word
			for _, f := range strings.Fields(text(c)) {
				ws = append(ws, word{f, c.Data == "th"})
			}
			wrapped[i] = wrap(ws, size, cw-2*pad)
			if len(wrapped[i]) > maxLines {
				maxLines = len(wrapped[i])
			}
		}
		h := float64(maxLines)*size*1.3 + 2*pad
		if r.y-h < margin {
			if err := r.newPage(); err != nil {
				return err
			}
		}
		for i, c := range cells {
			x := margin + float64(i)*cw
			if c.Data == "th" {
				fmt.Fprintf(&r.cur, "%.3f %.3f %.3f rg %.1f %.1f %.1f %.1f re f\n", .94, .94, .94, x, r.y-h, cw, h)
			}
			for j, ln := range wrapped[i] {
				r.text(ln, x+pad, r.y-pad-size*1.3*float64(j)-size, cw-2*pad, size, false, c.Data == "th", attr(c, "align"))
			}
		}
		fmt.Fprintf(&r.cur, "0.8 G 0.5 w %.1f %.1f m %.1f %.1f l S\n", margin, r.y-h, pageW-margin, r.y-h)
		r.y -= h
	}
	r.y -= 6
	return nil
}

func (r *renderer) drawLogo() error {
	if r.logo == nil {
		return nil
	}
	b := r.logo.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 || b.Dx()*b.Dy() > 4<<20 { // cap decode cost and PDF size
		return nil
	}
	w, h := 150.0, 150.0*float64(b.Dy())/float64(b.Dx())
	if h > 60 {
		h, w = 60, 60*float64(b.Dx())/float64(b.Dy())
	}
	if r.y-h < margin {
		if err := r.newPage(); err != nil {
			return err
		}
	}
	fmt.Fprintf(&r.cur, "q %.1f 0 0 %.1f %.1f %.1f cm /Im1 Do Q\n", w, h, margin, r.y-h)
	r.logoRef = true
	r.y -= h + 8
	return nil
}

func (r *renderer) write() ([]byte, error) {
	var out bytes.Buffer
	var offs []int
	obj := func(body string) {
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offs), body)
	}
	out.WriteString("%PDF-1.4\n")
	n := len(r.pages)
	// 1 catalog, 2 pages, 3-4 fonts, 5 image, then page/content pairs.
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	kids := make([]string, n)
	for i := range kids {
		kids[i] = fmt.Sprintf("%d 0 R", 6+2*i)
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	if r.logoRef {
		img := rgbFlate(r.logo)
		b := r.logo.Bounds()
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>\nstream\n", b.Dx(), b.Dy(), len(img))
		out.Write(img)
		out.WriteString("\nendstream\nendobj\n")
	} else {
		obj("null")
	}
	for i, c := range r.pages {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.0f %.0f] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> /XObject << /Im1 5 0 R >> >> /Contents %d 0 R >>", pageW, pageH, 7+2*i))
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", 7+2*i, len(c), c)
		if out.Len() > MaxPDFBytes {
			return nil, ErrTooLarge
		}
	}
	x := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, x)
	if out.Len() > MaxPDFBytes {
		return nil, ErrTooLarge
	}
	return out.Bytes(), nil
}

// rgbFlate flattens alpha onto white and returns zlib-compressed RGB bytes.
func rgbFlate(img image.Image) []byte {
	b := img.Bounds()
	raw := make([]byte, 0, b.Dx()*b.Dy()*3)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			a := int(c.A)
			for _, v := range []uint8{c.R, c.G, c.B} {
				raw = append(raw, uint8((int(v)*a+255*(255-a))/255))
			}
		}
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(raw)
	w.Close()
	return z.Bytes()
}
