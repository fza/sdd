package proctest_test

import (
	"slices"
	"testing"

	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
)

// A person who confirmed the playback in the guided mode owns the entry, even
// when the mode turns auto or assisted before the write: the confirm decides
// the authorship, not the mode the write runs in.
func TestCapture_AGuidedConfirmStaysThePersonsAfterAModeSwitch(t *testing.T) {
	for _, mode := range []string{"auto", "assisted"} {
		t.Run(mode, func(t *testing.T) {
			world, session := authorshipWorld(t)
			world.LLM.GuideFindings = []proctest.GuideFinding{{
				Reasoning: "the body leans on 'the earlier approach' without naming it",
				Axis:      "stranding", Quote: "the earlier approach", Repair: "write-in", Severity: "substantive",
			}}
			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			serve = session.Report(t, instance, directiveDraft("tactical"))
			proctest.RequireStep(t, serve, "playback")
			serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
			proctest.RequireStep(t, serve, "guideReview")

			world.SetDialogue(mode)
			session.Refresh(t)
			entry := writeCapture(t, world, session, instance, func() *sdd.WorkflowServe {
				return session.Answer(t, instance, "guideReview", "proceed", nil, "")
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
