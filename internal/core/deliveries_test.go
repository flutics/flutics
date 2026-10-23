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
	sig := signDeliveryToken("secret", "id-1", exp, "attachment")
	if !verifyDeliveryToken("secret", "id-1", exp.Unix(), "attachment", sig) {
		t.Fatal("verify failed")
	}
	if verifyDeliveryToken("secret", "id-1", exp.Unix(), "inline", sig) {
		t.Fatal("wrong disp")
	}
}

func TestDeliveryMIMEsReject(t *testing.T) {
	_, err := sniffMIME([]byte("hello"), "x.txt", DeliveryMIMEs, nil)
	if err == nil {
		t.Fatal("expected reject")
	}
	ct, err := sniffMIME([]byte("%PDF-1.4\n"), "a.pdf", DeliveryMIMEs, nil)
	if err != nil || ct != "application/pdf" {
		t.Fatalf("%s %v", ct, err)
	}
}

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}
