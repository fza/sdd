package proctest_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/proctest"
)

// The autonomous dialogue mode: the agent takes every choice a base procedure
// hands over and keeps the pre-flight override for the user.

func TestAutonomousDialogue_ShellServesTheAgentAndTheAgentConcludes(t *testing.T) {
	world := proctest.NewWorld(t, proctest.WithAutonomousDialogue())
	session, serve := openShell(t, world, "autonomous-shell")
	for _, want := range []string{"working on your own", "end the session yourself", "Start the move the work calls for yourself"} {
		if !strings.Contains(serve.Instructions, want) {
			t.Errorf("an autonomous shell should tell the agent it decides; missing %q", want)
		}
	}
	for _, unwanted := range []string{"offer to wrap the session up", "Recommend, never auto-run", "Be a colleague"} {
		if strings.Contains(serve.Instructions, unwanted) {
			t.Errorf("an autonomous shell should leave out wording for a user; found %q", unwanted)
		}
	}
	done := session.Decide(t, serve.Instance, "junction", "conclude", nil, "the work is done")
	proctest.RequireStatus(t, done, "completed")
}

func TestAutonomousDialogue_GuidedShellKeepsItsWording(t *testing.T) {
	world := proctest.NewWorld(t)
	session, serve := openShell(t, world, "guided-shell")
	if strings.Contains(serve.Instructions, "working on your own") || !strings.Contains(serve.Instructions, "offer to wrap the session up") {
		t.Error("a guided shell should serve its wording for a user")
	}
	if _, err := session.DecideErr(t, serve.Instance, "junction", "conclude", nil, "the work is done"); err == nil {
		t.Error("a guided session should refuse an agent's own answer")
	}
}

func TestAutonomousDialogue_AgentConfirmsACapture(t *testing.T) {
	_, session := newCaptureWorld(t, "autonomous-capture", proctest.WithAutonomousDialogue(), clientActor("autonomous-capture"))
	serve := session.Start(t, "capture", nil)
	serve = session.Report(t, serve.Instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	if !strings.Contains(serve.Instructions, "Verify the draft yourself") || strings.Contains(serve.Instructions, "Present the draft to the user") {
		t.Errorf("an autonomous playback should ask the agent to verify the draft itself, got %q", serve.Instructions)
	}
	serve = session.Decide(t, serve.Instance, "playback", "confirm", nil, "the draft states the fixture gap")
	proctest.RequireStep(t, serve, "verifySummary")
}

// No user reads a staged draft file in an autonomous session, so the body
// travels in the report, where a revision costs no extra request.
func TestAutonomousDialogue_CaptureAsksForTheBodyInline(t *testing.T) {
	const inline = "report the body inline as `body`"
	for _, tc := range []struct {
		name       string
		options    []proctest.Option
		wantInline bool
	}{
		{"autonomous", []proctest.Option{proctest.WithAutonomousDialogue()}, true},
		{"guided", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, session := newCaptureWorld(t, tc.name+"-capture-body", tc.options...)
			serve := session.Start(t, "capture", nil)
			if strings.Contains(serve.Instructions, inline) != tc.wantInline {
				t.Errorf("a %s capture should ask for the body inline only when no user reviews the draft, got %q", tc.name, serve.Instructions)
			}
		})
	}
}

func TestAutonomousDialogue_OverrideStaysTheUsers(t *testing.T) {
	world, session := newCaptureWorld(t, "autonomous-override", proctest.WithAutonomousDialogue(), clientActor("autonomous-override"))
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "test-block", Observation: "Review this finding."}}
	serve := session.Start(t, "capture", nil)
	session.Report(t, serve.Instance, captureDraft())
	serve = session.Decide(t, serve.Instance, "playback", "confirm", nil, "the draft holds")
	proctest.RequireStep(t, serve, "reviseOrOverride")
	if _, err := session.DecideErr(t, serve.Instance, "reviseOrOverride", "override", nil, "the finding does not apply"); err == nil || !strings.Contains(err.Error(), "unattended rule") {
		t.Fatalf("the agent should not override a failed pre-flight on its own, got %v", err)
	}
	world.LLM.PreflightFindings = nil
	world.SetDialogue("guided")
	session.Refresh(t)
	serve = session.Answer(t, serve.Instance, "reviseOrOverride", "override", nil, "override it, the finding does not apply")
	// The agent confirmed the playback, so the person confirms it before the write.
	proctest.RequireStep(t, serve, "playback")
	serve = session.Answer(t, serve.Instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "verifySummary")
}

// No user reads an autonomous playback, so the sentences a guide revision
// added are put to the agent's own check.
func TestAutonomousDialogue_GuideRevisionPlaybackAddressesTheAgent(t *testing.T) {
	world, session := newCaptureWorld(t, "autonomous-guide-added", proctest.WithAutonomousDialogue(), clientActor("autonomous-guide-added"))
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "the body names no reason the gap matters", Axis: "stranding",
		Quote: "the fixture observes something", Repair: "write-in", Severity: "substantive",
	}}
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "guideReview")
	serve = session.Answer(t, instance, "guideReview", "revise", map[string]any{"body": "# " + captureTitle + "\n\nA tactical gap: the fixture observes something.\n\nThe earlier approach failed under load."}, "")
	proctest.RequireStep(t, serve, "playback")
	if strings.Contains(serve.Instructions, "not your words") {
		t.Errorf("an autonomous playback should not address a user about the revision, got:\n%s", serve.Instructions)
	}
	for _, want := range []string{"Added by your revision", `- "The earlier approach failed under load."`} {
		if !strings.Contains(serve.Instructions, want) {
			t.Errorf("an autonomous playback should put the revision's added sentences to the agent, missing %q:\n%s", want, serve.Instructions)
		}
	}
}

// No user reads an autonomous playback, so the sentences a guide revision
// removed are put to the agent's own check.
func TestAutonomousDialogue_GuideRevisionRemovalsAddressTheAgent(t *testing.T) {
	world, session := newCaptureWorld(t, "autonomous-guide-removed", proctest.WithAutonomousDialogue(), clientActor("autonomous-guide-removed"))
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "the second sentence repeats the first", Axis: "stranding",
		Quote: "It blocks the release.", Repair: "cut", Severity: "substantive",
	}}
	draft := captureDraft()
	draft["body"] = "# Tactical gap fixture observes nec57\n\nA tactical gap: the fixture observes something. It blocks the release."
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	serve = session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "guideReview")
	serve = session.Answer(t, instance, "guideReview", "revise", map[string]any{"body": "# " + captureTitle + "\n\nA tactical gap: the fixture observes something."}, "")
	proctest.RequireStep(t, serve, "playback")
	if strings.Contains(serve.Instructions, "Changed by the checks") {
		t.Errorf("an autonomous playback should not address a user about the removal, got:\n%s", serve.Instructions)
	}
	for _, want := range []string{"Removed by your revision", `- "It blocks the release."`} {
		if !strings.Contains(serve.Instructions, want) {
			t.Errorf("an autonomous playback should put the revision's removed sentences to the agent, missing %q:\n%s", want, serve.Instructions)
		}
	}
}
