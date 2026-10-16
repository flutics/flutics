package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"testing"

	"github.com/allanbr/meadow/internal/auth"
	"github.com/allanbr/meadow/internal/seed"
)

// minimalWebM is a tiny valid-enough WebM header for upload MIME checks (see Matroska EBML).
var minimalWebM = []byte{
	0x1a, 0x45, 0xdf, 0xa3, 0x9f, 0x42, 0x86, 0x81, 0x01, 0x42, 0xf7, 0x81, 0x01, 0x42, 0xf2, 0x81,
	0x04, 0x42, 0xf3, 0x81, 0x08, 0x42, 0x82, 0x84, 0x77, 0x65, 0x62, 0x6d, 0x42, 0x87, 0x81, 0x04,
	0x42, 0x85, 0x81, 0x02, 0x18, 0x53, 0x80, 0x67, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
	0x11, 0x4d, 0x9b, 0x74, 0x41, 0x4d, 0x41, 0x52, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1f,
	0x42, 0x86, 0x81, 0x01, 0x42, 0xf7, 0x81, 0x01, 0x42, 0xf2, 0x81, 0x04, 0x42, 0xf3, 0x81, 0x08,
	0x42, 0x82, 0x84, 0x77, 0x65, 0x62, 0x6d, 0x42, 0x87, 0x81, 0x02, 0x42, 0x85, 0x81, 0x02,
}

func homeworkRT(t *testing.T, e *env) (*client, string) {
	hw, _ := e.svc.FindApp(ctx, "homework")
	tok, _, err := auth.SignAppTokenWithLink(e.svc.Cfg.Secret, "", hw.ID, e.wsA.ID, seed.HomeworkDemoToken)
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
	publishHomeworkExamples(t, e)
	c, appID := homeworkRT(t, e)

	ctx := firstRow(rtQuery(t, c, appID, "context"))
	if ctx == nil {
		t.Fatal("no context row")
	}
	qs := rtQuery(t, c, appID, "questions")
	qrows, _ := qs["rows"].([]any)
	if len(qrows) < 2 {
		t.Fatalf("expected seeded questions, got %d", len(qrows))
	}
	linkID := ctx["link_id"].(string)
	asgID := ctx["assignment_id"].(string)

	rtAction(t, c, appID, "homework-teacher.student_ensure_submission", map[string]any{
		"link_id": linkID, "assignment_id": asgID, "status": "in_progress",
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
	rtAction(t, c, appID, "homework-teacher.student_save_answer", map[string]any{
		"submission_id": subID, "question_id": textQ["id"], "text_value": "Light and water",
	})
	fileID := rtUpload(t, c, appID, "homework-teacher.student_save_answer", "audio_file_id", "audio/webm", minimalWebM)
	rtAction(t, c, appID, "homework-teacher.student_save_answer", map[string]any{
		"submission_id": subID, "question_id": audioQ["id"], "audio_file_id": fileID,
	})
	rtAction(t, c, appID, "homework-teacher.student_submit", map[string]any{
		"id": subID, "status": "submitted", "submitted_at": "2026-10-16T12:00:00Z",
	})
	ctx = firstRow(rtQuery(t, c, appID, "context"))
	if ctx["status"] != "submitted" {
		t.Fatalf("want submitted, got %v", ctx["status"])
	}
}

func TestHomeworkMCPStudentQueries(t *testing.T) {
	e := setup(t)
	publishHomeworkExamples(t, e)
	hw, _ := e.svc.FindApp(ctx, "homework")
	tok, _, err := auth.SignAppTokenWithLink(e.svc.Cfg.Secret, "", hw.ID, e.wsA.ID, seed.HomeworkDemoToken)
	must(t, err)

	// Exercise the same HTTP surface the MCP server proxies for run_query.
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
