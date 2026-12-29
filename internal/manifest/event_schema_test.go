package manifest

import (
	"encoding/json"
	"testing"
)

func TestEffectiveEmitSchemaRequired(t *testing.T) {
	e := &Emit{
		Required: []string{"order_id"},
		Schema:   []*Arg{{Name: "ref", Type: "text", Required: true}},
	}
	s := EffectiveEmitSchema(e)
	if len(s) != 2 {
		t.Fatalf("schema len %d", len(s))
	}
}

func TestValidateEventPayload(t *testing.T) {
	schema := []*Arg{{Name: "n", Type: "int", Required: true}}
	fields := map[string]json.RawMessage{"n": json.RawMessage(`3`)}
	if err := ValidateEventPayload("shop.e.v1", schema, fields); err != nil {
		t.Fatal(err)
	}
	bad, _ := json.Marshal(map[string]any{"n": "x"})
	fields["n"] = bad
	if err := ValidateEventPayload("shop.e.v1", schema, fields); err == nil {
		t.Fatal("expected type error")
	}
}

func TestEventDataTypeCompatible(t *testing.T) {
	if !EventDataTypeCompatible("int", "number") {
		t.Fatal("int->number")
	}
	if EventDataTypeCompatible("text", "int") {
		t.Fatal("text->int")
	}
}
