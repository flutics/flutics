package core

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/flutics/flutics/internal/rbac"
)

const (
	maxRealtimeSubs = 20  // per stream
	realtimeBatch   = 100 // rows per read, over all topics
	// realtimeReplay is how old a cursor may be. It is short of the hour rows are
	// kept, by more than a stream lives, so a replay never meets pruned rows.
	realtimeReplay = 50 * time.Minute
	// realtimeMinRead spaces the reads of a stream, combining wake-ups.
	realtimeMinRead = time.Second

	maxRealtimeUserStreams = 10  // per instance
	maxRealtimeOrgStreams  = 200 // per instance, so one org cannot take every slot
	maxRealtimeStreams     = 1000
)

// realtimeHeartbeat is how often a stream reads without a wake-up, in case one
// was lost, and shows the client it is alive. A variable for tests.
var realtimeHeartbeat = 20 * time.Second

// RealtimeSubscription is one requested or accepted topic. A cursor is the last
// seq seen and a time before which no later message was created.
type RealtimeSubscription struct {
	Channel string `json:"channel"`
	Key     string `json:"key,omitempty"`
	Cursor  string `json:"cursor,omitempty"`
}

// RealtimeMessage is one delivered message.
type RealtimeMessage struct {
	Channel string          `json:"channel"`
	Key     string          `json:"key,omitempty"`
	ID      int64           `json:"id"`
	Data    json.RawMessage `json:"data"`
	Cursor  string          `json:"cursor"`
}

func cursorAt(seq int64, at time.Time) string {
	return strconv.FormatInt(seq, 10) + "." + strconv.FormatInt(at.Unix(), 10)
}

// parseCursor reports whether a replay can start at c. Cursors are not signed:
// every read is limited to the app, the topic and the caller's current access.
func parseCursor(c string, now time.Time) (int64, bool) {
	a, b, _ := strings.Cut(c, ".")
	seq, err1 := strconv.ParseInt(a, 10, 64)
	at, err2 := strconv.ParseInt(b, 10, 64)
	return seq, err1 == nil && err2 == nil && seq >= 0 && now.Sub(time.Unix(at, 0)) <= realtimeReplay
}

type realtimeTopic struct {
	channel, key string
	after        int64
}

// RealtimeStream follows up to maxRealtimeSubs topics of one app for one user.
type RealtimeStream struct {
	s             *Service
	appID, userID string
	orgID         string
	topics        map[string]*realtimeTopic // by topic name
	wake          chan struct{}
	mu            sync.Mutex
	dirty         map[string]bool // topics to read

	// Accepted are the subscriptions the caller may follow, with their start
	// cursors. Gaps are those among them that may have missed messages.
	Accepted, Gaps []RealtimeSubscription
}

// realtimeHub counts the open streams and finds those a notification wakes.
type realtimeHub struct {
	mu     sync.Mutex
	topics map[string]map[*RealtimeStream]bool
	open   int
	users  map[string]int // open streams by user
	orgs   map[string]int // open streams by org
}

func (h *realtimeHub) acquire(orgID, userID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.open >= maxRealtimeStreams || h.users[userID] >= maxRealtimeUserStreams || h.orgs[orgID] >= maxRealtimeOrgStreams {
		return &Error{Status: 429, Code: "rate_limited", Msg: "too many open realtime streams", RetryAfter: 30}
	}
	if h.users == nil {
		h.users = map[string]int{}
	}
	if h.orgs == nil {
		h.orgs = map[string]int{}
	}
	h.open++
	h.users[userID]++
	h.orgs[orgID]++
	return nil
}

// WakeRealtime wakes the streams following a topic. An empty topic, sent after a
// listener reconnect, wakes them all.
func (s *Service) WakeRealtime(topic string) {
	s.realtime.mu.Lock()
	defer s.realtime.mu.Unlock()
	wake := func(name string) {
		for st := range s.realtime.topics[name] {
			st.mark(name)
		}
	}
	if topic != "" {
		wake(topic)
		return
	}
	for name := range s.realtime.topics {
		wake(name)
	}
}

func (st *RealtimeStream) mark(topic string) {
	st.mu.Lock()
	st.dirty[topic] = true
	st.mu.Unlock()
	select {
	case st.wake <- struct{}{}:
	default:
	}
}

// realtimeIdentity returns the identity of a user who may open the app now.
func (s *Service) realtimeIdentity(ctx context.Context, rt *appRuntime, userID string) (*Identity, error) {
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.Status != "active" || u.Kind == "external" {
		return nil, errf(403, "this user cannot subscribe")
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

// authorizeChannel reports whether the channel's authorize select returns a row,
// run read-only under the app role as the caller. A channel without one is open
// to everyone who can open the app.
func (s *Service) authorizeChannel(ctx context.Context, rt *appRuntime, id *Identity, channel, key string) (bool, error) {
	ch := rt.M.Channel(channel)
	if ch == nil {
		return false, errf(404, "channel %q is not declared in %s's manifest", channel, rt.Slug)
	}
	switch {
	case ch.Key && !cacheKeyRe.MatchString(key):
		return false, errf(400, "channel %s: key must match %s", channel, cacheKeyRe)
	case !ch.Key && key != "":
		return false, errf(400, "channel %s has no keys", channel)
	}
	if ch.Require != "" && !identityHasGroup(id, ch.Require) {
		return false, nil
	}
	ca := rt.C.Authorize[channel]
	if ca == nil {
		return true, nil
	}
	values := map[string]string{"user_id": id.UserID, "user_email": id.Email, "key": key}
	params := []any{}
	for _, name := range ca.Params {
		params = append(params, values[name])
	}
	_, _, timeout := s.effectiveQueryLimits(ctx, rt.WorkspaceID, nil)
	tx, err := s.beginSession(ctx, rt, id, true, timeout)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var ok bool
	if err := tx.QueryRow(ctx, fmt.Sprintf("select exists(select 1 from (%s\n) a)", ca.SQL), params...).Scan(&ok); err != nil {
		// A select that fails for this key or this app (bad value, too many rows,
		// bad SQL or grant, raised by a function) refuses this channel only.
		// Anything else may pass, so it stays a server error.
		var pe *pgconn.PgError
		if errors.As(err, &pe) && slices.Contains([]string{"21", "22", "42", "P0"}, pe.Code[:2]) {
			slog.Warn("channel authorize failed", "app", rt.Slug, "channel", channel, "code", pe.Code)
			return false, nil
		}
		return false, err
	}
	return ok, nil
}

// OpenRealtime checks the subscriptions and fixes where each starts. A missing or
// old cursor starts at the topic's newest message and is a gap. A subscription
// that cannot be followed is left out, so one bad key does not stop the others;
// when none is left, the first reason is the error. The caller must Close the
// stream.
func (s *Service) OpenRealtime(ctx context.Context, appID, userID string, subs []RealtimeSubscription) (_ *RealtimeStream, err error) {
	if len(subs) == 0 || len(subs) > maxRealtimeSubs {
		return nil, errf(400, "subscribe takes 1 to %d subscriptions", maxRealtimeSubs)
	}
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil, err
	}
	id, err := s.realtimeIdentity(ctx, rt, userID)
	if err != nil {
		return nil, err
	}
	st := &RealtimeStream{s: s, appID: appID, userID: userID, orgID: rt.OrgID, topics: map[string]*realtimeTopic{},
		wake: make(chan struct{}, 1), dirty: map[string]bool{}, Accepted: []RealtimeSubscription{}}
	// The slot is taken first, so concurrent requests cannot pass the limit.
	if err := s.realtime.acquire(rt.OrgID, userID); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			st.Close()
		}
	}()
	var refused error
	for _, sub := range subs {
		ok, err := s.authorizeChannel(ctx, rt, id, sub.Channel, sub.Key)
		if e, is := AsError(err); is && (e.Status == 400 || e.Status == 404) {
			refused = cmp.Or(refused, err)
			continue
		}
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		name := message{channel: sub.Channel, key: sub.Key}.topic(appID)
		if st.topics[name] != nil {
			return nil, errf(400, "channel %s is subscribed twice", sub.Channel)
		}
		t := &realtimeTopic{channel: sub.Channel, key: sub.Key}
		st.topics[name] = t
		// Registered before the start is read, so no notification falls between.
		st.register(name)
		now := time.Now()
		after, resume := parseCursor(sub.Cursor, now)
		var waiting bool
		if resume {
			t.after = after
			err = s.DB.QueryRow(ctx, `select exists(select 1 from flutics.realtime_messages
				where org_id = $1 and app_id = $2 and channel = $3 and key = $4 and seq > $5)`, rt.OrgID, appID, t.channel, t.key, after).Scan(&waiting)
		} else {
			// The newest seq of this topic: a table-wide one could pass a message
			// of this topic that has not committed yet.
			err = s.DB.QueryRow(ctx, `select coalesce(max(seq), 0) from flutics.realtime_messages
				where org_id = $1 and app_id = $2 and channel = $3 and key = $4`, rt.OrgID, appID, t.channel, t.key).Scan(&t.after)
		}
		if err != nil {
			return nil, mapPgErr(err)
		}
		// A caught-up cursor is issued anew, so a quiet topic does not age into a gap.
		if !waiting {
			sub.Cursor = cursorAt(t.after, now)
		}
		st.Accepted = append(st.Accepted, sub)
		if !resume {
			st.Gaps = append(st.Gaps, sub)
		}
		st.mark(name)
	}
	if len(st.Accepted) == 0 {
		return nil, cmp.Or(refused, error(errf(403, "not authorized for any of these channels")))
	}
	return st, nil
}

func (st *RealtimeStream) register(topic string) {
	h := &st.s.realtime
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.topics == nil {
		h.topics = map[string]map[*RealtimeStream]bool{}
	}
	if h.topics[topic] == nil {
		h.topics[topic] = map[*RealtimeStream]bool{}
	}
	h.topics[topic][st] = true
}

// Close stops wake-ups and frees the stream's slot. Call it once.
func (st *RealtimeStream) Close() {
	h := &st.s.realtime
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open--
	if h.users[st.userID]--; h.users[st.userID] == 0 {
		delete(h.users, st.userID)
	}
	if h.orgs[st.orgID]--; h.orgs[st.orgID] == 0 {
		delete(h.orgs, st.orgID)
	}
	for name := range st.topics {
		delete(h.topics[name], st)
		if len(h.topics[name]) == 0 {
			delete(h.topics, name)
		}
	}
}

// Run replays each topic from its cursor and then follows it, until ctx ends,
// send fails or the caller loses access to a topic. Nothing is queued: the next
// read waits for send to return, and send holds no database connection. A send
// without messages is a heartbeat.
func (st *RealtimeStream) Run(ctx context.Context, send func([]RealtimeMessage) error) error {
	beat := time.NewTicker(realtimeHeartbeat)
	defer beat.Stop()
	for {
		due := false
		select {
		case <-ctx.Done():
			return nil
		case <-st.wake:
		case <-beat.C:
			due = true
			st.mu.Lock()
			for name := range st.topics {
				st.dirty[name] = true
			}
			st.mu.Unlock()
		}
		read := time.Now()
		msgs, err := st.read(ctx)
		full := len(msgs) == realtimeBatch
		if err == nil && (due || len(msgs) > 0) {
			err = send(msgs)
		}
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		// A full read continues at once; wake-ups wait out the interval.
		if full {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Until(read.Add(realtimeMinRead))):
		}
	}
}

// read returns the next messages of the dirty topics. The access checks follow
// the row reads: a message published after access was revoked is never sent.
func (st *RealtimeStream) read(ctx context.Context) ([]RealtimeMessage, error) {
	st.mu.Lock()
	dirty := st.dirty
	st.dirty = map[string]bool{}
	st.mu.Unlock()
	if len(dirty) == 0 {
		return nil, nil
	}
	rt, err := st.s.runtimeFor(ctx, st.appID)
	if err != nil {
		return nil, err
	}
	var out []RealtimeMessage
	var found []*realtimeTopic
	for name := range dirty {
		limit := realtimeBatch - len(out)
		if limit == 0 {
			st.mark(name) // for the next read
			continue
		}
		t := st.topics[name]
		rows, err := st.s.DB.Query(ctx, `select seq, data::text, created_at from flutics.realtime_messages
			where org_id = $1 and app_id = $2 and channel = $3 and key = $4 and seq > $5 order by seq limit $6`,
			rt.OrgID, st.appID, t.channel, t.key, t.after, limit)
		if err != nil {
			return nil, mapPgErr(err)
		}
		m := RealtimeMessage{Channel: t.channel, Key: t.key}
		var data string
		var at time.Time
		n := 0
		_, err = pgx.ForEachRow(rows, []any{&m.ID, &data, &at}, func() error {
			m.Data, m.Cursor = json.RawMessage(data), cursorAt(m.ID, at)
			out = append(out, m)
			n++
			return nil
		})
		if err != nil {
			return nil, mapPgErr(err)
		}
		if n > 0 {
			t.after = m.ID
			found = append(found, t)
		}
		if n == limit {
			st.mark(name)
		}
	}
	if len(found) == 0 {
		return nil, nil
	}
	id, err := st.s.realtimeIdentity(ctx, rt, st.userID)
	if err != nil {
		return nil, err
	}
	for _, t := range found {
		ok, err := st.s.authorizeChannel(ctx, rt, id, t.channel, t.key)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errf(403, "no longer authorized for channel %s", t.channel)
		}
	}
	return out, nil
}
