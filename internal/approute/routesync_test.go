package approute

import "testing"

func TestRouteSyncNoEcho(t *testing.T) {
	ws, slug := "acme", "roadmap"
	shell := "/w/acme/apps/roadmap/view/board"
	if ShouldPostAppRoute("/view/board", "", shell, "", ws, slug, false) {
		t.Fatal("should not post route when shell already matches")
	}
	if !ShouldPostAppRoute("/issue/MDW-1", "", shell, "", ws, slug, false) {
		t.Fatal("should post when path differs")
	}
	if ShouldSendAppNavigate(true, "/view/board", "", shell, "", ws, slug) {
		t.Fatal("should not navigate iframe when already at route")
	}
	if !ShouldSendAppNavigate(true, "/view/backlog", "", shell, "", ws, slug) {
		t.Fatal("should navigate when last sent differs")
	}
}
