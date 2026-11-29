// Core capture flow through the real application: assemble, writing guide,
// playback, pre-flight write gate, summary verification. Ported from
// internal/engine's capture behavior tests — fake counters became scripted-LLM
// call counts and real entries on disk.
package proctest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/basefacts"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
)

const (
	captureRefID = "20260601-120000-d-tac-ref"
	// captureRef2ID resolves in the fixture graph but is never logged as read —
	// the refsInspected gate tests draft against it.
	captureRef2ID = "20260601-130000-s-tac-raw"
	// captureTitle is the title heading captureDraft's body opens with.
	captureTitle = "Fixture observation gap"
)

func captureFixtureEntries() []*model.Entry {
	return []*model.Entry{
		{
			ID: captureRefID, Type: model.TypeDecision, Kind: model.KindDirective, Layer: model.LayerTactical, Intent: model.IntentPending,
			Summary: "A directive the fixture capture refs.", Content: "A directive the fixture capture refs.",
			Topics: proctest.MustTopics("cli/ux"),
		},
		{
			ID: captureRef2ID, Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical,
			Summary: "A signal no fixture session has read in full.", Content: "A signal no fixture session has read in full.",
		},
	}
}

// newCaptureWorld opens a session over the capture fixtures that has read the
// primary ref in full, so drafts against captureRefID pass refsInspected.
func newCaptureWorld(t *testing.T, connID string, options ...proctest.Option) (*proctest.World, *proctest.Session) {
	t.Helper()
	world := proctest.NewWorld(t, append(options, proctest.WithEntries(captureFixtureEntries()...))...)
	session := world.Open(t, connID)
	session.LogRead(t, "show", []string{captureRefID}, nil)
	return world, session
}

// clientActor records an actor naming the MCP client connID, which an
// autonomous capture from it needs (clientActorKnown).
func clientActor(connID string) proctest.Option {
	return proctest.WithEntries(&model.Entry{
		ID: "20260101-080000-s-prc-cli", Type: model.TypeSignal, Kind: model.KindActor, Layer: model.LayerProcess,
		Canonical: "Agent", Aliases: []string{connID}, Content: "The agent behind the fixture's MCP client.",
	})
}

// captureDraft is the one-shot batched report covering every assemble field.
// secondCaptureDraft is captureDraft under a title of its own, for a second
// capture into a graph the first one wrote to.
func secondCaptureDraft() map[string]any {
	draft := captureDraft()
	draft["body"] = "# Second fixture observation gap\n\nA tactical gap: the fixture observes something."
	return draft
}

func captureDraft() map[string]any {
	return map[string]any{
		"body":        "# " + captureTitle + "\n\nA tactical gap: the fixture observes something.",
		"entryKind":   "gap",
		"layer":       "tactical",
		"refs":        []any{map[string]any{"id": captureRefID, "kind": "addresses", "desc": "realizes it"}},
		"topics":      []any{"cli/ux"},
		"confidence":  "medium",
		"widenReport": "searched from three angles, inspected d-tac-ref",
	}
}

func hasDiagnostic(serve *sdd.WorkflowServe, substr string) bool {
	for _, d := range serve.Diagnostics {
		if strings.Contains(d, substr) {
			return true
		}
	}
	return false
}

func TestCapture_OneShotHappyPath(t *testing.T) {
	world, session := newCaptureWorld(t, "core-happy")

	serve := session.Start(t, "capture", nil)
	proctest.RequireStep(t, serve, "assemble")
	if !strings.Contains(serve.Instructions, "cli/ux") {
		t.Errorf("assemble unit should carry the injected topics view, got %q", serve.Instructions)
	}
	if len(serve.Missing) == 0 {
		t.Error("fresh assemble should name missing required fields")
	}
	instance := serve.Instance

	// One-shot batched report cascades straight through assemble to the
	// playback chooser.
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	if serve.PendingChooser == nil || serve.PendingChooser.Kind != "user" {
		t.Fatalf("playback must serve a user chooser, got %+v", serve.PendingChooser)
	}
	if !strings.Contains(serve.Instructions, "A tactical gap") {
		t.Errorf("playback unit should render the body, got %q", serve.Instructions)
	}

	// User confirms → write gate → real newEntry (clean pre-flight) →
	// verifySummary agent chooser.
	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "verifySummary")
	if got := world.LLM.Calls("preflight"); got != 1 {
		t.Fatalf("pre-flight ran %d times, want 1", got)
	}
	if serve.PendingChooser == nil || serve.PendingChooser.Kind != "agent" {
		t.Fatalf("verifySummary must serve an agent chooser, got %+v", serve.PendingChooser)
	}
	if !strings.Contains(serve.Instructions, "A generated summary.") {
		t.Errorf("verifySummary unit should render the stored summary, got %q", serve.Instructions)
	}

	serve = session.Answer(t, instance, "verifySummary", "faithful",
		map[string]any{"fidelityNote": "matches the body"}, "")
	proctest.RequireStatus(t, serve, "completed")
	entryID, _ := serve.Produced["entryId"].(string)
	if entryID == "" {
		t.Fatalf("capture produced no entryId: %+v", serve.Produced)
	}
	entry := proctest.LoadEntry(t, world.GraphDir, entryID)
	if !strings.Contains(entry.Content, "the fixture observes something") {
		t.Fatalf("persisted entry body = %q", entry.Content)
	}
}

// TestCapture_BodyAssertingMissingAttachmentBlockedAtGate pins the write-gate
// consistency check (20260707-175502-s-prc-lgu): a body linking an attachment
// the entry does not carry is blocked with a named finding, never written.
func TestCapture_BodyAssertingMissingAttachmentBlockedAtGate(t *testing.T) {
	_, session := newCaptureWorld(t, "core-attach-claim")

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	draft := captureDraft()
	draft["body"] = "# Proctest fixture entry\n\nA tactical gap: the fixture observes something. Full record: [review]({{attachments}}/review.md)."
	serve = session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "playback")

	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "preflightRoute")
	if !strings.Contains(serve.Instructions, "broken attachment link") || !strings.Contains(serve.Instructions, "review.md") {
		t.Errorf("blocked write should serve the broken-link finding naming the file, got %q", serve.Instructions)
	}
}

// TestCapture_AttachmentLinkResolvesOnDisk: the happy half — a staged
// attachment listed in the report materializes, and the body's
// {{attachments}} placeholder resolves at write instead of landing literally.
func TestCapture_AttachmentLinkResolvesOnDisk(t *testing.T) {
	world, session := newCaptureWorld(t, "core-attach-link")

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	handle := session.Stage(t, "review.md", []byte("the full record"))
	draft := captureDraft()
	draft["body"] = "# Proctest fixture entry\n\nA tactical gap: the fixture observes something. Full record: [review]({{attachments}}/review.md)."
	draft["attachments"] = []any{handle}
	serve = session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "playback")
	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "verifySummary")
	serve = session.Answer(t, instance, "verifySummary", "faithful",
		map[string]any{"fidelityNote": "matches the body"}, "")
	proctest.RequireStatus(t, serve, "completed")

	entryID, _ := serve.Produced["entryId"].(string)
	entry := proctest.LoadEntry(t, world.GraphDir, entryID)
	if strings.Contains(entry.Content, "{{attachments}}") {
		t.Errorf("placeholder must resolve at write, body = %q", entry.Content)
	}
	if want := "./" + entryID[6:] + "/review.md"; !strings.Contains(entry.Content, want) {
		t.Errorf("body should carry the resolved link %s, got %q", want, entry.Content)
	}
	attachDir, err := model.AttachDirRelPath(entryID)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(world.GraphDir, attachDir, "review.md"))
	if err != nil || string(content) != "the full record" {
		t.Fatalf("materialized attachment = %q, %v", content, err)
	}
}

// TestCapture_KindCorrectableAtPlayback pins the widened correctable set
// (20260826-003953-d-tac-ktg): entry kind and layer are adjustable at playback
// without abandoning the draft, with the kind change re-entering assemble's
// ordinary gate.
func TestCapture_KindCorrectableAtPlayback(t *testing.T) {
	world, session := newCaptureWorld(t, "core-kind-adjust")

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")

	// The user spots the wrong kind and layer at playback; both land through
	// adjust and the draft re-validates at assemble, cascading back.
	serve = session.Answer(t, instance, "playback", "adjust",
		map[string]any{"entryKind": "insight", "layer": "process"}, "this is an insight, process layer")
	proctest.RequireStep(t, serve, "playback")

	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "verifySummary")
	serve = session.Answer(t, instance, "verifySummary", "faithful",
		map[string]any{"fidelityNote": "matches the body"}, "")
	proctest.RequireStatus(t, serve, "completed")

	entryID, _ := serve.Produced["entryId"].(string)
	entry := proctest.LoadEntry(t, world.GraphDir, entryID)
	if entry.Kind != model.KindInsight || entry.Layer != model.LayerProcess {
		t.Fatalf("persisted kind/layer = %s/%s, want insight/process", entry.Kind, entry.Layer)
	}
}

// TestCapture_SupersededKindStateRefusedAtGate pins ktg's guard: state
// licensed only by the superseded kind (intent, collected while the draft was
// a directive) is refused at the gate after the kind change, and clears by a
// null report rather than an abandon.
func TestCapture_SupersededKindStateRefusedAtGate(t *testing.T) {
	_, session := newCaptureWorld(t, "core-kind-guard")

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	draft := captureDraft()
	draft["entryKind"] = "directive"
	draft["intent"] = "guiding"
	draft["reasonWords"] = "the fixture needs it"
	draft["intentWords"] = "it keeps applying"
	serve = session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "playback")

	// Kind changes to gap while intent — licensed only by the directive kind —
	// stays behind: the assemble gate must hold, naming the stale field.
	serve = session.Answer(t, instance, "playback", "adjust",
		map[string]any{"entryKind": "gap"}, "this is a gap, not a directive")
	proctest.RequireStep(t, serve, "assemble")
	if !hasDiagnostic(serve, "intent") {
		t.Fatalf("gate should name the stale intent field, got %v", serve.Diagnostics)
	}

	// Clearing the stale field by null unblocks the draft.
	serve = session.Report(t, instance, map[string]any{"intent": nil})
	proctest.RequireStep(t, serve, "playback")
}

// TestCapture_AttachmentsCorrectableAtPlayback: a staged file forgotten in the
// report is repairable at playback instead of forcing a redraft
// (20260707-175502-s-prc-lgu's second hole).
func TestCapture_AttachmentsCorrectableAtPlayback(t *testing.T) {
	world, session := newCaptureWorld(t, "core-attach-adjust")

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	handle := session.Stage(t, "record.md", []byte("the record"))
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")

	serve = session.Answer(t, instance, "playback", "adjust",
		map[string]any{"attachments": []any{handle}}, "attach the record")
	proctest.RequireStep(t, serve, "playback")
	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "verifySummary")
	serve = session.Answer(t, instance, "verifySummary", "faithful",
		map[string]any{"fidelityNote": "matches the body"}, "")
	proctest.RequireStatus(t, serve, "completed")

	entryID, _ := serve.Produced["entryId"].(string)
	attachDir, err := model.AttachDirRelPath(entryID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(world.GraphDir, attachDir, "record.md")); err != nil {
		t.Fatalf("attachment adjusted at playback should materialize: %v", err)
	}
}

// TestCapture_BodyPatchAtPlayback pins the patch report on the shipped
// procedure (20260826-120330-d-tac-8f8): a small edit reports as search-replace
// pairs at playback adjust instead of re-transmitting the body whole, and a
// failing pair refuses the answer naming itself.
func TestCapture_BodyPatchAtPlayback(t *testing.T) {
	world, session := newCaptureWorld(t, "core-body-patch")

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")

	_, err := session.AnswerErr(t, instance, "playback", "adjust", map[string]any{
		"bodyPatch": []any{map[string]any{"old": "not in the body", "new": "x"}},
	}, "fix the wording")
	if err == nil || !strings.Contains(err.Error(), "pair 1") {
		t.Fatalf("failing pair must refuse the answer naming itself, got %v", err)
	}

	serve = session.Answer(t, instance, "playback", "adjust", map[string]any{
		"bodyPatch": []any{map[string]any{"old": "observes something", "new": "observes a repetition"}},
	}, "fix the wording")
	proctest.RequireStep(t, serve, "playback")
	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "verifySummary")
	serve = session.Answer(t, instance, "verifySummary", "faithful",
		map[string]any{"fidelityNote": "matches the body"}, "")
	proctest.RequireStatus(t, serve, "completed")

	entryID, _ := serve.Produced["entryId"].(string)
	entry := proctest.LoadEntry(t, world.GraphDir, entryID)
	if !strings.Contains(entry.Content, "observes a repetition") {
		t.Fatalf("patched body should persist, got %q", entry.Content)
	}
}

// TestCapture_TopLevelFieldWithChooserAnswerRefused mirrors the observed gap
// (20260811-233331-s-tac-bjn): a declared state field reported at playback
// beside the adjust answer is refused by name, never silently dropped.
func TestCapture_TopLevelFieldWithChooserAnswerRefused(t *testing.T) {
	_, session := newCaptureWorld(t, "core-envelope")

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")

	_, err := session.ReportErr(t, instance, map[string]any{
		"chooser":     "playback",
		"choice":      "adjust",
		"fields":      map[string]any{"body": "# Proctest fixture entry\n\nAn adjusted body."},
		"userWords":   "fix the body and the involvement",
		"involvement": []any{map[string]any{"target": captureRefID}},
	})
	if err == nil || !strings.Contains(err.Error(), `"involvement"`) {
		t.Fatalf("top-level field beside a chooser answer must be refused by name, got %v", err)
	}
}

func TestCapture_SelectedKindPointsAtItsAuthoringFact(t *testing.T) {
	_, session := newCaptureWorld(t, "core-kind")

	serve := session.Start(t, "capture", map[string]any{"kind": "directive"})
	if !strings.Contains(serve.Instructions, "Selected-kind authoring fact") ||
		!strings.Contains(serve.Instructions, basefacts.DirectiveFactID) {
		t.Fatalf("preselected kind guidance = %q", serve.Instructions)
	}
}

// In a guided capture the writing guide runs once, on the content the user
// approved: playback comes first, the review
// after the confirm, and proceeding keeps the approval and writes.
func TestCapture_WritingGuideFindingsServeReviewThenProceed(t *testing.T) {
	world, session := newCaptureWorld(t, "core-guide-review")
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "the body leans on 'the earlier approach' without naming or pointing at it, so a reader outside the dialogue cannot act",
		Axis:      "stranding", Quote: "the earlier approach", Repair: "write-in", Severity: "substantive",
	}}

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	if got := world.LLM.Calls("writing-guide"); got != 0 {
		t.Fatalf("playback rounds run without the writing guide, it ran %d times", got)
	}

	serve = session.Answer(t, instance, "playback", "confirm", nil, "looks right")
	proctest.RequireStep(t, serve, "guideReview")
	if serve.PendingChooser == nil || serve.PendingChooser.Kind != "agent" {
		t.Fatalf("guideReview must serve an agent chooser, got %+v", serve.PendingChooser)
	}
	for _, want := range []string{"stranding", "the earlier approach", "write-in", "substantive", "drafting input", "judged the content the user approved",
		"(repair: write-in) This finding names what is missing, not its content. Write in only what the user said; otherwise dismiss it.",
		"A revision adds nothing the user did not say and keeps every line the user gave."} {
		if !strings.Contains(serve.Instructions, want) {
			t.Errorf("guideReview unit missing %q:\n%s", want, serve.Instructions)
		}
	}
	if got := world.LLM.Calls("writing-guide"); got != 1 {
		t.Fatalf("the writing guide should run once after the confirm, ran %d times", got)
	}

	serve = session.Answer(t, instance, "guideReview", "proceed", nil, "")
	proctest.RequireStep(t, serve, "verifySummary")
	if got := world.LLM.Calls("writing-guide"); got != 1 {
		t.Fatalf("proceeding keeps the approval and writes without another guide run, ran %d times", got)
	}
}

// A guide quote locates its passage and need not match it
// (20261005-170145-d-tac-gch); the serve tells the drafting agent so, and
// renders a quote with characters the draft does not have as it came.
func TestCapture_WritingGuideQuoteLocatesThePassage(t *testing.T) {
	world, session := newCaptureWorld(t, "core-guide-quote")
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "the passage names a button label without saying where it appears",
		Axis:      "stranding", Quote: `von "Code einlösen"`, Repair: "write-in", Severity: "minor",
	}}

	serve := session.Start(t, "capture", nil)
	serve = session.Report(t, serve.Instance, captureDraft())
	serve = session.Answer(t, serve.Instance, "playback", "confirm", nil, "yes")
	proctest.RequireStep(t, serve, "guideReview")
	for _, want := range []string{`von "Code einlösen"`, "locate the passage from it instead of matching it"} {
		if !strings.Contains(serve.Instructions, want) {
			t.Errorf("guideReview unit missing %q:\n%s", want, serve.Instructions)
		}
	}
}

// A revision folding the guide's findings in goes back to the user for one
// more confirm, and the guide does not run again on it.
func TestCapture_WritingGuideRunsOncePerCapture(t *testing.T) {
	world, session := newCaptureWorld(t, "core-guide-once")
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "removing the second sentence loses nothing", Axis: "dilution",
		Quote: "the fixture observes something", Repair: "cut", Severity: "minor",
	}}

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	serve = session.Answer(t, instance, "playback", "adjust", map[string]any{"topics": []any{"cli/ux", "agent/ux"}}, "tweak topics")
	proctest.RequireStep(t, serve, "playback")
	if got := world.LLM.Calls("writing-guide"); got != 0 {
		t.Fatalf("an adjust before the approval runs no guide, it ran %d times", got)
	}
	serve = session.Answer(t, instance, "playback", "confirm", nil, "yes")
	proctest.RequireStep(t, serve, "guideReview")
	if strings.Contains(serve.Instructions, "names what is missing") {
		t.Errorf("only a write-in finding should carry the write-in rule, got:\n%s", serve.Instructions)
	}

	serve = session.Answer(t, instance, "guideReview", "revise",
		map[string]any{"body": "# Proctest fixture entry\n\nA tactical gap: the fixture observes one thing."}, "")
	proctest.RequireStep(t, serve, "playback")
	if !strings.Contains(serve.Instructions, "observes one thing") {
		t.Errorf("the user should see the revised body for one more confirm, got %q", serve.Instructions)
	}
	serve = session.Answer(t, instance, "playback", "confirm", nil, "fine")
	proctest.RequireStep(t, serve, "verifySummary")
	if got := world.LLM.Calls("writing-guide"); got != 1 {
		t.Fatalf("the writing guide runs once per capture, ran %d times", got)
	}
}

// The playback after a guide revision lists each sentence of the draft the
// revision removed, so the user sees what the entry no longer says.
func TestCapture_GuideRevisionPlaybackListsRemovedSentences(t *testing.T) {
	world, session := newCaptureWorld(t, "core-guide-removed")
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "the second sentence repeats the first", Axis: "stranding",
		Quote: "It blocks the release.", Repair: "cut", Severity: "substantive",
	}}
	draft := captureDraft()
	draft["body"] = "# Tactical gap fixture observes nec57\n\nA tactical gap: the fixture observes something. It blocks the release."
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, draft)
	session.Answer(t, instance, "playback", "confirm", nil, "yes")
	serve = session.Answer(t, instance, "guideReview", "revise", map[string]any{"body": "# " + captureTitle + "\n\nA tactical gap: the fixture observes something."}, "")
	proctest.RequireStep(t, serve, "playback")
	for _, want := range []string{"Changed by the checks", "Removed:", `- "It blocks the release."`} {
		if !strings.Contains(serve.Instructions, want) {
			t.Errorf("playback should list the sentence the revision removed, missing %q:\n%s", want, serve.Instructions)
		}
	}
	if strings.Contains(serve.Instructions, `- "A tactical gap: the fixture observes something."`) {
		t.Errorf("a sentence the revision kept is not listed as removed:\n%s", serve.Instructions)
	}
	serve = session.Answer(t, instance, "playback", "confirm", nil, "fine")
	proctest.RequireStep(t, serve, "verifySummary")
}

// The playback after a guide revision lists each sentence the revision added,
// so the user sees what they never said.
func TestCapture_GuideRevisionPlaybackListsAddedSentences(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantAdded []string
	}{
		{
			name:      "a written-in sentence is listed",
			body:      "# " + captureTitle + "\n\nA tactical gap: the fixture observes something.\n\nThe earlier approach failed under load.",
			wantAdded: []string{`- "The earlier approach failed under load."`},
		},
		{
			name: "a revision adding nothing shows no list",
			body: "# " + captureTitle + "\n\nA tactical gap: the fixture observes.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			world, session := newCaptureWorld(t, "core-guide-added")
			world.LLM.GuideFindings = []proctest.GuideFinding{{
				Reasoning: "the body names no reason the gap matters", Axis: "stranding",
				Quote: "the fixture observes something", Repair: "write-in", Severity: "substantive",
			}}

			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			session.Report(t, instance, captureDraft())
			session.Answer(t, instance, "playback", "confirm", nil, "yes")
			serve = session.Answer(t, instance, "guideReview", "revise", map[string]any{"body": tt.body}, "")
			proctest.RequireStep(t, serve, "playback")

			const header = "Added, not the user's words:"
			if len(tt.wantAdded) == 0 {
				if strings.Contains(serve.Instructions, header) {
					t.Fatalf("a revision adding no sentence should list none, got:\n%s", serve.Instructions)
				}
				return
			}
			for _, want := range append([]string{header}, tt.wantAdded...) {
				if !strings.Contains(serve.Instructions, want) {
					t.Errorf("playback should list the revision's added sentence, missing %q:\n%s", want, serve.Instructions)
				}
			}
			if strings.Contains(serve.Instructions, `- "A tactical gap: the fixture observes something."`) {
				t.Errorf("a sentence the draft held before the revision is not listed as added:\n%s", serve.Instructions)
			}

			serve = session.Answer(t, instance, "playback", "confirm", nil, "fine")
			proctest.RequireStep(t, serve, "verifySummary")
		})
	}
}

// Only the user's last adjust after the guide's pass gets a delta check, of
// the lines it changed.
func TestCapture_LastAdjustGetsADeltaCheck(t *testing.T) {
	world, session := newCaptureWorld(t, "core-guide-delta")
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "removing the second sentence loses nothing", Axis: "dilution",
		Quote: "the fixture observes something", Repair: "cut", Severity: "minor",
	}}

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	session.Answer(t, instance, "playback", "confirm", nil, "yes")
	world.LLM.GuideFindings = nil
	serve = session.Answer(t, instance, "guideReview", "revise", map[string]any{"body": "# " + captureTitle + "\n\nA tactical gap: the fixture observes one thing."}, "")
	proctest.RequireStep(t, serve, "playback")

	serve = session.Answer(t, instance, "playback", "adjust",
		map[string]any{"body": "# Tactical gap fixture observes na118\n\nA tactical gap: the fixture observes one thing.\n\nIt shows on every run."}, "add the frequency")
	proctest.RequireStep(t, serve, "playback")
	serve = session.Answer(t, instance, "playback", "confirm", nil, "now it is right")
	proctest.RequireStep(t, serve, "verifySummary")

	prompts := world.LLM.Prompts("writing-guide")
	if len(prompts) != 2 {
		t.Fatalf("the last adjust should get one delta check after the guide's pass, got %d guide calls", len(prompts))
	}
	delta := prompts[1].UserPrompt
	if !strings.Contains(delta, "Changed since the last check") || !strings.Contains(delta, "It shows on every run.") {
		t.Fatalf("the delta check should name the changed lines:\n%s", delta)
	}
	if strings.Contains(delta[strings.Index(delta, "Changed since the last check"):], "observes one thing") {
		t.Fatalf("the delta check should leave out the lines the guide's judgment already covers:\n%s", delta)
	}
}

func TestCapture_WritingGuideRecheckRunsFreshOnReworkedDraft(t *testing.T) {
	world, session := newCaptureWorld(t, "core-guide-recheck")
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "two commitments fused", Axis: "conflation",
		Quote: "the fixture observes something", Repair: "split", Severity: "substantive",
	}}

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	serve = session.Answer(t, instance, "playback", "confirm", nil, "yes")
	proctest.RequireStep(t, serve, "guideReview")

	// Recheck discards the recorded run: the reworked draft goes back to the
	// user, and the guide judges it fresh after the next confirm.
	world.LLM.GuideFindings = nil
	serve = session.Answer(t, instance, "guideReview", "recheck",
		map[string]any{"body": "# Proctest fixture entry\n\nA tactical gap: a completely reworked observation."}, "")
	proctest.RequireStep(t, serve, "playback")
	serve = session.Answer(t, instance, "playback", "confirm", nil, "yes")
	proctest.RequireStep(t, serve, "verifySummary")
	if got := world.LLM.Calls("writing-guide"); got != 2 {
		t.Fatalf("writing guide ran %d times, want 2 (fresh run after recheck)", got)
	}
}

// In an autonomous capture the writing guide and the verifier run before
// playback, since no dialogue edits follow.
func TestCapture_AutonomousRunsGuideAndVerifierBeforePlayback(t *testing.T) {
	world, session := newCaptureWorld(t, "core-autonomous-checks", proctest.WithAutonomousDialogue(), clientActor("core-autonomous-checks"), proctest.WithGroundingEnforced(),
		proctest.WithVerifier(sdd.VerifierPolicy{Mode: "prose"}, 200000, 4096))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Gather(t, instance)
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	if world.LLM.Calls("writing-guide") != 1 || world.LLM.Calls("preflight") != 1 {
		t.Fatalf("both checks should run before playback, guide %d and pre-flight %d times", world.LLM.Calls("writing-guide"), world.LLM.Calls("preflight"))
	}
	serve = session.Decide(t, instance, "playback", "confirm", nil, "the draft holds")
	proctest.RequireStep(t, serve, "verifySummary")
	if world.LLM.Calls("writing-guide") != 1 || world.LLM.Calls("preflight") != 1 {
		t.Fatalf("the confirm writes on the checks already run, guide %d and pre-flight %d times", world.LLM.Calls("writing-guide"), world.LLM.Calls("preflight"))
	}
}

// Without the verifier, an autonomous capture runs the guide before playback
// and pre-flight after the confirm, as before.
func TestCapture_AutonomousWithoutVerifierKeepsPreflightAfterConfirm(t *testing.T) {
	world, session := newCaptureWorld(t, "core-autonomous-off", proctest.WithAutonomousDialogue(), clientActor("core-autonomous-off"))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	if world.LLM.Calls("writing-guide") != 1 || world.LLM.Calls("preflight") != 0 {
		t.Fatalf("the guide runs before playback, pre-flight after it; guide %d and pre-flight %d times", world.LLM.Calls("writing-guide"), world.LLM.Calls("preflight"))
	}
	serve = session.Decide(t, instance, "playback", "confirm", nil, "the draft holds")
	proctest.RequireStep(t, serve, "verifySummary")
	if world.LLM.Calls("preflight") != 1 {
		t.Fatalf("pre-flight runs after the confirm, ran %d times", world.LLM.Calls("preflight"))
	}
}

func TestCapture_PlaybackNamesTargetPrecedenceFromTypedAndServedState(t *testing.T) {
	_, session := newCaptureWorld(t, "core-target-unbound")
	serve := session.Start(t, "capture", nil)
	serve = session.Report(t, serve.Instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	for _, want := range []string{
		"explicit typed `captureBranch` wins",
		"current session binding wins",
		"served session framing declares it",
		"configured default branch",
		"Do not invent a branch from cwd",
	} {
		if !strings.Contains(serve.Instructions, want) {
			t.Fatalf("unbound playback missing target-precedence wording %q:\n%s", want, serve.Instructions)
		}
	}

	// An explicit captureBranch routes reads and the eventual write to that
	// branch's graph, so the branch must exist and hold the fixture entries.
	branchDir := t.TempDir()
	for _, e := range captureFixtureEntries() {
		proctest.WriteEntry(t, branchDir, e)
	}
	world := proctest.NewWorld(t,
		proctest.WithEntries(captureFixtureEntries()...),
		proctest.WithBranchDir("feature/work", branchDir))
	explicit := world.Open(t, "core-target-explicit")
	explicit.LogRead(t, "show", []string{captureRefID}, nil)
	serve = explicit.Start(t, "capture", map[string]any{"captureBranch": "feature/work"})
	serve = explicit.Report(t, serve.Instance, captureDraft())
	if !strings.Contains(serve.Instructions, "- target branch: feature/work (explicit `captureBranch`)") {
		t.Fatalf("explicit playback did not render typed captureBranch:\n%s", serve.Instructions)
	}
}

// The non-replay half of the engine's fact-index test: set the index at
// assemble, playback renders it nested, a playback adjust clears it and the
// re-served playback drops it. (Replay durability stays in internal/engine.)
func TestCapture_FactIndexSetThenCleared(t *testing.T) {
	_, session := newCaptureWorld(t, "core-fact-index")

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	draft := captureDraft()
	draft["entryKind"] = "fact"
	draft["body"] = "# Proctest fixture entry\n\nGraph views compose from layout expressions; this fact records how."
	draft["index"] = map[string]any{"title": "How to compose graph views", "topic": "cli/ux"}
	serve = session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "playback")
	const playback = `- index: {"title":"How to compose graph views","topic":"cli/ux"}`
	if !strings.Contains(serve.Instructions, playback) {
		t.Fatalf("playback missing fact index in the draft block:\n%s", serve.Instructions)
	}

	serve = session.Answer(t, instance, "playback", "adjust", map[string]any{"index": nil}, "remove the index")
	proctest.RequireStep(t, serve, "playback")
	if !strings.Contains(serve.Instructions, "- index: (cleared)") {
		t.Fatalf("playback delta should mark the cleared fact index:\n%s", serve.Instructions)
	}
}

func TestCapture_StallNamesExactlyWhatIsMissing(t *testing.T) {
	_, session := newCaptureWorld(t, "core-stall")
	serve := session.Start(t, "capture", nil)

	// Partial report: no widenReport, no confidence — both required collects,
	// so the step stays and names exactly what's missing.
	draft := captureDraft()
	delete(draft, "widenReport")
	delete(draft, "confidence")
	serve = session.Report(t, serve.Instance, draft)
	proctest.RequireStep(t, serve, "assemble")
	if got := strings.Join(serve.Missing, ","); got != "confidence,widenReport" {
		t.Fatalf("missing = %q, want confidence,widenReport", got)
	}
	if !strings.Contains(serve.Instructions, "missing: confidence, widenReport") {
		t.Errorf("stall instructions should name missing fields, got %q", serve.Instructions)
	}
}

// TestCapture_GateDelegatesKindRulesToBoundary confirms the assemble gate
// carries no per-kind required-field list of its own: a topic-less ordinary
// draft passes (topics are not a contract-backed requirement), while a done
// draft with no closes and no refs holds on the construction boundary's
// closes-or-refs rule for the done kind.
func TestCapture_GateDelegatesKindRulesToBoundary(t *testing.T) {
	_, session := newCaptureWorld(t, "core-gate-topicless")
	serve := session.Start(t, "capture", nil)
	draft := captureDraft()
	delete(draft, "topics")
	serve = session.Report(t, serve.Instance, draft)
	if serve.Step == "assemble" {
		t.Fatalf("a topic-less ordinary draft must pass assemble, diagnostics=%v", serve.Diagnostics)
	}

	_, session2 := newCaptureWorld(t, "core-gate-done")
	serve2 := session2.Start(t, "capture", nil)
	done := captureDraft()
	done["entryKind"] = "done"
	delete(done, "refs")
	serve2 = session2.Report(t, serve2.Instance, done)
	proctest.RequireStep(t, serve2, "assemble")
	if !hasDiagnostic(serve2, "does not satisfy its kind's structural rules") {
		t.Fatalf("diagnostics = %v, want the draftValidates message (done anchor rule)", serve2.Diagnostics)
	}
}

func TestCapture_HighFindingsRouteToOverride(t *testing.T) {
	world, session := newCaptureWorld(t, "core-override")
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{
		Severity: "high", Category: "test-block", Observation: "blocked until override",
	}}

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "preflightRoute")
	if !strings.Contains(serve.Instructions, "Pre-flight findings") {
		t.Errorf("preflightRoute should render the findings, got %q", serve.Instructions)
	}
	if got := world.LLM.Calls("preflight"); got != 1 {
		t.Fatalf("pre-flight ran %d times before override, want 1", got)
	}

	// The agent holds the finding for the user; their confirm at the
	// playback records the override, which skips pre-flight and writes.
	serve = session.Answer(t, instance, "preflightRoute", "hold", nil, "")
	proctest.RequireStep(t, serve, "playback")
	serve = session.Answer(t, instance, "playback", "confirm", nil, "skip it, the finding is wrong")
	proctest.RequireStep(t, serve, "verifySummary")
	if got := world.LLM.Calls("preflight"); got != 1 {
		t.Fatalf("pre-flight ran %d times after override, want still 1 (override skips it)", got)
	}

	serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
	proctest.RequireStatus(t, serve, "completed")
	entryID, _ := serve.Produced["entryId"].(string)
	if entryID == "" {
		t.Fatalf("overridden capture produced no entryId: %+v", serve.Produced)
	}
	proctest.LoadEntry(t, world.GraphDir, entryID)
}

func TestCapture_EditAfterConfirmReopensPlayback(t *testing.T) {
	world, session := newCaptureWorld(t, "core-stale-confirm")
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{
		Severity: "high", Category: "test-block", Observation: "blocked until override",
	}}

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "preflightRoute")

	// Blocked at preflightRoute. The agent edits the body — the confirmed
	// state is now stale.
	session.Report(t, instance, map[string]any{"body": "# Proctest fixture entry\n\nEdited after confirmation is a stale draft."})

	// A hold would go on toward the write — but the confirmation no longer
	// covers the state, so playback reopens instead of writing.
	serve = session.Answer(t, instance, "preflightRoute", "hold", nil, "")
	proctest.RequireStep(t, serve, "playback")
	if got := world.LLM.Calls("preflight"); got != 1 {
		t.Fatalf("the write gate must not re-run on a stale confirmation, pre-flight ran %d times", got)
	}
	if id, ok := serve.Produced["entryId"]; ok {
		t.Fatalf("no entry may be written on a stale confirmation, produced %v", id)
	}

	// Changed input invalidates the earlier finding and its hold.
	serve = session.Answer(t, instance, "playback", "confirm", nil, "yes, with the edit")
	proctest.RequireStep(t, serve, "preflightRoute")
	if got := world.LLM.Calls("preflight"); got != 2 {
		t.Fatalf("edited input needs a new preflight, got %d calls", got)
	}
	proctest.RequireStep(t, session.Answer(t, instance, "preflightRoute", "hold", nil, ""), "playback")
	serve = session.Answer(t, instance, "playback", "confirm", nil, "override this finding for the edited input")
	proctest.RequireStep(t, serve, "verifySummary")
	serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
	proctest.RequireStatus(t, serve, "completed")
	entryID, _ := serve.Produced["entryId"].(string)
	if entryID == "" {
		t.Fatalf("re-confirmed capture produced no entryId: %+v", serve.Produced)
	}
	entry := proctest.LoadEntry(t, world.GraphDir, entryID)
	if !strings.Contains(entry.Content, "Edited after confirmation") {
		t.Fatalf("persisted entry must carry the re-confirmed body, got %q", entry.Content)
	}
}

func TestCapture_AdjustLoopsBackAndRequiresReconfirm(t *testing.T) {
	_, session := newCaptureWorld(t, "core-adjust")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())

	// Adjust with a revised body: back through assemble, fields still
	// complete, so the cascade returns to playback for a fresh confirm.
	serve = session.Answer(t, instance, "playback", "adjust",
		map[string]any{"body": "# Proctest fixture entry\n\nSharper first sentence for the fixture observation."}, "tighten it")
	proctest.RequireStep(t, serve, "playback")
	if !strings.Contains(serve.Instructions, "Sharper first sentence") {
		t.Errorf("playback should render the adjusted body, got %q", serve.Instructions)
	}
}

func TestCapture_AbortAndAbandon(t *testing.T) {
	_, session := newCaptureWorld(t, "core-abort")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	serve = session.Answer(t, instance, "playback", "abort", nil, "not now")
	proctest.RequireStatus(t, serve, "abandoned")
	if _, err := session.ReportErr(t, instance, captureDraft()); err == nil {
		t.Error("reporting to an ended instance must fail")
	}

	// Explicit abandon of a second instance.
	serve2 := session.Start(t, "capture", nil)
	if err := abandonInstance(t, session, serve2.Instance, "session over"); err != nil {
		t.Fatal(err)
	}
	if err := abandonInstance(t, session, serve2.Instance, "twice"); err == nil {
		t.Error("double abandon must fail")
	}
}

// abandonInstance abandons one procedure instance through the application's
// workflow surface — the harness wraps Start/Report/Answer but not Abandon.
func abandonInstance(t *testing.T, s *proctest.Session, instance, reason string) error {
	t.Helper()
	_, err := s.WF.Abandon(t.Context(), s.World.Identity, instance, reason)
	return err
}

func TestCapture_ParamsValidatedAtStart(t *testing.T) {
	_, session := newCaptureWorld(t, "core-params")

	if _, err := session.StartErr(t, "capture", map[string]any{"anchor": "not-an-id"}); err == nil ||
		!strings.Contains(err.Error(), "anchor") {
		t.Errorf("malformed param must fail start, got %v", err)
	}
	if _, err := session.StartErr(t, "capture", map[string]any{"unknown": true}); err == nil ||
		!strings.Contains(err.Error(), "unknown start input") {
		t.Errorf("unknown start input must fail start, got %v", err)
	}
	if _, err := session.StartErr(t, "capture", map[string]any{"anchor": captureRefID}); err != nil {
		t.Errorf("valid param rejected: %v", err)
	}
}

// The delta check judges the changed lines only: a finding quoting a line the
// guide's judgment already covered is dropped, whatever the model returns.
func TestCapture_DeltaCheckKeepsOnlyFindingsOnChangedLines(t *testing.T) {
	world, session := newCaptureWorld(t, "core-guide-delta-scope")
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "removing the second sentence loses nothing", Axis: "dilution",
		Quote: "the fixture observes something", Repair: "cut", Severity: "minor",
	}}
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	session.Answer(t, instance, "playback", "confirm", nil, "yes")
	serve = session.Answer(t, instance, "guideReview", "revise", map[string]any{"body": "# " + captureTitle + "\n\nA tactical gap: the fixture observes one thing."}, "")
	proctest.RequireStep(t, serve, "playback")
	serve = session.Answer(t, instance, "playback", "adjust",
		map[string]any{"body": "# Tactical gap fixture observes na118\n\nA tactical gap: the fixture observes one thing.\n\nIt shows on every run."}, "add the frequency")
	proctest.RequireStep(t, serve, "playback")

	world.LLM.GuideFindings = []proctest.GuideFinding{
		{Reasoning: "the unchanged opening strands its claim", Axis: "stranding", Quote: "the fixture observes one thing", Repair: "point", Severity: "substantive"},
		{Reasoning: "the frequency claim names no source", Axis: "stranding", Quote: "It shows on every run", Repair: "point", Severity: "substantive"},
	}
	serve = session.Answer(t, instance, "playback", "confirm", nil, "now it is right")
	proctest.RequireStep(t, serve, "guideReview")
	if !strings.Contains(serve.Instructions, "the frequency claim names no source") {
		t.Fatalf("the finding on the changed line should be served:\n%s", serve.Instructions)
	}
	if strings.Contains(serve.Instructions, "the unchanged opening strands its claim") {
		t.Fatalf("a finding on a line the guide already judged should be dropped:\n%s", serve.Instructions)
	}
}
