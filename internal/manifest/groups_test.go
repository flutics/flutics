package manifest

import "testing"

func TestValidateDeclaredGroups(t *testing.T) {
	ok := []GroupDecl{{Name: "Finance Approvers", Description: "Can approve"}}
	if iss := ValidateDeclaredGroups("groups", ok); len(iss) != 0 {
		t.Fatalf("valid: %+v", iss)
	}
	dup := []GroupDecl{{Name: "Team A"}, {Name: "team-a"}}
	if iss := ValidateDeclaredGroups("groups", dup); len(iss) == 0 {
		t.Fatal("duplicate slug expected")
	}
	reserved := []GroupDecl{{Name: "Admin"}}
	if iss := ValidateDeclaredGroups("groups", reserved); len(iss) == 0 {
		t.Fatal("reserved expected")
	}
	longName := []GroupDecl{{Name: string(make([]byte, 65))}}
	if iss := ValidateDeclaredGroups("groups", longName); len(iss) == 0 {
		t.Fatal("long name expected")
	}
	longDesc := []GroupDecl{{Name: "Approvers", Description: string(make([]byte, 201))}}
	if iss := ValidateDeclaredGroups("groups", longDesc); len(iss) == 0 {
		t.Fatal("long description expected")
	}
	badSlug := []GroupDecl{{Name: "---"}}
	if iss := ValidateDeclaredGroups("groups", badSlug); len(iss) == 0 {
		t.Fatal("empty slug expected")
	}
	many := make([]GroupDecl, 11)
	for i := range many {
		many[i] = GroupDecl{Name: "G" + string(rune('a'+i))}
	}
	if iss := ValidateDeclaredGroups("groups", many); len(iss) == 0 {
		t.Fatal("max groups expected")
	}
}
