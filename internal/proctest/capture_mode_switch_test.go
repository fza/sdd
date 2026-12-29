package proctest_test

import (
	"slices"
	"testing"

	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/llm"
)

// An autonomous capture with the verifier on runs pre-flight before playback,
// so a pre-flight parked there has no confirmation behind it. A person taking
// it over in the guided mode gets the playback first.
func TestCapture_AGuidedRetryOfAnUnconfirmedParkedPreflightReopensPlayback(t *testing.T) {
	world, session := newCaptureWorld(t, "mode-switch-unconfirmed", proctest.WithAutonomousDialogue(), clientActor("mode-switch-unconfirmed"),
		proctest.WithVerifier(sdd.VerifierPolicy{Mode: "prose"}, 200000))
	world.LLM.PreflightErr = preflightTimedOut()
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "preflightTimedOut")
	serve = session.Decide(t, instance, "preflightTimedOut", "retry", nil, "a slow call may pass")
	if serve.Parked == nil || serve.Parked.Step != "preflightTimedOut" {
		t.Fatalf("a second timeout should park the capture, got step %s parked %+v", serve.Step, serve.Parked)
	}

	world.SetDialogue("guided")
	resumed, _, err := world.App.ResumeWorkflow(t.Context(), world.Identity, sdd.WorkflowResumeRequest{SessionID: session.ID, ClientName: "person"})
	if err != nil {
		t.Fatal(err)
	}
	session.WF = resumed
	world.LLM.PreflightErr = nil
	serve = session.Answer(t, instance, "preflightTimedOut", "retry", nil, "retry it")
	proctest.RequireStep(t, serve, "playback")
	if serve.PendingChooser == nil || serve.PendingChooser.Kind != "user" {
		t.Fatalf("the reopened playback should be the person's choice, got %+v", serve.PendingChooser)
	}

	serve = session.Answer(t, instance, "playback", "confirm", nil, "write it")
	proctest.RequireStep(t, serve, "verifySummary")
	if got := world.LLM.Calls(llm.PurposePreflight); got != 3 {
		t.Fatalf("pre-flight should judge the confirmed draft after its two timeouts, ran %d times", got)
	}
}

// A person who confirmed the playback in the guided mode owns the entry, even
// when the mode turns auto or assisted before the write: the confirm decides
// the authorship, not the mode the write runs in.
func TestCapture_AGuidedConfirmStaysThePersonsAfterAModeSwitch(t *testing.T) {
	for _, mode := range []string{"auto", "assisted"} {
		t.Run(mode, func(t *testing.T) {
			world, session := authorshipWorld(t)
			world.LLM.PreflightErr = preflightTimedOut()
			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			serve = session.Report(t, instance, directiveDraft("tactical"))
			proctest.RequireStep(t, serve, "playback")
			serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
			proctest.RequireStep(t, serve, "preflightTimedOut")

			world.SetDialogue(mode)
			session.Refresh(t)
			world.LLM.PreflightErr = nil
			entry := writeCapture(t, world, session, instance, func() *sdd.WorkflowServe {
				return session.Decide(t, instance, "preflightTimedOut", "retry", nil, "a slow call may pass")
			})
			if entry.DecidedBy != "" || entry.RunBy != "" || !slices.Equal(entry.Participants, []string{"Ada"}) || entry.IntentBy != "Ada" {
				t.Errorf("the person's guided confirm should make the entry theirs, got decided-by %q run-by %q participants %v intent-by %q",
					entry.DecidedBy, entry.RunBy, entry.Participants, entry.IntentBy)
			}
		})
	}
}

// A draft sent back after a high finding and confirmed again unchanged is
// checked again: only an accepted check stands in for a new one.
func TestCapture_AnUnchangedDraftAfterAHighFindingIsCheckedAgain(t *testing.T) {
	world, session := newCaptureWorld(t, "unchanged-after-high")
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "strain", Observation: "the draft contradicts a standing entry"}}
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	serve = session.Answer(t, instance, "playback", "confirm", nil, "write it")
	proctest.RequireStep(t, serve, "reviseOrOverride")
	serve = session.Answer(t, instance, "reviseOrOverride", "revise", nil, "keep it and look again")
	proctest.RequireStep(t, serve, "playback")

	serve = session.Answer(t, instance, "playback", "confirm", nil, "write it as it stands")
	proctest.RequireStep(t, serve, "reviseOrOverride")
	if got := world.LLM.Calls("preflight"); got != 2 {
		t.Errorf("the unchanged draft should be checked again, got %d pre-flight calls", got)
	}
}
