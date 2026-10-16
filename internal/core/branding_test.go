package core

import (
	"testing"
)

func TestUpdateWorkspaceBrandingAudit(t *testing.T) {
	f := setup(t)
	ctx := ctx
	b, err := f.s.UpdateWorkspaceBranding(ctx, f.wsA.ID, f.owner.ID, f.owner.Email, WorkspaceBranding{
		BrandName: "Acme Panel", PrimaryColor: "#2563eb",
	})
	must(t, err)
	if b.BrandName != "Acme Panel" || b.PrimaryColor != "#2563eb" {
		t.Fatalf("branding: %+v", b)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from meadow.audit_events where workspace_id = $1 and action = 'workspace.branding.update'`, f.wsA.ID).Scan(&n))
	if n < 1 {
		t.Fatal("expected audit row")
	}
	got, err := f.s.GetWorkspaceBranding(ctx, f.wsA.ID)
	must(t, err)
	if got.BrandName != "Acme Panel" {
		t.Fatalf("reload: %+v", got)
	}
}

func TestBrandingRejectsBadColor(t *testing.T) {
	f := setup(t)
	b, err := f.s.UpdateWorkspaceBranding(ctx, f.wsA.ID, f.owner.ID, "", WorkspaceBranding{PrimaryColor: "not-a-color", BrandName: "X"})
	must(t, err)
	if b.PrimaryColor != "" {
		t.Fatalf("invalid color stripped: %q", b.PrimaryColor)
	}
}

func TestPutBrandingLogoAsset(t *testing.T) {
	f := setup(t)
	b, err := f.s.PutBrandingAsset(ctx, f.wsA.ID, f.owner.ID, "", "logo", []byte("fake-png"), "image/png")
	must(t, err)
	if b.LogoKey == "" {
		t.Fatal("expected logo key")
	}
	data, _, err := f.s.GetBrandingAsset(ctx, f.wsA.ID, "logo")
	must(t, err)
	if string(data) != "fake-png" {
		t.Fatalf("got %q", data)
	}
}
