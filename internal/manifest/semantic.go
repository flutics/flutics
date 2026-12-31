package manifest

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Semantic declares governed metrics over the app's own tables or imported
// export views. Field names follow MetricFlow (semantic models, entities,
// dimensions, measures, simple/ratio/derived metrics). Metrics compile onto the
// aggregate engine (CompileMetrics), so a metric query is an ordinary query:
// it runs under the app's restricted role with the caller's RLS.
type Semantic struct {
	Models    []*SemModel  `json:"models" yaml:"models"`
	Metrics   []*SemMetric `json:"metrics" yaml:"metrics"`
	CostRules []*CostRule  `json:"cost_rules,omitempty" yaml:"cost_rules"`
}

type SemModel struct {
	Name string `json:"name" yaml:"name"`
	// Table is one of the app's tables or an imported export view; for an
	// import, Columns declares its column names and types (checked at publish).
	Table      string            `json:"table" yaml:"table"`
	Columns    map[string]string `json:"columns,omitempty" yaml:"columns"`
	Entities   []*SemEntity      `json:"entities,omitempty" yaml:"entities"`
	Dimensions []*SemDimension   `json:"dimensions" yaml:"dimensions"`
	Measures   []*SemMeasure     `json:"measures" yaml:"measures"`
	Time       string            `json:"time,omitempty" yaml:"time"`
}

// SemEntity is declared for the later MetricFlow sidecar; v1 joins by shared dimension name.
type SemEntity struct {
	Name   string `json:"name" yaml:"name"`
	Type   string `json:"type" yaml:"type"` // primary | foreign | unique | natural
	Column string `json:"column,omitempty" yaml:"column"`
}

// SemDimension is a column of the model's table with the same name.
type SemDimension struct {
	Name  string `json:"name" yaml:"name"`
	Type  string `json:"type" yaml:"type"`             // categorical | time
	Grain string `json:"grain,omitempty" yaml:"grain"` // native grain of a time dimension
}

type SemMeasure struct {
	Name   string     `json:"name" yaml:"name"`
	Agg    string     `json:"agg" yaml:"agg"` // count | sum | avg | min | max
	Column string     `json:"column,omitempty" yaml:"column"`
	Format *SemFormat `json:"format,omitempty" yaml:"format"`
}

type SemMetric struct {
	Name        string            `json:"name" yaml:"name"`
	Description string            `json:"description,omitempty" yaml:"description"`
	Type        string            `json:"type" yaml:"type"` // simple | ratio | derived
	Measure     string            `json:"measure,omitempty" yaml:"measure"`
	Where       map[string]string `json:"where,omitempty" yaml:"where"` // equality on categorical dimensions
	Numerator   string            `json:"numerator,omitempty" yaml:"numerator"`
	Denominator string            `json:"denominator,omitempty" yaml:"denominator"`
	Expr        string            `json:"expr,omitempty" yaml:"expr"`
	Owners      []string          `json:"owners,omitempty" yaml:"owners"`
	Status      string            `json:"status,omitempty" yaml:"status"`     // draft (default) | certified | deprecated
	Requires    []string          `json:"requires,omitempty" yaml:"requires"` // groups the caller must be in
	Unit        string            `json:"unit,omitempty" yaml:"unit"`
	Format      *SemFormat        `json:"format,omitempty" yaml:"format"` // overrides the measure's; needed on ratio and derived metrics
}

// parseSemantic decodes the semantic block, rejecting unknown keys: a typo in
// `requires` must not silently drop a restriction.
func parseSemantic(n *yaml.Node) (*Semantic, error) {
	if n == nil || n.Kind == 0 {
		return nil, nil
	}
	b, err := yaml.Marshal(n)
	if err != nil {
		return nil, &ParseError{"semantic: " + err.Error()}
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var s Semantic
	if err := dec.Decode(&s); err != nil {
		return nil, &ParseError{"semantic: " + strings.TrimPrefix(err.Error(), "yaml: ")}
	}
	return &s, nil
}

func (md *SemModel) dim(name string) *SemDimension {
	for _, d := range md.Dimensions {
		if d.Name == name {
			return d
		}
	}
	return nil
}

func (md *SemModel) measure(name string) *SemMeasure {
	for _, x := range md.Measures {
		if x.Name == name {
			return x
		}
	}
	return nil
}

func (s *Semantic) metric(name string) *SemMetric {
	for _, x := range s.Metrics {
		if x.Name == name {
			return x
		}
	}
	return nil
}

// colType is the type of a model column: a table column, a declared import column or a platform column.
func (m *Manifest) semColType(md *SemModel, col string) (string, bool) {
	if t := m.Table(md.Table); t != nil {
		if c := t.Column(col); c != nil {
			return c.Type, true
		}
		if isPlatformCol(col) {
			return platformColType(col), true
		}
		return "", false
	}
	ty, ok := md.Columns[col]
	return ty, ok
}

func (md *SemModel) aggregate() *Aggregate {
	a := &Aggregate{Table: md.Table, Columns: md.Columns, noLimit: true}
	for _, d := range md.Dimensions {
		if d.Type == "time" {
			if d.Name == md.Time {
				a.Bucket = &AggBucket{Column: d.Name, By: "day", As: "bucket"}
			}
			continue
		}
		a.GroupBy = append(a.GroupBy, d.Name)
	}
	for _, x := range md.Measures {
		a.Metrics = append(a.Metrics, &AggMetric{Fn: x.Agg, Column: x.Column, As: x.Name})
	}
	return a
}

// ImportColumnDecls returns the declared columns per imported export, from
// aggregate queries and semantic models, so a publish can check them against
// the exporter's declared export columns.
func (m *Manifest) ImportColumnDecls() map[string][]map[string]string {
	out := map[string][]map[string]string{}
	add := func(table string, cols map[string]string) {
		if len(cols) > 0 && importedName(m, table) {
			out[table] = append(out[table], cols)
		}
	}
	for _, q := range m.Queries {
		if q.Aggregate != nil {
			add(q.Aggregate.Table, q.Aggregate.Columns)
		}
	}
	if m.Semantic != nil {
		for _, md := range m.Semantic.Models {
			add(md.Table, md.Columns)
		}
	}
	return out
}

var semStatuses = []string{"draft", "certified", "deprecated"}

func validateSemantic(r *Result, m *Manifest) {
	s := m.Semantic
	if s == nil {
		return
	}
	if len(s.Models) == 0 {
		r.err("semantic.models", "at least one model is required")
	}
	models := map[string]*SemModel{}
	measureOwner := map[string]*SemModel{}
	for i, md := range s.Models {
		p := fmt.Sprintf("semantic.models[%d]", i)
		if !identRe.MatchString(md.Name) {
			r.err(p+".name", "must be a lowercase identifier")
		} else if models[md.Name] != nil {
			r.err(p+".name", "duplicate model %q", md.Name)
		}
		models[md.Name] = md
		dims := map[string]bool{}
		for j, d := range md.Dimensions {
			dp := fmt.Sprintf("%s.dimensions[%d]", p, j)
			switch {
			case !identRe.MatchString(d.Name) || d.Name == "time":
				r.err(dp+".name", "must be a lowercase identifier other than \"time\" (the column name is used)")
			case dims[d.Name]:
				r.err(dp+".name", "duplicate dimension %q", d.Name)
			}
			dims[d.Name] = true
			if d.Type != "categorical" && d.Type != "time" {
				r.err(dp+".type", "must be categorical or time")
			}
			if d.Grain != "" && d.Type != "time" || d.Grain != "" && !contains([]string{"day", "week", "month"}, d.Grain) {
				r.err(dp+".grain", "only a time dimension has a grain: day, week or month")
			}
		}
		if md.Time != "" {
			if d := md.dim(md.Time); d == nil || d.Type != "time" {
				r.err(p+".time", "must name a dimension of type time")
			}
		}
		for j, x := range md.Measures {
			mp := fmt.Sprintf("%s.measures[%d]", p, j)
			if !identRe.MatchString(x.Name) {
				r.err(mp+".name", "must be a lowercase identifier")
			} else if o := measureOwner[x.Name]; o != nil {
				r.err(mp+".name", "measure %q is already defined in model %q", x.Name, o.Name)
			}
			measureOwner[x.Name] = md
			validateFormat(r, mp+".format", x.Format)
		}
		if len(md.Measures) > 0 {
			// compileAggregate checks the table, columns and numeric types.
			compileAggregate(r, p, m, &Query{Aggregate: md.aggregate()})
		}
	}
	names := map[string]bool{}
	deps := map[string][]string{}
	for i, mt := range s.Metrics {
		p := fmt.Sprintf("semantic.metrics[%d]", i)
		if !identRe.MatchString(mt.Name) {
			r.err(p+".name", "must be a lowercase identifier")
		} else if mt.Name == "time" {
			r.err(p+".name", "\"time\" is reserved for the time bucket")
		} else if names[mt.Name] {
			r.err(p+".name", "duplicate metric %q", mt.Name)
		}
		names[mt.Name] = true
		if mt.Status == "" {
			mt.Status = "draft"
		}
		if !contains(semStatuses, mt.Status) {
			r.err(p+".status", "must be draft, certified or deprecated")
		}
		validateFormat(r, p+".format", mt.Format)
		for _, g := range mt.Requires {
			if strings.TrimSpace(g) == "" {
				r.err(p+".requires", "group names must not be empty")
			}
		}
		switch mt.Type {
		case "simple":
			md := measureOwner[mt.Measure]
			if md == nil {
				r.err(p+".measure", "unknown measure %q", mt.Measure)
				break
			}
			for k, v := range mt.Where {
				if d := md.dim(k); d == nil || d.Type != "categorical" {
					r.err(p+".where."+k, "must be a categorical dimension of model %q", md.Name)
				} else if v == "" {
					r.err(p+".where."+k, "value is required")
				}
			}
		case "ratio":
			deps[mt.Name] = []string{mt.Numerator, mt.Denominator}
		case "derived":
			e, err := parseMetricExpr(mt.Expr)
			if err != nil {
				r.err(p+".expr", "%v", err)
				break
			}
			deps[mt.Name] = e.names(nil)
			if len(deps[mt.Name]) == 0 {
				r.err(p+".expr", "must reference at least one metric")
			}
		default:
			r.err(p+".type", "must be simple, ratio or derived")
		}
	}
	for i, mt := range s.Metrics {
		for _, d := range deps[mt.Name] {
			if s.metric(d) == nil {
				r.err(fmt.Sprintf("semantic.metrics[%d]", i), "metric %q refers to unknown metric %q", mt.Name, d)
			}
		}
	}
	defer validateCostRules(r, m)
	// cycles
	state := map[string]int{}
	var visit func(string) bool
	visit = func(n string) bool {
		switch state[n] {
		case 1:
			return true
		case 2:
			return false
		}
		state[n] = 1
		for _, d := range deps[n] {
			if visit(d) {
				return true
			}
		}
		state[n] = 2
		return false
	}
	for _, mt := range s.Metrics {
		if visit(mt.Name) {
			r.err("semantic.metrics", "metric %q is part of a cycle", mt.Name)
			break
		}
	}
}

// ---- expressions: + - * / ( ) over metric names and numbers, parsed here and never pasted into SQL ----

type mexpr struct {
	op   byte // 0 leaf; + - * /
	name string
	num  string
	l, r *mexpr
}

func (e *mexpr) names(acc []string) []string {
	if e == nil {
		return acc
	}
	if e.op == 0 {
		if e.name != "" {
			acc = append(acc, e.name)
		}
		return acc
	}
	return e.r.names(e.l.names(acc))
}

func parseMetricExpr(src string) (*mexpr, error) {
	p := &mparser{s: strings.TrimSpace(src)}
	if p.s == "" {
		return nil, fmt.Errorf("is required")
	}
	e, err := p.sum()
	if err != nil {
		return nil, err
	}
	if p.skip(); p.i != len(p.s) {
		return nil, fmt.Errorf("unexpected %q at position %d", p.s[p.i:p.i+1], p.i)
	}
	return e, nil
}

type mparser struct {
	s string
	i int
}

func (p *mparser) skip() {
	for p.i < len(p.s) && p.s[p.i] == ' ' {
		p.i++
	}
}

func (p *mparser) sum() (*mexpr, error) {
	l, err := p.prod()
	for err == nil {
		p.skip()
		if p.i >= len(p.s) || (p.s[p.i] != '+' && p.s[p.i] != '-') {
			return l, nil
		}
		op := p.s[p.i]
		p.i++
		var r *mexpr
		if r, err = p.prod(); err == nil {
			l = &mexpr{op: op, l: l, r: r}
		}
	}
	return nil, err
}

func (p *mparser) prod() (*mexpr, error) {
	l, err := p.atom()
	for err == nil {
		p.skip()
		if p.i >= len(p.s) || (p.s[p.i] != '*' && p.s[p.i] != '/') {
			return l, nil
		}
		op := p.s[p.i]
		p.i++
		var r *mexpr
		if r, err = p.atom(); err == nil {
			l = &mexpr{op: op, l: l, r: r}
		}
	}
	return nil, err
}

func (p *mparser) atom() (*mexpr, error) {
	p.skip()
	if p.i >= len(p.s) {
		return nil, fmt.Errorf("expression ends early")
	}
	c := p.s[p.i]
	if c == '(' {
		p.i++
		e, err := p.sum()
		if err != nil {
			return nil, err
		}
		if p.skip(); p.i >= len(p.s) || p.s[p.i] != ')' {
			return nil, fmt.Errorf("missing )")
		}
		p.i++
		return e, nil
	}
	j := p.i
	switch {
	case c >= '0' && c <= '9':
		for j < len(p.s) && (p.s[j] >= '0' && p.s[j] <= '9' || p.s[j] == '.') {
			j++
		}
		num := p.s[p.i:j]
		if strings.Count(num, ".") > 1 || strings.HasSuffix(num, ".") || len(num) > 18 {
			return nil, fmt.Errorf("bad number %q", num)
		}
		p.i = j
		return &mexpr{num: num}, nil
	case c >= 'a' && c <= 'z':
		for j < len(p.s) && (p.s[j] >= 'a' && p.s[j] <= 'z' || p.s[j] >= '0' && p.s[j] <= '9' || p.s[j] == '_') {
			j++
		}
		name := p.s[p.i:j]
		p.i = j
		return &mexpr{name: name}, nil
	}
	return nil, fmt.Errorf("unexpected %q at position %d", string(c), p.i)
}

// ---- compilation ----

// MetricRequest is a query over metrics. Where is equality on categorical
// dimensions; GroupBy lists categorical dimensions.
type MetricRequest struct {
	Metrics []string          `json:"metrics"`
	GroupBy []string          `json:"group_by"`
	Where   map[string]string `json:"where"`
	Time    *MetricTime       `json:"time"`
	Limit   int               `json:"limit"`
}

// MetricTime bounds the range ([From, To), dates) and buckets rows by Grain.
// A range is snapped outward to grain boundaries so a mid-month From cannot
// keep a whole month of one model against half a month of another.
type MetricTime struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Grain string `json:"grain"`
}

// MetricPlan is a compiled metric query: SQL with positional parameters.
type MetricPlan struct {
	SQL     string         `json:"sql"`
	Params  []any          `json:"params"`
	Columns []string       `json:"columns"`
	Limit   int            `json:"limit"`
	Lineage map[string]any `json:"lineage"`
}

// MetricInfo describes a metric a caller may query.
type MetricInfo struct {
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	Type        string     `json:"type"`
	Status      string     `json:"status"`
	Owners      []string   `json:"owners,omitempty"`
	Unit        string     `json:"unit,omitempty"`
	Format      *SemFormat `json:"format,omitempty"`
	Definition  string     `json:"definition"`
	Dimensions  []string   `json:"dimensions"`
	Time        bool       `json:"time"`
}

func hasGroups(have []string, need []string) (missing string, ok bool) {
	for _, n := range need {
		found := false
		for _, h := range have {
			if strings.EqualFold(h, n) {
				found = true
			}
		}
		if !found {
			return n, false
		}
	}
	return "", true
}

// OpenMetricsOnExport names metrics any app member could query that read export.
func (s *Semantic) OpenMetricsOnExport(export string) []string {
	var open []string
	for _, mt := range s.Metrics {
		if !metricOpenToAll(s, mt) || !metricTouchesExport(s, mt, export) {
			continue
		}
		open = append(open, mt.Name)
	}
	sort.Strings(open)
	return open
}

func metricOpenToAll(s *Semantic, mt *SemMetric) bool {
	var leaves []*SemMetric
	s.leaves(mt.Name, map[string]bool{}, &leaves)
	for _, x := range append([]*SemMetric{mt}, leaves...) {
		if len(x.Requires) > 0 {
			return false
		}
	}
	return true
}

func metricTouchesExport(s *Semantic, mt *SemMetric, export string) bool {
	var leaves []*SemMetric
	s.leaves(mt.Name, map[string]bool{}, &leaves)
	for _, leaf := range leaves {
		if md := s.modelOf(leaf); md != nil && md.Table == export {
			return true
		}
	}
	return false
}

// leaves returns the (model, measure) behind every simple metric under name.
func (s *Semantic) leaves(name string, seen map[string]bool, out *[]*SemMetric) {
	if seen[name] {
		return
	}
	seen[name] = true
	mt := s.metric(name)
	if mt == nil {
		return
	}
	switch mt.Type {
	case "simple":
		*out = append(*out, mt)
	case "ratio":
		s.leaves(mt.Numerator, seen, out)
		s.leaves(mt.Denominator, seen, out)
	case "derived":
		if e, err := parseMetricExpr(mt.Expr); err == nil {
			for _, n := range e.names(nil) {
				s.leaves(n, seen, out)
			}
		}
	}
}

func (s *Semantic) modelOf(mt *SemMetric) *SemModel {
	for _, md := range s.Models {
		if md.measure(mt.Measure) != nil {
			return md
		}
	}
	return nil
}

func (s *Semantic) definition(mt *SemMetric) string {
	switch mt.Type {
	case "ratio":
		return mt.Numerator + " / " + mt.Denominator
	case "derived":
		return mt.Expr
	}
	md := s.modelOf(mt)
	if md == nil {
		return mt.Measure
	}
	x := md.measure(mt.Measure)
	d := x.Agg + "(" + md.Name + "." + x.Column + ")"
	keys := make([]string, 0, len(mt.Where))
	for k := range mt.Where {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		d += fmt.Sprintf(" where %s = %s", k, mt.Where[k])
	}
	return d
}

// ListMetrics returns the metrics the groups may query. A metric whose
// `requires` groups the caller lacks is omitted, as a query would be refused.
func (m *Manifest) ListMetrics(groups []string) []MetricInfo {
	out := []MetricInfo{}
	s := m.Semantic
	if s == nil {
		return out
	}
	for _, mt := range s.Metrics {
		var ls []*SemMetric
		s.leaves(mt.Name, map[string]bool{}, &ls)
		allowed := true
		for _, x := range append([]*SemMetric{mt}, ls...) {
			if _, ok := hasGroups(groups, x.Requires); !ok {
				allowed = false
			}
		}
		if !allowed {
			continue
		}
		info := MetricInfo{Name: mt.Name, Description: mt.Description, Type: mt.Type, Status: mt.Status, Owners: mt.Owners, Unit: mt.Unit, Format: s.MetricFormat(mt.Name), Definition: s.definition(mt), Dimensions: []string{}, Time: len(ls) > 0}
		for i, l := range ls {
			md := s.modelOf(l)
			if md == nil {
				continue
			}
			var dims []string
			for _, d := range md.Dimensions {
				if d.Type != "categorical" {
					continue
				}
				if i > 0 && !contains(info.Dimensions, d.Name) {
					continue
				}
				dims = append(dims, d.Name)
			}
			info.Dimensions = dims
			info.Time = info.Time && md.Time != ""
		}
		out = append(out, info)
	}
	return out
}

// snapRange widens [from, to) to whole grain periods.
func snapRange(from, to, grain string) (string, string, error) {
	parse := func(f, v string) (time.Time, error) {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			return t, fmt.Errorf("time.%s must be a date (YYYY-MM-DD)", f)
		}
		return t, nil
	}
	var f, t time.Time
	var err error
	if from != "" {
		if f, err = parse("from", from); err != nil {
			return "", "", err
		}
	}
	if to != "" {
		if t, err = parse("to", to); err != nil {
			return "", "", err
		}
	}
	floor := func(d time.Time) time.Time {
		switch grain {
		case "week":
			return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
		case "month":
			return time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
		}
		return d
	}
	next := func(d time.Time) time.Time {
		switch grain {
		case "week":
			return d.AddDate(0, 0, 7)
		case "month":
			return d.AddDate(0, 1, 0)
		}
		return d
	}
	if !f.IsZero() {
		from = floor(f).Format("2006-01-02")
	}
	if !t.IsZero() {
		c := floor(t)
		if !c.Equal(t) {
			c = next(c)
		}
		to = c.Format("2006-01-02")
	}
	return from, to, nil
}

type semGroup struct {
	model   *SemModel
	where   map[string]string
	metrics []*SemMeasure
}

// CompileMetrics plans req: it checks status and access, joins one aggregate
// per (model, metric where) on the requested dimensions and builds ratio and
// derived metrics over them. Every identifier comes from the manifest and every
// value is bound, so no request text reaches the SQL.
func CompileMetrics(m *Manifest, req MetricRequest, groups []string) (*MetricPlan, error) {
	s := m.Semantic
	if s == nil {
		return nil, fmt.Errorf("this app declares no metrics")
	}
	if len(req.Metrics) == 0 || len(req.Metrics) > 20 {
		return nil, fmt.Errorf("metrics: list 1 to 20 metric names")
	}
	var warnings []string
	var linMetrics []map[string]any
	seenOut := map[string]bool{}
	for _, n := range req.Metrics {
		mt := s.metric(n)
		if mt == nil {
			return nil, fmt.Errorf("unknown metric %q", n)
		}
		if seenOut[n] {
			return nil, fmt.Errorf("metric %q is listed twice", n)
		}
		seenOut[n] = true
		// Fail closed: RLS hides rows silently, so a caller outside the
		// metric's groups would get a wrong number instead of an error.
		var all []*SemMetric
		s.leaves(n, map[string]bool{}, &all)
		for _, x := range append([]*SemMetric{mt}, all...) {
			if g, ok := hasGroups(groups, x.Requires); !ok {
				return nil, fmt.Errorf("metric %q needs group %q (via %q)", n, g, x.Name)
			}
		}
		if mt.Status != "certified" {
			warnings = append(warnings, fmt.Sprintf("metric %q is %s, not certified", n, mt.Status))
		}
		linMetrics = append(linMetrics, map[string]any{"name": n, "status": mt.Status, "owners": mt.Owners, "definition": s.definition(mt), "unit": mt.Unit, "format": s.MetricFormat(n)})
	}
	// leaf measures -> groups
	var leaves []*SemMetric
	for _, n := range req.Metrics {
		s.leaves(n, map[string]bool{}, &leaves)
	}
	var grps []*semGroup
	leafRef := map[*SemMetric]string{} // leaf -> `g<i>."m<k>"` and its aggregation
	leafAgg := map[*SemMetric]string{}
	canon := func(w map[string]string) string {
		keys := make([]string, 0, len(w))
		for k := range w {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		for _, k := range keys {
			b.WriteString(k + "=" + w[k] + ";")
		}
		return b.String()
	}
	for _, l := range leaves {
		md := s.modelOf(l)
		var g *semGroup
		gi := -1
		for i, x := range grps {
			if x.model == md && canon(x.where) == canon(l.Where) {
				g, gi = x, i
			}
		}
		if g == nil {
			g = &semGroup{model: md, where: l.Where}
			grps = append(grps, g)
			gi = len(grps) - 1
		}
		ms := md.measure(l.Measure)
		k := -1
		for i, x := range g.metrics {
			if x == ms {
				k = i
			}
		}
		if k < 0 {
			g.metrics = append(g.metrics, ms)
			k = len(g.metrics) - 1
		}
		leafRef[l] = fmt.Sprintf(`g%d."m%d"`, gi, k)
		leafAgg[l] = ms.Agg
	}
	// dimensions
	for _, d := range req.GroupBy {
		if d == "" {
			return nil, fmt.Errorf("group_by: empty dimension")
		}
	}
	checkDim := func(d string) error {
		for _, g := range grps {
			if x := g.model.dim(d); x == nil || x.Type != "categorical" {
				return fmt.Errorf("dimension %q is not available: model %q has no such categorical dimension", d, g.model.Name)
			}
			t0, _ := m.semColType(grps[0].model, d)
			t1, _ := m.semColType(g.model, d)
			if p0, _ := PGType(t0); p0 != mustPG(t1) {
				return fmt.Errorf("dimension %q has different types in models %q and %q", d, grps[0].model.Name, g.model.Name)
			}
		}
		return nil
	}
	dimSeen := map[string]bool{}
	for _, d := range req.GroupBy {
		if dimSeen[d] {
			return nil, fmt.Errorf("group_by: duplicate %q", d)
		}
		dimSeen[d] = true
		if seenOut[d] {
			return nil, fmt.Errorf("%q is both a metric and a dimension", d)
		}
		if err := checkDim(d); err != nil {
			return nil, err
		}
	}
	whereKeys := make([]string, 0, len(req.Where))
	for k := range req.Where {
		whereKeys = append(whereKeys, k)
	}
	sort.Strings(whereKeys)
	for _, k := range whereKeys {
		if err := checkDim(k); err != nil {
			return nil, err
		}
	}
	// time
	var rng map[string]any
	var tFrom, tTo, grain string
	if t := req.Time; t != nil && (t.From != "" || t.To != "" || t.Grain != "") {
		grain = t.Grain
		if grain != "" && grain != "day" && grain != "week" && grain != "month" {
			return nil, fmt.Errorf("time.grain must be day, week or month")
		}
		for _, g := range grps {
			if g.model.Time == "" {
				return nil, fmt.Errorf("model %q has no time dimension", g.model.Name)
			}
		}
		var err error
		if tFrom, tTo, err = snapRange(t.From, t.To, grain); err != nil {
			return nil, err
		}
		rng = map[string]any{"from": tFrom, "to": tTo, "grain": grain}
	}
	// per-group aggregate SQL; every value is a named, typed argument
	type bound struct {
		typ string
		val any
	}
	args := map[string]bound{}
	var argList []*Arg
	addArg := func(name, typ string, v any) {
		if _, dup := args[name]; !dup {
			args[name] = bound{typ, v}
			argList = append(argList, &Arg{Name: name, Type: typ})
		}
	}
	dimCols := append([]string{}, req.GroupBy...)
	if grain != "" {
		dimCols = append(dimCols, "time")
	}
	var from []string
	for gi, g := range grps {
		a := &Aggregate{Table: g.model.Table, Columns: g.model.Columns, GroupBy: req.GroupBy, noLimit: true}
		if grain != "" {
			a.Bucket = &AggBucket{Column: g.model.Time, By: grain, As: "time"}
		}
		for k, ms := range g.metrics {
			a.Metrics = append(a.Metrics, &AggMetric{Fn: ms.Agg, Column: ms.Column, As: fmt.Sprintf("m%d", k)})
		}
		filter := func(arg, dim, op, val string) {
			ty, _ := m.semColType(g.model, dim)
			addArg(arg, ty, val)
			a.Filters = append(a.Filters, &AggFilter{Column: dim, Op: op, Arg: arg})
		}
		for _, k := range sortedKeys(g.where) {
			filter(fmt.Sprintf("c%d_%s", gi, k), k, "eq", g.where[k])
		}
		for _, k := range whereKeys {
			filter("w_"+k, k, "eq", req.Where[k])
		}
		if tFrom != "" {
			addArg("t_from", "date", tFrom)
			a.Filters = append(a.Filters, &AggFilter{Column: g.model.Time, Op: "gte", Arg: "t_from"})
		}
		if tTo != "" {
			addArg("t_to", "date", tTo)
			a.Filters = append(a.Filters, &AggFilter{Column: g.model.Time, Op: "lt", Arg: "t_to"})
		}
		r := &Result{}
		sql, ok := compileAggregate(r, "metrics", m, &Query{Aggregate: a, Args: argList})
		if !ok {
			return nil, fmt.Errorf("%s", r.Error())
		}
		from = append(from, fmt.Sprintf("(%s) g%d", sql, gi))
	}
	// outer expressions
	var ref func(name string) (string, error)
	ref = func(name string) (string, error) {
		mt := s.metric(name)
		switch mt.Type {
		case "simple":
			if agg := leafAgg[mt]; agg == "sum" || agg == "count" {
				return "coalesce(" + leafRef[mt] + ", 0)", nil
			}
			return leafRef[mt], nil
		case "ratio":
			n, err := ref(mt.Numerator)
			if err != nil {
				return "", err
			}
			d, err := ref(mt.Denominator)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("(%s)::numeric / nullif((%s)::numeric, 0)", n, d), nil
		}
		e, err := parseMetricExpr(mt.Expr)
		if err != nil {
			return "", err
		}
		var emit func(*mexpr) (string, error)
		emit = func(e *mexpr) (string, error) {
			switch {
			case e.op == 0 && e.name != "":
				return ref(e.name)
			case e.op == 0:
				return e.num, nil
			}
			l, err := emit(e.l)
			if err != nil {
				return "", err
			}
			r, err := emit(e.r)
			if err != nil {
				return "", err
			}
			if e.op == '/' {
				return fmt.Sprintf("(%s)::numeric / nullif((%s)::numeric, 0)", l, r), nil
			}
			return fmt.Sprintf("(%s %c %s)", l, e.op, r), nil
		}
		return emit(e)
	}
	var sel []string
	for _, d := range dimCols {
		sel = append(sel, `"`+d+`"`)
	}
	for _, n := range req.Metrics {
		x, err := ref(n)
		if err != nil {
			return nil, err
		}
		sel = append(sel, fmt.Sprintf(`%s as "%s"`, x, n))
	}
	if len(from) == 0 {
		return nil, fmt.Errorf("no metric resolves to a measure")
	}
	sql := "select " + strings.Join(sel, ", ") + " from " + from[0]
	for i := 1; i < len(from); i++ {
		if len(dimCols) == 0 {
			sql += " full outer join " + from[i] + " on true"
			continue
		}
		q := make([]string, len(dimCols))
		for j, d := range dimCols {
			q[j] = `"` + d + `"`
		}
		sql += " full outer join " + from[i] + " using (" + strings.Join(q, ", ") + ")"
	}
	if len(dimCols) > 0 {
		q := make([]string, len(dimCols))
		for j, d := range dimCols {
			q[j] = `"` + d + `"`
		}
		sql += " order by " + strings.Join(q, ", ")
	}
	limit := req.Limit
	if limit < 0 || limit > aggMaxLimit {
		return nil, fmt.Errorf("limit must be from 1 to %d", aggMaxLimit)
	}
	if limit == 0 {
		limit = aggDefaultLimit
	}
	sql += fmt.Sprintf(" limit %d", limit+1) // one extra row detects truncation
	rw, err := RewritePlaceholders(sql, func(n string) string { return argPGType(args[n].typ) })
	if err != nil {
		return nil, err
	}
	params := make([]any, len(rw.Names))
	for i, n := range rw.Names {
		v, err := (&Arg{Name: n, Type: args[n].typ}).Coerce(args[n].val)
		if err != nil {
			return nil, fmt.Errorf("%v", err)
		}
		params[i] = *v
	}
	var models []string
	for _, g := range grps {
		models = append(models, g.model.Name)
	}
	lin := map[string]any{"metrics": linMetrics, "models": models, "warnings": warnings}
	if rng != nil {
		lin["range"] = rng
	}
	return &MetricPlan{SQL: rw.SQL, Params: params, Columns: append(dimCols, req.Metrics...), Limit: limit, Lineage: lin}, nil
}

func mustPG(t string) string { p, _ := PGType(t); return p }

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
