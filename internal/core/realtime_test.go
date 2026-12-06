package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/manifest"
)

const liveApp = `
manifest: 1
name: Deals
slug: deals-app
realtime:
  - { name: deal, key: true, authorize: "select 1" }
  - { name: news }
tables:
  deals:
    columns: { title: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: add
    kind: insert_data
    table: deals
    args: { title: {} }
    publishes:
      - { channel: news, sql: "select null::text as key, jsonb_build_object('title', :title) as data" }
  - id: move
    kind: transaction
    args: { key: { type: text }, n: { type: int }, size: { type: int } }
    mutations: [{ kind: insert, table: deals, args: { title: moved } }]
    publishes:
      - { channel: deal, sql: "select :key::text as key, jsonb_build_object('i', i, 'pad', repeat('x', :size::int)) as data from generate_series(1, :n::int) i" }
`

func TestRealtimePublish(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	res, err := f.publish(t, f.wsA, f.owner, liveApp)
	must(t, err)
	appID := res.App.ID
	rt, err := f.s.runtimeFor(ctx, appID)
	must(t, err)
	if len(rt.C.Publishes["add"]) != 1 || len(rt.C.Publishes["move"]) != 1 {
		t.Fatalf("compiled publishes: %v", rt.C.Publishes)
	}
	id, err := f.s.LoadIdentity(ctx, f.owner.ID, f.wsA.ID)
	must(t, err)
	run := func(action string, args map[string]any) error {
		_, err := f.s.RunAction(ctx, appID, action, args, id, nil)
		return err
	}
	move := func(key string, n, size int) map[string]any {
		return map[string]any{"key": key, "n": n, "size": size}
	}
	log := func() []string {
		rows, err := f.s.DB.Query(ctx, `select channel || '/' || key || ' ' || coalesce(data->>'title', data->>'i') from flutics.realtime_messages where app_id = $1 order by seq`, appID)
		must(t, err)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		must(t, err)
		return out
	}
	deals := func() (n int) {
		must(t, f.s.DB.QueryRow(ctx, fmt.Sprintf(`select count(*) from %s.deals`, manifest.QuoteIdent(rt.Schema))).Scan(&n))
		return n
	}

	// A committed action stores its messages and names only the topic.
	listener, err := f.s.DB.Acquire(ctx)
	must(t, err)
	defer listener.Release()
	_, err = listener.Exec(ctx, "listen "+cluster.ChanRealtime)
	must(t, err)
	must(t, run("add", map[string]any{"title": "hello"}))
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	note, err := listener.Conn().WaitForNotification(wait)
	must(t, err)
	if note.Payload != appID+":news:" {
		t.Fatalf("notification: %q", note.Payload)
	}
	must(t, run("move", move("d1", 2, 1)))
	want := "news/ hello,deal/d1 1,deal/d1 2"
	if got := strings.Join(log(), ","); got != want {
		t.Fatalf("log: %s", got)
	}

	// Broken limits abort the action: no message and no row.
	before := deals()
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{move("d1", maxPublishRows+1, 1), "more than"},
		{move("d1", 1, maxPublishData), "over"},
		{move("a b", 1, 1), "key must match"},
		{move(strings.Repeat("k", 300), 1, 1), "key must match"},
	} {
		if err := run("move", c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v", c.want, err)
		}
	}
	// So does anything that rolls the transaction back after the messages are in.
	boom := errors.New("boom")
	fail := func(context.Context, pgx.Tx, *Result) (func(), error) { return nil, boom }
	if _, err := f.s.execAction(ctx, rt, rt.M.Action("add"), map[string]any{"title": "lost"}, id, fail, ""); !errors.Is(err, boom) {
		t.Fatalf("data action: %v", err)
	}
	if _, err := f.s.execTransaction(ctx, rt, rt.M.Action("move"), move("d1", 1, 1), id, fail, ""); !errors.Is(err, boom) {
		t.Fatalf("transaction: %v", err)
	}
	if got := strings.Join(log(), ","); got != want || deals() != before {
		t.Fatalf("rolled back actions published: %s (%d rows, want %d)", got, deals(), before)
	}

	// The app role cannot read or write the log.
	tx, err := f.s.beginSession(ctx, rt, id, true, f.s.effectiveActionLimits(ctx, rt.WorkspaceID, nil, true))
	must(t, err)
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `select 1 from flutics.realtime_messages`); err == nil {
		t.Fatal("app role read the log")
	}
	must(t, tx.Rollback(ctx))

	// Messages past replay are pruned.
	_, err = f.s.DB.Exec(ctx, `update flutics.realtime_messages set created_at = now() - interval '61 minutes' where channel = 'news'`)
	must(t, err)
	must(t, f.s.PruneRealtimeJob(ctx))
	if got := strings.Join(log(), ","); got != "deal/d1 1,deal/d1 2" {
		t.Fatalf("after prune: %s", got)
	}
}

// A topic's publishers commit one at a time, so seq order is commit order and a
// cursor never passes a message that commits late.
func TestRealtimeTopicOrder(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	res, err := f.publish(t, f.wsA, f.owner, liveApp)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, res.App.ID)
	must(t, err)
	id, err := f.s.LoadIdentity(ctx, f.owner.ID, f.wsA.ID)
	must(t, err)
	// start runs one publish and calls hold between its insert and its commit.
	start := func(key string, hold func()) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := f.s.execTransaction(ctx, rt, rt.M.Action("move"), map[string]any{"key": key, "n": 1, "size": 0}, id,
				func(context.Context, pgx.Tx, *Result) (func(), error) { hold(); return func() {}, nil }, "")
			done <- err
		}()
		return done
	}
	finish := func(name string, c <-chan error) {
		t.Helper()
		select {
		case err := <-c:
			must(t, err)
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not finish", name)
		}
	}
	held, release := make(chan struct{}), make(chan struct{})
	first := start("d1", func() { close(held); <-release })
	select {
	case <-held:
	case err := <-first:
		t.Fatalf("first: %v", err)
	}
	second := start("d1", func() {})
	finish("another topic", start("d2", func() {}))
	select {
	case err := <-second:
		close(release)
		t.Fatalf("second publisher of a topic passed an open one: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	finish("first", first)
	finish("second", second)
	var order string
	must(t, f.s.DB.QueryRow(ctx, `select string_agg(key, ',' order by seq) from flutics.realtime_messages where app_id = $1`, res.App.ID).Scan(&order))
	if order != "d1,d2,d1" {
		t.Fatalf("order: %s", order)
	}
}

// followed is a user's view of one app's streams.
type followed struct {
	t     *testing.T
	s     *Service
	appID string
}

// run follows an open stream. got yields each message's data.i or data.title, and
// ended the error Run returned.
func (f followed) run(st *RealtimeStream) (got chan string, ended chan error, stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	got, ended = make(chan string, 500), make(chan error, 1)
	go func() {
		defer st.Close()
		ended <- st.Run(ctx, func(msgs []RealtimeMessage) error {
			if len(msgs) > realtimeBatch {
				return fmt.Errorf("%d messages in one read", len(msgs))
			}
			for _, m := range msgs {
				var d struct {
					I     int
					Title string
				}
				if err := json.Unmarshal(m.Data, &d); err != nil {
					return err
				}
				got <- fmt.Sprintf("%s/%s %d%s", m.Channel, m.Key, d.I, d.Title)
			}
			return nil
		})
	}()
	return got, ended, cancel
}

func (f followed) next(got chan string, want ...string) {
	f.t.Helper()
	for _, w := range want {
		select {
		case g := <-got:
			if g != w {
				f.t.Fatalf("got %q, want %q", g, w)
			}
		case <-time.After(5 * time.Second):
			f.t.Fatalf("no message, want %q", w)
		}
	}
}

func TestRealtimeStream(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	res, err := f.publish(t, f.wsA, f.owner, liveApp)
	must(t, err)
	appID := res.App.ID
	// A deal topic is open to anyone who sees a deal titled like its key. The key
	// "boom" and "twin" make the select fail.
	_, err = f.s.DB.Exec(ctx, `update flutics.app_versions v set manifest = jsonb_set(v.manifest, '{realtime,0,authorize}',
		'"select 1 from deals where title = :key and 1 / (length(:key) - 4) < 9 or (select true from generate_series(1, 2) where :key = ''twin'')"') from flutics.apps a where a.current_version_id = v.id and a.id = $1`, appID)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, appID)
	must(t, err)
	id, err := f.s.LoadIdentity(ctx, f.owner.ID, f.wsA.ID)
	must(t, err)
	run := func(action string, args map[string]any) {
		t.Helper()
		_, err := f.s.RunAction(ctx, appID, action, args, id, nil)
		must(t, err)
	}
	move := func(key string, n int) {
		t.Helper()
		run("move", map[string]any{"key": key, "n": n, "size": 0})
		f.s.WakeRealtime(appID + ":deal:" + key) // no listener in this test
	}
	for _, title := range []string{"d1", "d2"} {
		run("add", map[string]any{"title": title})
	}
	v := followed{t: t, s: f.s, appID: appID}
	deal := func(key, cursor string) RealtimeSubscription {
		return RealtimeSubscription{Channel: "deal", Key: key, Cursor: cursor}
	}
	open := func(user string, subs ...RealtimeSubscription) *RealtimeStream {
		t.Helper()
		st, err := f.s.OpenRealtime(ctx, appID, user, subs)
		must(t, err)
		return st
	}

	// Refused requests.
	many := make([]RealtimeSubscription, maxRealtimeSubs+1)
	for _, c := range []struct {
		subs []RealtimeSubscription
		want string
	}{
		{nil, "1 to 20"},
		{many, "1 to 20"},
		{[]RealtimeSubscription{{Channel: "nope"}}, "not declared"},
		{[]RealtimeSubscription{deal("", "")}, "key must match"},
		{[]RealtimeSubscription{deal("a b", "")}, "key must match"},
		{[]RealtimeSubscription{{Channel: "news", Key: "x"}}, "has no keys"},
		{[]RealtimeSubscription{deal("d1", ""), deal("d1", "")}, "twice"},
		{[]RealtimeSubscription{deal("hidden", "")}, "not authorized"},
		{[]RealtimeSubscription{deal("boom", "")}, "not authorized"},
		{[]RealtimeSubscription{deal("twin", "")}, "not authorized"},
		{[]RealtimeSubscription{deal("hidden", ""), {Channel: "nope"}}, "not declared"},
	} {
		if _, err := f.s.OpenRealtime(ctx, appID, f.bob.ID, c.subs); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%v: %v", c.subs, err)
		}
	}
	if h := &f.s.realtime; len(h.topics) != 0 || h.open != 0 || len(h.users) != 0 || len(h.orgs) != 0 {
		t.Fatalf("refused requests left streams registered: %v %d %v", h.topics, h.open, h.users)
	}

	// Streams are limited per user and per instance, and closing frees a slot.
	var slots []*RealtimeStream
	for range maxRealtimeUserStreams {
		slots = append(slots, open(f.bob.ID, deal("d1", "")))
	}
	limited := func(user string) {
		t.Helper()
		_, err := f.s.OpenRealtime(ctx, appID, user, []RealtimeSubscription{deal("d1", "")})
		if err == nil || !strings.Contains(err.Error(), "too many") {
			t.Fatalf("over the limit: %v", err)
		}
	}
	limited(f.bob.ID)
	open(f.owner.ID, deal("d1", "")).Close()
	slots[0].Close()
	slots[0] = open(f.bob.ID, deal("d1", ""))
	f.s.realtime.open = maxRealtimeStreams
	limited(f.owner.ID)
	f.s.realtime.open = len(slots)
	f.s.realtime.orgs[rt.OrgID] = maxRealtimeOrgStreams
	limited(f.owner.ID)
	f.s.realtime.orgs[rt.OrgID] = len(slots)
	for _, st := range slots {
		st.Close()
	}

	// The heartbeat reads again, so a lost notification only delays a message.
	realtimeHeartbeat = 100 * time.Millisecond
	t.Cleanup(func() { realtimeHeartbeat = 20 * time.Second })
	hb := open(f.bob.ID, deal("d1", ""))
	beats := make(chan []RealtimeMessage, 100)
	hbCtx, hbStop := context.WithCancel(ctx)
	hbDone := make(chan error, 1)
	go func() {
		hbDone <- hb.Run(hbCtx, func(m []RealtimeMessage) error {
			select {
			case beats <- m:
			default:
			}
			return nil
		})
	}()
	run("move", map[string]any{"key": "d1", "n": 1, "size": 0}) // no wake-up
	for empty, got := false, false; !empty || !got; {
		select {
		case m := <-beats:
			empty, got = empty || len(m) == 0, got || len(m) > 0
		case <-time.After(5 * time.Second):
			t.Fatalf("heartbeat %v, message %v", empty, got)
		}
	}
	hbStop()
	must(t, <-hbDone)
	hb.Close()
	realtimeHeartbeat = 20 * time.Second

	// A new subscription is a gap and starts after what is there; a topic the
	// caller may not see is left out.
	move("d1", 1)
	st := open(f.bob.ID, deal("d1", ""), deal("hidden", ""), deal("boom", ""), deal("a b", ""), RealtimeSubscription{Channel: "nope"})
	if len(st.Accepted) != 1 || len(st.Gaps) != 1 || st.Accepted[0].Cursor == "" {
		t.Fatalf("accepted %v gaps %v", st.Accepted, st.Gaps)
	}
	start := st.Accepted[0].Cursor
	got, _, stop := v.run(st)
	move("d1", 2)
	v.next(got, "deal/d1 1", "deal/d1 2") // the second move's two rows, not the first
	stop()

	// Resuming replays everything after the cursor, over more than one page.
	for range 3 {
		move("d1", maxPublishRows)
	}
	st = open(f.bob.ID, deal("d1", start))
	if len(st.Gaps) != 0 || st.Accepted[0].Cursor != start {
		t.Fatalf("resume: accepted %v gaps %v", st.Accepted, st.Gaps)
	}
	got, _, stop = v.run(st)
	v.next(got, "deal/d1 1", "deal/d1 2")
	for range 3 {
		for i := range maxPublishRows {
			v.next(got, fmt.Sprintf("deal/d1 %d", i+1))
		}
	}
	stop()

	// A read is bounded over all topics, and none of them starves.
	st = open(f.bob.ID, deal("d1", start), RealtimeSubscription{Channel: "news", Cursor: cursorAt(0, time.Now())})
	got, ended, stop := v.run(st)
	for n := range 3*maxPublishRows + 2 + 2 { // deal d1, and the two titles in news
		select {
		case <-got:
		case err := <-ended:
			t.Fatalf("ended after %d messages: %v", n, err)
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d messages", n)
		}
	}
	stop()

	// An old or unreadable cursor is a gap that replays nothing.
	seq, _, _ := strings.Cut(start, ".")
	for _, cursor := range []string{seq + "." + fmt.Sprint(time.Now().Add(-realtimeReplay-time.Minute).Unix()), "junk"} {
		st = open(f.bob.ID, deal("d1", cursor))
		if len(st.Gaps) != 1 || st.Accepted[0].Cursor == cursor {
			t.Fatalf("%q: gaps %v", cursor, st.Gaps)
		}
		st.Close()
	}
	// A caught-up cursor is issued anew, so a quiet topic does not become a gap.
	st = open(f.bob.ID, deal("d2", ""))
	quiet, _, _ := strings.Cut(st.Accepted[0].Cursor, ".")
	st.Close()
	older := quiet + "." + fmt.Sprint(time.Now().Add(-40*time.Minute).Unix())
	st = open(f.bob.ID, deal("d2", older))
	if st.Accepted[0].Cursor == older {
		t.Fatal("cursor of a caught-up topic was not renewed")
	}
	st.Close()

	// A message that commits after the subscription starts is not skipped, even
	// when another topic has already committed a higher seq.
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := f.s.execTransaction(ctx, rt, rt.M.Action("move"), map[string]any{"key": "d2", "n": 1, "size": 0}, id,
			func(context.Context, pgx.Tx, *Result) (func(), error) {
				close(held)
				<-release
				return func() {}, nil
			}, "")
		done <- err
	}()
	<-held
	move("d1", 1)
	st = open(f.bob.ID, deal("d2", ""))
	got, ended, stop = v.run(st)
	close(release)
	must(t, <-done)
	f.s.WakeRealtime("") // as after a listener reconnect
	v.next(got, "deal/d2 1")

	// Losing the authorize row ends the stream before the next message.
	_, err = f.s.DB.Exec(ctx, fmt.Sprintf(`delete from %s.deals where title = 'd2'`, manifest.QuoteIdent(rt.Schema)))
	must(t, err)
	move("d2", 1)
	refused := func(got chan string, ended chan error, want string) {
		t.Helper()
		select {
		case err := <-ended:
			if err == nil || !strings.Contains(err.Error(), want) || len(got) != 0 {
				t.Fatalf("ended with %v and %d messages", err, len(got))
			}
		case <-time.After(5 * time.Second):
			t.Fatal("stream did not end")
		}
	}
	refused(got, ended, "no longer authorized")
	stop()

	// So does losing access to the app.
	st = open(f.bob.ID, deal("d1", ""))
	got, ended, stop = v.run(st)
	defer stop()
	must(t, f.s.RemoveMember(ctx, f.wsA.ID, f.bob.ID))
	move("d1", 1)
	refused(got, ended, "missing permission")
	if _, err := f.s.OpenRealtime(ctx, appID, f.bob.ID, []RealtimeSubscription{deal("d1", "")}); err == nil {
		t.Fatal("a removed member subscribed")
	}
}

func TestRealtimeChannelRequire(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, strings.Replace(liveApp, "{ name: news }", "{ name: news, require: nogroup }", 1))
	must(t, err)
	_, err = f.s.OpenRealtime(context.Background(), res.App.ID, f.owner.ID, []RealtimeSubscription{{Channel: "news"}})
	if err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("a user outside the group followed the channel: %v", err)
	}
}
