package core

import "strings"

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

// LocaleFromAcceptLanguage returns the first supported tag in the header.
func LocaleFromAcceptLanguage(header string) string {
	for _, part := range strings.Split(header, ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		if tag == "pt" || strings.HasPrefix(tag, "pt-") || strings.HasPrefix(tag, "pt_") {
			return LocalePortugueseBrazil
		}
		if tag == "en" || strings.HasPrefix(tag, "en-") || strings.HasPrefix(tag, "en_") {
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
