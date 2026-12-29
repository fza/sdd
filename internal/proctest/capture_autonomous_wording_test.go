package proctest_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
)

// No user reads what an autonomous capture serves the agent, so what a guided
// capture tells the user goes to the agent's own check or its report; a guided
// capture keeps its wording for the user.

type wordingMode struct {
	name     string
	options  []proctest.Option
	guided   bool
	want     []string
	unwanted []string
}

func requireWording(t *testing.T, serve *sdd.WorkflowServe, mode wordingMode) {
	t.Helper()
	text := serve.Instructions
	for _, want := range mode.want {
		if !strings.Contains(text, want) {
			t.Errorf("the %s capture should carry %q:\n%s", mode.name, want, text)
		}
	}
	for _, unwanted := range mode.unwanted {
		if strings.Contains(text, unwanted) {
			t.Errorf("the %s capture should not carry %q:\n%s", mode.name, unwanted, text)
		}
	}
}

func TestCaptureWording_GuideReviewNamesSubstantiveFindings(t *testing.T) {
	for _, mode := range []wordingMode{
		{name: "autonomous", options: []proctest.Option{proctest.WithAutonomousDialogue(), clientActor("guide-wording-autonomous")}, want: []string{"Name each `substantive` finding you act on or dismiss in what you report;"}, unwanted: []string{"to the user in your own words"}},
		{name: "guided", guided: true, want: []string{"name to the user in your own words each `substantive` finding you dismiss"}, unwanted: []string{"in what you report"}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			world, session := newCaptureWorld(t, "guide-wording-"+mode.name, mode.options...)
			world.LLM.GuideFindings = []proctest.GuideFinding{{
				Reasoning: "the body leans on 'the earlier approach' without naming it",
				Axis:      "stranding", Quote: "the earlier approach", Repair: "write-in", Severity: "substantive",
			}}
			serve := session.Start(t, "capture", nil)
			serve = session.Report(t, serve.Instance, captureDraft())
			if mode.guided {
				proctest.RequireStep(t, serve, "playback")
				serve = session.Answer(t, serve.Instance, "playback", "confirm", nil, "looks right")
			}
			proctest.RequireStep(t, serve, "guideReview")
			requireWording(t, serve, mode)
		})
	}
}

func TestCaptureWording_PlaybackTellsTheUserOnlyWhenGuided(t *testing.T) {
	told := []string{
		"what you present to the user is composed from what you hold plus what the block confirms.",
		"the entry is written with the local participant alone, so name that person to the user.",
	}
	for _, mode := range []wordingMode{
		{name: "autonomous", options: []proctest.Option{proctest.WithAutonomousDialogue(), clientActor("playback-wording-autonomous")}, want: []string{"the entry is written with the local participant alone."}, unwanted: append([]string{"Tell the user", "to the user"}, told...)},
		{name: "guided", guided: true, want: told},
	} {
		t.Run(mode.name, func(t *testing.T) {
			_, session := newCaptureWorld(t, "playback-wording-"+mode.name, mode.options...)
			serve := session.Start(t, "capture", nil)
			serve = session.Report(t, serve.Instance, captureDraft())
			proctest.RequireStep(t, serve, "playback")
			requireWording(t, serve, mode)
		})
	}
}
