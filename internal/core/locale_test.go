package core

import "testing"

func TestResolveLocale(t *testing.T) {
	cases := []struct {
		pref, header, want string
	}{
		{"", "", "en"},
		{"", "pt-BR,pt;q=0.9,en;q=0.8", "pt-BR"},
		{"", "fr-FR,pt;q=0.9", "pt-BR"},
		{"", "en-US,en;q=0.9", "en"},
		{"", "en;q=0.1, pt-BR;q=0.9", "pt-BR"},
		{"", "pt-BR;q=0, en;q=0.8", "en"},
		{"", "pt-BR;q=0", "en"},
		{"en", "pt-BR,pt;q=0.9", "en"},
		{"pt-BR", "en-US", "pt-BR"},
	}
	for _, c := range cases {
		if got := ResolveLocale(c.pref, c.header); got != c.want {
			t.Errorf("ResolveLocale(%q, %q) = %q, want %q", c.pref, c.header, got, c.want)
		}
	}
}

func TestEmailStringsAreLocalized(t *testing.T) {
	if en, pt := emailStrings(LocaleEnglish), emailStrings(LocalePortugueseBrazil); en.resetSubject == pt.resetSubject || en.testSubject == pt.testSubject {
		t.Fatal("pt-BR email copy must differ from English")
	}
	if emailStrings(LocalePortugueseBrazil).resetSubject != "Redefina sua senha" {
		t.Fatal("unexpected pt-BR reset subject")
	}
}
