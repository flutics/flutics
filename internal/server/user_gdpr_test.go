package server

import (
	"testing"
)

func TestUserGDPRRequiresInstanceAdmin(t *testing.T) {
	e := setup(t)
	member := e.login("member")
	owner := e.login("owner")
	target := e.users["member"].ID
	exportPath := "/api/v1/admin/users/" + target + "/export"
	anonPath := "/api/v1/admin/users/" + target + "/anonymize"

	if st := member.do("GET", exportPath, nil, nil); st != 403 {
		t.Fatalf("member export: %d", st)
	}
	if st := member.do("POST", anonPath, nil, nil); st != 403 {
		t.Fatalf("member anonymize: %d", st)
	}
	if st := owner.do("GET", exportPath, nil, nil); st != 200 {
		t.Fatalf("admin export: %d", st)
	}
}
