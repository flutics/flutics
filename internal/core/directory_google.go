package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"
)

// GoogleDirectoryAPI lists users and groups (overridable in tests).
var GoogleDirectoryAPI = "https://admin.googleapis.com/admin/directory/v1"

// GoogleOAuthTokenURL is the OAuth token endpoint (tests may override before sync).
var GoogleOAuthTokenURL = "https://oauth2.googleapis.com/token"

const (
	googleDirectoryRunTimeout  = 5 * time.Minute
	googleDirectoryHTTPTimeout = 60 * time.Second
	googleDirectoryMaxPages    = 200
	googleDirectoryReadLimit   = 1 << 20
	googleDirectoryErrLimit    = 512
)

var googleDirectoryScopes = []string{
	"https://www.googleapis.com/auth/admin.directory.user.readonly",
	"https://www.googleapis.com/auth/admin.directory.group.readonly",
	"https://www.googleapis.com/auth/admin.directory.group.member.readonly",
}

type googleSA struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

type googleUser struct {
	ID           string `json:"id"`
	PrimaryEmail string `json:"primaryEmail"`
	Name         struct {
		FullName string `json:"fullName"`
	} `json:"name"`
	Suspended bool `json:"suspended"`
}

type googleGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type googleMember struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Type  string `json:"type"`
}

func googleOAuthTokenURL() string {
	return GoogleOAuthTokenURL
}

// GoogleDirectoryRunTimeout is the per-run timeout for directory sync (API + job).
func GoogleDirectoryRunTimeout() time.Duration {
	return googleDirectoryRunTimeout
}

// RunGoogleDirectorySync pulls users and groups for one workspace.
// When forceSweep is true, the large-removal safety guard is bypassed once (manual run-now only).
func (s *Service) RunGoogleDirectorySync(ctx context.Context, wsID string, forceSweep bool) error {
	ctx, cancel := context.WithTimeout(ctx, googleDirectoryRunTimeout)
	defer cancel()

	cfg, err := s.GetDirectorySync(ctx, wsID, true)
	if err != nil {
		return err
	}
	if !cfg.Enabled || !cfg.HasCredentials || cfg.AdminEmail == "" {
		return errf(400, "directory sync is not configured")
	}
	w, err := s.GetWorkspace(ctx, wsID)
	if err != nil {
		return err
	}
	var sa googleSA
	if err := json.Unmarshal([]byte(cfg.Credentials), &sa); err != nil || sa.ClientEmail == "" || sa.PrivateKey == "" {
		return errf(400, "invalid service account JSON")
	}
	customer := cfg.Customer
	if customer == "" {
		customer = "my_customer"
	}
	ts := (&jwt.Config{
		Email:      sa.ClientEmail,
		PrivateKey: []byte(sa.PrivateKey),
		Scopes:     googleDirectoryScopes,
		TokenURL:   googleOAuthTokenURL(),
		Subject:    cfg.AdminEmail,
	}).TokenSource(ctx)
	hc := oauth2.NewClient(ctx, ts)
	hc.Timeout = googleDirectoryHTTPTimeout

	users, err := googleListUsers(ctx, hc, customer)
	if err != nil {
		s.recordDirectorySyncRun(ctx, wsID, nil, err)
		return err
	}
	groups, err := googleListGroups(ctx, hc, customer)
	if err != nil {
		s.recordDirectorySyncRun(ctx, wsID, nil, err)
		return err
	}
	stats, err := s.applyGoogleDirectory(ctx, w, users, groups, hc, forceSweep)
	s.recordDirectorySyncRun(ctx, wsID, stats, err)
	return err
}

func googleListUsers(ctx context.Context, hc *http.Client, customer string) ([]googleUser, error) {
	out := []googleUser{}
	page := ""
	seenTokens := map[string]bool{}
	for pageNum := 0; pageNum < googleDirectoryMaxPages; pageNum++ {
		if page != "" {
			if seenTokens[page] {
				return nil, fmt.Errorf("google directory users: repeated page token")
			}
			seenTokens[page] = true
		}
		q := url.Values{"customer": {customer}, "maxResults": {"500"}, "orderBy": {"email"}}
		if page != "" {
			q.Set("pageToken", page)
		}
		var body struct {
			Users         []googleUser `json:"users"`
			NextPageToken string       `json:"nextPageToken"`
		}
		if err := googleGET(ctx, hc, "/users?"+q.Encode(), &body); err != nil {
			return nil, err
		}
		out = append(out, body.Users...)
		page = body.NextPageToken
		if page == "" {
			break
		}
	}
	if page != "" {
		return nil, fmt.Errorf("google directory users: page limit exceeded")
	}
	return out, nil
}

func googleListGroups(ctx context.Context, hc *http.Client, customer string) ([]googleGroup, error) {
	out := []googleGroup{}
	page := ""
	seenTokens := map[string]bool{}
	for pageNum := 0; pageNum < googleDirectoryMaxPages; pageNum++ {
		if page != "" {
			if seenTokens[page] {
				return nil, fmt.Errorf("google directory groups: repeated page token")
			}
			seenTokens[page] = true
		}
		q := url.Values{"customer": {customer}, "maxResults": {"200"}}
		if page != "" {
			q.Set("pageToken", page)
		}
		var body struct {
			Groups        []googleGroup `json:"groups"`
			NextPageToken string        `json:"nextPageToken"`
		}
		if err := googleGET(ctx, hc, "/groups?"+q.Encode(), &body); err != nil {
			return nil, err
		}
		out = append(out, body.Groups...)
		page = body.NextPageToken
		if page == "" {
			break
		}
	}
	if page != "" {
		return nil, fmt.Errorf("google directory groups: page limit exceeded")
	}
	return out, nil
}

func googleListMembers(ctx context.Context, hc *http.Client, groupID string) ([]googleMember, error) {
	out := []googleMember{}
	page := ""
	seenTokens := map[string]bool{}
	for pageNum := 0; pageNum < googleDirectoryMaxPages; pageNum++ {
		if page != "" {
			if seenTokens[page] {
				return nil, fmt.Errorf("google directory members: repeated page token")
			}
			seenTokens[page] = true
		}
		q := url.Values{"maxResults": {"200"}}
		if page != "" {
			q.Set("pageToken", page)
		}
		var body struct {
			Members       []googleMember `json:"members"`
			NextPageToken string         `json:"nextPageToken"`
		}
		if err := googleGET(ctx, hc, "/groups/"+url.PathEscape(groupID)+"/members?"+q.Encode(), &body); err != nil {
			return nil, err
		}
		out = append(out, body.Members...)
		page = body.NextPageToken
		if page == "" {
			break
		}
	}
	if page != "" {
		return nil, fmt.Errorf("google directory members: page limit exceeded")
	}
	return out, nil
}

func googleGET(ctx context.Context, hc *http.Client, path string, out any) error {
	u := strings.TrimRight(GoogleDirectoryAPI, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("google directory API %s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, googleDirectoryReadLimit)).Decode(out)
}

func (s *Service) isWorkspaceOwner(ctx context.Context, wsID, userID string) bool {
	ownerRole := s.BuiltinRoleID(ctx, "Owner")
	if ownerRole == "" {
		return false
	}
	var ok bool
	s.DB.QueryRow(ctx, `select exists(select 1 from flutics.role_bindings where workspace_id = $1 and subject_type = 'user' and subject_id = $2 and role_id = $3)`,
		wsID, userID, ownerRole).Scan(&ok)
	return ok
}

func (s *Service) countUserWorkspaces(ctx context.Context, userID string) int {
	var n int
	s.DB.QueryRow(ctx, `select count(*) from flutics.workspace_members where user_id = $1`, userID).Scan(&n)
	return n
}

func (s *Service) hasGoogleWorkspaceMembership(ctx context.Context, wsID, userID string) bool {
	var ok bool
	s.DB.QueryRow(ctx, `select exists(select 1 from flutics.workspace_members where workspace_id = $1 and user_id = $2 and source = 'google')`, wsID, userID).Scan(&ok)
	return ok
}

func googleSweepWouldAbort(memberCount, wouldChange int) bool {
	if wouldChange == 0 {
		return false
	}
	pct := (memberCount*20 + 99) / 100
	threshold := pct
	if threshold < 5 {
		threshold = 5
	}
	return wouldChange > threshold
}

func (s *Service) suspendForDirectory(ctx context.Context, userID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `update flutics.users set status = 'suspended', directory_suspended = true where id = $1`, userID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return s.afterUserStatusChange(ctx, userID, "suspended")
}

func (s *Service) reactivateFromDirectory(ctx context.Context, userID string) error {
	var dirSusp bool
	if err := s.DB.QueryRow(ctx, `select directory_suspended from flutics.users where id = $1`, userID).Scan(&dirSusp); err != nil {
		return err
	}
	if !dirSusp {
		return nil
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `update flutics.users set status = 'active', directory_suspended = false where id = $1`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func reloadWorkspaceMembers(ctx context.Context, s *Service, wsID string) (map[string]bool, error) {
	out := map[string]bool{}
	mrows, err := s.DB.Query(ctx, `select user_id from flutics.workspace_members where workspace_id = $1`, wsID)
	if err != nil {
		return nil, err
	}
	for mrows.Next() {
		var uid string
		if err := mrows.Scan(&uid); err != nil {
			mrows.Close()
			return nil, err
		}
		out[uid] = true
	}
	mrows.Close()
	return out, nil
}

func (s *Service) applyGoogleDirectory(ctx context.Context, w *Workspace, users []googleUser, groups []googleGroup, hc *http.Client, forceSweep bool) (map[string]any, error) {
	if len(users) == 0 {
		return nil, errors.New("google directory returned no users; sync aborted")
	}

	memberRole := s.BuiltinRoleID(ctx, "Member")
	activeGoogle := map[string]bool{}
	wsMembers := map[string]bool{}
	mrows, err := s.DB.Query(ctx, `select user_id from flutics.workspace_members where workspace_id = $1`, w.ID)
	if err != nil {
		return nil, err
	}
	for mrows.Next() {
		var uid string
		if err := mrows.Scan(&uid); err != nil {
			mrows.Close()
			return nil, err
		}
		wsMembers[uid] = true
	}
	mrows.Close()

	userStats := struct{ upserted, suspended, removed int }{}

	for _, gu := range users {
		email := strings.ToLower(strings.TrimSpace(gu.PrimaryEmail))
		if email == "" {
			continue
		}
		ext := gu.ID
		name := gu.Name.FullName
		if name == "" {
			name = strings.Split(email, "@")[0]
		}
		u, err := s.FindUserByEmail(ctx, email)
		if err != nil {
			if err != ErrNotFound {
				return nil, err
			}
			u, err = s.CreateUser(ctx, w.OrgID, email, name, "", "google", &ext)
			if err != nil {
				return nil, err
			}
			userStats.upserted++
		} else {
			if u.OrgID != w.OrgID {
				continue
			}
			if u.Source != "google" {
				continue
			}
			if u.ExternalID == nil || *u.ExternalID != ext {
				s.DB.Exec(ctx, `update flutics.users set external_id = $2 where id = $1 and source = 'google'`, u.ID, ext)
			}
		}

		if s.IsInstanceAdmin(ctx, u.ID) || s.isWorkspaceOwner(ctx, w.ID, u.ID) {
			if !gu.Suspended {
				activeGoogle[u.ID] = true
			}
			continue
		}

		if gu.Suspended {
			if u.Status == "active" && s.hasGoogleWorkspaceMembership(ctx, w.ID, u.ID) {
				if err := s.suspendForDirectory(ctx, u.ID); err != nil {
					return nil, err
				}
				userStats.suspended++
			}
			continue
		}
		activeGoogle[u.ID] = true
		if u.Status == "suspended" && s.hasGoogleWorkspaceMembership(ctx, w.ID, u.ID) {
			if err := s.reactivateFromDirectory(ctx, u.ID); err != nil {
				return nil, err
			}
		}
		if !s.IsMember(ctx, w.ID, u.ID) {
			if err := s.AddMember(ctx, w.ID, u.ID, "google"); err != nil {
				return nil, err
			}
			s.SetSubjectRoles(ctx, w.ID, "user", u.ID, []string{memberRole})
			userStats.upserted++
		}
	}

	type sweepRow struct {
		id, status string
	}
	var googleMembers []sweepRow
	rows, err := s.DB.Query(ctx, `select u.id, u.status from flutics.users u
		join flutics.workspace_members wm on wm.user_id = u.id
		where wm.workspace_id = $1 and wm.source = 'google'`, w.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r sweepRow
		if err := rows.Scan(&r.id, &r.status); err != nil {
			rows.Close()
			return nil, err
		}
		googleMembers = append(googleMembers, r)
	}
	rows.Close()

	var wouldChange int
	for _, r := range googleMembers {
		if activeGoogle[r.id] || r.status != "active" {
			continue
		}
		if s.IsInstanceAdmin(ctx, r.id) || s.isWorkspaceOwner(ctx, w.ID, r.id) {
			continue
		}
		wouldChange++
	}
	if !forceSweep && googleSweepWouldAbort(len(googleMembers), wouldChange) {
		return nil, fmt.Errorf("directory sync would remove or suspend %d of %d google-sourced members; sync aborted", wouldChange, len(googleMembers))
	}

	for _, r := range googleMembers {
		if activeGoogle[r.id] || r.status != "active" {
			continue
		}
		if s.IsInstanceAdmin(ctx, r.id) || s.isWorkspaceOwner(ctx, w.ID, r.id) {
			continue
		}
		if s.countUserWorkspaces(ctx, r.id) <= 1 {
			if err := s.suspendForDirectory(ctx, r.id); err != nil {
				return nil, err
			}
			userStats.suspended++
		} else {
			if err := s.RemoveMember(ctx, w.ID, r.id); err != nil && err != ErrNotFound {
				return nil, err
			}
			userStats.removed++
		}
	}

	wsMembers, err = reloadWorkspaceMembers(ctx, s, w.ID)
	if err != nil {
		return nil, err
	}
	groupStats := struct{ groups, members int }{}
	gs, err := s.ListGroups(ctx, w.ID)
	if err != nil {
		return nil, err
	}
	byExt := map[string]*Group{}
	for _, g := range gs {
		if g.ExternalID != nil {
			byExt[*g.ExternalID] = g
		}
	}

	for _, gg := range groups {
		g := byExt[gg.ID]
		if g == nil {
			ext := gg.ID
			g, err = s.CreateGroup(ctx, w.ID, gg.Name, "", "google", &ext)
			if err != nil {
				return nil, err
			}
			byExt[gg.ID] = g
			groupStats.groups++
		} else if g.Source != "google" {
			continue
		} else if g.Name != gg.Name {
			s.UpdateGroup(ctx, w.ID, g.ID, &gg.Name, nil)
		}
		members, err := googleListMembers(ctx, hc, gg.ID)
		if err != nil {
			return nil, err
		}
		want := []string{}
		for _, m := range members {
			if m.Type != "USER" {
				continue
			}
			email := strings.ToLower(m.Email)
			if email == "" {
				continue
			}
			u, err := s.FindUserByEmail(ctx, email)
			if err != nil {
				continue
			}
			if !activeGoogle[u.ID] && !wsMembers[u.ID] {
				continue
			}
			want = append(want, u.ID)
		}
		if err := s.SetGroupMembers(ctx, w.ID, g.ID, want, true); err != nil {
			return nil, err
		}
		groupStats.members += len(want)
	}

	return map[string]any{
		"users_upserted": userStats.upserted, "users_suspended": userStats.suspended, "users_removed": userStats.removed,
		"groups_synced": groupStats.groups, "group_memberships": groupStats.members,
	}, nil
}

// DirectorySyncJob runs enabled workspace syncs under a cluster advisory lock.
func (s *Service) DirectorySyncJob(ctx context.Context) error {
	ok, err := db.TryWithLock(ctx, s.DB, db.LockDirectorySync, func(*pgxpool.Conn) error {
		rows, err := s.DB.Query(ctx, `select workspace_id from flutics.directory_syncs where enabled and credentials_enc is not null and admin_email <> ''`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var wsID string
			if err := rows.Scan(&wsID); err != nil {
				return err
			}
			var due bool
			s.DB.QueryRow(ctx, `select last_run_at is null or last_run_at + make_interval(secs => sync_every_seconds) <= now() from flutics.directory_syncs where workspace_id = $1`, wsID).Scan(&due)
			if !due {
				continue
			}
			runCtx, cancel := context.WithTimeout(ctx, googleDirectoryRunTimeout)
			err := s.RunGoogleDirectorySync(runCtx, wsID, false)
			cancel()
			if err != nil {
				slog.WarnContext(ctx, "directory sync failed", "workspace_id", wsID, "err", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !ok {
		slog.DebugContext(ctx, "directory sync job skipped; another instance holds the lock")
	}
	return nil
}
