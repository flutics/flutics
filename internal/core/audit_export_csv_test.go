package core

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
)

func TestCsvCellFormulaNeutralization(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"plain text", "plain text"},
		{"=1+1", "'=1+1"},
		{"+cmd", "'+cmd"},
		{"-sum(a1)", "'-sum(a1)"},
		{"@evil", "'@evil"},
		{"\tleading tab", "'\tleading tab"},
		{"\rleading cr", "'\rleading cr"},
	}
	for _, tc := range tests {
		if got := csvCell(tc.in); got != tc.want {
			t.Errorf("csvCell(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCsvCellThroughWriter(t *testing.T) {
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	row := []string{
		csvCell("normal"),
		csvCell("=formula"),
		csvCell(`has,comma`),
		csvCell("line\nbreak"),
	}
	if err := cw.Write(row); err != nil {
		t.Fatal(err)
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if out != "normal,'=formula,\"has,comma\",\"line\nbreak\"\n" {
		t.Fatalf("csv output:\n%q", out)
	}
	rr := csv.NewReader(strings.NewReader(out))
	parsed, err := rr.Read()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"normal", "'=formula", "has,comma", "line\nbreak"}
	if len(parsed) != len(want) {
		t.Fatalf("got %d fields, want %d", len(parsed), len(want))
	}
	for i := range want {
		if parsed[i] != want[i] {
			t.Fatalf("field %d: got %q, want %q", i, parsed[i], want[i])
		}
	}
}
