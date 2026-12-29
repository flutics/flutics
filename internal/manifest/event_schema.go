package manifest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// EffectiveEmitSchema merges explicit schema fields with required-key shorthand.
func EffectiveEmitSchema(e *Emit) []*Arg {
	byName := map[string]*Arg{}
	order := []string{}
	add := func(a *Arg) {
		if a == nil || a.Name == "" {
			return
		}
		if byName[a.Name] == nil {
			order = append(order, a.Name)
		}
		cp := *a
		byName[a.Name] = &cp
	}
	for _, a := range e.Schema {
		add(a)
	}
	for _, name := range e.Required {
		if byName[name] == nil {
			add(&Arg{Name: name, Type: "json", Required: true})
		} else {
			byName[name].Required = true
		}
	}
	out := make([]*Arg, 0, len(order))
	for _, name := range order {
		out = append(out, byName[name])
	}
	return out
}

func validateEventArg(r *Result, p string, a *Arg, m *Manifest) {
	if a.Type == "file" {
		r.err(p+".type", "file is not allowed in event schema")
		return
	}
	if a.Source != "" {
		r.err(p+".source", "session-sourced args are not allowed in event schema")
		return
	}
	validateArg(r, p, a, m)
}

func validateEmitSchemas(r *Result, m *Manifest) {
	seen := map[string][]*Arg{}
	for _, a := range m.Actions {
		for i, e := range a.Emits {
			ep := fmt.Sprintf("actions.%s.emits[%d]", a.ID, i)
			schema := EffectiveEmitSchema(e)
			for j, ar := range schema {
				validateEventArg(r, fmt.Sprintf("%s.schema[%d]", ep, j), ar, m)
			}
			if prev, ok := seen[e.Type]; ok {
				if !schemasEqual(prev, schema) {
					r.err(ep+".type", "conflicting schema for event type %q", e.Type)
				}
			} else {
				seen[e.Type] = schema
			}
		}
	}
}

func schemasEqual(a, b []*Arg) bool {
	if len(a) != len(b) {
		return false
	}
	ma := map[string]*Arg{}
	for _, x := range a {
		ma[x.Name] = x
	}
	for _, x := range b {
		y := ma[x.Name]
		if y == nil || y.Type != x.Type || y.Required != x.Required || len(y.Values) != len(x.Values) {
			return false
		}
	}
	return true
}

// ValidateEventPayload checks emit data against the schema; err names the field.
func ValidateEventPayload(typ string, schema []*Arg, fields map[string]json.RawMessage) error {
	schemaBy := map[string]*Arg{}
	for _, a := range schema {
		schemaBy[a.Name] = a
	}
	for _, a := range schema {
		raw, ok := fields[a.Name]
		required := a.Required || (!a.Optional && a.Default == nil)
		if !ok || len(raw) == 0 || string(raw) == "null" {
			if required {
				return fmt.Errorf("event %s: data.%s is required", typ, a.Name)
			}
			continue
		}
		if err := coerceEventField(a, raw); err != nil {
			return fmt.Errorf("event %s: data.%s: %w", typ, a.Name, err)
		}
	}
	return nil
}

// coerceEventField decodes one jsonb value and runs Arg.Coerce on it.
func coerceEventField(a *Arg, raw json.RawMessage) error {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("invalid JSON")
	}
	_, err := a.Coerce(v)
	return err
}

// SubscriptionDataUses collects data.<field> paths referenced by a subscription.
func SubscriptionDataUses(s *Subscription) (forEach string, fields []string) {
	if s.ForEach != "" {
		fields = append(fields, s.ForEach)
	}
	for _, tpl := range s.Args {
		str, ok := tpl.(string)
		if !ok {
			continue
		}
		for _, ph := range placeholderTplRe.FindAllStringSubmatch(str, -1) {
			expr := ph[1]
			if list, ok := strings.CutPrefix(expr, "uuid:"); ok {
				for _, e := range strings.Split(list, ",") {
					fields = appendUniqueDataField(fields, strings.TrimSpace(e))
				}
				continue
			}
			fields = appendUniqueDataField(fields, expr)
		}
	}
	return s.ForEach, fields
}

func appendUniqueDataField(list []string, expr string) []string {
	root, path, ok := strings.Cut(expr, ".")
	if !ok || root != "data" || path == "" {
		return list
	}
	top, _, _ := strings.Cut(path, ".")
	for _, x := range list {
		if x == top {
			return list
		}
	}
	return append(list, top)
}

// PlaceholderArgBindings maps action arg names to a top-level data field when the
// value is exactly one {{data.field}} placeholder.
func PlaceholderArgBindings(s *Subscription) map[string]string {
	out := map[string]string{}
	for name, tpl := range s.Args {
		str, ok := tpl.(string)
		if !ok {
			continue
		}
		if m := placeholderTplRe.FindStringSubmatch(str); m != nil && m[0] == str {
			root, path, ok := strings.Cut(m[1], ".")
			if ok && root == "data" && path != "" && !strings.Contains(path, ".") {
				out[name] = path
			}
		}
	}
	return out
}

// EventDataTypeCompatible reports whether a payload field type may bind to an action arg.
func EventDataTypeCompatible(dataType, argType string) bool {
	if dataType == argType {
		return true
	}
	switch argType {
	case "text", "enum":
		return dataType == "text" || dataType == "enum" || dataType == "uuid" || dataType == "user"
	case "int", "bigint":
		return dataType == "int" || dataType == "bigint" || dataType == "number"
	case "number":
		return dataType == "number" || dataType == "int" || dataType == "bigint"
	case "boolean":
		return dataType == "boolean"
	case "date", "timestamp":
		return dataType == "date" || dataType == "timestamp" || dataType == "text"
	case "uuid", "user":
		return dataType == "uuid" || dataType == "user" || dataType == "text"
	case "json":
		return true
	}
	return false
}

// SchemaField returns the arg schema for a top-level data field name.
func SchemaField(schema []*Arg, name string) *Arg {
	for _, a := range schema {
		if a.Name == name {
			return a
		}
	}
	return nil
}

// EventTypeVersion parses the trailing .vN suffix; 0 when missing.
func EventTypeVersion(typ string) int {
	i := strings.LastIndex(typ, ".v")
	if i < 0 {
		return 0
	}
	n := 0
	for _, c := range typ[i+2:] {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func schemaTypesCompatible(oldT, newT string) bool {
	if oldT == newT {
		return true
	}
	return EventDataTypeCompatible(oldT, newT) && EventDataTypeCompatible(newT, oldT)
}

// BreakingSchemaChange reports whether newSchema breaks consumers of oldSchema.
func BreakingSchemaChange(oldSchema, newSchema []*Arg) (field string, incompatible bool) {
	oldBy := map[string]*Arg{}
	for _, a := range oldSchema {
		oldBy[a.Name] = a
	}
	newBy := map[string]*Arg{}
	for _, a := range newSchema {
		newBy[a.Name] = a
	}
	for name, oa := range oldBy {
		na := newBy[name]
		if na == nil {
			return name, false
		}
		if !schemaTypesCompatible(oa.Type, na.Type) {
			return name, true
		}
	}
	return "", false
}
