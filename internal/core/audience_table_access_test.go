package core

import (
	"testing"

	"github.com/meadow-platform/meadow/internal/manifest"
)

// MDW-122: the per-table allow_external / allow_anonymous flags must gate reads as
// well as writes. Gating only writes left a latent tenant-data leak: any generic
// table-read path would serve every table in the app to an external identity.
func TestCheckTableAccessGatesReadsAndWrites(t *testing.T) {
	closed := &manifest.Table{Name: "leads"}
	extOnly := &manifest.Table{Name: "leads", AllowExternal: true}
	anonOnly := &manifest.Table{Name: "leads", AllowAnonymous: true}

	cases := []struct {
		name    string
		kind    string
		table   *manifest.Table
		wantErr bool
	}{
		{"internal reads a closed table", "internal", closed, false},
		{"internal writes a closed table", "internal", closed, false},
		{"empty kind reads a closed table", "", closed, false},

		{"external reads a closed table", "external", closed, true},
		{"external writes a closed table", "external", closed, true},
		{"external reads a table allowing external", "external", extOnly, false},

		{"anonymous reads a closed table", "anonymous", closed, true},
		{"anonymous writes a closed table", "anonymous", closed, true},
		{"anonymous reads a table allowing anonymous", "anonymous", anonOnly, false},

		// An anonymous caller is not an external one: allow_external alone must not
		// open a table to anonymous traffic.
		{"anonymous reads a table allowing only external", "anonymous", extOnly, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckTableAccess(&Identity{Kind: tc.kind}, tc.table)
			if tc.wantErr && err == nil {
				t.Fatalf("kind %q on table %q: want 403, got nil", tc.kind, tc.table.Name)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("kind %q on table %q: want nil, got %v", tc.kind, tc.table.Name, err)
			}
			if err != nil {
				if e, ok := err.(*Error); !ok || e.Status != 403 {
					t.Fatalf("want a 403 *Error, got %T %v", err, err)
				}
			}
		})
	}
}
