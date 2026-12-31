package manifest

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// Subscription runs one of the app's exported actions for each event of a type
// published by another app in the same workspace.
type Subscription struct {
	On      string         `json:"on" yaml:"on"`
	Action  string         `json:"action" yaml:"action"`
	ForEach string         `json:"for_each,omitempty" yaml:"for_each"` // data field holding a list: one call per item
	Only    string         `json:"only,omitempty" yaml:"only"`         // item field that must be true
	Groups  []string       `json:"groups,omitempty" yaml:"groups"`     // groups the action runs with
	Args    map[string]any `json:"args,omitempty" yaml:"args"`         // literals or {{…}} templates
}

// EventEnvelope is the CloudEvents-style envelope a subscription sees.
type EventEnvelope struct {
	ID, Type, Source, Time, Subject, CorrelationID string
	Data                                           map[string]any
}

// MaxForEach bounds the calls one delivery makes, so it can finish within a lease.
const MaxForEach = 1000

// ErrTooManyItems means no retry can deliver the event.
var ErrTooManyItems = fmt.Errorf("for_each takes at most %d items", MaxForEach)

// SubscriptionCall is one action invocation an event expands to.
type SubscriptionCall struct {
	Key  string // "" or the item index; stable across retries
	Args map[string]any
}

var placeholderTplRe = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)

var envelopeFields = map[string]bool{"id": true, "type": true, "source": true, "time": true, "subject": true, "correlationid": true}

// Calls expands an event into the action calls of this subscription.
func (s *Subscription) Calls(ev *EventEnvelope) ([]SubscriptionCall, error) {
	if s.ForEach == "" {
		args, err := s.render(ev, nil)
		if err != nil {
			return nil, err
		}
		return []SubscriptionCall{{Args: args}}, nil
	}
	items, ok := ev.Data[s.ForEach].([]any)
	if !ok {
		return nil, fmt.Errorf("data.%s is not a list", s.ForEach)
	}
	if len(items) > MaxForEach {
		return nil, fmt.Errorf("data.%s has %d items: %w", s.ForEach, len(items), ErrTooManyItems)
	}
	out := []SubscriptionCall{}
	for i, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("data.%s[%d] is not an object", s.ForEach, i)
		}
		if s.Only != "" && item[s.Only] != true {
			continue
		}
		args, err := s.render(ev, item)
		if err != nil {
			return nil, err
		}
		out = append(out, SubscriptionCall{Key: strconv.Itoa(i), Args: args})
	}
	return out, nil
}

// render resolves every arg. An arg that is one placeholder keeps the value's
// type and is left out when the value is missing.
func (s *Subscription) render(ev *EventEnvelope, item map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for name, tpl := range s.Args {
		str, ok := tpl.(string)
		if !ok {
			out[name] = tpl
			continue
		}
		if m := placeholderTplRe.FindStringSubmatch(str); m != nil && m[0] == str {
			v, err := evalExpr(m[1], ev, item)
			if err != nil {
				return nil, fmt.Errorf("arg %s: %w", name, err)
			}
			if v != nil {
				out[name] = v
			}
			continue
		}
		var failed error
		out[name] = placeholderTplRe.ReplaceAllStringFunc(str, func(ph string) string {
			v, err := evalExpr(placeholderTplRe.FindStringSubmatch(ph)[1], ev, item)
			if err == nil && v == nil {
				err = fmt.Errorf("%s has no value", ph)
			}
			if err != nil {
				failed = err
				return ""
			}
			return plainString(v)
		})
		if failed != nil {
			return nil, fmt.Errorf("arg %s: %w", name, failed)
		}
	}
	return out, nil
}

func plainString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// evalExpr resolves event.<field>, data.<path>, item.<path> or
// uuid:<expr>,<expr> (a UUIDv5 of the values, for idempotency keys).
func evalExpr(expr string, ev *EventEnvelope, item map[string]any) (any, error) {
	if list, ok := strings.CutPrefix(expr, "uuid:"); ok {
		parts := []string{}
		for _, e := range strings.Split(list, ",") {
			v, err := evalExpr(strings.TrimSpace(e), ev, item)
			if err != nil {
				return nil, err
			}
			if v == nil {
				return nil, fmt.Errorf("%s has no value", strings.TrimSpace(e))
			}
			parts = append(parts, plainString(v))
		}
		return uuid.NewSHA1(uuid.NameSpaceOID, []byte(strings.Join(parts, ":"))).String(), nil
	}
	root, path, _ := strings.Cut(expr, ".")
	var v any
	switch root {
	case "event":
		return map[string]string{"id": ev.ID, "type": ev.Type, "source": ev.Source, "time": ev.Time,
			"subject": ev.Subject, "correlationid": ev.CorrelationID}[path], nil
	case "data":
		v = ev.Data
	case "item":
		v = item
	}
	for _, k := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, nil
		}
		v = m[k]
	}
	return v, nil
}

func checkTemplate(expr string, forEach bool) error {
	if list, ok := strings.CutPrefix(expr, "uuid:"); ok {
		for _, e := range strings.Split(list, ",") {
			if err := checkTemplate(strings.TrimSpace(e), forEach); err != nil {
				return err
			}
		}
		return nil
	}
	root, path, _ := strings.Cut(expr, ".")
	switch {
	case path == "":
	case root == "event" && envelopeFields[path]:
		return nil
	case root == "data", root == "item" && forEach:
		return nil
	}
	return fmt.Errorf("unknown placeholder {{%s}}", expr)
}

func validateSubscriptions(r *Result, m *Manifest) {
	seen := map[string]bool{}
	for i, s := range m.Subscribes {
		p := fmt.Sprintf("subscribes[%d]", i)
		if !EventTypeRe.MatchString(s.On) || strings.HasPrefix(s.On, m.Slug+".") {
			r.err(p+".on", "must be an event type of another app: <slug>.<name>.v<N>")
		}
		if seen[s.On+"|"+s.Action] {
			r.err(p, "duplicate subscription of %s to %s", s.Action, s.On)
		}
		seen[s.On+"|"+s.Action] = true
		if s.Only != "" && s.ForEach == "" {
			r.err(p+".only", "needs for_each")
		}
		for _, g := range s.Groups {
			if strings.TrimSpace(g) == "" {
				r.err(p+".groups", "must not contain empty names")
			}
		}
		a := m.Action(s.Action)
		if e := m.Export(s.Action); a == nil || e == nil || e.Kind != "action" || e.Visibility == Private {
			r.err(p+".action", "must be an action of this app that is exported (protected or public) to the publisher")
			continue
		}
		if a.Require != "" && !slices.ContainsFunc(s.Groups, func(g string) bool { return strings.EqualFold(g, a.Require) }) {
			r.warn(p+".groups", "action %s requires group %s, which is not listed here: every run will be refused", a.ID, a.Require)
		}
		declared := map[string]bool{}
		for _, ar := range a.Args {
			declared[ar.Name] = true
			if _, ok := s.Args[ar.Name]; !ok && !ar.Optional && ar.Default == nil {
				r.err(p+".args", "required argument %q of %s is not set", ar.Name, a.ID)
			}
		}
		for name, tpl := range s.Args {
			if !declared[name] {
				r.err(p+".args."+name, "is not an argument of %s", a.ID)
			}
			str, _ := tpl.(string)
			for _, ph := range placeholderTplRe.FindAllStringSubmatch(str, -1) {
				if err := checkTemplate(ph[1], s.ForEach != ""); err != nil {
					r.err(p+".args."+name, "%v", err)
				}
			}
		}
	}
}
