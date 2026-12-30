package manifest

import "testing"

func TestManifestLabelsParseAndValidate(t *testing.T) {
	m, err := Parse([]byte(`
manifest: 1
name: Sales
slug: sales
description: Sales CRM.
labels:
  en:
    name: Sales
    description: Quotes and orders.
  pt-BR:
    name: Vendas
    description: Orçamentos e pedidos.
`))
	if err != nil {
		t.Fatal(err)
	}
	if r := Validate(m); !r.OK() {
		t.Fatalf("unexpected validation errors: %v", r.Errors)
	}
	if m.Labels["pt-BR"].Name != "Vendas" || m.Labels["pt-BR"].Description != "Orçamentos e pedidos." {
		t.Fatalf("labels not parsed: %+v", m.Labels)
	}
}

func TestManifestLabelsRejectUnknownLocaleAndKey(t *testing.T) {
	m, err := Parse([]byte(`
manifest: 1
name: Sales
slug: sales
labels:
  fr:
    name: Ventes
`))
	if err != nil {
		t.Fatal(err)
	}
	r := Validate(m)
	if r.OK() {
		t.Fatal("unknown locale must be rejected")
	}
	if _, err := Parse([]byte(`
manifest: 1
name: Sales
slug: sales
labels:
  en:
    label: Sales
`)); err == nil {
		t.Fatal("unknown label key must be rejected by strict parsing")
	}
}
