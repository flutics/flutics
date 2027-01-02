package core

import (
	"encoding/json"
	"testing"
)

func TestUpdateWorkspaceBrandingAudit(t *testing.T) {
	f := setup(t)
	ctx := ctx
	b, err := f.s.UpdateWorkspaceBranding(ctx, f.wsA.ID, f.owner.ID, f.owner.Email, WorkspaceBranding{
		AccentColor: "#2563eb",
	})
	must(t, err)
	if b.AccentColor != "#2563eb" {
		t.Fatalf("branding: %+v", b)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where workspace_id = $1 and action = 'workspace.branding.update'`, f.wsA.ID).Scan(&n))
	if n < 1 {
		t.Fatal("expected audit row")
	}
	got, err := f.s.GetWorkspaceBranding(ctx, f.wsA.ID)
	must(t, err)
	if got.AccentColor != "#2563eb" {
		t.Fatalf("reload: %+v", got)
	}
}

func TestBrandingRejectsBadColor(t *testing.T) {
	f := setup(t)
	_, err := f.s.UpdateWorkspaceBranding(ctx, f.wsA.ID, f.owner.ID, "", WorkspaceBranding{AccentColor: "not-a-color"})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestPutBrandingLogoAsset(t *testing.T) {
	f := setup(t)
	b, err := f.s.PutBrandingAsset(ctx, f.wsA.ID, f.owner.ID, "", "icon", []byte("fake-png"), "image/png")
	must(t, err)
	if b.IconKey == "" {
		t.Fatal("expected icon key")
	}
	data, _, err := f.s.GetBrandingAsset(ctx, f.wsA.ID, "icon")
	must(t, err)
	if string(data) != "fake-png" {
		t.Fatalf("got %q", data)
	}
}

func TestUpdateWorkspaceBrandingIgnoresClientIconKey(t *testing.T) {
	f := setup(t)
	ctx := ctx
	_, err := f.s.PutBrandingAsset(ctx, f.wsA.ID, f.owner.ID, "", "icon", []byte("mine"), "image/png")
	must(t, err)
	evil := brandingAssetKey(f.wsB.ID, "icon")
	must(t, f.s.Store.Put(ctx, evil, []byte("stolen"), "image/png"))
	b, err := f.s.UpdateWorkspaceBranding(ctx, f.wsA.ID, f.owner.ID, "", WorkspaceBranding{IconKey: evil})
	must(t, err)
	if b.IconKey == evil {
		t.Fatalf("client icon_key must be ignored, got %q", b.IconKey)
	}
	_, _, err = f.s.GetBrandingAsset(ctx, f.wsA.ID, "icon")
	must(t, err)
}

func TestBrandingBlocksCrossWorkspaceStorageKey(t *testing.T) {
	f := setup(t)
	ctx := ctx
	evil := brandingAssetKey(f.wsB.ID, "icon")
	must(t, f.s.Store.Put(ctx, evil, []byte("secret-bytes"), "image/png"))
	raw, _ := json.Marshal(WorkspaceBranding{IconKey: evil})
	_, err := f.s.DB.Exec(ctx, `update flutics.workspaces set branding = $2::jsonb where id = $1`, f.wsA.ID, raw)
	must(t, err)
	_, _, err = f.s.GetBrandingAsset(ctx, f.wsA.ID, "icon")
	if err != ErrNotFound {
		t.Fatalf("expected not found for foreign key, got %v", err)
	}
}

func TestLegacyDefaultPrimaryNormalizes(t *testing.T) {
	if got := normalizeInstanceBranding(InstanceBranding{PrimaryColor: "#059669"}).PrimaryColor; got != defaultPrimaryLight {
		t.Fatalf("stored legacy default: got %q want %q", got, defaultPrimaryLight)
	}
	if got := (InstanceBranding{PrimaryColor: "#059669"}).ResolvedPrimary(false); got != defaultPrimaryLight {
		t.Fatalf("resolved legacy default: got %q want %q", got, defaultPrimaryLight)
	}
	if got := (InstanceBranding{PrimaryColor: "#112233"}).ResolvedPrimary(false); got != "#112233" {
		t.Fatalf("custom primary must stay: got %q", got)
	}
}
