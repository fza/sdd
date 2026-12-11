package engine

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"text/template"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/serveview"
	"github.com/networkteam/sdd/internal/truncate"
	"github.com/networkteam/sdd/pkg/application/types"
)

// InstanceStatus is a procedure instance's lifecycle state.
type InstanceStatus string

const (
	StatusRunning   InstanceStatus = "running"
	StatusCompleted InstanceStatus = "completed"
	StatusAbandoned InstanceStatus = "abandoned"
)

// Instance is one running procedure — a spec, its typed store, and a step
// position. Instances belong to a session; sub-procedures carry a parent
// link.
type Instance struct {
	ID     string
	Spec   *Spec
	Store  *Store
	Step   string
	Status InstanceStatus
	// Outcome is the end(...) label the instance finished with.
	Outcome string
	// Parent is the spawning instance's ID for sub-procedures, empty at the
	// top level.
	Parent string
	// opDone marks the current step's op as executed for this arrival, so a
	// stalled gate re-evaluated by a later report doesn't re-run its side
	// effect. Reset on every transition.
	opDone bool
	// interactionStep excludes reports at automatic operation steps.
	interactionStep string
	// dispatchSeed is the handoff a dispatching junction declared when its
	// option was answered — child field ← parent field. The next child started
	// under this instance inherits it (seedFromParent). Empty until a
	// seed-bearing option is answered; re-derived from the chooser answer on
	// replay.
	dispatchSeed map[string]string
	// dispatchProcedure guards dispatchSeed to a named child canonical when the
	// answered option declared one; empty means the seed applies to whatever is
	// dispatched next (a generic junction like engage's move).
	dispatchProcedure string
	// dispatchReceive and dispatchSend are the delegate mappings the same
	// answered option declared, recorded on the fork its next task starts.
	dispatchReceive map[string]string
	dispatchSend    map[string]string
	// lastWords holds, per chooser, the choice and user words of its latest
	// answer: replayed from the log, so the refusal of repeatedWords holds
	// across a resume.
	lastWords map[string]chosenWords
	// userWords are the person's words of every answer, in order; replayed
	// from the log.
	userWords []string
	// unattended counts, per step, the agent's answers since a person last
	// answered it; replayed from the log.
	unattended map[string]int
	// parking is the step an autonomous session parked the instance at,
	// cleared by its next answer.
	parking *Parking
	// sealed is the state snapshot the approval gate last held the instance
	// at (revisedSinceGate); replayed from the park event.
	sealed string
	// forkPending marks a delegate dispatch answered whose fork is not
	// recorded yet, so a delegateEnded route does not fire before it.
	forkPending bool
	// forks are the delegate child sessions this instance dispatched.
	forks []*Fork
	// unconsumed marks the fields holding a delivery no await gate has taken
	// yet.
	unconsumed map[string]bool
	// sent counts the deliveries this instance sent, interim the delegate's
	// accepted interim ones, which the round cap bounds.
	sent     int
	interim  int
	exchange []ExchangeItem
	// draftServed holds, per step, the serveDelta snapshot last served to this
	// instance — the engine-owned base later serves diff against. In-memory
	// only, deliberately: a process restart or resume forgets it, so those
	// paths serve whole (20260826-120330-d-tac-8f8).
	draftServed map[string]map[string]string
	// unservedDraft names the state fields an Update wrote that no delivered
	// serve has played back yet; unlike draftServed it is rebuilt on replay.
	unservedDraft map[string]bool
	// retiredStep is the logged position when the log placed the instance on
	// a step its procedure no longer has (see ReplaySession).
	retiredStep string
	// reading folds the grounding reads credited to this instance; replay
	// restores it from the read events.
	reading model.Reading
	// hookBase is keyed by step id.
	hookBase map[string]hookBase
	// startHeld marks the current step held by a failing start hook.
	startHeld bool
	// beforeMark marks a move the log started before the build mark.
	beforeMark bool
}

// Reading returns the instance's credited grounding reads.
func (i *Instance) Reading() *model.Reading { return &i.reading }

// loggedStep is the instance's position as its log records it.
func (i *Instance) loggedStep() string {
	if i.retiredStep != "" {
		return i.retiredStep
	}
	return i.Step
}

// currentStep returns the instance's step definition, nil when terminal.
func (i *Instance) currentStep() *Step {
	if i.Status != StatusRunning {
		return nil
	}
	return i.Spec.StepByID[i.Step]
}

// FailedPredicate names a predicate that held a gate, with its registered
// failure message — the message becomes the served instruction.
type FailedPredicate struct {
	Name    string
	Message string
}

// ChooserOption is one selectable choice in a served chooser.
type ChooserOption struct {
	Choice  string
	Collect []CollectField
}

// ChooserServe is the pending-chooser part of a serve: which step's chooser is
// pending, who answers, and what the options are. Chooser is the step ID the
// caller must name in a chooser answer — carried here so the value the answer
// requires appears in the payload it answers.
type ChooserServe struct {
	Chooser string
	Kind    ChooserKind
	Options []ChooserOption
}

// Serve is what the engine returns after every advance — the current step's
// rendered instructions, the report schema, chooser material when one is
// pending, and stall diagnostics naming exactly what's missing.
type Serve struct {
	Instance  string
	Procedure string
	Status    InstanceStatus
	Outcome   string
	Step      string
	// Goal is a one-line statement of what advances the instance from here.
	Goal string
	// Instructions is the step's instruction unit rendered against the
	// store, with stall diagnostics appended when a gate is held.
	Instructions string
	// Unit names the instruction unit rendered into Instructions (empty when
	// the step has none). Shells key their served-instruction memory on it.
	Unit string
	// UnitText is the rendered unit alone, without diagnostics — what a
	// shell replaces with a one-line reminder once the unit was served.
	UnitText string
	// Lanes are the unit's rendered lanes in declaration order (empty
	// rendered lanes dropped), the blocks a host dedups independently
	// (d-tac-87o), led by the DraftLane where the step serves one. UnitText
	// is their join.
	Lanes []ServeLane
	// Diagnostics are the stall messages appended to Instructions ("Gate
	// held" lines), kept separate so shells can recompose around UnitText.
	Diagnostics []string
	// Missing names the current step's required collect fields not yet in
	// the store.
	Missing []string
	// Failing lists predicates currently holding the gate.
	Failing []FailedPredicate
	// ReportSchema is the JSON Schema for the current step's report.
	ReportSchema map[string]any
	// Chooser is set when the step awaits an agent or user choice.
	Chooser *ChooserServe
	// Produced carries the engine-written results on completion (e.g. the
	// created entry ID), excluding internal trust machinery.
	Produced map[string]any
	// Sizes is the per-part byte accounting of this serve — inject results,
	// rendered lanes, schema, diagnostics, produced (d-tac-qwc).
	Sizes []PartSize
	// Cuts records every bound that fired on this serve; the engine-owned
	// cuts lane renders them and the measurement harness reads them.
	Cuts []truncate.Cut
	// Cancellation is the current cancellation this serve lands, rendered as
	// its own lane; nil on every other serve.
	Cancellation *CancellationServe
	// Waiting marks a dispatching move held only by its delegate's delivery:
	// Instructions is the one line naming what it waits for and when to check
	// again, and a host serves nothing beside it. It carries no report
	// schema: the line names the one field the gate takes, and the report is
	// checked on arrival all the same.
	Waiting bool
	// Dispatches names the procedure the chooser answer this serve follows
	// dispatches, so the shell forks a delegating task in the answering call
	// (20260829-122157-d-cpt-zpe); empty on every other serve.
	Dispatches string
	// Framing is the step's declared framing blocks; nil carries them all.
	Framing []string
	// Parked is set when the serve parks the instance for a person.
	Parked *Parking
	// PlaysBack is set when the serve carries a draft change no delivered
	// serve played back yet; whoever delivers it records that with
	// RecordPlayback.
	PlaysBack bool
}

// ServeLane is defined in pkg/application/types — the exported surface names
// it, so the definition lives in the cycle-free public leaf (s-tac-ah2).
type ServeLane = types.ServeLane

// DraftLane is types.DraftLane.
const DraftLane = types.DraftLane

// evalGuard evaluates a step guard or transition guard against the registry,
// returning the verdict and the clauses that block it for diagnostics.
func (s *Session) evalGuard(inst *Instance, g *GuardExpr) (bool, []FailedPredicate, error) {
	ok, ruledOut, failing, err := s.explainGuard(inst, g, s.isSelector)
	if err != nil || ok || !ruledOut {
		return ok, failing, err
	}
	// A guard ruled out by selectors holds the step on its mode alone; name
	// the selectors rather than serve a hold without a reason.
	ok, _, failing, err = s.explainGuard(inst, g, nil)
	return ok, failing, err
}

// explainGuard evaluates g and, when it fails, renders its blocking clauses
// (GuardExpr.Blocking) as failing predicates.
func (s *Session) explainGuard(inst *Instance, g *GuardExpr, isSelector func(string) bool) (bool, bool, []FailedPredicate, error) {
	ctx, err := s.funcContext(inst)
	if err != nil {
		return false, false, nil, err
	}
	ok, ruledOut, clauses, err := g.Blocking(func(name string) (bool, error) {
		p, found := s.engine.Registry.Predicate(name)
		if !found {
			return false, fmt.Errorf("unknown predicate %q", name)
		}
		return p.Fn(ctx)
	}, isSelector)
	if err != nil || ok {
		return ok, false, nil, err
	}
	failing := make([]FailedPredicate, 0, len(clauses))
	for _, c := range clauses {
		p, _ := s.engine.Registry.Predicate(c.Name)
		if c.Negated {
			// FailMessage reads for the false case, so a true predicate
			// under `not` gets the neutral form.
			failing = append(failing, FailedPredicate{Name: c.Name, Message: "predicate " + c.Name + " holds"})
			continue
		}
		msg := p.FailMessage
		if p.FailDetail != nil {
			if detail := p.FailDetail(ctx); detail != "" {
				msg = detail
			}
		}
		failing = append(failing, FailedPredicate{Name: c.Name, Message: msg})
	}
	return false, ruledOut, failing, nil
}

func (s *Session) isSelector(name string) bool {
	p, found := s.engine.Registry.Predicate(name)
	return found && p.Selector
}

// funcContext builds the Context registry functions run against at the
// instance's current position, resolving the current graph through the
// engine's provider. Reading can fail (a disk load error surfaces here rather
// than through a mutable field poked from outside); callers propagate it.
func (s *Session) funcContext(inst *Instance) (*Context, error) {
	var (
		graph *model.Graph
		err   error
	)
	if contextual, ok := s.engine.Graphs.(ContextualGraphs); ok {
		graph, err = contextual.CurrentFor(inst.Store)
	} else {
		graph, err = s.engine.Graphs.Current()
	}
	if err != nil {
		return nil, fmt.Errorf("resolving current graph: %w", err)
	}
	_, joined := inst.hookBase[inst.Step]
	ctx := &Context{Instance: inst.ID, Store: inst.Store, Graph: graph, Step: inst.Step, Reads: s.reads, Reading: &inst.reading, hooksJoined: joined}
	if step := inst.currentStep(); step != nil {
		ctx.Arrived = inst.arrived(step)
	}
	if s.DialogueMode == model.DialogueAssisted {
		ctx.sealed = inst.sealed
	}
	return ctx, nil
}

// cascade advances gate steps until something stops them — a failing
// predicate, a missing field (no transition fires), or a chooser that
// belongs to the agent or the user. Ops run once per arrival, before the
// step's transitions are considered.
func (s *Session) cascade(inst *Instance) error {
	for inst.Status == StatusRunning {
		step := inst.currentStep()
		if step == nil {
			return fmt.Errorf("instance %s: step %q not found", inst.ID, inst.Step)
		}
		if err := s.release(inst); err != nil {
			return err
		}
		if step.Chooser != ChooserGate {
			return nil // pending chooser — agent or user judgment
		}
		if err := s.restoreHookFindings(inst, step); err != nil {
			return err
		}

		if step.Guard != nil {
			ok, failing, err := s.evalGuard(inst, step.Guard)
			if err != nil {
				return err
			}
			if !ok {
				if reopened, err := s.reopenPlayback(inst, failing); err != nil {
					return err
				} else if reopened {
					continue
				}
				return nil // stalled: guard holds the gate
			}
		}
		if s.roundCapReached(inst, step) {
			s.endInstance(inst, fmt.Sprintf("round cap %d reached", inst.Spec.Rounds))
			return s.checkSink()
		}
		if len(step.Await) > 0 && inst.awaitHeld(step) {
			if step.DelegateEnded == "" || inst.forkPending || inst.liveFork() {
				return nil // stalled: the linked session has not delivered yet
			}
			if err := s.moveTo(inst, step.DelegateEnded, false, nil); err != nil {
				return err
			}
			continue
		}

		if step.Op != "" && !inst.opDone {
			if err := s.runCommand(inst, step.Op, "", nil, nil); err != nil {
				return err
			}
			inst.opDone = true
		}

		target, err := s.selectTransition(inst, step)
		if err != nil || target == "" {
			return err // stalled: the serve names what's missing
		}
		joined, err := s.leave(inst, target)
		if err != nil {
			return err
		}
		if joined {
			// Joined findings run the gate again: a guard reading the
			// channel holds the step, a transition reading it redirects.
			if step.Guard != nil {
				ok, _, err := s.evalGuard(inst, step.Guard)
				if err != nil || !ok {
					return err
				}
			}
			if target, err = s.selectTransition(inst, step); err != nil || target == "" {
				return err
			}
		}
		if len(step.Deliver) > 0 {
			proceed, err := s.deliver(inst, step, target)
			if err != nil || !proceed {
				return err
			}
		}
		if err := s.moveTo(inst, target, false, step.Await); err != nil {
			return err
		}
	}
	return nil
}

// selectTransition returns the target of the gate's first transition that
// fires, empty when none does.
func (s *Session) selectTransition(inst *Instance, step *Step) (string, error) {
	for _, t := range step.Transitions {
		if t.Otherwise {
			return t.To, nil
		}
		ok, _, err := s.evalGuard(inst, t.When)
		if err != nil {
			return "", err
		}
		if ok {
			return t.To, nil
		}
	}
	return "", nil
}

// reopenPlayback returns a gate held on playbackConfirmed to a chooser that
// records a confirmation: the one whose stale record it clears
// (edit-after-confirm), or with none recorded the spec's confirming chooser,
// since only a confirmation moves such a gate on. A gate reaches that state
// when a mode switch drops the selector that let it pass unconfirmed.
func (s *Session) reopenPlayback(inst *Instance, failing []FailedPredicate) (bool, error) {
	holdsOnConfirmation := false
	for _, f := range failing {
		if f.Name == "playbackConfirmed" {
			holdsOnConfirmation = true
			break
		}
	}
	if !holdsOnConfirmation {
		return false, nil
	}
	target := confirmingStep(inst.Spec)
	v, _ := inst.Store.Get(fieldPlaybackConfirmation)
	conf, recorded := asConfirmation(v)
	if recorded {
		if conf.Snapshot == inst.Store.StateSnapshot() {
			return false, nil // confirmation is current; the gate is held by something else
		}
		if inst.Spec.StepByID[conf.Step] != nil {
			target = conf.Step
		}
	}
	if target == "" {
		return false, nil
	}
	if recorded {
		if err := inst.Store.WriteEngine(fieldPlaybackConfirmation, nil); err != nil {
			return false, err
		}
		s.appendEvent(inst.ID, EventOpResult, map[string]any{
			"step": inst.Step,
			"fn":   "reopenPlayback",
			"writes": map[string]any{
				fieldPlaybackConfirmation: nil,
			},
		})
	}
	return true, s.transitionTo(inst, target, true)
}

// confirmingStep returns the one step with an option calling
// confirmPlayback, empty when the spec has none or several.
func confirmingStep(spec *Spec) string {
	found := ""
	for _, step := range spec.Steps {
		for _, o := range step.Options {
			if o.Call != commandConfirmPlayback {
				continue
			}
			if found != "" && found != step.ID {
				return ""
			}
			found = step.ID
		}
	}
	return found
}

// runCommand executes a registry command at the instance's current step and
// logs its engine writes as an op_result event. A non-empty to names the
// transition the dispatching option owes after the command, recorded with the
// intent so a retry completes it. answered names the state fields the chooser
// answer calling the command carried. A non-nil beforeResult runs once the
// command passed, right before its result is logged.
func (s *Session) runCommand(inst *Instance, name, to string, answered []string, beforeResult func() error) error {
	if err := s.checkSink(); err != nil {
		return err
	}
	cmd, ok := s.engine.Registry.Command(name)
	if !ok {
		return fmt.Errorf("instance %s: %q is not a registered command", inst.ID, name)
	}
	ctx := &Context{Instance: inst.ID, Store: inst.Store, Step: inst.Step, Reads: s.reads, Reading: &inst.reading, agentAnswers: s.DialogueMode.AgentAnswers(), answered: answered}
	if step := inst.currentStep(); step != nil {
		ctx.approval = s.approvalGateAt(inst, step)
	}
	if cmd.Rounds {
		step := inst.currentStep()
		ctx.Round = func(fields map[string]any) error {
			_, err := s.fireStep(inst, step, ctx.Store, HookRound, "", fields)
			return err
		}
	}
	if cmd.Prepare != nil {
		if s.intent == nil || s.intentDone {
			values, err := cmd.Prepare(ctx)
			if err != nil {
				return fmt.Errorf("preparing command %q: %w", name, err)
			}
			data := map[string]any{"step": inst.Step, "fn": name, "values": values}
			if to != "" {
				data["to"] = to
			}
			position := s.appendEvent(inst.ID, EventMutationIntent, data)
			if err := s.checkSink(); err != nil {
				return err
			}
			s.intent = &MutationIntent{Ref: position, Instance: inst.ID, Step: inst.Step, Command: name, Values: values, To: to}
			s.intentStore = inst.Store.Clone()
			s.intentDone = false
			s.intentCommitted = nil
			s.cancelled = nil
		}
		if s.intent.Instance != inst.ID || s.intent.Step != inst.Step || s.intent.Command != name {
			return s.pendingError()
		}
		ctx.Intent = s.intent
	}
	if !cmd.GraphIndependent {
		loaded, err := s.funcContext(inst)
		if err != nil {
			return s.commandError(ctx.Intent, err)
		}
		ctx.Graph = loaded.Graph
	}
	candidate := inst.Store.Clone()
	if ctx.Intent != nil {
		candidate = s.intentStore.Clone()
	}
	ctx.Store = candidate
	candidate.beginJournal()
	if ctx.Intent != nil {
		if err := s.openCommits(inst, ctx, candidate); err != nil {
			return s.commandError(ctx.Intent, err)
		}
	}
	if err := cmd.Fn(ctx); err != nil {
		return s.commandError(ctx.Intent, fmt.Errorf("command %q at step %s: %w", name, inst.Step, err))
	}
	writes := candidate.drainJournal()
	if beforeResult != nil {
		if err := beforeResult(); err != nil {
			return err
		}
	}
	event := EventOpResult
	if ctx.Intent != nil {
		event = EventMutationOutcome
	}
	data := map[string]any{"step": inst.Step, "fn": name, "writes": writes}
	if ctx.Intent != nil {
		data["intent_ref"] = ctx.Intent.Ref
	}
	s.appendEvent(inst.ID, event, data)
	if err := s.checkSink(); err != nil {
		return err
	}
	inst.Store.commit(candidate)
	if ctx.Intent != nil {
		s.intentDone = true
	}
	// A send-mapped value the command wrote reaches the live forks as a
	// reported one does.
	if err := s.sendFills(inst, slices.Sorted(maps.Keys(writes))); err != nil {
		return err
	}
	if cmd.MutatesGraph {
		s.engine.Graphs.Invalidate()
	}
	if cmd.Announces != "" {
		// The outcome is committed: a failing hook must not re-run the op.
		if step := inst.currentStep(); step != nil && step.Op == name {
			inst.opDone = true
		}
		_, err := s.fire(HookPoint{Event: cmd.Announces, Procedure: inst.Spec.Canonical, Instance: inst.ID, Step: inst.Step, Store: inst.Store})
		return err
	}
	return nil
}

// prepares reports whether the named command records a mutation intent.
func (s *Session) prepares(name string) bool {
	cmd, ok := s.engine.Registry.Command(name)
	return ok && cmd.Prepare != nil
}

// transitionTo moves the instance to a step or terminal target and logs the
// transition. The reopen flag marks the edit-after-confirm return to a
// chooser.
func (s *Session) transitionTo(inst *Instance, to string, reopen bool) error {
	if err := s.checkSink(); err != nil {
		return err
	}
	if _, err := s.leave(inst, to); err != nil {
		return err
	}
	return s.moveTo(inst, to, reopen, nil)
}

// moveTo logs the transition, moves the instance, and raises the target
// step's start event; the step's done event was raised before. Leaving an
// await gate passes the consumed deliveries, which the transition event
// records for replay.
func (s *Session) moveTo(inst *Instance, to string, reopen bool, consumed []string) error {
	if err := s.checkSink(); err != nil {
		return err
	}
	from := inst.Step
	data := map[string]any{"from": from, "to": to}
	if reopen {
		data["reopen"] = true
	}
	if len(consumed) > 0 {
		data["consumed"] = consumed
	}
	s.appendEvent(inst.ID, EventTransition, data)
	if err := s.checkSink(); err != nil {
		return err
	}
	inst.consume(consumed)
	inst.unpark(to)

	switch to {
	case EndCompleted:
		inst.Status = StatusCompleted
		inst.Outcome = "completed"
		s.appendEvent(inst.ID, EventCompleted, map[string]any{
			"produced": inst.produced(),
		})
	case EndAbandoned:
		inst.Status = StatusAbandoned
		inst.Outcome = "abandoned"
		s.appendEvent(inst.ID, EventAbandoned, map[string]any{
			"reason": "procedure exit",
		})
	default:
		if inst.Spec.StepByID[to] == nil {
			return fmt.Errorf("instance %s: transition target %q not found", inst.ID, to)
		}
		inst.Step = to
		inst.opDone = false
		inst.retiredStep = ""
		if withinStage(inst.Spec, inst.Spec.StepByID[from], to) {
			return nil
		}
		if err := s.arrive(inst); err != nil {
			return err
		}
	}
	return nil
}

// isTrustMachineryField reports whether a store field is internal trust
// machinery — the playback confirmation record and the pre-flight override —
// never surfaced to the agent as produced or collected state. The one
// authoritative exclusion list, shared by produced() and Store.Collected().
func isTrustMachineryField(name string) bool {
	return name == fieldPlaybackConfirmation || name == fieldPreflightOverride
}

// produced returns the engine-written values worth surfacing on completion,
// excluding the internal trust machinery fields.
func (i *Instance) produced() map[string]any {
	out := make(map[string]any)
	for name, ev := range i.Store.Export() {
		if ev.Provenance != ProvenanceEngine {
			continue
		}
		if isTrustMachineryField(name) {
			continue
		}
		if ev.Value == nil {
			continue
		}
		out[name] = ev.Value
	}
	return out
}

// serve builds the Serve for the instance's current position: rendered
// instructions, report schema, chooser material, and stall diagnostics.
func (s *Session) serve(inst *Instance) (*Serve, error) {
	return s.serveWith(inst, false)
}

// serveWith renders the position; fullDraft forces serveDelta fields whole —
// the rehydrate path (Serve), where a resuming agent holds no earlier base.
func (s *Session) serveWith(inst *Instance, fullDraft bool) (*Serve, error) {
	sv := &Serve{
		Instance:  inst.ID,
		Procedure: inst.Spec.Canonical,
		Status:    inst.Status,
		Outcome:   inst.Outcome,
	}
	if inst.Status != StatusRunning {
		sv.Produced = inst.produced()
		if n := partBytes(sv.Produced); n > 0 {
			sv.Sizes = append(sv.Sizes, PartSize{Part: "produced", Bytes: n})
		}
		sv.Goal = "procedure ended (" + inst.Outcome + ")"
		if cancelled := s.cancelled; cancelled != nil && cancelled.Intent.Instance == inst.ID {
			cancellation, err := s.Cancellation()
			if err != nil {
				return nil, err
			}
			sv.Cancellation = cancellation
			sv.Instructions = CancellationNotice(cancellation)
			sv.Lanes = []ServeLane{{Name: "cancellation", Text: sv.Instructions}}
		}
		return sv, nil
	}
	if s.foreign(inst) {
		sv.Step = inst.loggedStep()
		sv.Goal = ForeignMoveGoal
		sv.Instructions = foreignMoveInstructions
		sv.Sizes = []PartSize{{Part: "foreign", Bytes: len(sv.Instructions)}}
		return sv, nil
	}

	step := inst.currentStep()
	if step == nil {
		return nil, fmt.Errorf("instance %s: step %q not found", inst.ID, inst.Step)
	}
	sv.Step = step.ID
	sv.Framing = step.Framing
	if pending := s.PendingMutation(); pending != nil && pending.Instance == inst.ID {
		// Only retry or cancel can advance here, so the step's unit, schema
		// and gate are withheld (d-tac-t6u).
		sv.Goal = PendingOperationGoal
		sv.Instructions = PendingOperationInstructions
		sv.Sizes = []PartSize{{Part: "operation", Bytes: len(sv.Instructions)}}
		return sv, nil
	}
	personAnswers := s.personAnswersAt(inst, step)
	switch {
	case personAnswers:
		if err := s.hold(inst, step); err != nil {
			return nil, err
		}
	case s.unattendedAt(step) != nil && inst.unattendedSpent(step):
		return sv, s.park(inst, step, sv)
	}
	if s.approvalGateAt(inst, step) {
		s.holdForApproval(inst, step)
	}
	switch {
	case len(step.Await) == 0:
		sv.ReportSchema = inst.Spec.ReportSchemaForStep(step, inst.Store)
	case len(step.Collect) > 0:
		// A gate awaiting a delivery takes only what it collects; one that
		// collects nothing takes no report.
		sv.ReportSchema = inst.Spec.collectSchema(step, inst.Store)
	}
	sv.Missing = s.missingFields(inst, step)

	unitName := step.ID
	if step.Render != "" {
		unitName = step.Render
	}
	if _, ok := inst.Spec.Units[unitName]; ok {
		sv.Unit = unitName
	}
	lanes, sizes, cuts, err := s.renderUnit(inst, step)
	if err != nil {
		return nil, err
	}
	if personAnswers {
		lanes = append([]ServeLane{s.heldForPersonLane(inst, step)}, lanes...)
	}
	if lane, exchangeCuts := s.exchangeLane(inst); lane != nil {
		lanes = append(lanes, *lane)
		cuts = append(cuts, exchangeCuts...)
	}
	if len(step.ServeDelta) > 0 {
		cur := draftSnapshot(inst, step.ServeDelta)
		var prev map[string]string
		if !fullDraft {
			prev = inst.draftServed[step.ID]
		}
		draftCap := serveview.Default().Cap(serveview.PartDraft).MaxBytes
		if block, draftCuts := renderDraft(inst.Spec, step.ServeDelta, prev, cur, fullDraft, draftCap); block != "" {
			lanes = append([]ServeLane{{Name: DraftLane, Text: block, Authored: true}}, lanes...)
			cuts = append(cuts, draftCuts...)
		}
		if inst.draftServed == nil {
			inst.draftServed = map[string]map[string]string{}
		}
		inst.draftServed[step.ID] = cur
		sv.PlaysBack = len(inst.unservedDraft) > 0
	}
	if len(cuts) > 0 {
		lanes = append(lanes, ServeLane{Name: "cuts", Text: renderCuts(cuts)})
		sv.Cuts = cuts
	}
	if cancelled := s.cancelled; cancelled != nil && cancelled.Intent.Instance == inst.ID {
		cancellation, err := s.Cancellation()
		if err != nil {
			return nil, err
		}
		sv.Cancellation = cancellation
		lanes = append(lanes, ServeLane{Name: "cancellation", Text: CancellationNotice(cancellation)})
	}
	sv.Lanes = lanes
	for _, lane := range lanes {
		sizes = append(sizes, PartSize{Part: "lane:" + lane.Name, Bytes: len(lane.Text)})
	}
	texts := make([]string, 0, len(lanes))
	for _, lane := range lanes {
		texts = append(texts, lane.Text)
	}
	instructions := strings.Join(texts, "\n\n")
	sv.UnitText = instructions

	var diagnostics []string
	switch step.Chooser {
	case ChooserGate:
		if step.Guard != nil {
			ok, failing, err := s.evalGuard(inst, step.Guard)
			if err != nil {
				return nil, err
			}
			if !ok {
				sv.Failing = failing
			}
		}
		awaiting := len(step.Await) > 0 && inst.awaitHeld(step)
		if awaiting {
			sv.Waiting = s.Lineage == nil && len(sv.Failing) == 0 && len(sv.Missing) == 0 && len(lanes) == 0
			sv.Failing = append(sv.Failing, FailedPredicate{Name: "await", Message: s.awaitDiagnostic(inst, step)})
		}
		if !awaiting && len(sv.Failing) == 0 && len(sv.Missing) == 0 && len(step.Transitions) > 0 {
			// The gate didn't cascade, its guard holds, and no collect field
			// is missing — the transitions' own predicates hold it. Name
			// those.
			sv.Failing = s.transitionDiagnostics(inst, step)
		}
		for _, f := range sv.Failing {
			msg := f.Message
			if msg == "" {
				msg = "predicate " + f.Name + " does not hold"
			}
			diagnostics = append(diagnostics, msg)
		}
		if len(sv.Missing) > 0 {
			diagnostics = append(diagnostics, "missing: "+strings.Join(sv.Missing, ", "))
		}
		sv.Goal = "report the missing fields"
		switch {
		case sv.Waiting:
			sv.Goal = "call next again for the delegate's delivery"
		case len(sv.Failing) > 0:
			sv.Goal = "fix what holds the gate, then report again"
		}
	case ChooserAgent, ChooserUser:
		options := make([]ChooserOption, 0, len(step.Options))
		for _, o := range step.Options {
			options = append(options, ChooserOption{Choice: o.Choice, Collect: o.Collect})
		}
		sv.Chooser = &ChooserServe{Chooser: step.ID, Kind: step.Chooser, Options: options}
		// At a chooser the report is a chooser-answer envelope, not a flat
		// state write — serve the schema that matches, so collected fields nest
		// under `fields` and the chooser is named where the answer needs it.
		sv.ReportSchema = inst.Spec.AnswerSchemaForStep(step, s.modeAt(inst, step), inst.Store)
		switch {
		case personAnswers:
			sv.Goal = "put the choice to the person as your own question rules say, else through " + s.HowToAsk() + "; relay their answer verbatim"
		case s.unattendedAt(step) != nil:
			sv.Goal = fmt.Sprintf("answer %q yourself with a one-line reason; nothing else passes here", step.Unattended.Answer)
		case s.approvalGateAt(inst, step):
			sv.Goal = "play the checked draft back to the person and ask as your own question rules say, else through " + s.HowToAsk() + "; relay their answer verbatim"
		case step.Chooser == ChooserUser && step.Delegable && s.DialogueMode.AgentAnswers():
			sv.Goal = "decide yourself; answer with a one-line reason"
		case step.Chooser == ChooserUser:
			sv.Goal = "put the choice to the user as your own question rules say, else through " + s.HowToAsk() + "; relay their answer verbatim"
		default:
			sv.Goal = "judge the chooser; answer with the evidence its option collects"
		}
	}
	if step.Goal != "" {
		sv.Goal = step.Goal
	}

	sv.Diagnostics = diagnostics
	sv.Instructions = ComposeInstructions(instructions, diagnostics)
	if sv.Waiting {
		sv.Instructions = strings.Join(diagnostics, " ")
		sv.ReportSchema = nil
	}
	if n := partBytes(sv.ReportSchema); n > 0 {
		sizes = append(sizes, PartSize{Part: "schema", Bytes: n})
	}
	if len(diagnostics) > 0 {
		sizes = append(sizes, PartSize{Part: "diagnostics", Bytes: len(strings.Join(diagnostics, "\n"))})
	}
	sv.Sizes = sizes

	s.appendEvent(inst.ID, EventServed, map[string]any{"step": step.ID})
	return sv, nil
}

// narrowToFailing serves a gate that holds the report it just took with a
// schema of the fields holding it: those still
// missing and those its failing checks read. A gate held only by checks that
// read no reportable field keeps the whole schema.
func (s *Session) narrowToFailing(inst *Instance, sv *Serve) {
	step := inst.currentStep()
	props, _ := sv.ReportSchema["properties"].(map[string]any)
	if step == nil || step.Chooser != ChooserGate || props == nil {
		return
	}
	var fields []string
	add := func(name string) {
		if _, ok := props[name]; ok && !slices.Contains(fields, name) {
			fields = append(fields, name)
		}
	}
	for _, name := range sv.Missing {
		add(name)
	}
	for _, failed := range sv.Failing {
		if p, ok := s.engine.Registry.Predicate(failed.Name); ok {
			for _, name := range p.Doc.Reads {
				add(name)
			}
		}
	}
	if len(fields) == 0 {
		return
	}
	sv.ReportSchema = failingSchema(sv.ReportSchema, fields)
	for i := range sv.Sizes {
		if sv.Sizes[i].Part == "schema" {
			sv.Sizes[i].Bytes = partBytes(sv.ReportSchema)
		}
	}
}

// ComposeInstructions joins a rendered unit (or a shell-substituted
// reminder) with stall diagnostics — the one composition rule for the
// Instructions field, shared by the engine's serve and shells recomposing
// around served-instruction memory.
func ComposeInstructions(unitText string, diagnostics []string) string {
	out := unitText
	if len(diagnostics) > 0 {
		if out != "" {
			out += "\n\n"
		}
		out += "Gate held:\n- " + strings.Join(diagnostics, "\n- ")
	}
	return out
}

// missingFields names the step's required collect fields not yet present —
// the "names exactly what's missing" part of the cascade rule.
func (s *Session) missingFields(inst *Instance, step *Step) []string {
	var missing []string
	for _, cf := range step.Collect {
		if cf.Optional {
			continue
		}
		if !inst.Store.Has(cf.Name) {
			missing = append(missing, cf.Name)
		}
	}
	sort.Strings(missing)
	return missing
}

// transitionDiagnostics evaluates the step's transition guards and returns
// the clauses that block them — why no transition fired. A transition ruled
// out by a selector is off the step's path and blocks on no clause.
func (s *Session) transitionDiagnostics(inst *Instance, step *Step) []FailedPredicate {
	seen := make(map[string]bool)
	var failing []FailedPredicate
	for _, t := range step.Transitions {
		if t.When == nil {
			continue
		}
		_, _, f, err := s.explainGuard(inst, t.When, s.isSelector)
		if err != nil {
			continue
		}
		for _, fp := range f {
			if !seen[fp.Name] {
				seen[fp.Name] = true
				failing = append(failing, fp)
			}
		}
	}
	return failing
}

// renderUnit renders the step's instruction unit (its render override or the
// section named after the step) lane by lane, each lane a Go template over
// the store, with inject query results in the template context under each
// call's effective id. Lanes whose rendered text is empty are dropped.
func (s *Session) renderUnit(inst *Instance, step *Step) ([]ServeLane, []PartSize, []truncate.Cut, error) {
	unitName := step.ID
	if step.Render != "" {
		unitName = step.Render
	}
	unit, ok := inst.Spec.Units[unitName]
	if !ok {
		return nil, nil, nil, nil // gates without prose serve diagnostics and schema only
	}

	tmplCtx, err := s.templateContext(inst)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("unit %s: %w", unitName, err)
	}
	tmpls := make([]*template.Template, len(unit.Lanes))
	for i, lane := range unit.Lanes {
		tmpls[i], err = template.New(lane.Name).Option("missingkey=zero").Parse(lane.Text)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("unit %s: lane %s: %w", unitName, lane.Name, err)
		}
	}
	var sizes []PartSize
	var cuts []truncate.Cut
	// Store values interpolate into served text uncapped otherwise; the bound
	// applies only here, on the unit context — inject args render against the
	// raw store (renderInjectArgs), and the draft lane carries its own bound.
	// A cut serves its notice only where the lanes read the value.
	storeCap := serveview.Default().Cap(serveview.PartStoreValue)
	injected := make(map[string]bool, len(step.Inject))
	for _, inj := range step.Inject {
		injected[inj.EffectiveID()] = true
	}
	reads := templateReads(tmpls)
	for _, name := range slices.Sorted(maps.Keys(tmplCtx)) {
		// An inject under a store value's name replaces it with its own bound.
		if !inst.Store.Has(name) || injected[name] {
			continue
		}
		bounded, cut := serveview.BoundValue(tmplCtx[name], storeCap)
		if cut != nil && reads[name] {
			cut.Part = "store:" + name
			cuts = append(cuts, *cut)
		}
		tmplCtx[name] = bounded
	}
	if len(step.Inject) > 0 {
		fctx, err := s.funcContext(inst)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("step %s: %w", step.ID, err)
		}
		for _, inj := range step.Inject {
			q, found := s.engine.Registry.Query(inj.Fn)
			if !found {
				return nil, nil, nil, fmt.Errorf("step %s: inject fn %q is not a registered query", step.ID, inj.Fn)
			}
			args, err := s.renderInjectArgs(inst, inj.Args)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("step %s: inject %s: %w", step.ID, inj.Fn, err)
			}
			fctx.Cap = effectiveCap(q, inj)
			result, err := q.Fn(fctx, args)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("step %s: inject %s: %w", step.ID, inj.Fn, err)
			}
			value, cut := boundInject(q, inj, args, result)
			if cut != nil {
				cuts = append(cuts, *cut)
			}
			tmplCtx[inj.EffectiveID()] = value
			sizes = append(sizes, PartSize{Part: "inject:" + inj.EffectiveID(), Bytes: partBytes(value)})
		}
	}

	lanes := make([]ServeLane, 0, len(unit.Lanes))
	for i, lane := range unit.Lanes {
		var buf strings.Builder
		if err := tmpls[i].Execute(&buf, tmplCtx); err != nil {
			return nil, nil, nil, fmt.Errorf("unit %s: lane %s: %w", unitName, lane.Name, err)
		}
		if text := strings.TrimSpace(buf.String()); text != "" {
			lanes = append(lanes, ServeLane{Name: lane.Name, Text: text})
		}
	}
	return lanes, sizes, cuts, nil
}

// boundInject applies one inject's effective cap — the spec's declaration
// over the query's registration default — and stamps the cut with the part
// name and, when the query knows how, the pull for the remainder.
func boundInject(q *Query, inj InjectCall, args map[string]any, result any) (any, *truncate.Cut) {
	value, cut := serveview.BoundValue(result, effectiveCap(q, inj))
	if cut == nil {
		return value, nil
	}
	cut.Part = inj.EffectiveID()
	if cut.Pull == "" && q.Bound.Pull != nil {
		cut.Pull = q.Bound.Pull(args, *cut)
	}
	return value, cut
}

func effectiveCap(q *Query, inj InjectCall) serveview.Cap {
	return serveview.Effective(inj.Cap, q.Bound.Cap)
}

// renderInjectArgs renders string args as Go templates against the store
// (literals pass through untouched); non-string args pass through as
// literals.
func (s *Session) renderInjectArgs(inst *Instance, args map[string]any) (map[string]any, error) {
	if len(args) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(args))
	tmplCtx, err := s.templateContext(inst)
	if err != nil {
		return nil, err
	}
	for name, v := range args {
		str, ok := v.(string)
		if !ok || !strings.Contains(str, "{{") {
			out[name] = v
			continue
		}
		tmpl, err := template.New(name).Option("missingkey=zero").Parse(str)
		if err != nil {
			return nil, fmt.Errorf("arg %s: %w", name, err)
		}
		var buf strings.Builder
		if err := tmpl.Execute(&buf, tmplCtx); err != nil {
			return nil, fmt.Errorf("arg %s: %w", name, err)
		}
		out[name] = buf.String()
	}
	return out, nil
}

// templateContext is the store's template context plus the engine's host-
// supplied template values. A value whose name collides with a declared param
// or state field fails the render — the spec's own vocabulary always wins,
// and silently shadowing either side would corrupt whichever loses.
func (s *Session) templateContext(inst *Instance) (map[string]any, error) {
	ctx := inst.Store.TemplateContext()
	for name, value := range s.engine.templateValues {
		if _, ok := inst.Spec.Params[name]; ok {
			return nil, fmt.Errorf("template value %q collides with a procedure param", name)
		}
		if _, ok := inst.Spec.State[name]; ok {
			return nil, fmt.Errorf("template value %q collides with a procedure state field", name)
		}
		ctx[name] = value
	}
	for _, name := range []string{dialogueModeValue, questionToolValue, heldForApprovalValue} {
		if _, ok := inst.Spec.Params[name]; ok {
			return nil, fmt.Errorf("template value %q collides with a procedure param", name)
		}
		if _, ok := inst.Spec.State[name]; ok {
			return nil, fmt.Errorf("template value %q collides with a procedure state field", name)
		}
	}
	ctx[dialogueModeValue] = string(s.modeAt(inst, inst.currentStep()))
	ctx[questionToolValue] = s.HowToAsk()
	ctx[heldForApprovalValue] = inst.sealed != "" && inst.sealed == inst.Store.StateSnapshot()
	return ctx, nil
}

// dialogueModeValue names the dialogue mode the current step is served in
// (Session.modeAt), questionToolValue how the agent puts a choice to its
// person, and heldForApprovalValue whether an assisted approval gate held the
// instance at its current state, in every unit's template context.
const (
	dialogueModeValue    = "dialogueMode"
	questionToolValue    = "questionTool"
	heldForApprovalValue = "heldForApproval"
)

func (s *Session) dialogueMode() model.DialogueMode {
	if s.DialogueMode.AgentAnswers() {
		return s.DialogueMode
	}
	return model.DialogueGuided
}

type chosenWords struct{ choice, words string }

func (inst *Instance) recordWords(chooser, choice, words string) {
	if words == "" {
		return
	}
	if inst.lastWords == nil {
		inst.lastWords = map[string]chosenWords{}
	}
	inst.lastWords[chooser] = chosenWords{choice, words}
	inst.userWords = append(inst.userWords, words)
}

// repeatedWords refuses user words relayed for another choice at the same
// chooser than they were given for: words asking for a change say nothing
// about the changed draft the step serves next.
func (inst *Instance) repeatedWords(chooser, choice, words string) error {
	last, ok := inst.lastWords[chooser]
	if !ok || words == "" || last.choice == choice || last.words != words {
		return nil
	}
	return fmt.Errorf("userWords repeat the user's words of the earlier %s answer at %s: relay the user's own answer to what this step serves now; they have not given one? End your turn and wait for it", last.choice, chooser)
}
