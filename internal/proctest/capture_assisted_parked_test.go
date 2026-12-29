package proctest_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
)

// In an assisted session the person is present: a check the agent spent its
// unattended answers on is put to them, and their relayed words answer it, as
// in a guided session. Auto mode keeps parking it for a resume in one.

// heldFindings drives an assisted capture to a high pre-flight finding twice:
// the agent revises on the first itself, and the second finds its answer
// spent.
func heldFindings(t *testing.T, connID string) (*proctest.World, *proctest.Session, string, *sdd.WorkflowServe) {
	t.Helper()
	world, session := newCaptureWorld(t, connID, proctest.WithAssistedDialogue(), clientActor(connID))
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "strain", Observation: "the draft contradicts a standing entry"}}
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	proctest.RequireStep(t, session.Report(t, instance, captureDraft()), "reviseOrOverride")
	serve = session.Decide(t, instance, "reviseOrOverride", "revise", map[string]any{"body": "A tactical gap: the fixture observes one thing."}, "the strain is named now")
	proctest.RequireStep(t, serve, "reviseOrOverride")
	return world, session, instance, serve
}

func TestAssisted_ASpentCheckIsPutToThePerson(t *testing.T) {
	_, _, _, serve := heldFindings(t, "assisted-held-serve")
	if serve.Parked != nil || serve.PendingChooser == nil || serve.PendingChooser.Kind != "user" {
		t.Fatalf("the spent check should be put to the person, not parked for a resume, got parked %+v chooser %+v", serve.Parked, serve.PendingChooser)
	}
	if !strings.HasPrefix(serve.Goal, "put the choice to the person") {
		t.Errorf("the goal should have the agent ask the person, got %q", serve.Goal)
	}
	text := serve.Instructions
	for _, want := range []string{
		"Held at reviseOrOverride for the person: blocked again after 1 unattended revise.",
		"relay their answer verbatim as `userWords`",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the held step should carry %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Answer **revise** with your reason") {
		t.Errorf("the held step should not address the agent's own answer:\n%s", text)
	}
	properties, _ := serve.ReportSchema["properties"].(map[string]any)
	choice, _ := properties["choice"].(map[string]any)
	required, _ := serve.ReportSchema["required"].([]string)
	if enum, _ := choice["enum"].([]any); len(enum) != 3 || properties["reason"] != nil || !slices.Contains(required, "userWords") {
		t.Errorf("the held step's schema should take the person's words for any option, got %v", serve.ReportSchema)
	}
}

func TestAssisted_ThePersonsRelayedAnswerSettlesASpentCheck(t *testing.T) {
	t.Run("directly", func(t *testing.T) {
		world, session, instance, _ := heldFindings(t, "assisted-held-direct")
		world.LLM.PreflightFindings = nil
		serve := session.Answer(t, instance, "reviseOrOverride", "revise", map[string]any{"body": "A tactical gap: the fixture observes it once."}, "say it once")
		proctest.RequireStep(t, serve, "playback")
	})
	t.Run("after resume_session", func(t *testing.T) {
		world, session, instance, _ := heldFindings(t, "assisted-held-resume")
		sessions, err := world.App.ListWorkflowSessions(t.Context(), world.Identity, "proctest")
		if err != nil {
			t.Fatal(err)
		}
		if parked := parkedMove(sessions, session.ID); parked == nil || parked.Step != "reviseOrOverride" {
			t.Fatalf("the held check should be listed as parked, got %+v", sessions)
		}
		resumed, served := world.Resume(t, session.ID, "assisted-held-resume")
		if serve := servedInstance(served.Open, instance); serve == nil || serve.Step != "reviseOrOverride" || serve.PendingChooser == nil {
			t.Fatalf("the resume should put the held check to the person, got %+v", serve)
		}
		world.LLM.PreflightFindings = nil
		serve := resumed.Answer(t, instance, "reviseOrOverride", "revise", map[string]any{"body": "A tactical gap: the fixture observes it once."}, "say it once")
		proctest.RequireStep(t, serve, "playback")
		sessions, err = world.App.ListWorkflowSessions(t.Context(), world.Identity, "proctest")
		if err != nil {
			t.Fatal(err)
		}
		if parked := parkedMove(sessions, session.ID); parked != nil && parked.Step == "reviseOrOverride" {
			t.Errorf("the person's answer should end the hold at the check, got %+v", parked)
		}
	})
}

func TestAssisted_TheAgentCannotAnswerASpentCheck(t *testing.T) {
	world, session, instance, _ := heldFindings(t, "assisted-held-agent")
	_, err := session.DecideErr(t, instance, "reviseOrOverride", "revise", nil, "one more try")
	if err == nil || !strings.Contains(err.Error(), "reviseOrOverride is the person's now") || !strings.Contains(err.Error(), "as userWords") {
		t.Fatalf("the agent's own answer should be refused, naming how the person's answer is relayed, got %v", err)
	}
	_, err = session.WF.Abandon(t.Context(), world.Identity, instance, "the check stays open")
	if err == nil || !strings.Contains(err.Error(), "the person drops it by answering abort") {
		t.Fatalf("the agent should not abandon a check held for the person, got %v", err)
	}
}
