package core

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/manifest"
)

const (
	maxPublishRows = 50 // per action
	maxPublishData = 8 << 10
)

type message struct{ channel, key, data string }

// topic names what a subscriber follows. App ids and channel names hold no ":",
// so a key cannot reach another topic.
func (m message) topic(appID string) string { return appID + ":" + m.channel + ":" + m.key }

// writeMessages runs the action's publishes in tx: the selects under the app
// role (so RLS applies), the log inserts under the server role. A change and its
// messages commit together or not at all. It must be the action's last app SQL,
// so the topic locks are held briefly.
func (s *Service) writeMessages(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, binds map[string]string) error {
	msgs, err := publishRows(ctx, tx, rt, a, binds)
	if err != nil || len(msgs) == 0 {
		return err
	}
	// seq is taken at insert but visible at commit. A lock per topic, held until
	// commit, makes both orders equal, so a reader's cursor never passes a message
	// that commits late. Sorted, so two actions cannot deadlock.
	var topics []string
	for _, m := range msgs {
		topics = append(topics, m.topic(rt.AppID))
	}
	slices.Sort(topics)
	topics = slices.Compact(topics)
	return s.withServerRole(ctx, tx, rt, func() error {
		for _, t := range topics {
			if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, "realtime:"+t); err != nil {
				return mapPgErr(err)
			}
		}
		for _, m := range msgs {
			if _, err := tx.Exec(ctx, `insert into flutics.realtime_messages(org_id, app_id, channel, key, data, created_at)
				values ($1, $2, $3, $4, $5, clock_timestamp())`, rt.OrgID, rt.AppID, m.channel, m.key, m.data); err != nil {
				return mapPgErr(err)
			}
		}
		for _, t := range topics {
			if err := cluster.Notify(ctx, tx, cluster.ChanRealtime, t); err != nil {
				return mapPgErr(err)
			}
		}
		return nil
	})
}

// publishRows reads the messages of the action's publishes, in publish order.
// A channel with keys needs one per row; a channel without takes none.
func publishRows(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, binds map[string]string) ([]message, error) {
	var out []message
	for _, cp := range rt.C.Publishes[a.ID] {
		ch := rt.M.Channel(cp.Channel)
		params := []any{}
		for _, name := range cp.Params {
			if v, ok := binds[name]; ok {
				params = append(params, v)
			} else {
				params = append(params, nil)
			}
		}
		// As in cacheRows, oversized data and long keys are never loaded whole.
		rows, err := tx.Query(ctx, fmt.Sprintf(`select k, d is null, case when octet_length(d) <= %d then d end
			from (select left(e.key::text, 201) as k, to_jsonb(e.data)::text as d from (%s
			) e limit %d) r`, maxPublishData, cp.SQL, maxPublishRows+1), params...)
		if err != nil {
			return nil, mapPgErr(err)
		}
		for rows.Next() {
			var key, data *string
			var null bool
			if err := rows.Scan(&key, &null, &data); err != nil {
				rows.Close()
				return nil, mapPgErr(err)
			}
			m := message{channel: ch.Name}
			if key != nil {
				m.key = *key
			}
			switch {
			case ch.Key && !cacheKeyRe.MatchString(m.key):
				err = errf(500, "publish %s: key must match %s", ch.Name, cacheKeyRe)
			case !ch.Key && m.key != "":
				err = errf(500, "publish %s: the channel has no keys, so key must be null", ch.Name)
			case null:
				err = errf(500, "publish %s: data is required", ch.Name)
			case data == nil:
				err = errf(500, "publish %s: data is over %d bytes", ch.Name, maxPublishData)
			case len(out) == maxPublishRows:
				err = errf(500, "action %s publishes more than %d messages", a.ID, maxPublishRows)
			}
			if err != nil {
				rows.Close()
				return nil, err
			}
			m.data = *data
			out = append(out, m)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, mapPgErr(err)
		}
	}
	return out, nil
}

// PruneRealtimeJob deletes messages older than the hour they can be replayed.
func (s *Service) PruneRealtimeJob(ctx context.Context) error {
	return s.eachOrg(ctx, func(ctx context.Context) error {
		for {
			tag, err := s.DB.Exec(ctx, `delete from flutics.realtime_messages where seq in (
				select seq from flutics.realtime_messages where created_at < now() - interval '1 hour' limit $1)`, retentionBatch)
			if err != nil || tag.RowsAffected() < retentionBatch {
				return err
			}
		}
	})
}
