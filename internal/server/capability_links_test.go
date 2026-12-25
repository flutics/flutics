package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"testing"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/rbac"
)

const linkAppYAML = `
manifest: 1
name: Link Lab
slug: link-lab
access:
  public: true
  link_check: mine
permissions: [microphone]
uploads:
  enabled: true
  slots:
    clip_id:
      mime_types: [audio/webm, audio/ogg, audio/mp4]
      extensions: [webm, ogg, mp4]
      max_bytes: 65536
      max_files_per_actor: 10
      allow_anonymous: true
      require_link_token: true
tables:
  secrets:
    allow_anonymous: true
    columns:
      link_id: { type: uuid, required: true }
      note:    { type: text, required: true, max_length: 200 }
      clip_id: { type: file }
    rls:
      select: "current_user_kind() = 'internal' or link_id in (select id from links where token_hash = encode(flutics_rt.link_token_hash(), 'hex') and revoked_at is null)"
      insert: "current_user_kind() = 'anonymous' and link_id in (select id from links where token_hash = encode(flutics_rt.link_token_hash(), 'hex') and revoked_at is null)"
  links:
    columns:
      token_hash: { type: text, required: true }
      label:      { type: text, required: true, max_length: 80 }
      revoked_at: { type: timestamp }
    rls:
      select: "current_user_kind() = 'internal' or token_hash = encode(flutics_rt.link_token_hash(), 'hex')"
queries:
  - id: mine
    sql: select note from secrets
    allow_anonymous: true
actions:
  - id: add_note
    kind: insert_data
    table: secrets
    allow_anonymous: true
    args:
      link_id: { type: uuid, required: true }
      note:    { type: text, required: true, max_length: 200 }
  - id: upload_clip
    kind: merge_data
    table: secrets
    key: [id]
    allow_anonymous: true
    args:
      id:   { type: uuid, required: true }
      note: { type: text, required: true }
      clip_id:
        type: file
        optional: true
        mime_types: [audio/webm, audio/ogg, audio/mp4]
        extensions: [webm, ogg, mp4]
        max_bytes: 65536
        allow_anonymous: true
        require_link_token: true
`

func publishLinkLab(t *testing.T, e *env) (string, string, string) {
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["admin"].ID, e.wsA.ID)
	_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(linkAppYAML), Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["admin"].ID, Perms: perms, Trigger: "test"})
	must(t, err)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "link-lab")
	m, _ := manifest.Parse([]byte(linkAppYAML))
	_, err = e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, m, core.SetAppAudienceInput{Mode: core.AudiencePublic, PublicEnabled: true})
	must(t, err)
	tokA := auth.NewToken("lnk_")
	tokB := auth.NewToken("lnk_")
	hashA := core.LinkTokenHashHex(tokA)
	hashB := core.LinkTokenHashHex(tokB)
	var linkAID, linkBID string
	var schema string
	must(t, e.svc.DB.QueryRow(ctx, `select schema_name from flutics.apps where workspace_id = $1 and slug = 'link-lab'`, e.wsA.ID).Scan(&schema))
	_, err = e.svc.DB.Exec(ctx, `insert into `+schema+`.links(token_hash, label) values ($1,'A'),($2,'B')`, hashA, hashB)
	must(t, err)
	must(t, e.svc.DB.QueryRow(ctx, `select id from `+schema+`.links where token_hash = $1`, hashA).Scan(&linkAID))
	must(t, e.svc.DB.QueryRow(ctx, `select id from `+schema+`.links where token_hash = $1`, hashB).Scan(&linkBID))
	_, err = e.svc.DB.Exec(ctx, `insert into `+schema+`.secrets(link_id, note) values ($1,'hello-a'),($2,'hello-b')`, linkAID, linkBID)
	must(t, err)
	return app.ID, tokA, tokB
}

func publicRT(t *testing.T, e *env, appID, linkTok string) *client {
	tok, _, err := auth.NewKeyRing(e.svc.Cfg.Secret, "").SignAppTokenWithLinkEpoch("", appID, e.wsA.ID, linkTok, e.svc.SharesEpoch(ctx, e.wsA.ID))
	must(t, err)
	c := e.anon()
	c.bearer = tok
	return c
}

func (c *client) upload(t *testing.T, appID, action, field string, contentType string, body []byte) int {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	w.WriteField("action", action)
	w.WriteField("field", field)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="clip.webm"`)
	h.Set("Content-Type", contentType)
	part, _ := w.CreatePart(h)
	part.Write(body)
	w.Close()
	u := c.e.srv.URL + scopedAppAPI("ws-a", "link-lab", "/uploads?action="+action+"&field="+field)
	req, _ := http.NewRequest("POST", u, &buf)
	req.Header.Set("Authorization", "Bearer "+c.bearer)
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, _ := http.DefaultClient.Do(req)
	if res != nil {
		if res.StatusCode >= 400 {
			var dbg map[string]any
			json.NewDecoder(res.Body).Decode(&dbg)
			res.Body.Close()
			t.Logf("upload %d: %v", res.StatusCode, dbg)
			return res.StatusCode
		}
		res.Body.Close()
		return res.StatusCode
	}
	return 0
}

func TestCapabilityLinkAndUploads(t *testing.T) {
	e := setup(t)
	appID, tokA, tokB := publishLinkLab(t, e)

	rtA := publicRT(t, e, appID, tokA)
	var rows struct {
		Rows []map[string]any `json:"rows"`
	}
	var dbg map[string]any
	if st := rtA.do("POST", scopedAppAPI("ws-a", "link-lab", "/queries/mine"), map[string]any{}, &dbg); st != 200 {
		t.Fatalf("token A read: status=%d body=%v", st, dbg)
	}
	rows.Rows = nil
	if b, ok := dbg["rows"].([]any); ok {
		for _, r := range b {
			if m, ok := r.(map[string]any); ok {
				rows.Rows = append(rows.Rows, m)
			}
		}
	}
	if len(rows.Rows) != 1 || rows.Rows[0]["note"] != "hello-a" {
		t.Fatalf("token A read rows=%v", rows.Rows)
	}
	if st := publicRT(t, e, appID, "bad-token").do("POST", scopedAppAPI("ws-a", "link-lab", "/queries/mine"), map[string]any{}, &rows); st != 200 {
		t.Fatalf("bad token status: %d", st)
	}
	if len(rows.Rows) != 0 {
		t.Fatalf("bad token should see nothing, got %v", rows.Rows)
	}
	rtB := publicRT(t, e, appID, tokB)
	if st := rtB.do("POST", scopedAppAPI("ws-a", "link-lab", "/queries/mine"), map[string]any{}, &rows); st != 200 || len(rows.Rows) != 1 || rows.Rows[0]["note"] != "hello-b" {
		t.Fatalf("token B isolation: %v", rows.Rows)
	}
	big := make([]byte, 5000)
	if st := rtA.upload(t, appID, "upload_clip", "clip_id", "text/plain", big); st != 400 {
		t.Fatalf("wrong mime: %d", st)
	}
	if st := rtA.upload(t, appID, "upload_clip", "clip_id", "audio/webm", make([]byte, 70000)); st != 400 {
		t.Fatalf("oversize: %d", st)
	}
	if st := rtA.upload(t, appID, "upload_clip", "clip_id", "audio/webm", minimalWebM); st != 200 {
		t.Fatalf("ok upload: %d", st)
	}
	anonNoLink, _, err := auth.NewKeyRing(e.svc.Cfg.Secret, "").SignAppTokenWithLinkEpoch("", appID, e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
	must(t, err)
	nc := e.anon()
	nc.bearer = anonNoLink
	if st := nc.upload(t, appID, "upload_clip", "clip_id", "audio/webm", minimalWebM); st != 403 {
		t.Fatalf("anonymous upload without link token: want 403, got %d", st)
	}
	if st := e.anon().do("POST", "/api/v1/public/w/ws-a/apps/link-lab/token", map[string]any{"link_token": "not-a-real-token"}, nil); st != 403 {
		t.Fatalf("bad link token on public mint: want 403, got %d", st)
	}
}

func TestPublicCallEnforcesCapabilityLink(t *testing.T) {
	e := setup(t)
	_, tokA, _ := publishLinkLab(t, e)

	var dbg map[string]any
	// A direct public query must enforce the capability-link gate, not just the
	// app-token mint path.
	if st := e.anon().do("POST", "/api/v1/public/w/ws-a/apps/link-lab/queries/mine", map[string]any{}, &dbg); st != 403 {
		t.Fatalf("public query without a link token: want 403, got %d (%v)", st, dbg)
	}
	if st := e.anon().do("POST", "/api/v1/public/w/ws-a/apps/link-lab/queries/mine", map[string]any{"link_token": "not-a-real-token"}, &dbg); st != 403 {
		t.Fatalf("public query with a bad link token: want 403, got %d (%v)", st, dbg)
	}
	var out struct {
		Rows []map[string]any `json:"rows"`
	}
	if st := e.anon().do("POST", "/api/v1/public/w/ws-a/apps/link-lab/queries/mine", map[string]any{"link_token": tokA}, &out); st != 200 {
		t.Fatalf("public query with a valid link token: status=%d", st)
	}
	if len(out.Rows) != 1 || out.Rows[0]["note"] != "hello-a" {
		t.Fatalf("public query rows=%v", out.Rows)
	}
}
