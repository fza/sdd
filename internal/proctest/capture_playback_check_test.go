// A capture's playback names the draft's final check: the mode its kind is
// checked at, and whether it ran before the playback or runs after the
// confirm.
package proctest_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
)

func doneDraft() map[string]any {
	return map[string]any{
		"body":        "# Fixture directive carried out as done\n\nThe fixture directive was carried out; this records the work as done.",
		"entryKind":   "done",
		"layer":       "tactical",
		"refs":        []any{map[string]any{"id": captureRefID, "kind": "builds-on", "desc": "carries it out"}},
		"topics":      []any{"cli/ux"},
		"confidence":  "medium",
		"widenReport": "searched from three angles, inspected d-tac-ref",
		"verdicts":    []any{map[string]any{"ids": []any{captureRef2ID}, "code": model.VerdictCovered}},
	}
}

// reportDone gathers and reports the done draft, returning the serve that
// follows.
func reportDone(t *testing.T, session *proctest.Session) *sdd.WorkflowServe {
	t.Helper()
	serve := session.Start(t, "capture", nil)
	session.Gather(t, serve.Instance, captureRef2ID)
	return session.Report(t, serve.Instance, doneDraft())
}

func TestCapture_AGuidedPlaybackNamesTheChecksAfterTheConfirm(t *testing.T) {
	policy := sdd.VerifierPolicy{Mode: "deep", Kinds: map[string]string{"done": "prose", "directive": "deep"}}
	_, session := newCaptureWorld(t, "check-line-guided", proctest.WithGroundingEnforced(), proctest.WithVerifier(policy, 200000, 4096))
	serve := reportDone(t, session)
	proctest.RequireStep(t, serve, "playback")
	const line = "Check for this done: prose (grounding, then pre-flight), after the user confirms; no deep reading for this kind. Show this line to the user under the draft."
	if !strings.Contains(serve.Instructions, line) {
		t.Fatalf("a guided playback should name the done's prose check, after the confirm, without the deep reading:\n%s", serve.Instructions)
	}
}

// A kind named in verify.kinds gets exactly its mode, looser than the
// project's grounding included.
func TestCapture_APlaybackNamesTheModeItsKindIsSetTo(t *testing.T) {
	policy := sdd.VerifierPolicy{Mode: "prose", Kinds: map[string]string{"done": "off"}}
	_, session := newCaptureWorld(t, "check-line-kind", proctest.WithGroundingEnforced(), proctest.WithVerifier(policy, 200000, 4096))
	serve := reportDone(t, session)
	proctest.RequireStep(t, serve, "playback")
	const line = "Check for this done: off (pre-flight against the referenced entries only), after the user confirms."
	if !strings.Contains(serve.Instructions, line) {
		t.Fatalf("a playback should name the mode verify.kinds sets for its kind:\n%s", serve.Instructions)
	}
}

func TestCapture_AnAutonomousPlaybackNamesTheChecksThatRanBefore(t *testing.T) {
	const connID = "check-line-auto"
	_, session := newCaptureWorld(t, connID, proctest.WithGroundingEnforced(), proctest.WithVerifier(sdd.VerifierPolicy{Mode: "prose"}, 200000, 4096),
		proctest.WithAutonomousDialogue(), clientActor(connID))
	serve := reportDone(t, session)
	proctest.RequireStep(t, serve, "playback")
	const line = "Check for this done: prose (grounding, then pre-flight), ran before this playback."
	if !strings.Contains(serve.Instructions, line) {
		t.Fatalf("an autonomous playback should say the checks ran before it:\n%s", serve.Instructions)
	}
	if strings.Contains(serve.Instructions, "Show this line to") {
		t.Errorf("in auto mode no person sees the line:\n%s", serve.Instructions)
	}
}

func TestCapture_AGuidedPlaybackServedAgainNamesTheChecksThatRanAfterTheConfirm(t *testing.T) {
	_, session := heldPreflightWorld(t, "check-line-again")
	instance, serve := personModes[0].heldPreflight(t, session)
	requireOpenPoint(t, serve, heldLine)
	const ran = "Check for this gap: off (pre-flight against the referenced entries only), ran after the last confirm. Show this line to the user under the draft."
	if !strings.Contains(serve.Instructions, ran) {
		t.Fatalf("a playback served again over the checked draft should say the checks ran after the last confirm:\n%s", serve.Instructions)
	}
	serve = session.Answer(t, instance, "playback", "adjust", map[string]any{"body": heldBody}, "say it is in scope")
	proctest.RequireStep(t, serve, "playback")
	const next = "Check for this gap: off (pre-flight against the referenced entries only), after the user confirms. Show this line to the user under the draft."
	if !strings.Contains(serve.Instructions, next) {
		t.Fatalf("an adjusted draft's playback should say the checks run after the next confirm:\n%s", serve.Instructions)
	}
}

// A deep verifier turned on after the checks ran has not read the draft, so
// its checks run after the next confirm.
func TestCapture_AGuidedPlaybackServedAgainUnderANewDeepVerifierNamesTheChecksAfterTheConfirm(t *testing.T) {
	const connID = "check-line-deep-later"
	world, session := heldPreflightWorld(t, connID, proctest.WithVerifier(sdd.VerifierPolicy{}, 200000, 4096))
	instance, serve := personModes[0].heldPreflight(t, session)
	requireOpenPoint(t, serve, heldLine)
	world.SetVerifier(t, sdd.VerifierPolicy{Mode: "deep"})
	_, resumed := world.Resume(t, session.ID, connID)
	for _, open := range resumed.Open {
		if open.Instance != instance {
			continue
		}
		proctest.RequireStep(t, &open, "playback")
		const next = "Check for this gap: deep (grounding, then pre-flight's mechanical checks and the deep verifier), after the user confirms. Show this line to the user under the draft."
		if !strings.Contains(open.Instructions, next) {
			t.Fatalf("a playback whose draft the deep verifier has not read should say the checks run after the next confirm:\n%s", open.Instructions)
		}
		return
	}
	t.Fatalf("the resumed session should serve the capture's playback, got %+v", resumed.Open)
}
