package core

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Record comments and the notifications inbox. A comment belongs to one row of
// one app table. Reading or writing it needs the app access the caller already
// has and a row the caller's own RLS lets them see, so comments never reveal
// that a hidden row exists or what was said on it.

const (
	maxCommentBody = 4000
	maxMentions    = 20
	commentRate    = "30/min" // per user and app
)

var mentionRe = regexp.MustCompile(`@([A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,})`)

type Comment struct {
	ID         string     `json:"id"`
	AuthorID   string     `json:"author_id"`
	AuthorName string     `json:"author_name"`
	Body       string     `json:"body"`
	CreatedAt  time.Time  `json:"created_at"`
	EditedAt   *time.Time `json:"edited_at"`
}

type Notification struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	ActorName string     `json:"actor_name"`
	Body      string     `json:"body"`
	AppName   string     `json:"app_name"`
	AppURL    string     `json:"app_url"`
	Table     string     `json:"table"`
	RecordID  string     `json:"record_id"`
	CreatedAt time.Time  `json:"created_at"`
	ReadAt    *time.Time `json:"read_at"`
}

// commentIdentity returns userID's identity in the app, if that user may open it.
func (s *Service) commentIdentity(ctx context.Context, rt *appRuntime, userID string) (*Identity, error) {
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.Status != "active" || u.Kind != "internal" {
		return nil, errf(403, "this user cannot use comments")
	}
	perms, err := rbac.Effective(ctx, s.DB, u.ID, rt.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if !perms.Has(rbac.AppsRead) && !s.UserHasShareOnApp(ctx, u.ID, rt.AppID) {
		return nil, errf(403, "missing permission %s", rbac.AppsRead)
	}
	return s.LoadIdentityForUser(ctx, u, rt.WorkspaceID)
}

// rowVisible reports whether the row exists and passes the identity's RLS.
func (s *Service) rowVisible(ctx context.Context, rt *appRuntime, id *Identity, table, recordID string) (bool, error) {
	tx, err := s.beginSession(ctx, rt, id, true, 0)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var ok bool
	err = tx.QueryRow(ctx, "select exists(select 1 from "+manifest.QuoteIdent(rt.Schema)+"."+manifest.QuoteIdent(table)+" where id = ($1::text)::uuid)", recordID).Scan(&ok)
	return ok, err
}

func (s *Service) commentTarget(ctx context.Context, appID, userID, table, recordID string) (*appRuntime, *Identity, error) {
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil, nil, err
	}
	if rt.M.Table(table) == nil {
		return nil, nil, errf(404, "%s has no table %q", rt.Slug, table)
	}
	if _, err := uuid.Parse(recordID); err != nil {
		return nil, nil, errf(400, "record id must be a uuid")
	}
	id, err := s.commentIdentity(ctx, rt, userID)
	if err != nil {
		return nil, nil, err
	}
	ok, err := s.rowVisible(ctx, rt, id, table, recordID)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, errNotFoundRow()
	}
	return rt, id, nil
}

func (s *Service) ListComments(ctx context.Context, appID, userID, table, recordID string) ([]*Comment, error) {
	if _, _, err := s.commentTarget(ctx, appID, userID, table, recordID); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `select c.id, c.author_id, u.name, c.body, c.created_at, c.edited_at
		from flutics.record_comments c join flutics.users u on u.id = c.author_id
		where c.app_id = $1 and c.table_name = $2 and c.record_id = $3 and c.deleted_at is null
		order by c.created_at, c.id limit 500`, appID, table, recordID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Comment{}
	for rows.Next() {
		c := &Comment{}
		if err := rows.Scan(&c.ID, &c.AuthorID, &c.AuthorName, &c.Body, &c.CreatedAt, &c.EditedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AddComment stores a comment and notifies each @email-mentioned workspace
// member who can see the row (so a mention never exposes a hidden record).
func (s *Service) AddComment(ctx context.Context, appID, userID, table, recordID, body string) (*Comment, error) {
	body = strings.TrimSpace(body)
	if body == "" || len(body) > maxCommentBody {
		return nil, errf(400, "comment must be 1 to %d characters", maxCommentBody)
	}
	rt, _, err := s.commentTarget(ctx, appID, userID, table, recordID)
	if err != nil {
		return nil, err
	}
	if err := s.rateLimit(ctx, "c:"+userID+":"+appID, commentRate); err != nil {
		return nil, err
	}
	var recipients []mentionRecipient
	seen := map[string]bool{userID: true}
	for i, m := range mentionRe.FindAllStringSubmatch(body, -1) {
		if i >= maxMentions {
			break
		}
		mu, err := s.FindUserByEmail(ctx, m[1])
		if err != nil || seen[mu.ID] || !s.IsMember(ctx, rt.WorkspaceID, mu.ID) {
			continue
		}
		seen[mu.ID] = true
		mid, err := s.commentIdentity(ctx, rt, mu.ID)
		if err != nil {
			continue
		}
		if ok, err := s.rowVisible(ctx, rt, mid, table, recordID); err != nil || !ok {
			continue
		}
		pref, locale := "in_app", ""
		_ = s.DB.QueryRow(ctx, `select notify_mentions, locale from flutics.user_prefs where user_id = $1`, mu.ID).Scan(&pref, &locale)
		if pref != "off" {
			recipients = append(recipients, mentionRecipient{mu.ID, mu.Email, pref == "email", locale})
		}
	}
	// Resolved before the transaction: with no sender address, email is skipped
	// but the in-app notification is still stored.
	from, ferr := s.defaultFromAddress(ctx, rt.WorkspaceID)
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	c := &Comment{Body: body}
	err = tx.QueryRow(ctx, `insert into flutics.record_comments (org_id, app_id, table_name, record_id, author_id, body)
		values ($1,$2,$3,$4,$5,$6) returning id, author_id, (select name from flutics.users where id = $5), created_at`,
		rt.OrgID, appID, table, recordID, userID, body).Scan(&c.ID, &c.AuthorID, &c.AuthorName, &c.CreatedAt)
	if err != nil {
		return nil, err
	}
	queued := 0
	for _, r := range recipients {
		if _, err := tx.Exec(ctx, `insert into flutics.notifications (org_id, user_id, kind, comment_id) values ($1,$2,'mention',$3)`,
			rt.OrgID, r.ID, c.ID); err != nil {
			return nil, err
		}
		if r.Email && ferr == nil {
			ok, err := s.enqueueMentionEmail(ctx, tx, rt, from, userID, r, c)
			if err != nil {
				return nil, err
			}
			if ok {
				queued++
			}
		}
	}
	if queued > 0 {
		cluster.Notify(ctx, tx, cluster.ChanEmail, "")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

// ownComment loads the live comment as its author; anyone else, a deleted
// comment or one on another record gets the same 404 (no existence leak).
func (s *Service) ownComment(ctx context.Context, appID, userID, table, recordID, commentID string) (*appRuntime, error) {
	if _, err := uuid.Parse(commentID); err != nil {
		return nil, errf(400, "comment id must be a uuid")
	}
	rt, _, err := s.commentTarget(ctx, appID, userID, table, recordID)
	if err != nil {
		return nil, err
	}
	var ok bool
	err = s.DB.QueryRow(ctx, `select exists(select 1 from flutics.record_comments where id = $1 and app_id = $2
		and table_name = $3 and record_id = $4 and author_id = $5 and deleted_at is null)`,
		commentID, appID, table, recordID, userID).Scan(&ok)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errf(404, "comment not found")
	}
	return rt, nil
}

// EditComment changes the body of the caller's own comment. It does not notify
// again: mentions are sent once, when the comment is added.
func (s *Service) EditComment(ctx context.Context, appID, userID, table, recordID, commentID, body string) (*Comment, error) {
	body = strings.TrimSpace(body)
	if body == "" || len(body) > maxCommentBody {
		return nil, errf(400, "comment must be 1 to %d characters", maxCommentBody)
	}
	rt, err := s.ownComment(ctx, appID, userID, table, recordID, commentID)
	if err != nil {
		return nil, err
	}
	c := &Comment{}
	err = s.DB.QueryRow(ctx, `update flutics.record_comments set body = $2, edited_at = now()
		where id = $1 and author_id = $3 and deleted_at is null
		returning id, author_id, (select name from flutics.users where id = $3), body, created_at, edited_at`,
		commentID, body, userID).Scan(&c.ID, &c.AuthorID, &c.AuthorName, &c.Body, &c.CreatedAt, &c.EditedAt)
	if noRows(err) {
		return nil, errf(404, "comment not found")
	}
	if err != nil {
		return nil, err
	}
	s.Audit(ctx, rt.WorkspaceID, userID, "", "comment.edit", commentID, map[string]any{"app": rt.Slug, "table": table, "record": recordID})
	return c, nil
}

// DeleteComment soft-deletes the caller's own comment; its mention
// notifications disappear from inboxes with it.
func (s *Service) DeleteComment(ctx context.Context, appID, userID, table, recordID, commentID string) error {
	rt, err := s.ownComment(ctx, appID, userID, table, recordID, commentID)
	if err != nil {
		return err
	}
	tag, err := s.DB.Exec(ctx, `update flutics.record_comments set deleted_at = now()
		where id = $1 and author_id = $2 and deleted_at is null`, commentID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errf(404, "comment not found")
	}
	s.Audit(ctx, rt.WorkspaceID, userID, "", "comment.delete", commentID, map[string]any{"app": rt.Slug, "table": table, "record": recordID})
	return nil
}

type mentionRecipient struct {
	ID, Address string
	Email       bool
	Locale      string
}

// defuse breaks "{{" so user text can never form a {{secret:name}} marker, which
// the send path would otherwise resolve into the mail.
func defuse(s string) string { return strings.ReplaceAll(s, "{{", "{ {") }

// enqueueMentionEmail queues the mention mail in the platform email outbox, so
// it uses the same sender, quota, rate limit and retries as app email. A
// workspace over its daily quota just skips the mail; the inbox entry stays.
func (s *Service) enqueueMentionEmail(ctx context.Context, tx pgx.Tx, rt *appRuntime, from, authorID string, r mentionRecipient, c *Comment) (bool, error) {
	if err := s.checkEmailDailyQuota(ctx, tx, rt.WorkspaceID, 1); err != nil {
		if e, ok := AsError(err); ok && e.Status == 429 {
			return false, nil
		}
		return false, err
	}
	copy := emailStrings(ResolveLocale(r.Locale, ""))
	subject := defuse(strings.NewReplacer("{{actor}}", c.AuthorName, "{{app}}", rt.Name).Replace(copy.mentionSubj))
	text := defuse(strings.NewReplacer("{{actor}}", c.AuthorName, "{{app}}", rt.Name).Replace(copy.mentionText)+c.Body) + "\n\n" + s.ShellAppURL(ctx, rt.WorkspaceSlug, rt.Slug)
	tag, err := tx.Exec(ctx, `insert into flutics.email_outbox(org_id, workspace_id, app_id, app_slug, action_id, idempotency_key,
		from_addr, to_addrs, subject, text_body, message_id, created_by)
		values ($1,$2,$3,$4,'comment.mention',$5,$6,$7,$8,$9,$10,$11) on conflict (workspace_id, idempotency_key) do nothing`,
		rt.OrgID, rt.WorkspaceID, rt.AppID, rt.Slug, "mention:"+c.ID+":"+r.ID, from, []string{strings.ToLower(r.Address)},
		subject, text, "<"+events.NewID()+"@flutics>", authorID)
	return err == nil && tag.RowsAffected() > 0, err
}

// ListNotifications returns the user's newest notifications and the unread count.
func (s *Service) ListNotifications(ctx context.Context, userID string) ([]*Notification, int, error) {
	rows, err := s.DB.Query(ctx, `select n.id, n.kind, au.name, c.body, a.name, w.slug, a.slug, c.table_name, c.record_id, n.created_at, n.read_at
		from flutics.notifications n
		join flutics.record_comments c on c.id = n.comment_id and c.deleted_at is null
		join flutics.users au on au.id = c.author_id
		join flutics.apps a on a.id = c.app_id
		join flutics.workspaces w on w.id = a.workspace_id
		join flutics.workspace_members wm on wm.workspace_id = w.id and wm.user_id = n.user_id
		where n.user_id = $1 order by n.created_at desc limit 50`, userID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*Notification{}
	for rows.Next() {
		n := &Notification{}
		var wsSlug, appSlug string
		if err := rows.Scan(&n.ID, &n.Kind, &n.ActorName, &n.Body, &n.AppName, &wsSlug, &appSlug, &n.Table, &n.RecordID, &n.CreatedAt, &n.ReadAt); err != nil {
			return nil, 0, err
		}
		n.AppURL = s.ShellAppURL(ctx, wsSlug, appSlug)
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var unread int // same membership filter as the list, so a removed member sees nothing
	err = s.DB.QueryRow(ctx, `select count(*) from flutics.notifications n
		join flutics.record_comments c on c.id = n.comment_id and c.deleted_at is null join flutics.apps a on a.id = c.app_id
		join flutics.workspace_members wm on wm.workspace_id = a.workspace_id and wm.user_id = n.user_id
		where n.user_id = $1 and n.read_at is null`, userID).Scan(&unread)
	return out, unread, err
}

// MarkNotificationsRead marks the given ids (or all, when ids is empty) read.
func (s *Service) MarkNotificationsRead(ctx context.Context, userID string, ids []string) error {
	for _, id := range ids {
		if _, err := uuid.Parse(id); err != nil {
			return errf(400, "invalid notification id")
		}
	}
	_, err := s.DB.Exec(ctx, `update flutics.notifications set read_at = now()
		where user_id = $1 and read_at is null and (coalesce(cardinality($2::uuid[]), 0) = 0 or id = any($2::uuid[]))`, userID, ids)
	return err
}
