package server

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
)

func TestUploadFileDisposition(t *testing.T) {
	tests := []struct {
		ct   string
		want string
	}{
		{"text/html", "attachment"},
		{"image/svg+xml", "attachment"},
		{"application/xml", "attachment"},
		{"image/png", "inline"},
		{"application/pdf", "inline"},
		{"audio/webm", "inline"},
		{"AUDIO/MPEG", "inline"},
		{"image/png; charset=binary", "inline"},
		{"text/plain", "attachment"},
		{"video/mp4", "inline"},
	}
	for _, tc := range tests {
		if got := uploadFileDisposition(tc.ct); got != tc.want {
			t.Errorf("uploadFileDisposition(%q) = %q, want %q", tc.ct, got, tc.want)
		}
	}
}

func TestRtFileGetSecurityHeaders(t *testing.T) {
	e := setup(t)
	publishLinkFixtures(t, e)
	c, appID := linkFixtureRT(t, e, linkFixtureToken)
	uploadID := rtUpload(t, c, appID, linkfixturePublisherSlug+".save_answer", "file_id", "audio/webm", minimalWebM)

	var urlOut map[string]any
	path := scopedAppAPI("ws-a", linkfixtureSlug, "/files/"+uploadID+"/url")
	if st := c.do("POST", path, map[string]any{}, &urlOut); st != 200 {
		t.Fatalf("file url: %d %v", st, urlOut)
	}
	rawURL, _ := urlOut["url"].(string)
	res, err := http.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("GET signed file: %d", res.StatusCode)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("nosniff: %q", res.Header.Get("X-Content-Type-Options"))
	}
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("csp: %q", csp)
	}
	if disp := res.Header.Get("Content-Disposition"); !strings.HasPrefix(disp, "inline;") {
		t.Fatalf("disposition: %q", disp)
	}
}

func TestRtFileURLWrongApp(t *testing.T) {
	e := setup(t)
	publishLinkFixtures(t, e)
	c, appID := linkFixtureRT(t, e, linkFixtureToken)
	uploadID := rtUpload(t, c, appID, linkfixturePublisherSlug+".save_answer", "file_id", "audio/webm", minimalWebM)

	pub, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), linkfixturePublisherSlug)
	pubTok, _, err := auth.NewKeyRing(e.svc.Cfg.Secret, "").SignAppTokenWithLinkEpoch("", pub.ID, e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
	if err != nil {
		t.Fatal(err)
	}
	pubC := e.anon()
	pubC.bearer = pubTok
	path := scopedAppAPI("ws-a", linkfixturePublisherSlug, "/files/"+uploadID+"/url")
	if st := pubC.do("POST", path, map[string]any{}, nil); st != 404 {
		t.Fatalf("wrong app file url: want 404, got %d", st)
	}
}

func TestRtFileURLOutsiderDenied(t *testing.T) {
	e := setup(t)
	publishLinkFixtures(t, e)
	c, appID := linkFixtureRT(t, e, linkFixtureToken)
	uploadID := rtUpload(t, c, appID, linkfixturePublisherSlug+".save_answer", "file_id", "audio/webm", minimalWebM)

	outsider := e.login("outsider")
	path := scopedAppAPI("ws-a", linkfixtureSlug, "/files/"+uploadID+"/url")
	st := outsider.do("POST", path, map[string]any{}, nil)
	if st != 403 && st != 404 {
		t.Fatalf("outsider file url: want 403 or 404, got %d", st)
	}
}
