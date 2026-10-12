package manifest

// StateMachine is a declarative transition graph for one table column.
type StateMachine struct {
	ID          string                       `json:"id" yaml:"-"` // map key
	Table       string                       `json:"table" yaml:"table"`
	Field       string                       `json:"field" yaml:"field"`
	Transitions map[string]map[string]string `json:"transitions" yaml:"transitions"`
}

// CompiledStateMachine is validated at publish time.
type CompiledStateMachine struct {
	Machine *StateMachine
	States  map[string]bool
}
