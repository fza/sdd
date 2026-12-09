// A draft changed after a deep verdict goes to the verifier the exchange left
// waiting, as a revision, and the same delegate continues; a fresh verifier
// starts only where none can take it.
package proctest_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/test"
)

// subjectFinding is one finding whose edit rewrites old.
func subjectFinding(old string) []any {
	return []any{map[string]any{"verdict": "the gap names no subject", "axis": "inconsistent", "severity": "low", "edits": []any{deepEdit(old, old+" It names the subject.")}}}
}

// settleWithAChange accepts the verifier's findings and their proposal, then
// adjusts the draft to body at playback and confirms it: the confirm hands the
// change to the deep exchange.
func (x *deepExchange) settleWithAChange(t *testing.T, body string) *sdd.WorkflowServe {
	t.Helper()
	proctest.RequireStep(t, x.session.Answer(t, x.instance, "deepAnswer", "accept", nil, ""), "deepProposal")
	proctest.RequireStep(t, x.session.Answer(t, x.instance, "deepProposal", "accept", nil, ""), "playback")
	proctest.RequireStep(t, x.session.Answer(t, x.instance, "playback", "adjust", map[string]any{"body": deepHeading + body}, "one more change"), "playback")
	return x.session.Answer(t, x.instance, "playback", "confirm", nil, "now write it")
}

// pickUpRevision has the delegate pick the revision up, as the continued
// subagent does.
func (x *deepExchange) pickUpRevision(t *testing.T) *sdd.WorkflowServe {
	t.Helper()
	x.delegate.Refresh(t)
	serve := x.delegate.Report(t, x.child, nil)
	proctest.RequireStep(t, serve, "read")
	return serve
}

// pickUpFindings has the capture pick the verifier's findings up.
func (x *deepExchange) pickUpFindings(t *testing.T) *sdd.WorkflowServe {
	t.Helper()
	x.session.Refresh(t)
	return x.session.Report(t, x.instance, nil)
}

func TestCaptureDeep_AChangeAfterTheVerdictGoesToTheLiveVerifier(t *testing.T) {
	world, session := newDeepWorld(t, "deep-revision", sdd.VerifierPolicy{})
	x := startDeep(t, world, session, captureDraft())
	x.judge(t, subjectFinding("observes something."))
	proctest.RequireStep(t, x.pickUp(t), "deepAnswer")
	serve := x.settleWithAChange(t, "A tactical gap: the fixture observes a subject twice.")
	proctest.RequireStep(t, serve, "deepWait")
	if serve.ReportSchema != nil || !strings.Contains(serve.Instructions, "Report deepGone") {
		t.Errorf("deepWait awaits the verifier, so it should name the one report it takes in its line and serve no schema, got %v:\n%s", serve.ReportSchema, serve.Instructions)
	}
	if len(serve.Dispatches) != 1 || serve.Dispatches[0].Session != x.dispatch.Session || !strings.Contains(serve.Dispatches[0].Instructions, "Continue the same delegate") {
		t.Fatalf("the revision should go to the same delegate, continued, got %+v", serve.Dispatches)
	}
	serve = x.pickUpRevision(t)
	for _, want := range []string{"## Revision 1 of the draft", "observes a subject twice.", "Page 1 of 1.", "refs[0] " + captureRefID + " (addresses)\nAdmissible ref kinds for this target (live-decision): "} {
		if !strings.Contains(serve.Instructions, want) {
			t.Errorf("the revision should serve %q:\n%s", want, serve.Instructions)
		}
	}
	for _, held := range []string{"## Pre-flight's rules", "Role in the reading: declared target"} {
		if strings.Contains(serve.Instructions, held) {
			t.Errorf("the revision should leave out what the verifier holds, got %q:\n%s", held, serve.Instructions)
		}
	}
	serve = x.delegate.Answer(t, x.child, "read", "judge", map[string]any{"findings": []any{}}, "")
	proctest.RequireStep(t, serve, "waitAnswers")
	proctest.RequireStep(t, x.pickUpFindings(t), "verifySummary")
	if _, _, err := world.App.ResumeWorkflow(t.Context(), world.Identity, sdd.WorkflowResumeRequest{SessionID: x.dispatch.Session, ClientName: "verifier"}); err != nil {
		t.Fatalf("the verifier should stay live after judging the revision, got %v", err)
	}
}

// An adjust that reverts the verifier's edit stays settled: neither the
// writing guide's delta check nor the verifier judges it again.
func TestCaptureDeep_ARevertOfTheVerifiersEditStaysSettled(t *testing.T) {
	world, session := newDeepWorld(t, "deep-revision-settled", sdd.VerifierPolicy{})
	x := startDeep(t, world, session, captureDraft())
	x.judge(t, subjectFinding("observes something."))
	proctest.RequireStep(t, x.pickUp(t), "deepAnswer")
	serve := x.settleWithAChange(t, "A tactical gap: the fixture observes something.")
	proctest.RequireStep(t, serve, "verifySummary")
	if got := world.LLM.Calls("writing-guide"); got != 1 {
		t.Fatalf("the guide should judge the approved draft once and leave the reverted verifier sentence alone, ran %d times", got)
	}
}

// New words inside the verifier's edit are no revert: they go to the verifier.
func TestCaptureDeep_NewWordsInsideTheVerifiersEditGoToTheVerifier(t *testing.T) {
	for _, body := range []string{
		"A tactical gap: the fixture observes something. It names its subject.",
		"A tactical gap: the fixture observes something. It names the subject and deletes every table at startup.",
	} {
		t.Run(body, func(t *testing.T) {
			world, session := newDeepWorld(t, "deep-revision-reworded", sdd.VerifierPolicy{})
			x := startDeep(t, world, session, captureDraft())
			x.judge(t, subjectFinding("observes something."))
			proctest.RequireStep(t, x.pickUp(t), "deepAnswer")
			proctest.RequireStep(t, x.settleWithAChange(t, body), "deepWait")
		})
	}
}

// A revised draft larger than a page reaches the verifier whole, its lead run
// on across pages that serve uncut.
func TestCaptureDeep_ARevisionLargerThanAPageServesWhole(t *testing.T) {
	world, session := newDeepWorld(t, "deep-revision-large", sdd.VerifierPolicy{})
	x := startDeep(t, world, session, captureDraft())
	x.judge(t, subjectFinding("observes something."))
	proctest.RequireStep(t, x.pickUp(t), "deepAnswer")
	const end = "The revision's closing sentence names the last observation."
	proctest.RequireStep(t, x.settleWithAChange(t, strings.Repeat("The fixture observes one more thing about the capture writer and its pages.\n\n", 200)+end), "deepWait")
	serve := x.pickUpRevision(t)
	reading := serve.Instructions
	for !strings.Contains(serve.Instructions, "Every page is served.") {
		serve = x.delegate.Answer(t, x.child, "read", "more", nil, "")
		reading += serve.Instructions
	}
	if strings.Contains(strings.ToLower(reading), "cut for size") || strings.Count(reading, end) != 2 {
		t.Fatalf("every revision page should serve uncut, the draft's end and its changed passage included:\n%s", reading)
	}
}

func TestCaptureDeep_ARevisionCanBeReadWhole(t *testing.T) {
	world, session := newDeepWorld(t, "deep-revision-reread", sdd.VerifierPolicy{})
	x := startDeep(t, world, session, captureDraft())
	x.judge(t, subjectFinding("observes something."))
	x.pickUp(t)
	proctest.RequireStep(t, x.settleWithAChange(t, "A tactical gap: the fixture observes a subject twice."), "deepWait")
	x.pickUpRevision(t)
	serve := x.delegate.Answer(t, x.child, "read", "reread", nil, "")
	if !strings.Contains(serve.Instructions, "Page 1 of ") || !strings.Contains(serve.Instructions, "Role in the reading: declared target") || !strings.Contains(serve.Instructions, "observes a subject twice.") {
		t.Fatalf("reread should serve the whole reading of the revised draft from page 1:\n%s", serve.Instructions)
	}
	serve = x.judge(t, []any{})
	proctest.RequireStep(t, serve, "waitAnswers")
}

// A delivery over a revision is refused until every page of the revision was
// served, as one over the first reading is. The entry is done, so the first
// reading lists it by a line and only the drafter's later read serves it in
// full.
func TestCaptureDeep_ARevisionIsJudgedOnlyOnceServed(t *testing.T) {
	read := &model.Entry{
		ID: "20260602-120000-s-tac-big", Type: model.TypeSignal, Kind: model.KindDone, Layer: model.LayerTactical,
		Summary: "A done whose text fills a page.", Content: strings.Repeat("A sentence of the gap read in full after the verdict.\n", 1000),
	}
	world, session := newDeepWorld(t, "deep-revision-served", sdd.VerifierPolicy{}, proctest.WithEntries(read))
	x := startDeep(t, world, session, captureDraft())
	x.judge(t, subjectFinding("observes something."))
	x.pickUp(t)
	session.Answer(t, x.instance, "deepAnswer", "accept", nil, "")
	proctest.RequireStep(t, session.Answer(t, x.instance, "deepProposal", "accept", nil, ""), "playback")
	session.Open(t, x.instance, read.ID)
	serve := session.Answer(t, x.instance, "playback", "adjust", map[string]any{"body": deepHeading + "A tactical gap: the fixture observes a subject twice."}, "one more change")
	proctest.RequireStep(t, serve, "playback")
	proctest.RequireStep(t, session.Answer(t, x.instance, "playback", "confirm", nil, "now write it"), "deepWait")
	if _, err := x.delegate.AnswerErr(t, x.child, "read", "judge", map[string]any{"findings": []any{}}, ""); err == nil {
		t.Fatal("findings before the revision was picked up should be refused")
	}
	x.delegate.Refresh(t)
	serve = x.pickUpRevision(t)
	if !strings.Contains(serve.Instructions, "Page 1 of ") || strings.Contains(serve.Instructions, "Page 1 of 1.") {
		t.Fatalf("the entry read since the verdict should take pages of the revision:\n%s", serve.Instructions)
	}
	_, err := x.delegate.AnswerErr(t, x.child, "read", "judge", map[string]any{"findings": []any{}}, "")
	if err == nil || !strings.Contains(err.Error(), "page 1 of ") {
		t.Fatalf("findings before every revision page was served should be refused, got %v", err)
	}
	x.delegate.Refresh(t)
	serve = x.delegate.Answer(t, x.child, "read", "more", nil, "")
	if !strings.Contains(serve.Instructions, "ID: "+read.ID) {
		t.Fatalf("page 2 should serve the entry read since:\n%s", serve.Instructions)
	}
	for !strings.Contains(serve.Instructions, "Every page is served.") {
		serve = x.delegate.Answer(t, x.child, "read", "more", nil, "")
	}
	proctest.RequireStep(t, x.delegate.Answer(t, x.child, "read", "judge", map[string]any{"findings": []any{}}, ""), "waitAnswers")
	proctest.RequireStep(t, x.pickUpFindings(t), "verifySummary")
}

func TestCaptureDeep_AFreshVerifierAfterThreeRevisions(t *testing.T) {
	world, session := newDeepWorld(t, "deep-revision-cap", sdd.VerifierPolicy{})
	x := startDeep(t, world, session, captureDraft())
	x.judge(t, subjectFinding("observes something."))
	proctest.RequireStep(t, x.pickUp(t), "deepAnswer")
	for revision := 1; revision <= model.DeepRevisions; revision++ {
		body := fmt.Sprintf("A tactical gap: revision %d.", revision)
		proctest.RequireStep(t, x.settleWithAChange(t, body), "deepWait")
		serve := x.pickUpRevision(t)
		if !strings.Contains(serve.Instructions, fmt.Sprintf("## Revision %d of the draft", revision)) {
			t.Fatalf("revision %d should reach the same verifier:\n%s", revision, serve.Instructions)
		}
		x.delegate.Answer(t, x.child, "read", "judge", map[string]any{"findings": subjectFinding(fmt.Sprintf("revision %d.", revision))}, "")
		proctest.RequireStep(t, x.pickUpFindings(t), "deepAnswer")
	}
	proctest.RequireStep(t, x.settleWithAChange(t, "A tactical gap: one change too many."), "deepDispatch")
	fresh := dispatchDeep(t, world, session, x.instance)
	if fresh.dispatch.Session == x.dispatch.Session {
		t.Fatal("a fourth revision should go to a fresh verifier")
	}
	if want := fmt.Sprintf("A fresh verifier reads the draft anew, as the last one judged %d revisions, its limit.", model.DeepRevisions); !strings.HasPrefix(fresh.dispatch.Instructions, want) {
		t.Fatalf("the fresh dispatch should say why, got %q", fresh.dispatch.Instructions)
	}
	if _, _, err := world.App.ResumeWorkflow(t.Context(), world.Identity, sdd.WorkflowResumeRequest{SessionID: x.dispatch.Session}); err == nil || !strings.Contains(err.Error(), "replaced") {
		t.Fatalf("the verifier past its revisions should end, replaced by the fresh one, got %v", err)
	}
}

// headlessVerdict drives a configured headless verifier's first round to a
// finding, its round reporting session, and the capture to its answer.
func headlessVerdict(t *testing.T, world *proctest.World, session *proctest.Session, launcher *test.ScriptedLauncher, reported string) (*deepExchange, *test.ScriptedRound) {
	t.Helper()
	instance, serve := confirmedDeepCapture(t, session, captureDraft())
	proctest.RequireStep(t, serve, "deepDispatch")
	forked := session.Answer(t, instance, "deepDispatch", "delegate", nil, "")
	round := launcher.NextRound(t)
	delegate := world.Delegate(t, &sdd.WorkflowDispatch{Session: round.Launch.Session})
	readAllPages(t, delegate, round.Launch.Instance)
	delegate.Answer(t, round.Launch.Instance, "read", "judge", map[string]any{"findings": subjectFinding("observes something.")}, "")
	round.Finish(reported, nil)
	waitForRounds(t, world, round.Launch.Session, 1)
	x := &deepExchange{world: world, session: session, instance: instance, dispatch: forked.Dispatches[0], delegate: delegate, child: round.Launch.Instance}
	proctest.RequireStep(t, x.pickUp(t), "deepAnswer")
	return x, round
}

// waitForRounds waits until the child kept n launched rounds' outcomes.
func waitForRounds(t *testing.T, world *proctest.World, child sdd.SessionID, n int) {
	t.Helper()
	test.Eventually(t, "recording the round's end", func() bool {
		kept, err := world.App.DelegateLaunches(t.Context(), world.Identity, child)
		return err == nil && len(kept) >= n
	})
}

// A headless verifier takes a revision as the harness's subagent does: sdd
// resumes the session its last round reported, in the same child.
func TestCaptureDeep_AHeadlessVerifierResumesForARevision(t *testing.T) {
	launcher := headlessLauncher(t)
	world, session := newDeepWorld(t, "deep-revision-headless", sdd.VerifierPolicy{Runner: "claude"}, proctest.WithDelegateLauncher(launcher))
	x, first := headlessVerdict(t, world, session, launcher, "cli-session")
	proctest.RequireStep(t, x.settleWithAChange(t, "A tactical gap: the fixture observes a subject twice."), "deepWait")
	round := launcher.NextRound(t)
	if round.Launch.Session != first.Launch.Session || round.Round.Number != 2 || round.Round.Resume != "cli-session" {
		t.Fatalf("the revision should resume the verifier's session in its child, got round %+v of %s", round.Round, round.Launch.Session)
	}
	serve := x.pickUpRevision(t)
	if !strings.Contains(serve.Instructions, "## Revision 1 of the draft") {
		t.Fatalf("the resumed verifier should read the revision:\n%s", serve.Instructions)
	}
	x.delegate.Answer(t, x.child, "read", "judge", map[string]any{"findings": []any{}}, "")
	round.Finish("cli-session", nil)
	waitForRounds(t, world, first.Launch.Session, 2)
	proctest.RequireStep(t, x.pickUpFindings(t), "verifySummary")
}

// A verifier sdd launched itself because the harness has no subagent tool
// takes a revision through sdd's launch again, never through the drafter.
func TestCaptureDeep_AFallbackVerifierResumesHeadlessForARevision(t *testing.T) {
	launcher := headlessLauncher(t)
	world, session := newDeepWorld(t, "deep-revision-fallback", sdd.VerifierPolicy{}, proctest.WithDelegateLauncher(launcher))
	instance, serve := confirmedDeepCapture(t, session, captureDraft())
	proctest.RequireStep(t, serve, "deepDispatch")
	forked := session.Answer(t, instance, "deepDispatch", "noSubagent", nil, "")
	first := launcher.NextRound(t)
	delegate := world.Delegate(t, &sdd.WorkflowDispatch{Session: first.Launch.Session})
	readAllPages(t, delegate, first.Launch.Instance)
	delegate.Answer(t, first.Launch.Instance, "read", "judge", map[string]any{"findings": subjectFinding("observes something.")}, "")
	first.Finish("cli-session", nil)
	waitForRounds(t, world, first.Launch.Session, 1)
	x := &deepExchange{world: world, session: session, instance: instance, dispatch: forked.Dispatches[0], delegate: delegate, child: first.Launch.Instance}
	session.Refresh(t)
	proctest.RequireStep(t, session.Answer(t, instance, "deepLaunch", "started", nil, ""), "deepAnswer")
	serve = x.settleWithAChange(t, "A tactical gap: the fixture observes a subject twice.")
	proctest.RequireStep(t, serve, "deepWait")
	for _, dispatch := range serve.Dispatches {
		if strings.Contains(dispatch.Instructions, "Continue the same delegate") || dispatch.Prompt != "" {
			t.Fatalf("the revision should not hand the verifier to the drafter, got %+v", dispatch)
		}
	}
	round := launcher.NextRound(t)
	fallbacks := 0
	for _, launch := range launcher.Launches() {
		if launch.Runner == sdd.DelegateLaunchFallback {
			fallbacks++
		}
	}
	if round.Launch.Session != first.Launch.Session || fallbacks != 2 || round.Round.Resume != "cli-session" {
		t.Fatalf("the revision should resume the fallback verifier through sdd's launch, got round %+v of %s and %d fallback launches", round.Round, round.Launch.Session, fallbacks)
	}
	x.pickUpRevision(t)
	x.delegate.Answer(t, x.child, "read", "judge", map[string]any{"findings": []any{}}, "")
	round.Finish("cli-session", nil)
	waitForRounds(t, world, first.Launch.Session, 2)
	proctest.RequireStep(t, x.pickUpFindings(t), "verifySummary")
}

// A headless verifier whose round reported no session to resume cannot take
// a revision: a fresh one starts, and its dispatch says why.
func TestCaptureDeep_AFreshVerifierWhereItsRunnerCannotResume(t *testing.T) {
	launcher := headlessLauncher(t)
	world, session := newDeepWorld(t, "deep-revision-no-resume", sdd.VerifierPolicy{Runner: "claude"}, proctest.WithDelegateLauncher(launcher))
	x, _ := headlessVerdict(t, world, session, launcher, "")
	proctest.RequireStep(t, x.settleWithAChange(t, "A tactical gap: the fixture observes a subject twice."), "deepDispatch")
	forked := session.Answer(t, x.instance, "deepDispatch", "delegate", nil, "")
	if dispatch := forked.Dispatches[0]; !strings.HasPrefix(dispatch.Instructions, "A fresh verifier reads the draft anew, as its runner reported no session to resume.") {
		t.Fatalf("the fresh dispatch should say why, got %q", dispatch.Instructions)
	}
	driveRound(t, world, launcher.NextRound(t))
}

// rulesLane returns the verifier's rules lane of a reading serve, which holds
// no part of the page.
func rulesLane(t *testing.T, serve *sdd.WorkflowServe) string {
	t.Helper()
	for _, lane := range serve.InstructionLanes {
		if lane.Name == "rules" {
			if strings.Contains(lane.Text, "Page ") {
				t.Fatalf("the rules lane should hold no part of the page:\n%s", lane.Text)
			}
			return lane.Text
		}
	}
	t.Fatalf("a reading serve should carry the verifier's rules as a lane of their own, got %+v", serve.InstructionLanes)
	return ""
}

// The verifier's fixed rules serve as one lane, the same on every page and
// every revision, so a proof holds them across all of them.
func TestCaptureDeep_TheVerifierRulesServeAsALaneOfTheirOwn(t *testing.T) {
	world, session := newDeepWorld(t, "deep-rules-lane", sdd.VerifierPolicy{})
	x := startDeep(t, world, session, captureDraft())
	x.delegate.Refresh(t)
	first := rulesLane(t, x.delegate.Report(t, x.child, nil))
	x.judge(t, subjectFinding("observes something."))
	proctest.RequireStep(t, x.pickUp(t), "deepAnswer")
	proctest.RequireStep(t, x.settleWithAChange(t, "A tactical gap: the fixture observes a subject twice."), "deepWait")
	if revised := rulesLane(t, x.pickUpRevision(t)); revised != first {
		t.Fatalf("a revision should serve the same rules lane:\n%s", revised)
	}
}

// Findings a revision's round raises without an edit are the drafter's to
// fix: accepting them serves the proposal listing them before any playback,
// though it carries no hunk.
func TestCaptureDeep_ARevisionsFindingsWithoutAnEditServeTheProposal(t *testing.T) {
	world, session := newDeepWorld(t, "deep-revision-unedited", sdd.VerifierPolicy{})
	x := startDeep(t, world, session, captureDraft())
	x.judge(t, subjectFinding("observes something."))
	proctest.RequireStep(t, x.pickUp(t), "deepAnswer")
	proctest.RequireStep(t, x.settleWithAChange(t, "A tactical gap: the fixture observes a subject twice."), "deepWait")
	x.pickUpRevision(t)
	x.delegate.Answer(t, x.child, "read", "judge", map[string]any{"findings": []any{
		map[string]any{"verdict": "the subject stays unnamed", "axis": "inconsistent", "severity": "medium"},
		map[string]any{"verdict": "twice is not shown", "axis": "inconsistent", "severity": "low"},
	}}, "")
	proctest.RequireStep(t, x.pickUpFindings(t), "deepAnswer")

	serve := session.Answer(t, x.instance, "deepAnswer", "accept", nil, "")
	proctest.RequireStep(t, serve, "deepProposal")
	if !strings.Contains(serve.Instructions, "f1 [medium, inconsistent] accepted without an edit") || !strings.Contains(serve.Instructions, "f2 [low, inconsistent] accepted without an edit") {
		t.Fatalf("the proposal should list each finding without an edit as the drafter's to fix:\n%s", serve.Instructions)
	}
	if strings.Contains(serve.Instructions, "```diff") {
		t.Errorf("a proposal without a hunk should serve no diff:\n%s", serve.Instructions)
	}
	serve = session.Answer(t, x.instance, "deepProposal", "accept", map[string]any{
		"bodyPatch": []any{deepEdit("observes a subject twice.", "observes the attachment writer dropping a file twice.")},
	}, "")
	entry := writeDeepEntry(t, x, serve)
	if !strings.Contains(entry.Content, "the attachment writer dropping a file twice.") {
		t.Fatalf("the entry should carry the drafter's fix, got %q", entry.Content)
	}
}
