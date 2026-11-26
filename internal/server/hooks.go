package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// gitHook is the push-to-deploy webhook stub. It verifies a GitHub-style
// X-Hub-Signature-256 HMAC, matches the pushed repository to apps whose last
// publish recorded that repo_url and queues a deploy row per app. A build worker
// (not part of the MVP) would check out the commit and run `flutics publish`.
func (s *Server) gitHook(w http.ResponseWriter, r *http.Request) {
	secret := s.Svc.Cfg.GitWebhookSecret
	if secret == "" {
		writeJSON(w, 503, map[string]any{"error": "git webhook is not configured (set FLUTICS_GIT_WEBHOOK_SECRET)"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 5<<20))
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": "could not read body"})
		return
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	want := "sha256=" + hex.EncodeToString(m.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(r.Header.Get("X-Hub-Signature-256"))) {
		writeJSON(w, 401, map[string]any{"error": "invalid signature"})
		return
	}
	if ev := r.Header.Get("X-GitHub-Event"); ev != "" && ev != "push" {
		writeJSON(w, 202, map[string]any{"ignored": ev})
		return
	}
	var p struct {
		Ref        string `json:"ref"`
		After      string `json:"after"`
		Repository struct {
			FullName string `json:"full_name"`
			CloneURL string `json:"clone_url"`
			HTMLURL  string `json:"html_url"`
			SSHURL   string `json:"ssh_url"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		writeJSON(w, 400, map[string]any{"error": "invalid payload"})
		return
	}
	ctx := r.Context()
	norm := func(u string) string { return strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(u), "/"), ".git") }
	candidates := []string{norm(p.Repository.CloneURL), norm(p.Repository.HTMLURL), norm(p.Repository.SSHURL)}
	rows, err := s.Svc.DB.Query(ctx, `select id, workspace_id, slug from flutics.apps
		where lower(trim(trailing '/' from regexp_replace(coalesce(repo_url,''), '\.git$', ''))) = any($1)`, candidates)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "internal error"})
		return
	}
	type hit struct{ id, ws, slug string }
	hits := []hit{}
	for rows.Next() {
		var h hit
		rows.Scan(&h.id, &h.ws, &h.slug)
		hits = append(hits, h)
	}
	rows.Close()
	// GitHub redelivers on timeouts, possibly to another instance: the
	// delivery id makes the insert idempotent.
	delivery := r.Header.Get("X-GitHub-Delivery")
	var deliveryID any
	if delivery != "" {
		deliveryID = delivery
	}
	queued := []string{}
	for _, h := range hits {
		s.Svc.DB.Exec(ctx, `insert into flutics.deploys(workspace_id, app_id, trigger, status, repo, ref, sha, payload, delivery_id, org_id)
			values ($1,$2,'git','queued',$3,$4,$5,$6,$7,(select w.org_id from flutics.workspaces w where w.id = $1))
			on conflict do nothing`, h.ws, h.id, p.Repository.FullName, p.Ref, p.After, json.RawMessage(body), deliveryID)
		queued = append(queued, h.slug)
	}
	if len(hits) == 0 {
		oid, _ := s.Svc.OrgID(ctx)
		s.Svc.DB.Exec(ctx, `insert into flutics.deploys(trigger, status, repo, ref, sha, delivery_id, org_id) values ('git','unmatched',$1,$2,$3,$4,$5) on conflict do nothing`,
			p.Repository.FullName, p.Ref, p.After, deliveryID, oid.String())
	}
	writeJSON(w, 202, map[string]any{"queued": queued, "sha": p.After})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
