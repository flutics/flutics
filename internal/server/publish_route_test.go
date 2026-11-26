package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestHTTPUnknownAPIPostNot500(t *testing.T) {
	e := setup(t)
	b := e.login("builder")
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("manifest", "slug: x")
	mw.Close()
	for _, path := range []string{
		"/api/v1/w/nope/apps/publish",
		"/api/v1/w/default/apps/unknown-endpoint",
	} {
		resp := b.req("POST", path, &buf, mw.FormDataContentType())
		resp.Body.Close()
		if resp.StatusCode >= 500 {
			t.Fatalf("%s: want 4xx, got %d", path, resp.StatusCode)
		}
		if resp.StatusCode == 404 {
			continue
		}
		if resp.StatusCode != 401 && resp.StatusCode != 403 {
			t.Fatalf("%s: want 404/403, got %d", path, resp.StatusCode)
		}
	}
}

func TestCLIPublishMultipartPaths(t *testing.T) {
	e := setup(t)
	b := e.login("builder")
	man, _ := os.ReadFile("testdata/fixture-crm/flutics.yaml")
	for _, path := range []string{
		"/api/v1/w/ws-a/apps/publish",
		"/api/v1/workspaces/ws-a/apps/publish",
	} {
		st := postPublishMultipart(b, path, man)
		if st >= 500 {
			t.Fatalf("%s: publish returned %d", path, st)
		}
		if st != 200 && st != 201 {
			t.Fatalf("%s: want 200/201, got %d", path, st)
		}
	}
}

func postPublishMultipart(c *client, path string, man []byte) int {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("manifest", "flutics.yaml")
	fw.Write(man)
	fw, _ = mw.CreateFormFile("bundle", "app.js")
	fw.Write([]byte("export default function App(){return null}"))
	mw.Close()
	resp := c.req("POST", path, &buf, mw.FormDataContentType())
	resp.Body.Close()
	return resp.StatusCode
}

func TestStatusWriterUnwrapResponseController(t *testing.T) {
	rec := httptest.NewRecorder()
	outer := &statusWriter{ResponseWriter: rec, status: 200}
	inner := &statusWriter{ResponseWriter: outer, status: 200}
	rc := http.NewResponseController(inner)
	// Recorder has no underlying conn; Unwrap must at least be traversable (no panic).
	_ = rc.SetReadDeadline(time.Now().Add(time.Minute))
}
