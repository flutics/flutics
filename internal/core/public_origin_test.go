package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/org"
)

func TestPublicShellOriginCellPerOrg(t *testing.T) {
	cfg := config.Config{
		PublicURL:       "https://cell-internal.example",
		ContentURL:      "https://usercontent.example",
		InsecureCookies: true,
		Cell:            config.Cell{Mode: true, BaseDomain: "flutics.com"},
	}
	s := &Service{Cfg: cfg}

	ctxAcme := WithRequestOrg(context.Background(), &RequestOrg{Org: org.Org{Slug: "acme"}})
	ctxBeta := WithRequestOrg(context.Background(), &RequestOrg{Org: org.Org{Slug: "beta"}})

	acme := s.PublicShellOrigin(ctxAcme)
	beta := s.PublicShellOrigin(ctxBeta)
	if acme != "http://acme.flutics.com" || beta != "http://beta.flutics.com" {
		t.Fatalf("origins: %q %q", acme, beta)
	}
	if acme == beta {
		t.Fatal("orgs must differ")
	}
	want := "http://acme.flutics.com/w/default/apps/roadmap"
	if got := s.ShellAppURL(ctxAcme, "default", "roadmap"); got != want {
		t.Fatalf("shell app url: %q want %q", got, want)
	}
	if s.PublicShellOrigin(context.Background()) == acme {
		t.Fatal("missing org should not use org host")
	}
}
