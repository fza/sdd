package proctest_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/proctest"
)

// A writing-guide finding the agent dismisses on proceed is named to the
// user before it proceeds, since no playback follows the proceed.
func TestCapture_TheGuideReviewNamesDismissedFindingsBeforeProceed(t *testing.T) {
	world, session := newCaptureWorld(t, "guide-dismissed-told")
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "the body leans on 'the earlier approach' without naming it",
		Axis:      "stranding", Quote: "the earlier approach", Repair: "write-in", Severity: "substantive",
	}}
	serve := session.Start(t, "capture", nil)
	serve = session.Report(t, serve.Instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	serve = session.Answer(t, serve.Instance, "playback", "confirm", nil, "looks right")
	proctest.RequireStep(t, serve, "guideReview")
	want := "Before you choose **proceed**, name to the user in your own words each `substantive` finding you dismiss, since no playback follows"
	if text := serve.Instructions; !strings.Contains(text, want) {
		t.Fatalf("guideReview should carry %q:\n%s", want, text)
	}
}
