package manifest

import (
	"testing"
	"time"
)

func TestUploadsRequireEnabledWithFileArgs(t *testing.T) {
	m := &Manifest{
		Manifest: 1, Kind: "app", Name: "X", Slug: "x-app", Toolchain: "2026.10",
		Actions: []*Action{{ID: "save", Kind: "insert_data", Table: "t", Args: []*Arg{
			{Name: "f", Type: "file", MimeTypes: []string{"audio/webm"}, MaxBytes: 100, AllowAnonymous: true},
		}}},
	}
	r := Validate(m)
	if r.OK() {
		t.Fatal("expected validation error without uploads.enabled")
	}
}

func TestMergeUploadPolicySlot(t *testing.T) {
	slot := &UploadSlot{
		MimeTypes: []string{"audio/webm"}, Extensions: []string{"webm"}, MaxBytes: 1024,
		AllowAnonymous: true, RequireLinkToken: true, MaxFilesPerActor: 3,
	}
	p, err := MergeUploadPolicy(slot, &Arg{Type: "file", MimeTypes: []string{"audio/webm"}, MaxBytes: 1024, AllowAnonymous: true}, "12h")
	if err != nil {
		t.Fatal(err)
	}
	if p.MaxFilesPerActor != 3 || p.Retention != 12*time.Hour {
		t.Fatalf("policy: %+v", p)
	}
}
