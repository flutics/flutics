package core

import (
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/configfile"
	"gopkg.in/yaml.v3"
)

func TestExportSCIMGroupPreservesProvenance(t *testing.T) {
	f := setup(t)
	externalID := "idp-group-123"
	g, err := f.s.CreateGroup(ctx, f.wsA.ID, "directory-support", "Support team", "scim", &externalID)
	must(t, err)
	must(t, f.s.SetGroupMembers(ctx, f.wsA.ID, g.ID, []string{f.alice.ID}))

	exported, err := f.s.ExportWorkspaceConfig(ctx, f.wsA.ID, f.wsA.Slug)
	must(t, err)
	var scimGroup *configfile.Group
	for i := range exported.Document.Groups {
		if exported.Document.Groups[i].Name == g.Name {
			scimGroup = &exported.Document.Groups[i]
			break
		}
	}
	if scimGroup == nil || scimGroup.Source != "scim" || scimGroup.ExternalID != externalID {
		t.Fatalf("SCIM provenance missing from export: %+v", exported.Document.Groups)
	}
	// Membership is owned by the identity provider. Exporting the member list
	// would put every synced user's email into a git-committed file and invite
	// an edit that apply must reject.
	if len(scimGroup.Members) != 0 || scimGroup.MembersSet {
		t.Fatalf("SCIM group must not export its member list: %+v", scimGroup)
	}

	b, err := yaml.Marshal(exported.Document)
	must(t, err)
	if !strings.Contains(string(b), "source: scim") || !strings.Contains(string(b), "external_id: idp-group-123") {
		t.Fatalf("serialized export lost SCIM provenance: %s", b)
	}
	doc, err := configfile.Parse(b)
	must(t, err)
	if _, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, true); err != nil {
		t.Fatalf("exported SCIM config should be a valid no-op plan: %v", err)
	}
}
