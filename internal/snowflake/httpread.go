package snowflake

import (
	"errors"
	"io"
)

const (
	// DefaultMaxResponseBytes is the default cap on Snowflake/OAuth HTTP bodies.
	DefaultMaxResponseBytes = 8 << 20
	// ResponseReadSlack allows reading slightly past MaxBytes to detect overflow.
	ResponseReadSlack = 64 << 10
	// StreamDiscardMaxBytes is extra read budget after truncation to skip the rest
	// of data and read trailing JSON keys (discard-only, not buffered).
	StreamDiscardMaxBytes = 256 << 20
)

var (
	ErrResponseTooLarge = errors.New("snowflake response too large")
	ErrResponseDecode   = errors.New("snowflake response decode failed")
)

// phasedLimitReader enforces a strict collect-phase byte cap, then allows a larger
// discard-only budget once EnableDiscard is called (after result truncation).
type phasedLimitReader struct {
	r            io.Reader
	n            int64
	collectLimit int64
	discardExtra int64
	discard      bool
}

func newPhasedLimitReader(r io.Reader, collectLimit, discardExtra int64) *phasedLimitReader {
	return &phasedLimitReader{r: r, collectLimit: collectLimit, discardExtra: discardExtra}
}

func (p *phasedLimitReader) EnableDiscard() { p.discard = true }

func (p *phasedLimitReader) max() int64 {
	if p.discard {
		return p.collectLimit + p.discardExtra
	}
	return p.collectLimit
}

func (p *phasedLimitReader) Read(buf []byte) (int, error) {
	remain := p.max() - p.n
	if remain <= 0 {
		return 0, io.EOF
	}
	if int64(len(buf)) > remain {
		buf = buf[:remain]
	}
	n, err := p.r.Read(buf)
	p.n += int64(n)
	return n, err
}

// AtCollectLimit reports whether the collect-phase byte cap was reached.
func (p *phasedLimitReader) AtCollectLimit() bool {
	if p == nil {
		return false
	}
	return !p.discard && p.n >= p.collectLimit
}

// ReadResponseBody reads up to max+slack bytes from r.
func ReadResponseBody(r io.Reader, max int) ([]byte, error) {
	if max <= 0 {
		max = DefaultMaxResponseBytes
	}
	lim := int64(max) + ResponseReadSlack
	b, err := io.ReadAll(io.LimitReader(r, lim))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) >= lim {
		return nil, ErrResponseTooLarge
	}
	return b, nil
}

func truncateMsg(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
