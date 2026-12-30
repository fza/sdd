// A capture's playback names the draft's final check: the mode its kind is
// checked at, and whether it ran before the playback, ran after the last
// confirm or runs after the next one.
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

// reportDone gathers and reports the done draft, returning the playback that
// follows.
func reportDone(t *testing.T, session *proctest.Session) *sdd.WorkflowServe {
	t.Helper()
	serve := session.Start(t, "capture", nil)
	session.Gather(t, serve.Instance, captureRef2ID)
	serve = session.Report(t, serve.Instance, doneDraft())
	proctest.RequireStep(t, serve, "playback")
	return serve
}

func requireCheckLine(t *testing.T, serve *sdd.WorkflowServe, want string) {
	t.Helper()
	if !strings.Contains(serve.Instructions, want) {
		t.Fatalf("the playback should carry the line %q:\n%s", want, serve.Instructions)
	}
}

func TestCapture_AGuidedPlaybackNamesTheChecksAfterTheConfirm(t *testing.T) {
	policy := sdd.VerifierPolicy{Mode: "deep", Kinds: map[string]string{"done": "prose", "directive": "deep"}}
	_, session := newCaptureWorld(t, "check-line-guided", proctest.WithGroundingEnforced(), proctest.WithVerifier(policy, 200000))
	serve := reportDone(t, session)
	requireCheckLine(t, serve, "Check for this done: prose (grounding, then pre-flight), after the user confirms; no deep reading for this kind. Show this line to the user under the draft.")
}

// A kind named in verify.kinds gets exactly its mode, looser than the
// project's grounding included.
func TestCapture_APlaybackNamesTheModeItsKindIsSetTo(t *testing.T) {
	policy := sdd.VerifierPolicy{Mode: "prose", Kinds: map[string]string{"done": "off"}}
	_, session := newCaptureWorld(t, "check-line-kind", proctest.WithGroundingEnforced(), proctest.WithVerifier(policy, 200000))
	serve := reportDone(t, session)
	requireCheckLine(t, serve, "Check for this done: off (pre-flight against the referenced entries only), after the user confirms.")
}

func TestCapture_AnAutonomousPlaybackNamesTheChecksThatRanBefore(t *testing.T) {
	const connID = "check-line-auto"
	_, session := newCaptureWorld(t, connID, proctest.WithGroundingEnforced(), proctest.WithVerifier(sdd.VerifierPolicy{Mode: "prose"}, 200000),
		proctest.WithAutonomousDialogue(), clientActor(connID))
	serve := reportDone(t, session)
	requireCheckLine(t, serve, "Check for this done: prose (grounding, then pre-flight), ran before this playback.")
	if strings.Contains(serve.Instructions, "Show this line to") {
		t.Errorf("in auto mode no person sees the line:\n%s", serve.Instructions)
	}
}

func TestCapture_AnAssistedPlaybackShowsThePersonTheChecksThatRanBefore(t *testing.T) {
	const connID = "check-line-assisted"
	_, session := newCaptureWorld(t, connID, proctest.WithAssistedDialogue(), clientActor(connID))
	serve := reportDone(t, session)
	requireCheckLine(t, serve, "Check for this done: off (pre-flight against the referenced entries only), ran before this playback. Show this line to the person under the draft.")
}

// The playback served again over a draft the deep exchange left as it was says
// its checks ran; an adjusted draft has them ahead again.
func TestCapture_AGuidedPlaybackServedAgainNamesTheChecksThatRanAfterTheConfirm(t *testing.T) {
	world, session := newDeepWorld(t, "check-line-again", sdd.VerifierPolicy{})
	x := startDeep(t, world, session, captureDraft())
	x.judge(t, []any{map[string]any{"verdict": "the subject stays unnamed", "axis": "inconsistent", "severity": "medium"}})
	x.pickUp(t)
	session.Answer(t, x.instance, "deepAnswer", "accept", nil, "")
	serve := session.Answer(t, x.instance, "deepProposal", "accept", nil, "")
	proctest.RequireStep(t, serve, "playback")
	const check = "Check for this gap: deep (grounding, then pre-flight's mechanical checks and the deep verifier), "
	requireCheckLine(t, serve, check+"ran after the last confirm. Show this line to the user under the draft.")

	serve = session.Answer(t, x.instance, "playback", "adjust", map[string]any{"body": "# Capture fixture gap\n\nA tactical gap: the capture fixture observes something."}, "name the subject")
	proctest.RequireStep(t, serve, "playback")
	requireCheckLine(t, serve, check+"after the user confirms. Show this line to the user under the draft.")
}

// A deep verifier turned on after the checks ran has not read the draft, so
// its checks run after the next confirm.
func TestCapture_APlaybackUnderANewDeepVerifierNamesTheChecksAfterTheConfirm(t *testing.T) {
	const connID = "check-line-deep-later"
	world, session := newCaptureWorld(t, connID, proctest.WithAssistedDialogue(), clientActor(connID))
	instance := reportDone(t, session).Instance
	world.SetDialogue("guided")
	world.SetVerifier(t, sdd.VerifierPolicy{Mode: "deep"})
	_, resumed := world.Resume(t, session.ID, connID)
	for _, open := range resumed.Open {
		if open.Instance != instance {
			continue
		}
		proctest.RequireStep(t, &open, "playback")
		requireCheckLine(t, &open, "deep verifier), after the user confirms. Show this line to the user under the draft.")
		return
	}
	t.Fatalf("the resumed session should serve the capture's playback, got %+v", resumed.Open)
}
