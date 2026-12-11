package proctest_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
)

func confirmEditPatch() map[string]any {
	return map[string]any{
		"bodyPatch": []any{map[string]any{"old": "A tactical gap: the fixture observes something.", "new": confirmedEdit}},
	}
}

// startHookedPlayback runs a capture to its playback with the assemble hooks
// reporting nothing, then scripts them to report output.
func startHookedPlayback(t *testing.T, output string) (*proctest.Session, *proctest.ScriptedHooks, string) {
	t.Helper()
	_, session, scripted := newHookedCaptureWorld(t, sdd.Hook{HookConfig: model.HookConfig{Event: "capture.assemble", Command: "lint", Findings: true}})
	instance := session.Start(t, "capture", nil).Instance
	proctest.RequireStep(t, session.Report(t, instance, captureDraft()), "playback")
	scripted.Scripts["lint"] = proctest.HookScript{Output: output}
	return session, scripted, instance
}

// The hooks leaving assemble run on the edits a confirm carried: a finding
// they join is served for weighing as after an adjust, and the draft goes
// back to the playback instead of on to the checks.
func TestCapture_HookFindingOnAConfirmedEditReopensPlayback(t *testing.T) {
	t.Run("a finding to weigh", func(t *testing.T) {
		session, _, instance := startHookedPlayback(t, mediumFindingOutput)
		serve := session.Answer(t, instance, "playback", "confirm", confirmEditPatch(), "yes, with that wording")
		requireServedHookFinding(t, serve, "assembleHookReview")
		proctest.RequireStep(t, session.Answer(t, instance, "assembleHookReview", "proceed", nil, ""), "playback")
	})
	t.Run("a high finding", func(t *testing.T) {
		session, _, instance := startHookedPlayback(t, highFindingOutput)
		serve := session.Answer(t, instance, "playback", "confirm", confirmEditPatch(), "yes, with that wording")
		proctest.RequireStep(t, serve, "assemble")
		if !hasDiagnostic(serve, "the opening sentence is passive") {
			t.Fatalf("the held draft should name the hook's finding, diagnostics %v", serve.Diagnostics)
		}
	})
}

// A confirm carrying no edit leaves assemble's hooks alone.
func TestCapture_PlainConfirmRunsNoAssembleHooks(t *testing.T) {
	session, scripted, instance := startHookedPlayback(t, mediumFindingOutput)
	proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "capture it"), "verifySummary")
	if runs := scripted.RunsAt("capture.assemble"); len(runs) != 1 {
		t.Errorf("a plain confirm should not leave assemble again, its hooks ran %d times", len(runs))
	}
}

// Hooks that join nothing on the edited draft let the confirm go on to the
// checks and the write.
func TestCapture_CleanHooksLetAConfirmedEditGoOn(t *testing.T) {
	session, scripted, instance := startHookedPlayback(t, "")
	proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", confirmEditPatch(), "yes, with that wording"), "verifySummary")
	runs := scripted.RunsAt("capture.assemble")
	if len(runs) != 2 {
		t.Fatalf("the edited draft should leave assemble through its hooks once more, they ran %d times", len(runs))
	}
	draft, _ := runs[1].Payload["draft"].(map[string]any)
	if body, _ := draft["body"].(string); !strings.Contains(body, confirmedEdit) {
		t.Errorf("the hooks should read the edited draft, got %v", draft)
	}
}
