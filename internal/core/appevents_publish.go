package core

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/jackc/pgx/v5"
)

func publishedEventTypes(m *manifest.Manifest) map[string][]*manifest.Arg {
	out := map[string][]*manifest.Arg{}
	for _, a := range m.Actions {
		for _, e := range a.Emits {
			out[e.Type] = manifest.EffectiveEmitSchema(e)
		}
	}
	return out
}

func (s *Service) validatePublishAppEvents(ctx context.Context, tx pgx.Tx, wsID, appID string, m *manifest.Manifest) error {
	if err := s.validateConsumerSubscribes(ctx, tx, wsID, m); err != nil {
		return err
	}
	return s.validatePublisherSchemas(ctx, tx, wsID, appID, m)
}

func (s *Service) validateConsumerSubscribes(ctx context.Context, tx pgx.Tx, wsID string, m *manifest.Manifest) error {
	for i, sub := range m.Subscribes {
		p := fmt.Sprintf("subscribes[%d]", i)
		var schemaJSON []byte
		err := tx.QueryRow(ctx, `select t.schema
			from flutics.app_event_types t
			where t.workspace_id = $1 and t.type = $2 and t.active`,
			wsID, sub.On).Scan(&schemaJSON)
		if noRows(err) {
			return errf(422, "%s.on: no app in this workspace publishes %q yet; publish the emitter first", p, sub.On)
		}
		if err != nil {
			return err
		}
		schema, err := decodeEventSchema(schemaJSON)
		if err != nil {
			return err
		}
		if err := validateSubscriptionSchema(p, sub, schema, m); err != nil {
			return err
		}
	}
	return nil
}

func validateSubscriptionSchema(p string, sub *manifest.Subscription, schema []*manifest.Arg, m *manifest.Manifest) error {
	_, fields := manifest.SubscriptionDataUses(sub)
	for _, name := range fields {
		if manifest.SchemaField(schema, name) == nil {
			return errf(422, "%s references data.%s but the publisher schema has no such field", p, name)
		}
	}
	a := m.Action(sub.Action)
	if a == nil {
		return nil
	}
	argTypes := map[string]string{}
	for _, ar := range a.Args {
		argTypes[ar.Name] = ar.Type
	}
	for argName, dataField := range manifest.PlaceholderArgBindings(sub) {
		dt := manifest.SchemaField(schema, dataField)
		at := argTypes[argName]
		if dt == nil || at == "" {
			continue
		}
		if !manifest.EventDataTypeCompatible(dt.Type, at) {
			return errf(422, "%s.args.%s: publisher data.%s is %s, incompatible with action arg type %s", p, argName, dataField, dt.Type, at)
		}
	}
	return nil
}

func (s *Service) validatePublisherSchemas(ctx context.Context, tx pgx.Tx, wsID, appID string, m *manifest.Manifest) error {
	types := publishedEventTypes(m)
	for typ, newSchema := range types {
		var oldJSON []byte
		err := tx.QueryRow(ctx, `select schema from flutics.app_event_types where publisher_app_id = $1 and type = $2 and active`, appID, typ).Scan(&oldJSON)
		if noRows(err) {
			continue
		}
		if err != nil {
			return err
		}
		oldSchema, err := decodeEventSchema(oldJSON)
		if err != nil {
			return err
		}
		if eventSchemasEqual(oldSchema, newSchema) {
			continue
		}
		rows, err := tx.Query(ctx, `select a.slug, s.spec, s.consumer_app_id, a.current_version_id::text
			from flutics.event_subscriptions s
			join flutics.apps a on a.id = s.consumer_app_id
			where s.workspace_id = $1 and s.event_type = $2 and s.active`, wsID, typ)
		if err != nil {
			return err
		}
		for rows.Next() {
			var slug, consumerAppID, versionID string
			var spec []byte
			if err := rows.Scan(&slug, &spec, &consumerAppID, &versionID); err != nil {
				rows.Close()
				return err
			}
			var sub manifest.Subscription
			if json.Unmarshal(spec, &sub) != nil {
				continue
			}
			cm, _ := s.liveManifest(ctx, versionID)
			if cm == nil {
				cm = &manifest.Manifest{}
			}
			if err := validateSubscriptionSchema("subscribes", &sub, newSchema, cm); err != nil {
				rows.Close()
				return errf(422, "emit %s: schema change breaks subscriber %s: %s", typ, slug, err.Error())
			}
			_, uses := manifest.SubscriptionDataUses(&sub)
			for _, name := range uses {
				o := manifest.SchemaField(oldSchema, name)
				n := manifest.SchemaField(newSchema, name)
				if o != nil && n == nil {
					return errf(422, "emit %s: cannot remove data.%s while %s subscribes (bump the version in the type name, e.g. .v2)", typ, name, slug)
				}
				if o != nil && n != nil && o.Type != n.Type && !manifest.EventDataTypeCompatible(o.Type, n.Type) && !manifest.EventDataTypeCompatible(n.Type, o.Type) {
					return errf(422, "emit %s: cannot change data.%s from %s to %s while %s subscribes (bump the version in the type name)", typ, name, o.Type, n.Type, slug)
				}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

func decodeEventSchema(raw []byte) ([]*manifest.Arg, error) {
	var out []*manifest.Arg
	if len(raw) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errf(500, "stored event schema is invalid")
	}
	return out, nil
}

func eventSchemasEqual(a, b []*manifest.Arg) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

// syncEventTypes records emitted types and schemas for a published manifest.
func (s *Service) syncEventTypes(ctx context.Context, tx pgx.Tx, orgID any, wsID, appID string, m *manifest.Manifest) error {
	types := publishedEventTypes(m)
	keep := []string{}
	for typ, schema := range types {
		sj, err := json.Marshal(schema)
		if err != nil {
			return err
		}
		var id string
		if err := tx.QueryRow(ctx, `insert into flutics.app_event_types(org_id, workspace_id, publisher_app_id, type, schema)
			values ($1,$2,$3,$4,$5)
			on conflict (publisher_app_id, type) do update set schema = excluded.schema, active = true
			returning id`, orgID, wsID, appID, typ, sj).Scan(&id); err != nil {
			return err
		}
		keep = append(keep, typ)
	}
	_, err := tx.Exec(ctx, `update flutics.app_event_types set active = false where publisher_app_id = $1 and not (type = any($2::text[]))`, appID, keep)
	return err
}
