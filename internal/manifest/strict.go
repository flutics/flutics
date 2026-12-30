package manifest

import (
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

func yamlAllowedKeys(sample interface{}) map[string]bool {
	t := reflect.TypeOf(sample)
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	out := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("yaml")
		if tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = strings.ToLower(f.Name)
		}
		out[name] = true
	}
	return out
}

var (
	topLevelKeys      = yamlAllowedKeys(rawManifest{})
	uploadKeys        = yamlAllowedKeys(Uploads{})
	searchKeys        = yamlAllowedKeys(Search{})
	uploadSlotKeys    = yamlAllowedKeys(UploadSlot{})
	rawTableKeys      = yamlAllowedKeys(rawTable{})
	columnKeys        = yamlAllowedKeys(Column{})
	rawQueryKeys      = without(yamlAllowedKeys(rawQuery{}), "cache")
	rawActionKeys     = yamlAllowedKeys(rawAction{})
	rawExportKeys     = yamlAllowedKeys(rawExport{})
	connectionKeys    = yamlAllowedKeys(Connection{})
	argKeys           = yamlAllowedKeys(Arg{})
	limitsKeys        = yamlAllowedKeys(Limits{})
	aggregateKeys     = yamlAllowedKeys(Aggregate{})
	actionLimitsKeys  = yamlAllowedKeys(ActionLimits{})
	rlsKeys           = yamlAllowedKeys(RLS{})
	smKeys            = yamlAllowedKeys(StateMachine{})
	sequenceKeys      = yamlAllowedKeys(Sequence{})
	webhookKeys       = yamlAllowedKeys(WebhookRequest{})
	actionHookKeys    = yamlAllowedKeys(ActionHook{})
	assertionKeys     = yamlAllowedKeys(Assertion{})
	assertErrKeys     = yamlAllowedKeys(AssertionError{})
	mutationKeys      = yamlAllowedKeys(Mutation{})
	auditKeys         = yamlAllowedKeys(ActionAudit{})
	afterCommitKeys   = yamlAllowedKeys(AfterCommitStep{})
	secretRefKeys     = yamlAllowedKeys(SecretRef{})
	groupDeclKeys     = yamlAllowedKeys(GroupDecl{})
	labelKeys         = yamlAllowedKeys(LocalizedLabel{})
	emitKeys          = yamlAllowedKeys(Emit{})
	subscriptionKeys  = yamlAllowedKeys(Subscription{})
	scheduleKeys      = yamlAllowedKeys(Schedule{})
	cacheKeys         = yamlAllowedKeys(CacheNamespace{})
	channelKeys       = yamlAllowedKeys(Channel{})
	publishKeys       = yamlAllowedKeys(Publish{})
	cacheWriteKeys    = yamlAllowedKeys(CacheWrite{})
	emailTemplateKeys = yamlAllowedKeys(EmailTemplate{})
	integrationKeys   = yamlAllowedKeys(Integration{})
)

func without(m map[string]bool, drop string) map[string]bool {
	out := map[string]bool{}
	for k, v := range m {
		if k != drop {
			out[k] = v
		}
	}
	return out
}

func strictParse(root *yaml.Node) error {
	if root == nil || root.Kind == 0 {
		return nil
	}
	if err := strictMappingKeys(root, "", topLevelKeys); err != nil {
		return err
	}
	if err := walkTables(yamlMappingChild(root, "tables")); err != nil {
		return err
	}
	if err := walkStateMachines(yamlMappingChild(root, "state_machines")); err != nil {
		return err
	}
	if err := walkConnections(yamlMappingChild(root, "connections")); err != nil {
		return err
	}
	if err := walkSequenceEntries(yamlMappingChild(root, "sequences"), "sequences", sequenceKeys); err != nil {
		return err
	}
	if err := walkQueries(yamlMappingChild(root, "queries")); err != nil {
		return err
	}
	if err := walkActions(yamlMappingChild(root, "actions")); err != nil {
		return err
	}
	if err := walkSubscribes(yamlMappingChild(root, "subscribes")); err != nil {
		return err
	}
	if err := strictMappingKeys(yamlMappingChild(root, "search"), "search", searchKeys); err != nil {
		return err
	}
	if err := walkMappingList(yamlMappingChild(root, "schedules"), "schedules", scheduleKeys); err != nil {
		return err
	}
	if err := walkMappingList(yamlMappingChild(root, "cache"), "cache", cacheKeys); err != nil {
		return err
	}
	if err := walkMappingList(yamlMappingChild(root, "realtime"), "realtime", channelKeys); err != nil {
		return err
	}
	if err := walkExports(yamlMappingChild(root, "exports")); err != nil {
		return err
	}
	if err := walkUploads(yamlMappingChild(root, "uploads")); err != nil {
		return err
	}
	if err := walkSequenceEntries(yamlMappingChild(root, "secrets"), "secrets", secretRefKeys); err != nil {
		return err
	}
	if err := walkSequenceEntries(yamlMappingChild(root, "groups"), "groups", groupDeclKeys); err != nil {
		return err
	}
	if err := eachMapping(yamlMappingChild(root, "labels"), "labels", nil, func(k string, v *yaml.Node) error {
		return strictMappingKeys(v, "labels."+k, labelKeys)
	}); err != nil {
		return err
	}
	if err := walkSequenceEntries(yamlMappingChild(root, "email_templates"), "email_templates", emailTemplateKeys); err != nil {
		return err
	}
	if err := walkMappingList(yamlMappingChild(root, "integrations"), "integrations", integrationKeys); err != nil {
		return err
	}
	return nil
}

// walkSequenceEntries rejects unknown keys inside each entry of a top-level
// list, matching the schema's additionalProperties: false.
func walkSequenceEntries(n *yaml.Node, field string, allowed map[string]bool) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return &ParseError{fmt.Sprintf("%s: expected a list (line %d)", field, n.Line)}
	}
	for i, it := range n.Content {
		if err := strictMappingKeys(it, fmt.Sprintf("%s[%d]", field, i), allowed); err != nil {
			return err
		}
	}
	return nil
}

func walkUploads(n *yaml.Node) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if err := strictMappingKeys(n, "uploads", uploadKeys); err != nil {
		return err
	}
	return eachMapping(yamlMappingChild(n, "slots"), "uploads.slots", nil, func(_ string, v *yaml.Node) error {
		return strictMappingKeys(v, "uploads.slots.*", uploadSlotKeys)
	})
}

func yamlMappingChild(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func yamlMappingScalar(m *yaml.Node, key string) string {
	v := yamlMappingChild(m, key)
	if v == nil || v.Kind != yaml.ScalarNode {
		return ""
	}
	return v.Value
}

func walkTables(n *yaml.Node) error {
	return eachMapping(n, "tables", nil, func(name string, v *yaml.Node) error {
		if err := strictMappingKeys(v, "tables."+name, rawTableKeys); err != nil {
			return err
		}
		rls := yamlMappingChild(v, "rls")
		if rls != nil && rls.Kind == yaml.MappingNode {
			if err := strictMappingKeys(rls, "tables."+name+".rls", rlsKeys); err != nil {
				return err
			}
		}
		return eachMapping(yamlMappingChild(v, "columns"), "tables."+name+".columns", nil, func(cn string, cv *yaml.Node) error {
			if cv.Kind == yaml.ScalarNode {
				return nil
			}
			return strictMappingKeys(cv, "tables."+name+".columns."+cn, columnKeys)
		})
	})
}

func walkStateMachines(n *yaml.Node) error {
	return eachMapping(n, "state_machines", nil, func(name string, v *yaml.Node) error {
		return strictMappingKeys(v, "state_machines."+name, smKeys)
	})
}

func walkConnections(n *yaml.Node) error {
	if n == nil || n.Kind == 0 || (n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "")) {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return &ParseError{fmt.Sprintf("connections: expected a list (line %d)", n.Line)}
	}
	for i, it := range n.Content {
		if it.Kind == yaml.ScalarNode {
			continue
		}
		if err := strictMappingKeys(it, fmt.Sprintf("connections[%d]", i), connectionKeys); err != nil {
			return err
		}
	}
	return nil
}

func walkQueries(n *yaml.Node) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return &ParseError{fmt.Sprintf("queries: expected a list (line %d)", n.Line)}
	}
	for i, it := range n.Content {
		id := yamlMappingScalar(it, "id")
		path := queryPath(id, i)
		if err := strictMappingKeys(it, path, rawQueryKeys); err != nil {
			return err
		}
		if err := walkArgs(yamlMappingChild(it, "args"), path+".args"); err != nil {
			return err
		}
		lim := yamlMappingChild(it, "limits")
		if lim != nil && lim.Kind != yaml.ScalarNode {
			if err := strictMappingKeys(lim, path+".limits", limitsKeys); err != nil {
				return err
			}
		}
		if ag := yamlMappingChild(it, "aggregate"); ag != nil && ag.Kind == yaml.MappingNode {
			if err := strictMappingKeys(ag, path+".aggregate", aggregateKeys); err != nil {
				return err
			}
		}
	}
	return nil
}

func queryPath(id string, i int) string {
	if id != "" {
		return "queries." + id
	}
	return fmt.Sprintf("queries[%d]", i)
}

func actionPath(id string, i int) string {
	if id != "" {
		return "actions." + id
	}
	return fmt.Sprintf("actions[%d]", i)
}

func walkSubscribes(n *yaml.Node) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	return walkMappingList(n, "subscribes", subscriptionKeys)
}

func walkActions(n *yaml.Node) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return &ParseError{fmt.Sprintf("actions: expected a list (line %d)", n.Line)}
	}
	for i, it := range n.Content {
		id := yamlMappingScalar(it, "id")
		path := actionPath(id, i)
		if err := strictMappingKeys(it, path, rawActionKeys); err != nil {
			return err
		}
		if err := walkArgs(yamlMappingChild(it, "args"), path+".args"); err != nil {
			return err
		}
		req := yamlMappingChild(it, "request")
		if req != nil && req.Kind == yaml.MappingNode {
			if err := strictMappingKeys(req, path+".request", webhookKeys); err != nil {
				return err
			}
		}
		if hk := yamlMappingChild(it, "hook"); hk != nil && hk.Kind == yaml.MappingNode {
			if err := strictMappingKeys(hk, path+".hook", actionHookKeys); err != nil {
				return err
			}
		}
		if err := walkAssertionList(yamlMappingChild(it, "assertions"), path+".assertions"); err != nil {
			return err
		}
		if err := walkMutationList(yamlMappingChild(it, "mutations"), path+".mutations"); err != nil {
			return err
		}
		aud := yamlMappingChild(it, "audit")
		if aud != nil && aud.Kind == yaml.MappingNode {
			if err := strictMappingKeys(aud, path+".audit", auditKeys); err != nil {
				return err
			}
		}
		if err := walkAfterCommit(yamlMappingChild(it, "after_commit"), path+".after_commit"); err != nil {
			return err
		}
		if err := walkEmits(yamlMappingChild(it, "emits"), path+".emits"); err != nil {
			return err
		}
		if err := walkMappingList(yamlMappingChild(it, "publishes"), path+".publishes", publishKeys); err != nil {
			return err
		}
		if err := walkMappingList(yamlMappingChild(it, "caches"), path+".caches", cacheWriteKeys); err != nil {
			return err
		}
		lim := yamlMappingChild(it, "limits")
		if lim != nil && lim.Kind != yaml.ScalarNode {
			if err := strictMappingKeys(lim, path+".limits", actionLimitsKeys); err != nil {
				return err
			}
		}
	}
	return nil
}

func walkArgs(n *yaml.Node, path string) error {
	return eachMapping(n, path, nil, func(name string, v *yaml.Node) error {
		if v.Kind == yaml.ScalarNode {
			return nil
		}
		return strictMappingKeys(v, path+"."+name, argKeys)
	})
}

func walkAssertionList(n *yaml.Node, path string) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return &ParseError{fmt.Sprintf("%s: expected a list (line %d)", path, n.Line)}
	}
	for i, it := range n.Content {
		p := fmt.Sprintf("%s[%d]", path, i)
		if err := strictMappingKeys(it, p, assertionKeys); err != nil {
			return err
		}
		errN := yamlMappingChild(it, "error")
		if errN != nil && errN.Kind == yaml.MappingNode {
			if err := strictMappingKeys(errN, p+".error", assertErrKeys); err != nil {
				return err
			}
		}
	}
	return nil
}

func walkMutationList(n *yaml.Node, path string) error {
	return walkMappingList(n, path, mutationKeys)
}

func walkEmits(n *yaml.Node, path string) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return &ParseError{fmt.Sprintf("%s: expected a list (line %d)", path, n.Line)}
	}
	for i, it := range n.Content {
		p := fmt.Sprintf("%s[%d]", path, i)
		if err := strictMappingKeys(it, p, emitKeys); err != nil {
			return err
		}
		schema := yamlMappingChild(it, "schema")
		if schema == nil || schema.Kind == 0 {
			continue
		}
		if schema.Kind != yaml.SequenceNode {
			return &ParseError{fmt.Sprintf("%s.schema: expected a list (line %d)", p, schema.Line)}
		}
		for j, arg := range schema.Content {
			if err := strictMappingKeys(arg, fmt.Sprintf("%s.schema[%d]", p, j), argKeys); err != nil {
				return err
			}
		}
	}
	return nil
}

func walkMappingList(n *yaml.Node, path string, keys map[string]bool) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return &ParseError{fmt.Sprintf("%s: expected a list (line %d)", path, n.Line)}
	}
	for i, it := range n.Content {
		if it.Tag == "!!null" { // decodes to a nil entry that validation would dereference
			return &ParseError{fmt.Sprintf("%s[%d]: is empty (line %d)", path, i, it.Line)}
		}
		if err := strictMappingKeys(it, fmt.Sprintf("%s[%d]", path, i), keys); err != nil {
			return err
		}
	}
	return nil
}

func walkAfterCommit(n *yaml.Node, path string) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return &ParseError{fmt.Sprintf("%s: expected a list (line %d)", path, n.Line)}
	}
	for i, it := range n.Content {
		p := fmt.Sprintf("%s[%d]", path, i)
		if err := strictMappingKeys(it, p, afterCommitKeys); err != nil {
			return err
		}
		hook := yamlMappingChild(it, "webhook")
		if hook != nil && hook.Kind == yaml.MappingNode {
			if err := strictMappingKeys(hook, p+".webhook", webhookKeys); err != nil {
				return err
			}
		}
	}
	return nil
}

func walkExports(n *yaml.Node) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return &ParseError{fmt.Sprintf("exports: expected a list (line %d)", n.Line)}
	}
	for i, it := range n.Content {
		name := yamlMappingScalar(it, "name")
		path := "exports[" + fmt.Sprint(i) + "]"
		if name != "" {
			path = "exports." + name
		}
		if err := strictMappingKeys(it, path, rawExportKeys); err != nil {
			return err
		}
		if err := eachMapping(yamlMappingChild(it, "columns"), path+".columns", nil, func(cn string, cv *yaml.Node) error {
			if cv.Kind == yaml.ScalarNode {
				return nil
			}
			return strictMappingKeys(cv, path+".columns."+cn, columnKeys)
		}); err != nil {
			return err
		}
	}
	return nil
}

func strictMappingKeys(n *yaml.Node, path string, allowed map[string]bool) error {
	if n == nil || n.Kind == 0 || allowed == nil {
		return nil
	}
	if n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "") {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i].Value
		if !allowed[k] {
			p := path
			if p != "" {
				p += "." + k
			} else {
				p = k
			}
			return &ParseError{unknownKeyMsg(p, k, allowed)}
		}
	}
	return nil
}

func unknownKeyMsg(path, key string, allowed map[string]bool) string {
	msg := path + ": unknown key"
	if s := suggestKey(key, allowed); s != "" {
		msg += " (did you mean " + s + "?)"
	}
	return msg
}

func suggestKey(key string, allowed map[string]bool) string {
	best := ""
	bestD := 4
	for k := range allowed {
		d := levenshtein(key, k)
		if d < bestD {
			bestD = d
			best = k
		}
	}
	if best == "" {
		return ""
	}
	return best
}

func levenshtein(a, b string) int {
	if a == b {
		return 0
	}
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[lb]
}
