package proctest_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/proctest"
)

const confirmedEdit = "A tactical gap: the fixture observes something the user approved in their editor."

// A confirm carries the edits the user saw with the draft: sdd applies and
// checks them, and the confirmation binds to the edited draft, so the entry
// is written without a second playback.
func TestCapture_ConfirmCarryingEditsWritesWithoutASecondPlayback(t *testing.T) {
	tests := []struct {
		name   string
		fields map[string]any
	}{
		{
			name:   "a body patch",
			fields: map[string]any{"bodyPatch": []any{map[string]any{"old": "A tactical gap: the fixture observes something.", "new": confirmedEdit}}},
		},
		{
			name:   "a whole body",
			fields: map[string]any{"body": "# " + captureTitle + "\n\n" + confirmedEdit},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			world, session := newCaptureWorld(t, "capture-confirm-edits")
			instance := session.Start(t, "capture", nil).Instance
			serve := session.Report(t, instance, captureDraft())
			proctest.RequireStep(t, serve, "playback")
			if !strings.Contains(serve.Instructions, "Never carry an edit the user has not seen.") {
				t.Errorf("the playback should tell the agent a confirm carries only edits the user saw, got %q", serve.Instructions)
			}

			serve = session.Answer(t, instance, "playback", "confirm", tt.fields, "yes, with that wording")
			proctest.RequireStep(t, serve, "verifySummary")
			if got := world.LLM.Calls("writing-guide"); got != 1 {
				t.Errorf("the writing guide should not judge the confirmed edit again, it ran %d times", got)
			}
			if got := world.LLM.Calls("preflight"); got != 1 {
				t.Errorf("pre-flight should check the confirmed draft once, it ran %d times", got)
			}

			serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
			entryID, _ := serve.Produced["entryId"].(string)
			if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, confirmedEdit) {
				t.Errorf("the entry should carry the edit the confirm carried, got %q", entry.Content)
			}
		})
	}
}

// A confirm carrying no field moves on to pre-flight as it always did.
func TestCapture_PlainConfirmGoesStraightToPreflight(t *testing.T) {
	for name, fields := range map[string]map[string]any{"no fields": nil, "an empty field set": {}} {
		t.Run(name, func(t *testing.T) {
			world, session := newCaptureWorld(t, "capture-plain-confirm")
			instance := session.Start(t, "capture", nil).Instance
			proctest.RequireStep(t, session.Report(t, instance, captureDraft()), "playback")

			proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", fields, "capture it"), "verifySummary")
			if got := world.LLM.Calls("preflight"); got != 1 {
				t.Errorf("pre-flight should run once, it ran %d times", got)
			}
		})
	}
}

// A body patch that does not apply refuses a confirm as it refuses an adjust,
// and the refused answer changes nothing.
func TestCapture_ConfirmRefusesABodyPatchThatDoesNotApply(t *testing.T) {
	for _, choice := range []string{"adjust", "confirm"} {
		t.Run(choice, func(t *testing.T) {
			world, session := newCaptureWorld(t, "capture-confirm-edits-refused")
			instance := session.Start(t, "capture", nil).Instance
			proctest.RequireStep(t, session.Report(t, instance, captureDraft()), "playback")

			_, err := session.AnswerErr(t, instance, "playback", choice, map[string]any{
				"bodyPatch": []any{
					map[string]any{"old": "observes something", "new": "observes a repetition"},
					map[string]any{"old": "text the body does not hold", "new": "x"},
				},
			}, "change it")
			if err == nil || !strings.Contains(err.Error(), "pair 2") {
				t.Fatalf("the answer should be refused naming the failing pair, got %v", err)
			}

			serve := session.Answer(t, instance, "playback", "confirm", nil, "capture it")
			proctest.RequireStep(t, serve, "verifySummary")
			serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
			entryID, _ := serve.Produced["entryId"].(string)
			if entry := proctest.LoadEntry(t, world.GraphDir, entryID); strings.Contains(entry.Content, "repetition") {
				t.Errorf("a refused answer should apply none of its pairs, got %q", entry.Content)
			}
		})
	}
}

// A confirm whose edits fail an assemble check goes back to assemble naming
// the check, as an adjust does, and the repaired draft is played back again.
func TestCapture_ConfirmedEditFailingAnAssembleCheckReturnsToAssemble(t *testing.T) {
	for _, choice := range []string{"adjust", "confirm"} {
		t.Run(choice, func(t *testing.T) {
			world, session := newCaptureWorld(t, "capture-confirm-edits-unresolved")
			instance := session.Start(t, "capture", nil).Instance
			proctest.RequireStep(t, session.Report(t, instance, captureDraft()), "playback")

			serve := session.Answer(t, instance, "playback", choice, map[string]any{
				"refs": []any{map[string]any{"id": "20260601-120000-d-tac-zzz", "kind": "addresses"}},
			}, "point it there")
			proctest.RequireStep(t, serve, "assemble")
			if !hasDiagnostic(serve, "does not resolve") {
				t.Fatalf("assemble should name the unresolved ref, got %v", serve.Diagnostics)
			}
			if got := world.LLM.Calls("preflight"); got != 0 {
				t.Errorf("a draft failing assemble should reach no pre-flight, it ran %d times", got)
			}

			serve = session.Report(t, instance, map[string]any{"refs": captureDraft()["refs"]})
			proctest.RequireStep(t, serve, "playback")
		})
	}
}
