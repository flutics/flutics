package manifest

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	eventNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	stepNameRe  = identRe
)

// RecordEvents are emitted by the platform for every row an action writes.
var RecordEvents = []string{"record.inserted", "record.updated", "record.deleted"}

// PlatformEvents are emitted by Meadow itself.
var PlatformEvents = []string{"app.published", "app.deleted"}

func reservedEvent(name string) bool {
	return strings.HasPrefix(name, "record.") || strings.HasPrefix(name, "app.") || strings.HasPrefix(name, "meadow.")
}

// validateRules checks events, emits, composite steps, automations, column
// rules (pattern, min_length, transitions) and table checks.
func validateRules(r *Result, m *Manifest, tables map[string]*Table) {
	seen := map[string]bool{}
	for _, e := range m.Events {
		p := "events." + e.Name
		if !eventNameRe.MatchString(e.Name) {
			r.err(p, "event names are dotted lowercase identifiers, e.g. deal.won")
		} else if reservedEvent(e.Name) {
			r.err(p, "record.*, app.* and meadow.* are reserved for platform events")
		}
		if seen[e.Name] {
			r.err(p, "duplicate event")
		}
		seen[e.Name] = true
		validateVisibility(r, p, e.Visibility, e.ShareWith, false)
		for _, a := range e.Payload {
			if a.Type == "" || !contains(ArgTypes, a.Type) {
				r.err(p+".payload."+a.Name, "unknown type %q (use %s)", a.Type, strings.Join(ArgTypes, ", "))
			}
		}
	}

	for _, t := range m.Tables {
		tp := "tables." + t.Name
		for _, c := range t.Columns {
			cp := tp + ".columns." + c.Name
			if c.Pattern != "" {
				if c.Type != "text" {
					r.err(cp+".pattern", "only valid for text columns")
				} else if _, err := regexp.Compile(c.Pattern); err != nil {
					r.err(cp+".pattern", "invalid regular expression: %v", err)
				}
			}
			if c.MinLength < 0 || (c.MinLength > 0 && c.Type != "text") {
				r.err(cp+".min_length", "only valid for text columns")
			}
			if c.MaxLength > 0 && c.MinLength > c.MaxLength {
				r.err(cp+".min_length", "exceeds max_length")
			}
			if len(c.Transitions) > 0 || len(c.Initial) > 0 {
				if c.Type != "enum" {
					r.err(cp+".transitions", "state machines need an enum column")
					continue
				}
				for from, tos := range c.Transitions {
					if !contains(c.Values, from) {
						r.err(cp+".transitions", "%q is not one of the enum values", from)
					}
					for _, to := range tos {
						if !contains(c.Values, to) {
							r.err(cp+".transitions."+from, "%q is not one of the enum values", to)
						}
					}
				}
				for _, s := range c.Initial {
					if !contains(c.Values, s) {
						r.err(cp+".initial", "%q is not one of the enum values", s)
					}
				}
				if d, ok := c.Default.(string); ok && len(c.Initial) > 0 && !contains(c.Initial, d) {
					r.err(cp+".default", "default %q is not an initial state", d)
				}
			}
		}
		names := map[string]bool{}
		allowed := map[string]bool{t.Name: true}
		for i, ck := range t.Checks {
			p := fmt.Sprintf("%s.checks[%d]", tp, i)
			if !identRe.MatchString(ck.Name) {
				r.err(p+".name", "check names must be lowercase identifiers")
			}
			if names[ck.Name] {
				r.err(p+".name", "duplicate check")
			}
			names[ck.Name] = true
			if strings.TrimSpace(ck.Check) == "" {
				r.err(p+".check", "is required")
				continue
			}
			if err := CheckExpr(ck.Check, t.Name, allowed); err != nil {
				r.err(p+".check", "%v", err)
			}
			if strings.Contains(strings.ToLower(ck.Check), "select") {
				r.err(p+".check", "checks cannot contain subqueries")
			}
		}
	}

	for i, a := range m.Actions {
		p := fmt.Sprintf("actions[%d]", i)
		if a.ID != "" {
			p = "actions." + a.ID
		}
		if a.Kind == "composite" {
			validateComposite(r, p, a, m)
		} else if len(a.Steps) > 0 {
			r.err(p+".steps", "only composite actions take steps")
		}
		roots := []string{"args", "record", "previous", "user", "app"}
		if a.Kind == "composite" {
			roots = []string{"args", "steps", "user", "app"}
		}
		for j, e := range a.Emit {
			ep := fmt.Sprintf("%s.emit[%d]", p, j)
			if m.Event(e.Event) == nil {
				r.err(ep+".event", "event %q is not declared under events:", e.Event)
			}
			for k, v := range e.Payload {
				checkRefs(r, ep+".payload."+k, v, roots...)
			}
			if len(e.When) > 0 {
				t := tables[a.Table]
				if a.Kind == "composite" || a.Kind == "call_webhook" || t == nil {
					r.err(ep+".when", "when applies to insert_data, merge_data and delete_data actions")
					continue
				}
				for k := range e.When {
					if k != "id" && t.Column(k) == nil {
						r.err(ep+".when."+k, "%q is not a column of %s", k, a.Table)
					}
				}
			}
		}
	}

	ids := map[string]bool{}
	imports := map[string]bool{}
	for _, s := range m.Imports {
		imports[s] = true
	}
	for i, au := range m.Automations {
		if au.ID == "" {
			au.ID = fmt.Sprintf("%s_%d", strings.ReplaceAll(au.On, ".", "_"), i+1)
		}
		p := "automations." + au.ID
		if !identRe.MatchString(au.ID) {
			r.err(p+".id", "automation ids must be lowercase identifiers")
		}
		if ids[au.ID] {
			r.err(p, "duplicate automation id")
		}
		ids[au.ID] = true
		switch {
		case contains(RecordEvents, au.On):
			if au.From != "" && au.From != m.Slug {
				r.err(p+".from", "record events can only be subscribed to in the app that writes them")
			}
		case contains(PlatformEvents, au.On):
			r.err(p+".on", "platform events are available to webhook subscribers, not automations")
		case !eventNameRe.MatchString(au.On):
			r.err(p+".on", "must be an event name such as deal.won or record.inserted")
		}
		if au.From != "" && !slugRe.MatchString(au.From) {
			r.err(p+".from", "must be an app slug")
		}
		if au.Retries != nil && (*au.Retries < 0 || *au.Retries > 10) {
			r.err(p+".retries", "must be between 0 and 10")
		}
		if au.Run.Action == "" {
			r.err(p+".run.action", "is required")
		} else if au.Run.App == "" || au.Run.App == m.Slug {
			if a := m.Action(au.Run.Action); a == nil {
				r.err(p+".run.action", "%s has no action %q", m.Slug, au.Run.Action)
			}
		} else if !imports[au.Run.App+"."+au.Run.Action] {
			r.err(p+".run", "automations may only call this app's actions or imported actions; add %s.%s to imports", au.Run.App, au.Run.Action)
		}
		for k, v := range au.Run.Args {
			checkRefs(r, p+".run.args."+k, v, "event", "payload", "actor")
		}
	}
}

func validateComposite(r *Result, p string, a *Action, m *Manifest) {
	if a.Table != "" || len(a.Key) > 0 || a.Request != nil {
		r.err(p, "composite actions take args and steps, not table, key or request")
	}
	for _, arg := range a.Args {
		validateArg(r, p+".args."+arg.Name, arg, m)
	}
	if len(a.Steps) == 0 {
		r.err(p+".steps", "at least one step is required")
	}
	if len(a.Steps) > 20 {
		r.err(p+".steps", "at most 20 steps")
	}
	names := map[string]bool{}
	for i, st := range a.Steps {
		sp := fmt.Sprintf("%s.steps[%d]", p, i)
		if st.Name == "" {
			st.Name = fmt.Sprintf("step%d", i+1)
		}
		if !stepNameRe.MatchString(st.Name) || names[st.Name] {
			r.err(sp+".name", "step names must be unique lowercase identifiers")
		}
		roots := []string{"args", "user", "app", "steps"}
		for k, v := range st.Args {
			checkRefs(r, sp+".args."+k, v, roots...)
			for _, ref := range TemplateRefs(v) {
				parts := strings.Split(ref, ".")
				if parts[0] == "steps" && (len(parts) < 2 || !names[parts[1]]) {
					r.err(sp+".args."+k, "{{ %s }} refers to a step that has not run yet", ref)
				}
			}
		}
		names[st.Name] = true
		switch {
		case (st.Action == "") == (st.Query == ""):
			r.err(sp, "set exactly one of action or query")
		case st.Action != "":
			t := m.Action(st.Action)
			if t == nil {
				r.err(sp+".action", "unknown action %q", st.Action)
				continue
			}
			if t.Kind != "insert_data" && t.Kind != "merge_data" && t.Kind != "delete_data" {
				r.err(sp+".action", "steps run insert_data, merge_data or delete_data actions")
				continue
			}
			known := map[string]bool{}
			for _, ar := range t.Args {
				known[ar.Name] = true
			}
			for k := range st.Args {
				if !known[k] {
					r.err(sp+".args."+k, "%s has no argument %q", st.Action, k)
				}
			}
		default:
			q := m.Query(st.Query)
			if q == nil {
				r.err(sp+".query", "unknown query %q", st.Query)
				continue
			}
			known := map[string]bool{}
			for _, ar := range q.Args {
				known[ar.Name] = true
			}
			for k := range st.Args {
				if !known[k] {
					r.err(sp+".args."+k, "%s has no argument %q", st.Query, k)
				}
			}
		}
	}
}

// RulesSQL renders the per-table rules trigger (state machine transitions and
// initial states). It returns nil when the table has no state machine.
func RulesSQL(t *Table, n Names) (fn string, trigger string) {
	type sm struct {
		col *Column
	}
	cols := []*Column{}
	for _, c := range t.Columns {
		if c.Type == "enum" && (len(c.Transitions) > 0 || len(c.Initial) > 0) {
			cols = append(cols, c)
		}
	}
	if len(cols) == 0 {
		return "", ""
	}
	F := q(n.Schema) + "." + q(trunc63("meadow_rules_"+t.Name))
	T := q(n.Schema) + "." + q(t.Name)
	body := []string{}
	for _, c := range cols {
		C := "new." + q(c.Name)
		O := "old." + q(c.Name)
		label := t.Name + "." + c.Name
		cons := QuoteLiteral(trunc63(t.Name + "_" + c.Name + "_transition"))
		if len(c.Initial) > 0 {
			vals := []string{}
			for _, v := range c.Initial {
				vals = append(vals, QuoteLiteral(v))
			}
			body = append(body, fmt.Sprintf(`  if tg_op = 'INSERT' and %s is not null and %s not in (%s) then
    raise exception using errcode = 'check_violation', constraint = %s, hint = 'meadow:rule',
      message = format('%s cannot start as %%s (allowed: %s)', %s);
  end if;`, C, C, strings.Join(vals, ", "), cons, label, strings.Join(c.Initial, ", "), C))
		}
		if len(c.Transitions) > 0 {
			froms := make([]string, 0, len(c.Transitions))
			for f := range c.Transitions {
				froms = append(froms, f)
			}
			sort.Strings(froms)
			pairs := []string{}
			for _, f := range froms {
				for _, to := range c.Transitions[f] {
					pairs = append(pairs, fmt.Sprintf("(%s, %s)", QuoteLiteral(f), QuoteLiteral(to)))
				}
			}
			allowed := "false"
			if len(pairs) > 0 {
				allowed = fmt.Sprintf("(%s, %s) in (%s)", O, C, strings.Join(pairs, ", "))
			}
			body = append(body, fmt.Sprintf(`  if tg_op = 'UPDATE' and %s is distinct from %s and %s is not null and %s is not null and not %s then
    raise exception using errcode = 'check_violation', constraint = %s, hint = 'meadow:rule',
      message = format('%s cannot change from %%s to %%s', %s, %s);
  end if;`, C, O, O, C, allowed, cons, label, O, C))
		}
	}
	fn = fmt.Sprintf("create or replace function %s() returns trigger language plpgsql as $meadow$\nbegin\n%s\n  return new;\nend\n$meadow$", F, strings.Join(body, "\n"))
	trigger = fmt.Sprintf("create trigger meadow_rules before insert or update on %s for each row execute function %s()", T, F)
	return fn, trigger
}

// rulesSteps renders the rules step for every table (re-rendered on every publish).
func rulesSteps(old, next *Manifest, n Names) []string {
	sqls := []string{}
	for _, t := range next.Tables {
		T := q(n.Schema) + "." + q(t.Name)
		F := q(n.Schema) + "." + q(trunc63("meadow_rules_"+t.Name))
		fn, trg := RulesSQL(t, n)
		sqls = append(sqls, fmt.Sprintf("drop trigger if exists meadow_rules on %s", T))
		if fn == "" {
			sqls = append(sqls, fmt.Sprintf("drop function if exists %s()", F))
			continue
		}
		sqls = append(sqls, fn, trg)
	}
	return sqls
}

func checkConstraintName(t, name string) string { return q(trunc63(t + "_" + name + "_rule")) }

// checkSteps diffs table-level checks.
func checkSteps(p *Plan, ot, t *Table, n Names) {
	T := q(n.Schema) + "." + q(t.Name)
	old := map[string]*Check{}
	if ot != nil {
		for _, c := range ot.Checks {
			old[c.Name] = c
		}
	}
	for _, c := range t.Checks {
		o := old[c.Name]
		if o != nil && o.Check == c.Check {
			continue
		}
		p.add(Step{Op: "add_check", Target: t.Name + "." + c.Name, Note: "existing rows must satisfy it",
			SQL: []string{fmt.Sprintf("alter table %s drop constraint if exists %s", T, checkConstraintName(t.Name, c.Name)),
				fmt.Sprintf("alter table %s add constraint %s check (%s)", T, checkConstraintName(t.Name, c.Name), c.Check)}})
	}
	for name := range old {
		found := false
		for _, c := range t.Checks {
			if c.Name == name {
				found = true
			}
		}
		if !found {
			p.add(Step{Op: "drop_check", Target: t.Name + "." + name,
				SQL: []string{fmt.Sprintf("alter table %s drop constraint if exists %s", T, checkConstraintName(t.Name, name))}})
		}
	}
}

// CheckMessage returns the message for a table check constraint name, if any.
func (m *Manifest) CheckMessage(constraint string) string {
	for _, t := range m.Tables {
		for _, c := range t.Checks {
			if trunc63(t.Name+"_"+c.Name+"_rule") == constraint {
				if c.Message != "" {
					return c.Message
				}
				return fmt.Sprintf("%s violates rule %s", t.Name, c.Name)
			}
		}
		for _, c := range t.Columns {
			if trunc63(t.Name+"_"+c.Name+"_chk") == constraint {
				return columnRuleText(t.Name, c)
			}
		}
	}
	return ""
}

func columnRuleText(table string, c *Column) string {
	parts := []string{}
	if c.Type == "enum" {
		parts = append(parts, "one of "+strings.Join(c.Values, ", "))
	}
	if c.MinLength > 0 {
		parts = append(parts, fmt.Sprintf("at least %d characters", c.MinLength))
	}
	if c.MaxLength > 0 {
		parts = append(parts, fmt.Sprintf("at most %d characters", c.MaxLength))
	}
	if c.Pattern != "" {
		parts = append(parts, "matching "+c.Pattern)
	}
	if c.Min != nil {
		parts = append(parts, fmt.Sprintf(">= %v", *c.Min))
	}
	if c.Max != nil {
		parts = append(parts, fmt.Sprintf("<= %v", *c.Max))
	}
	return fmt.Sprintf("%s.%s must be %s", table, c.Name, strings.Join(parts, ", "))
}
