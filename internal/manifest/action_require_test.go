package manifest

import "testing"

// A group name that is not a slug used to be accepted on data actions, so an
// installed app must keep loading; only the next publish refuses it.
func TestActionRequireMustBeSlugAtPublish(t *testing.T) {
	src := []byte(`
manifest: 1
name: Notes
slug: notes
tables:
  notes: { columns: { body: { type: text } }, rls: { select: "true", insert: "true" } }
actions:
  - { id: add, kind: insert_data, table: notes, require: Sales Ops, args: { body: {} } }
`)
	m, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if Validate(m).OK() {
		t.Fatal("publish accepted a group that is not a slug")
	}
	if r := ValidateStored(m); !r.OK() {
		t.Fatalf("installed app no longer loads: %s", r.Error())
	}
}
