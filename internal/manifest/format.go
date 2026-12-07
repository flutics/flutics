package manifest

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

// SemFormat says how a measure or metric value is shown. Values stay raw in
// every result; only renderers (the SDK, query_metrics) apply it.
//
//	currency: the value is in minor units (cents); minor is the number of
//	          minor-unit digits (default 2), currency an ISO 4217 code.
//	percent:  the value is a fraction (0.25 shows as 25%).
//	number:   a plain number.
//
// decimals (percent, number) fixes the digits shown; unset shows up to 1
// (percent) or 2 (number) and trims zeros.
type SemFormat struct {
	Type     string `json:"type" yaml:"type"`
	Currency string `json:"currency,omitempty" yaml:"currency"`
	Minor    *int   `json:"minor,omitempty" yaml:"minor"`
	Decimals *int   `json:"decimals,omitempty" yaml:"decimals"`
}

var currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)

func validateFormat(r *Result, path string, f *SemFormat) {
	if f == nil {
		return
	}
	inRange := func(v *int, max int) bool { return v == nil || (*v >= 0 && *v <= max) }
	switch f.Type {
	case "currency":
		if !currencyRe.MatchString(f.Currency) {
			r.err(path+".currency", "must be an ISO 4217 code such as BRL")
		}
		if !inRange(f.Minor, 4) {
			r.err(path+".minor", "must be 0 to 4")
		}
		if f.Decimals != nil {
			r.err(path+".decimals", "does not apply to currency (use minor)")
		}
	case "percent", "number":
		if f.Currency != "" || f.Minor != nil {
			r.err(path, "currency and minor apply to type currency only")
		}
		if !inRange(f.Decimals, 6) {
			r.err(path+".decimals", "must be 0 to 6")
		}
	default:
		r.err(path+".type", "must be currency, percent or number")
	}
}

// MetricFormat is the metric's own format, else that of its measure.
func (s *Semantic) MetricFormat(name string) *SemFormat {
	mt := s.metric(name)
	if mt == nil {
		return nil
	}
	if mt.Format != nil || mt.Type != "simple" {
		return mt.Format
	}
	for _, md := range s.Models {
		for _, ms := range md.Measures {
			if ms.Name == mt.Measure {
				return ms.Format
			}
		}
	}
	return nil
}

// Format renders v (a number or numeric string) for people. Currency is
// "BRL 1,234.56": the ISO code, not a symbol, so it needs no locale tables.
func (f *SemFormat) Format(v any) string {
	if v == nil {
		return "–"
	}
	x, ok := new(big.Rat).SetString(fmt.Sprint(v))
	if !ok {
		return fmt.Sprint(v)
	}
	if f == nil {
		return group(x, 2, false)
	}
	switch f.Type {
	case "currency":
		minor := 2
		if f.Minor != nil {
			minor = *f.Minor
		}
		x.Quo(x, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(minor)), nil)))
		s := group(x, minor, true)
		if strings.HasPrefix(s, "-") {
			return "-" + f.Currency + " " + s[1:]
		}
		return f.Currency + " " + s
	case "percent":
		x.Mul(x, big.NewRat(100, 1))
		if f.Decimals != nil {
			return group(x, *f.Decimals, true) + "%"
		}
		return group(x, 1, false) + "%"
	}
	if f.Decimals != nil {
		return group(x, *f.Decimals, true)
	}
	return group(x, 2, false)
}

// group rounds x to digits decimals (half away from zero), adds thousands
// separators and, unless fixed, trims trailing zeros.
func group(x *big.Rat, digits int, fixed bool) string {
	s := x.FloatString(digits)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := b.String()
	if !fixed {
		frac = strings.TrimRight(frac, "0")
	}
	if frac != "" {
		out += "." + frac
	}
	if neg && strings.Trim(out, "0.,") != "" {
		out = "-" + out
	}
	return out
}
