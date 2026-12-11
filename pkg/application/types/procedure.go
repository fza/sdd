package types

// ProcedureSpec is a procedure's machine part as its frontmatter stores it.
// The engine validates it on load; Guard and When are expressions of its
// guard language, Args and Default literal values.
type ProcedureSpec struct {
	Params  map[string]ProcedureVar `yaml:"params,omitempty"`
	State   map[string]ProcedureVar `yaml:"state,omitempty"`
	Steps   []ProcedureStep         `yaml:"steps,omitempty"`
	Framing []ProcedureInject       `yaml:"framing,omitempty"`
	// ServeBudget is the declared worst-case serve total in bytes; zero
	// takes the engine's default.
	ServeBudget int `yaml:"serveBudget,omitempty"`
	// Rounds is a task's round cap: the most interim deliveries its delegate
	// makes; zero declares none.
	Rounds int `yaml:"rounds,omitempty"`
}

// ProcedureVar declares one param or state field. Type is a type expression
// such as text or list<attachment-handle>.
type ProcedureVar struct {
	Type          string `yaml:"type"`
	Optional      bool   `yaml:"optional,omitempty"`
	Desc          string `yaml:"desc,omitempty"`
	Default       any    `yaml:"default,omitempty"`
	PatchOf       string `yaml:"patchOf,omitempty"`
	ConfirmExempt bool   `yaml:"confirmExempt,omitempty"`
	HostSet       bool   `yaml:"hostSet,omitempty"`
	Seed          string `yaml:"seed,omitempty"`
}

// ProcedureStep is one node of a procedure's step graph. Collect names state
// fields, a trailing ? marking one optional.
type ProcedureStep struct {
	ID            string                `yaml:"id"`
	Collect       []string              `yaml:"collect,omitempty"`
	Inject        []ProcedureInject     `yaml:"inject,omitempty"`
	Render        string                `yaml:"render,omitempty"`
	Chooser       Chooser               `yaml:"chooser,omitempty"`
	Options       []ProcedureOption     `yaml:"options,omitempty"`
	Guard         string                `yaml:"guard,omitempty"`
	Op            string                `yaml:"op,omitempty"`
	Transitions   []ProcedureTransition `yaml:"transitions,omitempty"`
	Goal          string                `yaml:"goal,omitempty"`
	ServeDelta    []string              `yaml:"serveDelta,omitempty"`
	Redraft       string                `yaml:"redraft,omitempty"`
	Delegable     bool                  `yaml:"delegable,omitempty"`
	Unattended    *ProcedureUnattended  `yaml:"unattended,omitempty"`
	Deliver       []string              `yaml:"deliver,omitempty"`
	Await         []string              `yaml:"await,omitempty"`
	AwaitAny      []string              `yaml:"awaitAny,omitempty"`
	DelegateEnded string                `yaml:"delegateEnded,omitempty"`
	DelegateGone  string                `yaml:"delegateGone,omitempty"`
	Findings      string                `yaml:"findings,omitempty"`
	Stage         string                `yaml:"stage,omitempty"`
	// Framing is a pointer so an empty list, which the engine refuses, stays
	// apart from an absent one, which serves every framing block.
	Framing *[]string `yaml:"framing,omitempty"`
}

// ProcedureUnattended bounds an autonomous session at a user chooser step:
// Answer is the one choice the agent may make, Limit how often before the
// step parks; Park instead names the predicate that parks it on arrival.
type ProcedureUnattended struct {
	Answer string `yaml:"answer,omitempty"`
	Limit  int    `yaml:"limit,omitempty"`
	Park   string `yaml:"park,omitempty"`
}

// Chooser names who advances a step; empty means gate.
type Chooser string

const (
	ChooserGate  Chooser = "gate"
	ChooserAgent Chooser = "agent"
	ChooserUser  Chooser = "user"
)

// ProcedureInject is a query a step or a shell's framing runs before serving.
type ProcedureInject struct {
	ID       string         `yaml:"id,omitempty"`
	Fn       string         `yaml:"fn"`
	Args     map[string]any `yaml:"args,omitempty"`
	MaxBytes int            `yaml:"maxBytes,omitempty"`
	MaxItems int            `yaml:"maxItems,omitempty"`
}

// ProcedureOption is one choice on an agent or user chooser step.
type ProcedureOption struct {
	Choice   string             `yaml:"choice"`
	Call     string             `yaml:"call,omitempty"`
	Collect  []string           `yaml:"collect,omitempty"`
	To       string             `yaml:"to"`
	Dispatch *ProcedureDispatch `yaml:"dispatch,omitempty"`
}

// ProcedureDispatch wires a dispatched child: Seed and Send map child field
// <- parent field, Receive parent field <- child field.
type ProcedureDispatch struct {
	Procedure string            `yaml:"procedure,omitempty"`
	Seed      map[string]string `yaml:"seed,omitempty"`
	Receive   map[string]string `yaml:"receive,omitempty"`
	Send      map[string]string `yaml:"send,omitempty"`
}

// ProcedureTransition is one ordered transition; Otherwise marks the
// fallback.
type ProcedureTransition struct {
	When      string `yaml:"when,omitempty"`
	Otherwise string `yaml:"otherwise,omitempty"`
	To        string `yaml:"to,omitempty"`
}
