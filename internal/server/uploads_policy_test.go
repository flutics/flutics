package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
	"github.com/meadow-platform/meadow/internal/seed"
)

const noUploadYAML = `
manifest: 1
name: No Upload
slug: no-upload
access:
  public: true
actions:
  - id: save
    kind: insert_data
    table: t
    allow_anonymous: true
    args:
      f:
        type: file
        mime_types: [audio/webm]
        max_bytes: 1024
        allow_anonymous: true
tables:
  t:
    allow_anonymous: true
    columns:
      f: { type: file }
    rls:
      select: "true"
      insert: "true"
`

func TestUploadForbiddenWithoutManifestOptIn(t *testing.T) {
	e := setup(t)
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, e.wsA.ID)
	_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(noUploadYAML), Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
	if err == nil {
		t.Fatal("publish should fail without uploads.enabled")
	}
}

func TestAdminUploadUsage(t *testing.T) {
	e := setup(t)
	publishHomeworkExamples(t, e)
	owner := e.login("owner")
	var out map[string]any
	if st := owner.do("GET", "/api/v1/admin/uploads/usage", nil, &out); st != 200 {
		t.Fatalf("usage: %d %v", st, out)
	}
}

func TestUploadRejectedBadMIME(t *testing.T) {
	e := setup(t)
	publishHomeworkExamples(t, e)
	c, appID := homeworkRT(t, e, seed.HomeworkDemoToken)
	st := rtUploadStatus(t, c, appID, "homework-teacher.save_answer", "file_id", "text/plain", []byte("not audio"))
	if st != 400 {
		t.Fatalf("want 400 for bad mime, got %d", st)
	}
}

func rtUploadStatus(t *testing.T, c *client, appID, action, field, contentType string, body []byte) int {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="a.webm"`)
	h.Set("Content-Type", contentType)
	part, _ := w.CreatePart(h)
	part.Write(body)
	w.Close()
	u := c.e.srv.URL + "/api/v1/rt/apps/" + appID + "/uploads?action=" + action + "&field=" + field
	req, _ := http.NewRequest("POST", u, &buf)
	req.Header.Set("Authorization", "Bearer "+c.bearer)
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}
