package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/networkteam/slogutils"

	"github.com/networkteam/sdd/internal/engine"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/internal/secrets"
)

// fieldPreflightCut holds the error of a pre-flight model answer cut at the
// token cap: the model did not judge the draft.
const fieldPreflightCut = "preflightCut"

// fieldPreflightTimeout holds the error of a pre-flight model call that ran
// past llm.timeout: the model did not judge the draft.
const fieldPreflightTimeout = "preflightTimeout"

// fieldPreflightSkip records the user's skip of a pre-flight the model did
// not judge, as the cause model.MarkVerificationSkipped takes.
const fieldPreflightSkip = "preflightSkip"

// recordPreflightSkip records the user's skip after pre-flight's model answer
// was cut or timed out, under the verify.skip of a verifier that cannot run.
func (w *WorkflowSession) recordPreflightSkip(ctx *engine.Context) error {
	policy, _, err := w.deepPolicy(ctx.Instance, ctx.Store)
	if err != nil {
		return err
	}
	if policy.Skip == model.VerifierSkipNever {
		if timeout, _ := workflowStoreString(ctx.Store, fieldPreflightTimeout); timeout != "" {
			return errors.New("verify.skip is never, so the capture waits until pre-flight's model judges the draft: retry, or revise it once llm.timeout changed")
		}
		return errors.New("verify.skip is never, so the capture waits until pre-flight's model judges the draft: revise it once the settings changed")
	}
	for _, finding := range workflowStoreDocuments(ctx.Store, "findings") {
		if finding["severity"] == string(query.SeverityHigh) {
			return errors.New("a high finding is open, and a skip leaves it standing: revise the draft")
		}
	}
	return ctx.Store.WriteEngine(fieldPreflightSkip, model.DeepSkipFailure)
}

// credentialFinding is the category of a credential refusal served as a
// finding: the write refuses a credential whatever the pre-flight says.
const credentialFinding = "credential"

// credentialGuideFinding serves a credential refusal of the draft as a guide
// finding the agent revises, instead of an operation error.
func credentialGuideFinding(err error) (query.GuideFinding, bool) {
	if !errors.Is(err, secrets.ErrCredential) {
		return query.GuideFinding{}, false
	}
	return query.GuideFinding{Reasoning: err.Error(), Axis: credentialFinding, Quote: secrets.RefusedPassage(err), Repair: "remove the credential from the draft", Severity: query.GuideSubstantive}, true
}

var captureDraftFields = []string{"body", "entryKind", "layer", "refs", "topics", "index", "confidence", "intent", "attachments", "participants", "supersedes", "closes", "approves", "reason", "canonical", "class", "procedureSpec", "aliases", "actorKind", "roleActor", "involvement", "focusActors", "focusWhen", "captureBranch", "skipGrounding"}

func captureAttachments(draft *EntryDraft, staged map[string]string) error {
	for _, filename := range draft.AttachmentHandles {
		blob, ok := staged[filename]
		if !ok {
			return fmt.Errorf("attachment %q has not been staged in this session", filename)
		}
		draft.Attachments = append(draft.Attachments, StagedAttachment{Filename: filename, BlobID: blob})
	}
	return nil
}

func (w *WorkflowSession) runWorkflowPreflight(ctx *engine.Context) error {
	if err := noteCheckBase(ctx.Store); err != nil {
		return err
	}
	target, fromBinding := w.effectiveTargetFor(w.instanceProject(ctx.Instance), ctx.Store)
	if err := w.authorizeTarget(target.Project, AccessWrite); err != nil {
		return err
	}
	draft := w.draftFromStore(ctx.Store)
	draft.Target = target
	if err := captureAttachments(&draft, w.staged); err != nil {
		return err
	}
	if err := w.markDraft(ctx, &draft, true); err != nil {
		return err
	}
	deepJudges, err := w.deepJudgesPreflight(ctx)
	if err != nil {
		return err
	}
	result, err := w.app.preflightEntry(w.ctx, w.identity, target.Project, draft, instanceReading(ctx), deepJudges)
	err = w.withSessionBindingTargetError(err, fromBinding)
	if target.Branch == "" {
		err = withBaseTargetError("", err)
	}
	var validation *ValidationError
	var coded *ApplicationError
	var cut, timeout any
	switch {
	case errors.As(err, &validation):
		for _, warning := range validation.Warnings {
			result.Findings = append(result.Findings, Finding{Severity: string(query.SeverityHigh), Category: "validation", Observation: warning.Message})
		}
	case errors.Is(err, secrets.ErrCredential):
		result.Findings = append(result.Findings, Finding{Severity: string(query.SeverityHigh), Category: credentialFinding, Observation: err.Error() + "; an override cannot lift it, revise the draft"})
	case errors.As(err, &coded) && coded.Code == ErrorAnswerCut:
		cut = coded.Error()
	case errors.As(err, &coded) && coded.Code == ErrorTimedOut:
		timeout = coded.Error()
	case err != nil:
		return err
	}
	if err := ctx.Store.WriteEngine(fieldPreflightCut, cut); err != nil {
		return err
	}
	if err := ctx.Store.WriteEngine(fieldPreflightTimeout, timeout); err != nil {
		return err
	}
	if err := ctx.Store.WriteEngine(fieldPreflightSkip, nil); err != nil {
		return err
	}
	findings := make([]query.Finding, 0, len(result.Findings))
	for _, finding := range result.Findings {
		findings = append(findings, query.Finding{Severity: query.Severity(finding.Severity), Category: finding.Category, Observation: finding.Observation, Basis: finding.BasisIDs()})
	}
	if err := ctx.Store.WriteEngine("findings", findings); err != nil {
		return err
	}
	err = ctx.Store.WriteEngine("preflightCalls", result.Calls)
	if err != nil {
		return err
	}
	err = ctx.Store.WriteEngine("preflightExcerpted", result.Excerpted)
	if err != nil {
		return err
	}
	var rubric any
	if result.Rubric != "" {
		rubric = result.Rubric
	}
	err = ctx.Store.WriteEngine(fieldPreflightRubric, rubric)
	if err != nil {
		return err
	}
	if err := ctx.Store.WriteEngine("preflightOverride", nil); err != nil {
		return err
	}
	return ctx.Store.WriteEngine("resolvedCaptureBranch", result.Target.Branch)
}

func (w *WorkflowSession) prepareWorkflowNewEntry(ctx *engine.Context) (map[string]string, error) {
	if err := w.verifyCapturePreflight(ctx); err != nil {
		return nil, err
	}
	current, err := w.deepVerdictCurrent(ctx)
	if err != nil {
		return nil, err
	}
	if !current {
		return nil, fmt.Errorf("capture requires a current deep verdict or skip for its current input")
	}
	held, err := w.deepHeld(ctx)
	if err != nil {
		return nil, err
	}
	if held {
		return nil, fmt.Errorf("capture holds the deep verifier's open points for the person: their confirm at playback settles them")
	}
	branch, _ := workflowStoreString(ctx.Store, "resolvedCaptureBranch")
	if branch == "" {
		return nil, fmt.Errorf("capture has no preflight-resolved branch")
	}
	kind, _ := workflowStoreString(ctx.Store, "entryKind")
	layer, _ := workflowStoreString(ctx.Store, "layer")
	entryType, err := entryTypeForKind(model.Kind(kind))
	if err != nil {
		return nil, err
	}
	suffix, err := w.app.entrySuffix(3)
	if err != nil {
		return nil, err
	}
	id := model.GenerateIDAt(entryType, draftLayer(layer), suffix, w.app.now())
	project := w.instanceProject(ctx.Instance)
	_, source := w.effectiveTargetSource(project, ctx.Store)
	if source == "" {
		source = targetSourceBase
	}
	return map[string]string{"entryId": id, "project": string(project), "branch": branch, "source": source}, nil
}

// newEntryPublicationKey is the capture's storage identity: this session, the
// intent's position and the command as discriminator (d-tac-n47).
func (w *WorkflowSession) newEntryPublicationKey(intent *engine.MutationIntent) PublicationKey {
	return PublicationKey{Session: w.ID(), Sequence: intent.Ref, Discriminator: intent.Command}
}

// reportWorkflowNewEntryEffects reports the capture's entry as published,
// absent, or unknown when its store cannot answer (d-tac-7mh).
func (w *WorkflowSession) reportWorkflowNewEntryEffects(ctx *engine.Context) ([]engine.Effect, error) {
	if ctx.Intent == nil {
		return nil, fmt.Errorf("newEntry effects require a recorded invocation")
	}
	entryID := ctx.Intent.Values["entryId"]
	target := MutationTarget{Project: ProjectID(ctx.Intent.Values["project"]), Branch: ctx.Intent.Values["branch"]}
	state := "unknown"
	exists, err := w.app.entryPublicationExists(w.ctx, w.identity, target, w.newEntryPublicationKey(ctx.Intent), entryID)
	switch {
	case err != nil:
		slogutils.FromContext(w.ctx).Info("publication lookup for cancelled capture failed", "entry", entryID, "error", err)
	case exists:
		state = "published"
	default:
		state = "absent"
	}
	return []engine.Effect{{Kind: "entry", ID: entryID, State: state}}, nil
}

func (w *WorkflowSession) stagedAt(position uint64) (map[string]string, error) {
	_, _, stored, err := w.app.resolveSession(w.ctx, w.identity, w.ID())
	if err != nil {
		return nil, err
	}
	staged := make(map[string]string)
	for _, event := range stored.Events {
		if event.Sequence >= position {
			break
		}
		if event.Code == workflowStagedBlobReleasedCode {
			release, err := decodeStagedBlobRelease(event)
			if err != nil {
				return nil, err
			}
			releaseStaged(staged, release)
			continue
		}
		if event.Code != workflowStagedBlobCode {
			continue
		}
		var item struct {
			Handle string `json:"handle"`
			BlobID string `json:"blob_id"`
		}
		if err := json.Unmarshal(event.Payload, &item); err != nil {
			return nil, err
		}
		staged[item.Handle] = item.BlobID
	}
	return staged, nil
}

func (w *WorkflowSession) capturePreflightCurrent(ctx *engine.Context) (bool, error) {
	state, err := w.capturePreflightState(ctx)
	return state.current && (state.accepted || state.held), err
}

// preflightHeld reports whether the current input's high pre-flight findings
// wait for the person at playback: the agent held them, and no override
// settled them yet.
func (w *WorkflowSession) preflightHeld(ctx *engine.Context) (bool, error) {
	state, err := w.capturePreflightState(ctx)
	return state.current && state.held, err
}

func (w *WorkflowSession) verifyCapturePreflight(ctx *engine.Context) error {
	state, err := w.capturePreflightState(ctx)
	if err != nil {
		return err
	}
	if !state.current || !state.accepted {
		return fmt.Errorf("capture requires accepted preflight for its current input")
	}
	return nil
}

// preflightState is what the session log says of the pre-flight over the
// current input: whether one covers it, whether it leaves no high finding
// open, and whether the agent held the step's high findings, a hook's among
// them, for the person.
type preflightState struct {
	current, accepted, held bool
}

func (w *WorkflowSession) capturePreflightState(ctx *engine.Context) (preflightState, error) {
	_, _, stored, err := w.app.resolveSession(w.ctx, w.identity, w.ID())
	if err != nil {
		return preflightState{}, err
	}
	current, accepted, held, mechanicalOnly, credential, unjudged := false, false, false, false, false, false
	checkedBranch := ""
	selected := workflowStoreStrings(ctx.Store, "attachments")
	staged := make(map[string]string)
	for _, event := range stored.Events {
		if event.Code == workflowStagedBlobCode {
			var item struct {
				Handle string `json:"handle"`
				BlobID string `json:"blob_id"`
			}
			if err := json.Unmarshal(event.Payload, &item); err != nil {
				return preflightState{}, err
			}
			if slices.Contains(selected, item.Handle) && staged[item.Handle] != item.BlobID {
				current, accepted, held, unjudged = false, false, false, false
			}
			staged[item.Handle] = item.BlobID
			continue
		}
		if event.Code != WorkflowEventCode {
			continue
		}
		var record engine.Event
		if err := json.Unmarshal(event.Payload, &record); err != nil {
			return preflightState{}, err
		}
		if record.Instance != ctx.Instance {
			continue
		}
		switch record.Event {
		case engine.EventReport, engine.EventChooserAnswer:
			if fields, ok := record.Data["fields"].(map[string]any); ok {
				for name := range fields {
					if slices.Contains(captureDraftFields, name) {
						current, accepted, held, unjudged = false, false, false, false
					}
				}
			}
		case engine.EventOpResult:
			name, _ := record.Data["fn"].(string)
			if name == "preflightEntry" {
				writes, _ := record.Data["writes"].(map[string]any)
				unjudged = writes[fieldPreflightCut] != nil || writes[fieldPreflightTimeout] != nil
				current, accepted, held = !unjudged, true, false
				checkedBranch, _ = writes["resolvedCaptureBranch"].(string)
				rubric, _ := writes[fieldPreflightRubric].(string)
				mechanicalOnly = rubric != ""
				encoded, err := json.Marshal(writes["findings"])
				if err != nil {
					return preflightState{}, err
				}
				var findings []Finding
				if err := json.Unmarshal(encoded, &findings); err != nil {
					return preflightState{}, err
				}
				credential = false
				for _, finding := range findings {
					if finding.Severity == string(query.SeverityHigh) {
						accepted = false
					}
					if finding.Category == credentialFinding {
						credential = true
					}
				}
			}
			// A pre-flight the model did not judge covers the draft only
			// once the user skipped it.
			if name == "recordPreflightSkip" && unjudged {
				current = true
			}
			// An override of a credential sends the draft back through the
			// pre-flight, which serves the refusal again.
			if name == "recordOverride" && current {
				if credential {
					current = false
				} else {
					accepted = true
				}
				held = false
			}
			if name == commandHoldPreflight && current {
				held = true
			}
		}
	}
	if !current {
		return preflightState{}, nil
	}
	if mechanicalOnly {
		judges, err := w.deepJudgesPreflight(ctx)
		if err != nil || !judges {
			return preflightState{}, err
		}
	}
	target, _ := w.effectiveTargetFor(w.instanceProject(ctx.Instance), ctx.Store)
	if target.Branch == "" {
		runtime, err := w.targetRuntime(target.Project, AccessWrite)
		if err != nil {
			return preflightState{}, err
		}
		target, _, err = runtime.baseTarget(w.ctx)
		if err != nil {
			return preflightState{}, err
		}
	}
	if checkedBranch != target.Branch {
		return preflightState{}, nil
	}
	return preflightState{current: current, accepted: accepted, held: held}, nil
}

// commandHoldPreflight holds the current input's high pre-flight findings for
// the person, who settles them at playback (recordOverride on confirm).
const commandHoldPreflight = "holdPreflightFindings"

// holdPreflightFindings refuses a hold over a credential refusal, which no
// override lifts.
func holdPreflightFindings(ctx *engine.Context) error {
	for _, finding := range workflowStoreDocuments(ctx.Store, "findings") {
		if finding["category"] == credentialFinding {
			return errors.New("an override cannot lift a credential, so it is never held for the person: revise the draft to drop it")
		}
	}
	return nil
}

// heldPreflightLines renders the high pre-flight findings held for the
// person, one line each.
func heldPreflightLines(store *engine.Store) string {
	var b strings.Builder
	for _, finding := range workflowStoreDocuments(store, "findings") {
		if finding["severity"] == string(query.SeverityHigh) {
			fmt.Fprintf(&b, "- pre-flight [%v] %v: %v\n", finding["severity"], finding["category"], finding["observation"])
		}
	}
	return b.String()
}

// instanceReading is the capture's credited grounding reading as the light
// verifier judges it: entries served in full, entries listed in the order
// the reads listed them, and the drafter's verdicts.
func instanceReading(ctx *engine.Context) *captureReading {
	return captureReadingOf(ctx.Store, ctx.Reading)
}

// captureReadingOf is instanceReading of an instance's store and reading.
func captureReadingOf(store *engine.Store, credited *model.Reading) *captureReading {
	reading := &captureReading{setAside: storeVerdicts(store)}
	if credited == nil {
		return reading
	}
	reading.full = credited.Full()
	reading.shown = credited.Shown()
	seen := map[string]bool{}
	for _, read := range credited.Reads {
		for _, id := range read.IDs {
			if id != "" && !seen[id] {
				seen[id] = true
				reading.listed = append(reading.listed, id)
			}
		}
	}
	return reading
}
