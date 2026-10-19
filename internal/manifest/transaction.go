package manifest

// Sequence is a gap-free counter scoped to the workspace at runtime.
type Sequence struct {
	Name string `json:"name" yaml:"name"`
	Mask string `json:"mask" yaml:"mask"` // e.g. FA{yy}{mm}-{0000}
}

// AssertionError is returned when an assertion fails at runtime.
type AssertionError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Assertion string `json:"assertion"`
}

// Assertion is a read-only check run before mutations.
type Assertion struct {
	ID    string          `json:"id" yaml:"id"`
	SQL   string          `json:"sql" yaml:"sql"`
	Error *AssertionError `json:"error" yaml:"error"`
}

// Mutation is one write step inside a transaction action.
type Mutation struct {
	Kind     string            `json:"kind" yaml:"kind"` // sequence.next | insert | merge | update | delete | transition
	Machine  string            `json:"machine,omitempty" yaml:"machine"`
	Row      string            `json:"row,omitempty" yaml:"row"` // bind name holding the row uuid (default id)
	Event    string            `json:"event,omitempty" yaml:"event"`
	Sequence string            `json:"sequence,omitempty" yaml:"sequence"`
	Into     string            `json:"into,omitempty" yaml:"into"`
	Table    string            `json:"table,omitempty" yaml:"table"`
	Key      []string          `json:"key,omitempty" yaml:"key"`
	Upsert   bool              `json:"upsert,omitempty" yaml:"upsert"`
	Where    string            `json:"where,omitempty" yaml:"where"`
	Optional bool              `json:"optional,omitempty" yaml:"optional"` // update/delete: zero rows matched is OK
	Set      map[string]any    `json:"set,omitempty" yaml:"set"`
	Args     map[string]any    `json:"args,omitempty" yaml:"args"`
	Capture  map[string]string `json:"capture,omitempty" yaml:"capture"` // bind returned column -> stepVar name
}

// ActionAudit records one domain event in the outbox when the transaction commits.
type ActionAudit struct {
	Event   string         `json:"event" yaml:"event"`
	Payload map[string]any `json:"payload,omitempty" yaml:"payload"`
}

// CompiledAssertion is a validated assertion ready to execute.
type CompiledAssertion struct {
	Assertion *Assertion
	SQL       string
	Params    []string
}

// CompiledTransaction holds compiled artifacts for kind: transaction.
type CompiledTransaction struct {
	Assertions []*CompiledAssertion
}
