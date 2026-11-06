package core

import (
	"testing"
	"time"
)

func TestSanitizeDownloadName(t *testing.T) {
	if sanitizeDownloadName("../etc/passwd") != ".._etc_passwd" {
		t.Fatalf("%q", sanitizeDownloadName("../etc/passwd"))
	}
	if sanitizeDownloadName("report.pdf") != "report.pdf" {
		t.Fatal("basename kept")
	}
}

func TestSignDeliveryToken(t *testing.T) {
	exp := mustTime("2030-01-01T00:00:00Z")
	sig := signDeliveryToken("secret", "id-1", exp, "attachment", 7)
	if !verifyDeliveryToken("secret", "id-1", exp.Unix(), "attachment", sig, 7) {
		t.Fatal("verify failed")
	}
	if verifyDeliveryToken("secret", "id-1", exp.Unix(), "inline", sig, 7) {
		t.Fatal("wrong disp")
	}
	if verifyDeliveryToken("secret", "id-1", exp.Unix(), "attachment", sig, 8) {
		t.Fatal("wrong epoch must fail")
	}
}

func TestSniffDeliveryMIME(t *testing.T) {
	csv := []byte("name,score\nalice,1\n")
	ct, err := sniffDeliveryMIME(csv, "report.csv", "text/csv")
	if err != nil || ct != "text/csv; charset=utf-8" {
		t.Fatalf("csv: %q %v", ct, err)
	}
	jsonBody := []byte(`{"ok":true}`)
	ct, err = sniffDeliveryMIME(jsonBody, "data.json", "application/json")
	if err != nil || ct != "application/json" {
		t.Fatalf("json: %q %v", ct, err)
	}
	if _, err := sniffDeliveryMIME([]byte("plain text"), "x.pdf", "application/pdf"); err == nil {
		t.Fatal("text declared as pdf")
	}
	pdf := []byte("%PDF-1.4\n")
	if _, err := sniffDeliveryMIME(pdf, "x.csv", "text/csv"); err != nil {
		t.Fatalf("binary pdf should win: %v", err)
	}
	ct, err = sniffDeliveryMIME(pdf, "a.pdf", "application/pdf")
	if err != nil || ct != "application/pdf" {
		t.Fatalf("pdf: %s %v", ct, err)
	}
	if _, err := sniffDeliveryMIME(csv, "report.txt", "text/csv"); err == nil {
		t.Fatal("csv wrong extension")
	}
	if _, err := sniffDeliveryMIME([]byte("a\x00b"), "a.csv", "text/csv"); err == nil {
		t.Fatal("nul in text")
	}
	if _, err := sniffDeliveryMIME([]byte("{not json"), "a.json", "application/json"); err == nil {
		t.Fatal("invalid json")
	}
}

func TestDeliveryMIMEsReject(t *testing.T) {
	_, err := sniffDeliveryMIME([]byte("hello"), "x.txt", "text/plain")
	if err == nil {
		t.Fatal("expected reject")
	}
}

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}
