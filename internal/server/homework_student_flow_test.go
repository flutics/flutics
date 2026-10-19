package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"testing"

	"github.com/meadow-platform/meadow/internal/auth"
)

var minimalWebM = []byte{
	0x1a, 0x45, 0xdf, 0xa3, 0x9f, 0x42, 0x86, 0x81, 0x01, 0x42, 0xf7, 0x81, 0x01, 0x42, 0xf2, 0x81,
	0x04, 0x42, 0xf3, 0x81, 0x08, 0x42, 0x82, 0x84, 0x77, 0x65, 0x62, 0x6d, 0x42, 0x87, 0x81, 0x04,
	0x42, 0x85, 0x81, 0x02, 0x18, 0x53, 0x80, 0x67, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
	0x11, 0x4d, 0x9b, 0x74, 0x41, 0x4d, 0x41, 0x52, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1f,
	0x42, 0x86, 0x81, 0x01, 0x42, 0xf7, 0x81, 0x01, 0x42, 0xf2, 0x81, 0x04, 0x42, 0xf3, 0x81, 0x08,
	0x42, 0x82, 0x84, 0x77, 0x65, 0x62, 0x6d, 0x42, 0x87, 0x81, 0x02, 0x42, 0x85, 0x81, 0x02,
}

func homeworkRT(t *testing.T, e *env, token string) (*client, string) {
	hw, _ := e.svc.FindApp(ctx, fixtureLinkStudentSlug)
	tok, _, err := auth.SignAppTokenWithLink(e.svc.Cfg.Secret, "", hw.ID, e.wsA.ID, token)
	must(t, err)
	c := e.anon()
	c.bearer = tok
	return c, hw.ID
}

func rtQuery(t *testing.T, c *client, appID, qid string) map[string]any {
	var out map[string]any
	st := c.do("POST", "/api/v1/rt/apps/"+appID+"/queries/"+qid, map[string]any{}, &out)
	if st != 200 {
		t.Fatalf("query %s: %d %v", qid, st, out)
	}
	return out
}

func rtAction(t *testing.T, c *client, appID, aid string, args map[string]any) {
	var out map[string]any
	st := c.do("POST", "/api/v1/rt/apps/"+appID+"/actions/"+aid, map[string]any{"args": args}, &out)
	if st != 200 {
		t.Fatalf("action %s: %d %v", aid, st, out)
	}
}

func rtUpload(t *testing.T, c *client, appID, action, field, contentType string, body []byte) string {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="answer.webm"`)
	h.Set("Content-Type", contentType)
	part, _ := w.CreatePart(h)
	part.Write(body)
	w.Close()
	u := c.e.srv.URL + "/api/v1/rt/apps/" + appID + "/uploads?action=" + action + "&field=" + field
	req, _ := http.NewRequest("POST", u, &buf)
	req.Header.Set("Authorization", "Bearer "+c.bearer)
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	if res.StatusCode != 200 {
		t.Fatalf("upload: %d %v", res.StatusCode, out)
	}
	id, _ := out["id"].(string)
	return id
}

func firstRow(out map[string]any) map[string]any {
	rows, _ := out["rows"].([]any)
	if len(rows) == 0 {
		return nil
	}
	m, _ := rows[0].(map[string]any)
	return m
}

func TestHomeworkStudentSubmitE2E(t *testing.T) {
	e := setup(t)
	publishLinkFixtures(t, e)
	c, appID := homeworkRT(t, e, demoLinkToken)

	ctx := firstRow(rtQuery(t, c, appID, "context"))
	if ctx == nil {
		t.Fatal("no context row")
	}
	qs := rtQuery(t, c, appID, "questions")
	qrows, _ := qs["rows"].([]any)
	if len(qrows) < 2 {
		t.Fatalf("expected seeded questions, got %d", len(qrows))
	}
	studentID := ctx["student_id"].(string)
	asgID := ctx["assignment_id"].(string)

	rtAction(t, c, appID, fixtureLinkTeacherSlug+".start_submission", map[string]any{
		"assignment_id": asgID, "student_id": studentID, "status": "in_progress", "started_at": "2026-10-16T12:00:00Z",
	})
	ctx = firstRow(rtQuery(t, c, appID, "context"))
	subID := ctx["submission_id"].(string)

	var textQ, audioQ map[string]any
	for _, r := range qrows {
		m, _ := r.(map[string]any)
		if m["kind"] == "text" {
			textQ = m
		}
		if m["kind"] == "audio" {
			audioQ = m
		}
	}
	rtAction(t, c, appID, fixtureLinkTeacherSlug+".save_answer", map[string]any{
		"submission_id": subID, "question_id": textQ["id"], "text_value": "Light and water",
	})
	fileID := rtUpload(t, c, appID, fixtureLinkTeacherSlug+".save_answer", "file_id", "audio/webm", minimalWebM)
	rtAction(t, c, appID, fixtureLinkTeacherSlug+".save_answer", map[string]any{
		"submission_id": subID, "question_id": audioQ["id"], "file_id": fileID,
	})
	rtAction(t, c, appID, fixtureLinkTeacherSlug+".submit", map[string]any{
		"id": subID, "status": "submitted", "submitted_at": "2026-10-16T12:00:00Z",
	})
	ctx = firstRow(rtQuery(t, c, appID, "context"))
	if ctx["submission_status"] != "submitted" {
		t.Fatalf("want submitted, got %v", ctx["submission_status"])
	}
}

func TestHomeworkMCPStudentQueries(t *testing.T) {
	e := setup(t)
	publishLinkFixtures(t, e)
	hw, _ := e.svc.FindApp(ctx, fixtureLinkStudentSlug)
	tok, _, err := auth.SignAppTokenWithLink(e.svc.Cfg.Secret, "", hw.ID, e.wsA.ID, demoLinkToken)
	must(t, err)

	req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/rt/apps/"+hw.ID+"/queries/questions", bytes.NewReader([]byte("{}")))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("questions query: %d", res.StatusCode)
	}
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	rc, _ := out["row_count"].(float64)
	if int(rc) < 2 {
		t.Fatalf("expected questions for link holder, got %v", out)
	}
}

func TestHomeworkRevokedLinkForbidden(t *testing.T) {
	e := setup(t)
	publishLinkFixtures(t, e)
	hw, _ := e.svc.FindApp(ctx, fixtureLinkStudentSlug)
	bad, _, err := auth.SignAppTokenWithLink(e.svc.Cfg.Secret, "", hw.ID, e.wsA.ID, "not-the-seed-token-revoked-test-00000001")
	must(t, err)
	var out map[string]any
	st := e.anon().do("POST", "/api/v1/public/workspaces/ws-a/apps/"+fixtureLinkStudentSlug+"/token", map[string]any{"link_token": "not-the-seed-token-revoked-test-00000001"}, &out)
	if st == 200 {
		c := e.anon()
		c.bearer, _ = out["token"].(string)
		st2 := c.do("POST", "/api/v1/rt/apps/"+hw.ID+"/queries/context", map[string]any{}, &out)
		if st2 == 200 {
			rows, _ := out["rows"].([]any)
			if len(rows) > 0 {
				t.Fatal("expected no context for bad token")
			}
		}
	}
	_ = bad
}
