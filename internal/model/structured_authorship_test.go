package model_test

import (
	"reflect"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/application/types"
)

// The structured entry carries the fields the fork's show envelope renders,
// so a surface rendering from data alone loses none of them.
func TestStructuredEntryCarriesAuthorshipAndProvenance(t *testing.T) {
	const (
		origin  = "20260101-100000-d-tac-org"
		builtOn = "20260101-100100-d-tac-bld"
	)
	agent := agentEntry(origin)
	agent.Title = "Origin plan"
	agent.Reason = "The tests need it."
	agent.Preflight = model.PreflightSkipped
	agent.Grounding = "skipped"
	agent.Verification = "skipped"
	agent.ApprovedBy, agent.ReasonBy, agent.IntentBy = "alice", "bob", "carol"
	agent.Approves = []string{builtOn}
	agent.ActorKind = model.ActorKindMachine
	agent.RunBy = "capture"
	child := agentEntry(builtOn, ref(origin, model.RefKindBuildsOn))
	g := model.NewGraph([]*model.Entry{agent, child})

	got := g.StructuredEntry(agent, "", false)
	want := types.GraphEntry{
		Title: "Origin plan", ActorKind: "machine", Approves: []string{builtOn}, Preflight: model.PreflightSkipped,
		DecidedBy: "agent", RunBy: "capture", Reason: "The tests need it.",
		ApprovedBy: "alice", ReasonBy: "bob", IntentBy: "carol",
		Grounding: "skipped", Verification: "skipped", Brief: model.EntryBrief(agent),
	}
	fields := []string{"Title", "ActorKind", "Approves", "Preflight", "DecidedBy", "RunBy", "Reason", "ApprovedBy", "ReasonBy", "IntentBy", "Grounding", "Verification", "Brief"}
	for _, field := range fields {
		gotValue := reflect.ValueOf(got).FieldByName(field).Interface()
		wantValue := reflect.ValueOf(want).FieldByName(field).Interface()
		if !reflect.DeepEqual(gotValue, wantValue) {
			t.Errorf("the structured entry should carry %s", field)
		}
	}

	mark := g.AgentMark(builtOn)
	structured := g.StructuredEntry(child, "", false)
	if !mark.Marked || structured.AgentMark == nil || !reflect.DeepEqual(structured.AgentMark.Roots, mark.Roots) || structured.AgentMark.Hops != mark.Hops {
		t.Errorf("a marked entry should carry its chain mark, got %+v", structured.AgentMark)
	}
	if got := g.StructuredEntry(personEntry("20260101-100200-d-tac-per"), "", false); got.AgentMark != nil {
		t.Error("an unmarked entry should carry no chain mark")
	}
}

// A connected repo's entry shows under its repo prefix, where the no-repeat
// pointer does not apply.
func TestStructuredEntryLeavesTheBriefOffAConnectedRepoEntry(t *testing.T) {
	e := personEntry("20260101-100000-d-tac-rem")
	e.Summary = "A remote decision."
	g := model.NewGraph([]*model.Entry{e})
	if got := g.StructuredEntry(e, "example.com/team/dep", false); got.Brief != "" {
		t.Errorf("a connected repo's entry should carry no brief, got %q", got.Brief)
	}
}
