package application

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/networkteam/sdd/internal/engine"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/serveview"
)

const commandAcceptDeepProposal = "acceptDeepProposal"

// applyDeepProposal merges the deep verifier's proposal into an accept's
// fields, so the engine validates and writes them like reported ones and the
// answer's log holds them: the fields the proposal changes take its values,
// and the reported ones stand beside them. A reported field the proposal
// changes otherwise is refused. A proposal rewriting the body writes it
// inline, the reported bodyPatch applied over it, and drops a staged body's
// handle, so a confirm never reads the staged file back over it.
func (w *WorkflowSession) applyDeepProposal(request WorkflowAdvanceRequest) error {
	inst, ok := w.session.Instance(request.Instance)
	if !ok || inst.Status != engine.StatusRunning {
		return nil
	}
	chooser, _ := request.Report["chooser"].(string)
	choice, _ := request.Report["choice"].(string)
	option := answeredOption(inst.Spec, chooser, choice)
	if option == nil || option.Call != commandAcceptDeepProposal {
		return nil
	}
	proposal, _ := workflowStoreString(inst.Store, fieldDeepProposal)
	changed, err := deepProposalFields(inst.Store, proposal)
	if err != nil {
		return err
	}
	if len(changed) == 0 {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(changed)) {
		if !slices.ContainsFunc(option.Collect, func(field engine.CollectField) bool { return field.Name == name }) {
			return fmt.Errorf("the proposal changes %s, which accept cannot write: contest the finding whose edit changes it, or escalate", name)
		}
	}
	fields, _ := request.Report["fields"].(map[string]any)
	if fields == nil {
		fields = map[string]any{}
		request.Report["fields"] = fields
	}
	for _, name := range slices.Sorted(maps.Keys(changed)) {
		reported, ok := fields[name]
		if !ok {
			fields[name] = changed[name]
			continue
		}
		same, err := sameDraftValue(reported, changed[name])
		if err != nil {
			return err
		}
		if !same && name == fieldBody {
			return fmt.Errorf("accept reports body, which the proposal rewrites: edit the passages its hunks leave alone with %s, or contest the finding whose edit changes it", fieldBodyPatch)
		}
		if !same {
			return fmt.Errorf("accept reports %s otherwise than the proposal writes it: leave %s out to take the proposal's, or contest the finding whose edit changes it", name, name)
		}
	}
	if _, rewritten := changed[fieldBody]; !rewritten {
		return nil
	}
	if handle, _ := fields[fieldBodyHandle].(string); handle != "" {
		return fmt.Errorf("accept names the staged body %q, which the proposal rewrites: edit the passages its hunks leave alone with %s, or contest the finding whose edit changes it", handle, fieldBodyPatch)
	}
	if patch, ok := fields[fieldBodyPatch]; ok {
		body, err := mergeDeepBodyPatch(inst.Store, patch)
		if err != nil {
			return fmt.Errorf("field %s: %w: contest the finding to change its hunk", fieldBodyPatch, err)
		}
		fields[fieldBody] = body
		delete(fields, fieldBodyPatch)
	}
	if inst.Store.Has(fieldBodyHandle) {
		fields[fieldBodyHandle] = nil
	}
	return nil
}

// mergeDeepBodyPatch applies a reported bodyPatch over the body of the
// proposal the store's exchange built.
func mergeDeepBodyPatch(store *engine.Store, patch any) (string, error) {
	raw, err := json.Marshal(patch)
	if err != nil {
		return "", err
	}
	var edits []model.DeepEdit
	err = json.Unmarshal(raw, &edits)
	if err != nil {
		return "", fmt.Errorf("not a list of {old, new} pairs: %w", err)
	}
	changes, err := deepProposalChanges(store)
	if err != nil {
		return "", err
	}
	base, _ := workflowStoreString(store, fieldDeepBase)
	return model.MergeDeepBody(base, changes, edits)
}

// deepProposalChanges derives the proposal's changes from the exchange's
// findings and the verifier's responses.
func deepProposalChanges(store *engine.Store) ([]model.DeepChange, error) {
	findings, err := storeDeep[model.DeepFinding](store, fieldDeepFindings)
	if err != nil {
		return nil, err
	}
	history, err := storeDeep[model.DeepResponse](store, fieldDeepHistory)
	if err != nil {
		return nil, err
	}
	return model.DeepChanges(findings, history), nil
}

// deepProposalFields returns the draft fields proposal sets otherwise than
// the store holds them, nil for a field the proposal drops.
func deepProposalFields(store *engine.Store, proposal string) (map[string]any, error) {
	parsed, err := model.ParseDeepDraftDocument(proposal)
	if err != nil {
		return nil, fmt.Errorf("the proposal no longer reads as a draft (%w): report the fields so the draft matches it", err)
	}
	for name := range parsed.Fields {
		if name == fieldBody || !slices.Contains(guideDraftFields, name) {
			return nil, fmt.Errorf("the proposal names %q, which is no draft field: report the fields so the draft matches it", name)
		}
	}
	changed := map[string]any{}
	for _, name := range guideDraftFields {
		current, _ := store.Get(name)
		var proposed any
		if name == fieldBody {
			if parsed.HasBody {
				proposed = parsed.Body
			}
		} else {
			proposed = parsed.Fields[name]
		}
		same, err := sameDraftValue(current, proposed)
		if err != nil {
			return nil, err
		}
		if !same {
			changed[name] = proposed
		}
	}
	return changed, nil
}

// registerDeepProposalRefs registers the query serving the entries a deep
// proposal names that the session has not read in full, so the drafter judges
// them before accept and refsInspected passes on the draft accept writes.
func (w *WorkflowSession) registerDeepProposalRefs(registry *engine.Registry) error {
	return registry.RegisterQuery(engine.Query{
		// Not serve-safe: it logs reads, so it injects only into a step unit.
		Doc:   engine.FuncDoc{Name: "deepProposalRefs", Doc: "The entries the deep proposal's refs, supersedes, closes and approves name that the session has not read in full, each served in full without its chains; empty when there are none or the proposal no longer reads as a draft, which accept refuses by name.", Reads: []string{fieldDeepProposal}},
		Bound: engine.QueryBound{Part: serveview.PartEntryList},
		Fn: func(ctx *engine.Context, _ map[string]any) (any, error) {
			ids := deepProposalUnreadRefs(ctx)
			if len(ids) == 0 {
				return "", nil
			}
			return w.serveEntryChains(ctx, "inject:deepProposalRefs", ShowRequest{IDs: ids, Budget: serveChainBudget})
		},
	})
}

// deepProposalUnreadRefs returns the entries the proposal's reference fields
// name that the session has not read in full. Cross-repo targets are left
// out, as refsInspected leaves them out.
func deepProposalUnreadRefs(ctx *engine.Context) []string {
	proposal, _ := workflowStoreString(ctx.Store, fieldDeepProposal)
	parsed, err := model.ParseDeepDraftDocument(proposal)
	if err != nil {
		// accept refuses an unreadable proposal by name; contest and escalate
		// still need this serve.
		return nil
	}
	// A field of another shape names nothing to serve; draftValidates refuses
	// it once accept writes it.
	var named []string
	var refs []struct {
		ID string `json:"id"`
	}
	if decodeDraftValue(parsed.Fields["refs"], &refs) == nil {
		for _, ref := range refs {
			named = append(named, ref.ID)
		}
	}
	for _, field := range []string{"supersedes", "closes", "approves"} {
		var ids []string
		if decodeDraftValue(parsed.Fields[field], &ids) == nil {
			named = append(named, ids...)
		}
	}
	var unread []string
	for _, id := range named {
		if id == "" || model.IsCrossRepoID(id) || ctx.Reads[id] == engine.ReadFull || slices.Contains(unread, id) {
			continue
		}
		unread = append(unread, id)
	}
	slices.Sort(unread)
	return unread
}

// decodeDraftValue decodes a proposal field's parsed value into target; a
// field the proposal leaves out decodes to nothing.
func decodeDraftValue(value, target any) error {
	if value == nil {
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

func sameDraftValue(a, b any) (bool, error) {
	if a == nil || b == nil {
		return a == nil && b == nil, nil
	}
	left, err := draftJSON(a)
	if err != nil {
		return false, err
	}
	right, err := draftJSON(b)
	return left == right, err
}

func answeredOption(spec *engine.Spec, chooser, choice string) *engine.Option {
	step := spec.StepByID[chooser]
	if step == nil {
		return nil
	}
	for i := range step.Options {
		if step.Options[i].Choice == choice {
			return &step.Options[i]
		}
	}
	return nil
}
