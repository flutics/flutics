package core

import (
	"sort"
	"strconv"
	"strings"
)

const (
	LocaleEnglish          = "en"
	LocalePortugueseBrazil = "pt-BR"
)

// ResolveLocale picks an explicit supported preference first, then the
// Accept-Language header, then English.
func ResolveLocale(pref, acceptLanguage string) string {
	if pref == LocaleEnglish || pref == LocalePortugueseBrazil {
		return pref
	}
	return LocaleFromAcceptLanguage(acceptLanguage)
}

// LocaleFromAcceptLanguage picks the highest-weighted supported tag in the
// header (q=0 excludes a tag).
func LocaleFromAcceptLanguage(header string) string {
	type candidate struct {
		tag string
		q   float64
		i   int
	}
	var list []candidate
	for i, part := range strings.Split(header, ",") {
		bits := strings.Split(part, ";")
		tag := strings.ToLower(strings.TrimSpace(bits[0]))
		q := 1.0
		for _, p := range bits[1:] {
			p = strings.TrimSpace(p)
			if strings.HasPrefix(p, "q=") {
				if v, err := strconv.ParseFloat(strings.TrimPrefix(p, "q="), 64); err == nil {
					q = v
				}
			}
		}
		if q <= 0 {
			continue
		}
		list = append(list, candidate{tag: tag, q: q, i: i})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].q > list[j].q })
	for _, c := range list {
		if c.tag == "pt" || strings.HasPrefix(c.tag, "pt-") || strings.HasPrefix(c.tag, "pt_") {
			return LocalePortugueseBrazil
		}
		if c.tag == "en" || strings.HasPrefix(c.tag, "en-") || strings.HasPrefix(c.tag, "en_") {
			return LocaleEnglish
		}
	}
	return LocaleEnglish
}

type emailCopy struct {
	resetSubject string
	resetText    string // before the link
	resetAfter   string // after the link
	mentionSubj  string // "{{actor}} mentioned you in {{app}}"
	mentionText  string // "{{actor}} wrote:"
	testSubject  string
	testText     string
}

func emailStrings(locale string) emailCopy {
	if locale == LocalePortugueseBrazil {
		return emailCopy{
			resetSubject: "Redefina sua senha",
			resetText:    "Use este link para definir uma nova senha. Ele funciona uma única vez e expira em 60 minutos.\n\n",
			resetAfter:   "\n\nSe você não solicitou isso, ignore este e-mail; sua senha continua a mesma.",
			mentionSubj:  "{{actor}} mencionou você em {{app}}",
			mentionText:  "{{actor}} escreveu:\n\n",
			testSubject:  "Teste de e-mail do Flutics",
			testText:     "Esta é uma mensagem de teste do Flutics.",
		}
	}
	return emailCopy{
		resetSubject: "Reset your password",
		resetText:    "Use this link to set a new password. It works once and expires in 60 minutes.\n\n",
		resetAfter:   "\n\nIf you did not ask for this, ignore this email; your password is unchanged.",
		mentionSubj:  "{{actor}} mentioned you in {{app}}",
		mentionText:  "{{actor}} wrote:\n\n",
		testSubject:  "Flutics email test",
		testText:     "This is a test message from Flutics.",
	}
}
