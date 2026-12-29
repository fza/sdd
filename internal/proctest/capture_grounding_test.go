// Capture under grounding enforcement: the assemble gate judges the capture's
// credited gather reading, the write step answers entries that landed after
// it, and a recorded bypass writes the entry with low confidence.
package proctest_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	"github.com/networkteam/sdd/internal/relevance"
	sdd "github.com/networkteam/sdd/pkg/application"
	llmrelevance "github.com/networkteam/sdd/pkg/llm/relevance"
	"github.com/networkteam/sdd/pkg/local"
)

const groundingUnreadID = "20250101-000000-s-tac-zzz"

func newGroundingWorld(t *testing.T, connID string) (*proctest.World, *proctest.Session) {
	t.Helper()
	return newCaptureWorld(t, connID, proctest.WithGroundingEnforced())
}

func requireDiagnostics(t *testing.T, serve *sdd.WorkflowServe, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !hasDiagnostic(serve, part) {
			t.Fatalf("the refusal should name %q, got %v", part, serve.Diagnostics)
		}
	}
}

func TestCaptureGrounding_RefusesUntilTheCaptureIsRead(t *testing.T) {
	_, session := newGroundingWorld(t, "grounding-unread")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance

	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "assemble")
	requireDiagnostics(t, serve, "no credited reading", "call gather with instance "+instance)
	if len(serve.Diagnostics) != 1 {
		t.Fatalf("a guided capture without hooks owes only its reading, got %v", serve.Diagnostics)
	}

	gathered := session.Gather(t, instance)
	serve = session.Report(t, instance, answerMarked(gathered.Text, map[string]any{"confidence": "medium"}))
	proctest.RequireStep(t, serve, "playback")
}

// A project without an embedding model captures: its check runs the keyword
// searches and the listings, and the gate owes no search by meaning.
func TestCaptureGrounding_PassesWithoutAnEmbeddingModel(t *testing.T) {
	_, session := newCaptureWorld(t, "grounding-no-embedder", proctest.WithGroundingEnforced(), proctest.WithoutEmbedder())
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance

	session.Report(t, instance, captureDraft())
	gathered := session.Gather(t, instance)
	if !strings.Contains(gathered.Text, "no embedding model is set") || strings.Contains(gathered.Text, "semantic") {
		t.Fatalf("the check should state that no search by meaning ran:\n%s", gathered.Text)
	}
	serve = session.Report(t, instance, answerMarked(gathered.Text, map[string]any{"confidence": "medium"}))
	proctest.RequireStep(t, serve, "playback")
}

// markedLines returns the IDs of the lines a graph check marks as likely
// bearing.
func markedLines(text string) []string {
	var ids []string
	for line := range strings.Lines(text) {
		if !strings.HasPrefix(line, "! ") || len(line) < 12 {
			continue
		}
		id, _, _ := strings.Cut(line[12:], " ")
		ids = append(ids, strings.TrimSpace(id))
	}
	return ids
}

// A check without a judge marks its first five lines; each holds the report
// until a verdict or a reference answers it. An entry opened in full owes
// nothing.
func TestCaptureGrounding_AMarkedLineHoldsTheReport(t *testing.T) {
	_, session := newGroundingWorld(t, "grounding-marked")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance

	session.Report(t, instance, map[string]any{"body": "# Tactical gap fixture observes n6867\n\nA tactical gap: the fixture observes something.", "entryKind": "gap", "topics": []any{"cli/ux"}})
	gathered := session.Gather(t, instance)
	marked := markedLines(gathered.Text)
	if len(marked) != model.FallbackMarks || len(gathered.FullIDs) != 0 {
		t.Fatalf("marked %v, full %v: a check without a judge should mark its first five lines and serve nothing in full:\n%s", marked, gathered.FullIDs, gathered.Text)
	}
	session.Open(t, instance, captureRef2ID)
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "assemble")
	var owed []any
	for _, id := range marked {
		if id != captureRefID {
			requireDiagnostics(t, serve, "lines marked ! end neither in refs nor in verdicts", id)
			owed = append(owed, id)
		}
	}
	if hasDiagnostic(serve, captureRef2ID) && !slices.Contains(marked, captureRef2ID) {
		t.Fatalf("an opened entry without the mark should owe nothing, got %v", serve.Diagnostics)
	}

	serve = session.Report(t, instance, map[string]any{"verdicts": []any{map[string]any{"ids": owed, "code": model.VerdictCovered}}})
	proctest.RequireStep(t, serve, "playback")
}

func TestCaptureGrounding_VerdictNamesAListedEntry(t *testing.T) {
	_, session := newGroundingWorld(t, "grounding-verdict")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance

	session.Gather(t, instance)
	draft := captureDraft()
	draft["verdicts"] = []any{map[string]any{"ids": []any{groundingUnreadID}, "code": model.VerdictOther}}
	serve = session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "assemble")
	requireDiagnostics(t, serve, "never listed", groundingUnreadID, "call gather with instance "+instance+" and ids")

	_, err := session.ReportErr(t, instance, map[string]any{"verdicts": []any{map[string]any{"ids": []any{captureRef2ID}, "code": "unsure"}}})
	if err == nil || !strings.Contains(err.Error(), "verdict code") {
		t.Fatalf("a verdict code outside the closed set should be refused, got %v", err)
	}
}

// An entry that lands while the capture drafts is listed by sdd itself at
// the next report and counted as read: no report is refused for it, and a
// landed line marked likely bearing owes its answer like any other.
func TestCaptureGrounding_EntryLandedSinceTheReadingIsListedBySDD(t *testing.T) {
	world, session := newGroundingWorld(t, "grounding-landed")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance

	gathered := session.Gather(t, instance)
	landed := &model.Entry{ID: "20260602-090000-s-tac-lnd", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical,
		Summary: "A gap that landed during the reading.", Content: "A gap that landed during the reading."}
	proctest.WriteEntry(t, world.GraphDir, landed)

	serve = session.Report(t, instance, answerMarked(gathered.Text, captureDraft()))
	if hasDiagnostic(serve, "landed since the reading began") {
		t.Fatalf("no report should be refused for an entry that landed, got %v", serve.Diagnostics)
	}
	if !strings.Contains(serve.Instructions, "new since the reading began") || !strings.Contains(serve.Instructions, landed.ID) {
		t.Fatalf("the report's serve should list the landed entry:\n%s", serve.Instructions)
	}
	// Without a judge the agent judges the landed lines, the first five marked.
	if !slices.Contains(markedLines(serve.Instructions), landed.ID) {
		t.Fatalf("the landed line should carry the mark of a check the agent judges:\n%s", serve.Instructions)
	}
	proctest.RequireStep(t, serve, "assemble")
	requireDiagnostics(t, serve, "lines marked ! end neither in refs nor in verdicts", landed.ID)
	serve = session.Report(t, instance, map[string]any{"verdicts": []any{map[string]any{"ids": []any{landed.ID}, "code": model.VerdictOther}}})
	proctest.RequireStep(t, serve, "playback")
}

func TestCaptureGrounding_SeedsTheWidenReport(t *testing.T) {
	_, session := newGroundingWorld(t, "grounding-seed")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance

	session.Gather(t, instance)
	serve = session.Report(t, instance, map[string]any{"entryKind": "gap"})
	proctest.RequireStep(t, serve, "assemble")
	if !strings.Contains(serve.Instructions, "Reading recorded by sdd gather:") || !strings.Contains(serve.Instructions, "keyword(fixture): ") {
		t.Fatalf("the grounding lane should carry the seeded reading:\n%s", serve.Instructions)
	}

	draft := captureDraft()
	delete(draft, "widenReport")
	serve = session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "playback")
}

// An entry landing between the confirm and the write reaches lateEntries,
// whatever its ID's age, and setting it aside returns to the write without a
// new confirm.
func TestCaptureGrounding_EntryLandingAfterTheConfirmReachesLateEntries(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   string
	}{
		{"a later entry", "20260603-090000-s-tac-lat"},
		{"an older entry arriving by merge", "20240101-090000-s-tac-mrg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			world, session := newGroundingWorld(t, "grounding-late")
			world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "grounding", Observation: "the draft names no evidence"}}
			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			session.Gather(t, instance)
			serve = session.Report(t, instance, captureDraft())
			proctest.RequireStep(t, serve, "playback")
			serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
			proctest.RequireStep(t, serve, "reviseOrOverride")

			late := &model.Entry{ID: tc.id, Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical,
				Summary: "A gap that landed after the confirm.", Content: "A gap that landed after the confirm."}
			proctest.WriteEntry(t, world.GraphDir, late)

			serve = session.Answer(t, instance, "reviseOrOverride", "override", nil, "write it anyway")
			proctest.RequireStep(t, serve, "lateEntries")
			if !strings.Contains(serve.Instructions, late.ID) || !strings.Contains(serve.Instructions, "A gap that landed after the confirm.") {
				t.Fatalf("lateEntries should list the landed entry as its brief:\n%s", serve.Instructions)
			}

			serve = session.Answer(t, instance, "lateEntries", "setAside",
				map[string]any{"lateVerdicts": []any{map[string]any{"ids": []any{late.ID}, "code": model.VerdictOtherScope}}}, "")
			proctest.RequireStep(t, serve, "verifySummary")
		})
	}
}

// An entry landing between the write step's check and the write itself
// leaves the capture unwritten and reaches lateEntries.
func TestCaptureGrounding_EntryLandingBeforeTheWriteIsCaught(t *testing.T) {
	world, session := newGroundingWorld(t, "grounding-race")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Gather(t, instance)
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")

	late := &model.Entry{ID: "20260603-100000-s-tac-rce", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical,
		Summary: "A gap that landed during the pre-flight.", Content: "A gap that landed during the pre-flight."}
	world.LLM.DuringPreflight = func() { proctest.WriteEntry(t, world.GraphDir, late) }

	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "lateEntries")
	if !strings.Contains(serve.Instructions, late.ID) {
		t.Fatalf("lateEntries should list the entry that landed before the write:\n%s", serve.Instructions)
	}
	if got := world.LLM.Calls("summarize"); got != 0 {
		t.Fatalf("the capture should not be written while an entry is unanswered, %d summaries ran", got)
	}
}

func TestCaptureGrounding_ReviseFromLateEntriesReopensPlayback(t *testing.T) {
	world, session := newGroundingWorld(t, "grounding-late-revise")
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "grounding", Observation: "the draft names no evidence"}}
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Gather(t, instance)
	session.Report(t, instance, captureDraft())
	session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	late := &model.Entry{ID: "20260603-110000-s-tac-rev", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical,
		Summary: "A gap that changes the draft.", Content: "A gap that changes the draft."}
	proctest.WriteEntry(t, world.GraphDir, late)
	serve = session.Answer(t, instance, "reviseOrOverride", "override", nil, "write it anyway")
	proctest.RequireStep(t, serve, "lateEntries")

	world.LLM.PreflightFindings = nil
	session.LogRead(t, "show", []string{late.ID}, nil)
	serve = session.Answer(t, instance, "lateEntries", "revise", map[string]any{"refs": []any{
		map[string]any{"id": captureRefID, "kind": "addresses"},
		map[string]any{"id": late.ID, "kind": "addresses"},
	}}, "")
	proctest.RequireStep(t, serve, "playback")
}

func TestCaptureGrounding_BypassWritesLowConfidence(t *testing.T) {
	world, session := newGroundingWorld(t, "grounding-bypass")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance

	draft := captureDraft()
	draft["skipGrounding"] = true
	serve = session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "playback")
	if !strings.Contains(serve.Instructions, "- skipGrounding: true") {
		t.Fatalf("the playback should show the user the bypass that lowers the confidence they confirm:\n%s", serve.Instructions)
	}
	entry := confirmCapture(t, world, session, instance)
	if entry.Grounding != model.GroundingSkipped || entry.Confidence != "low" {
		t.Fatalf("a bypassed entry should carry grounding: skipped and confidence low, got %q and %q", entry.Grounding, entry.Confidence)
	}
}

func TestCaptureGrounding_ActorAndRoleDraftsAreExempt(t *testing.T) {
	world := proctest.NewWorld(t, proctest.WithGroundingEnforced(), proctest.WithEntries(append(captureFixtureEntries(), &model.Entry{
		ID: identityActorID, Type: model.TypeSignal, Kind: model.KindActor, Layer: model.LayerProcess, Canonical: "Christopher",
		Summary: "Christopher, the known actor role captures bind to.", Content: "Christopher, the known actor role captures bind to.",
	})...))
	for name, draft := range map[string]map[string]any{"actor": actorDraft(), "role": roleDraft()} {
		t.Run(name, func(t *testing.T) {
			session := world.Open(t, "grounding-exempt-"+name)
			serve := session.Start(t, "capture", nil)
			serve = session.Report(t, serve.Instance, draft)
			proctest.RequireStep(t, serve, "playback")
		})
	}
}

func TestCaptureGrounding_EnforcementOffPassesUnchanged(t *testing.T) {
	_, session := newCaptureWorld(t, "grounding-off")
	serve := session.Start(t, "capture", nil)
	serve = session.Report(t, serve.Instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
}

// The credited reading and its seed replay from the session log: a resumed
// client continues the capture on the reading made before it attached.
func TestCaptureGrounding_ReadingSurvivesResume(t *testing.T) {
	world, session := newGroundingWorld(t, "grounding-resume")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Gather(t, instance)

	resumed, _ := world.Resume(t, session.ID, "grounding-resumed")
	draft := captureDraft()
	delete(draft, "widenReport")
	serve = resumed.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "playback")
}

// The reading owes the searches and the
// listing of each draft topic; opening entries alone does not ground a draft.
func TestCaptureGrounding_SearchModeOwesTheSearchesAndListings(t *testing.T) {
	world, session := newCaptureWorld(t, "grounding-owed", proctest.WithGrounding(sdd.GroundingPolicy{Enforce: true}))
	world.GatherQuery, world.GatherTerms, world.GatherTopics = "", nil, nil
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance

	session.Gather(t, instance, captureRefID)
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "assemble")
	requireDiagnostics(t, serve, "the reading lacks the semantic search, a keyword search (gather's terms), the listing of topic cli/ux", "call gather with instance "+instance)
}

// A topic label no live entry carries has no listing to read, so a check made
// before the draft named it still grounds the draft.
func TestCaptureGrounding_ANewTopicOwesNoListing(t *testing.T) {
	world, session := newCaptureWorld(t, "grounding-new-topic", proctest.WithGrounding(sdd.GroundingPolicy{Enforce: true}))
	world.GatherTopics = nil
	instance := session.Start(t, "capture", nil).Instance
	session.Gather(t, instance, captureRefID)

	draft := captureDraft()
	draft["topics"] = []any{"cli/ux", "greeting/language"}
	serve := session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "assemble")
	requireDiagnostics(t, serve, "the reading lacks the listing of topic cli/ux: call gather")

	draft["topics"] = []any{"greeting/language"}
	proctest.RequireStep(t, session.Report(t, instance, draft), "playback")
}

// An entry another capture of the same dialogue wrote never counts as landed
// for a reading that began before it.
func TestCaptureGrounding_OwnCapturesNeverCountAsLanded(t *testing.T) {
	world, session := newGroundingWorld(t, "grounding-own")
	first := session.Start(t, "capture", nil).Instance
	session.Gather(t, first)

	second := session.Start(t, "capture", nil).Instance
	session.Gather(t, second)
	serve := session.Report(t, second, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	confirmCapture(t, world, session, second)

	later := captureDraft()
	later["body"] = secondCaptureBody
	serve = session.Report(t, first, later)
	proctest.RequireStep(t, serve, "playback")
}

// A published capture writes its reader records, keyed to the new entry, into
// the relevance ledger.
func TestCaptureGrounding_PublishStoresTheReaderVerdicts(t *testing.T) {
	store := local.NewMemoryRelevanceStore()
	world, session := newCaptureWorld(t, "grounding-ledger", proctest.WithGroundingEnforced(), proctest.WithRelevance(store))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance

	session.Gather(t, instance, captureRef2ID)
	draft := captureDraft()
	draft["verdicts"] = []any{map[string]any{"ids": []any{captureRef2ID}, "code": model.VerdictCovered}}
	serve = session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "playback")
	entry := confirmCapture(t, world, session, instance)

	segments, err := store.Segments(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ledger, err := relevance.Fold(segments)
	if err != nil {
		t.Fatal(err)
	}
	referenced, ok := ledger.Reader(model.NewRelevancePair(entry.ID, captureRefID))
	if !ok || referenced.Code != model.ReaderReferenced {
		t.Fatalf("the ref should be stored as referenced by the new entry, got %+v, %v", referenced, ok)
	}
	opened, ok := ledger.Reader(model.NewRelevancePair(entry.ID, captureRef2ID))
	covered, _ := model.VerdictReasonByte(model.VerdictCovered)
	if !ok || opened.Code != model.ReaderOpened || opened.Reason != covered {
		t.Fatalf("the entry served in full and set aside should be stored as opened with its code, got %+v, %v", opened, ok)
	}
}

// countingScorer scores every candidate the same, or fails, and counts the
// candidates it was asked about.
type countingScorer struct {
	score  float64
	fail   bool
	scored int
	// forward makes it a one-direction judge, as a reranker is.
	forward bool
}

func (s *countingScorer) Direction() llmrelevance.Direction {
	if s.forward {
		return llmrelevance.Forward
	}
	return llmrelevance.Both
}
func (s *countingScorer) MaxBatch() int       { return 0 }
func (s *countingScorer) MaxInputTokens() int { return 0 }
func (s *countingScorer) MaxPairTokens() int  { return 0 }

func (s *countingScorer) Score(_ context.Context, request llmrelevance.Request) (llmrelevance.Result, error) {
	s.scored += len(request.Candidates)
	if s.fail {
		return llmrelevance.Result{}, errors.New("provider unavailable")
	}
	result := llmrelevance.Result{}
	for range request.Candidates {
		result.Scores = append(result.Scores, s.score)
	}
	return result, nil
}

// The prefilter's scores ride the capture's reading: a later gather reuses
// them instead of scoring again, orders its lines by them, and publish
// stores them keyed to the new entry; a failed pass stores none.
func TestCaptureGrounding_PrefilterScoresRideTheReadingToTheLedger(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fail   bool
		stored bool
	}{{"scored", false, true}, {"provider down", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			store := local.NewMemoryRelevanceStore()
			scorer := &countingScorer{score: 0.25, fail: tc.fail}
			world, session := newCaptureWorld(t, "grounding-prefilter",
				proctest.WithGrounding(sdd.GroundingPolicy{Enforce: true, Prefilter: true, PrefilterFrom: 1}),
				proctest.WithRelevance(store), proctest.WithPrefilter(sdd.Prefilter{Scorer: scorer, Judge: "test:counting"}))
			world.GatherTopics = nil
			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			session.Report(t, instance, map[string]any{"body": "# Tactical gap fixture observes n639a\n\nA tactical gap: the fixture observes something first.", "entryKind": "gap", "topics": []any{"cli/ux"}})
			session.Gather(t, instance)
			first := scorer.scored
			if first == 0 {
				t.Fatal("the prefilter should rate the reading's candidates")
			}
			again := session.Gather(t, instance)
			if !tc.fail && scorer.scored != first {
				t.Fatalf("a second gather scored %d more candidates: the reading's scores should be reused", scorer.scored-first)
			}
			if strings.Contains(again.Text, "lines to judge run by falling score") == tc.fail {
				t.Fatalf("the second gather should name the order by score only over the scores the reading holds:\n%s", again.Text)
			}
			serve = session.Report(t, instance, answerMarked(again.Text, captureDraft()))
			proctest.RequireStep(t, serve, "playback")
			session.Gather(t, instance)
			if !tc.fail && scorer.scored == first {
				t.Fatal("a gather after the draft changed scored no candidate: a low judgement among the first 20 of the merged order is due a second look")
			}
			entry := confirmCapture(t, world, session, instance)

			segments, err := store.Segments(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			ledger, err := relevance.Fold(segments)
			if err != nil {
				t.Fatal(err)
			}
			_, scored := ledger.Score(model.NewRelevancePair(entry.ID, captureRef2ID), entry.ID, "test:counting")
			if scored != tc.stored {
				t.Fatalf("score stored = %v: a successful pass should store its scores, a failed one none", scored)
			}
		})
	}
}

// A publish tallies its check in the proof records: the threshold's step
// and the entries it set aside. No drift step follows, whatever the
// ledger's old audit labels show.
func TestCaptureGrounding_PublishTalliesTheCheckAndStepsNoThreshold(t *testing.T) {
	const judge = "test:counting"
	var seed model.RelevanceBatch
	for i := range 189 {
		pair := model.NewRelevancePair(fmt.Sprintf("20250101-%02d%02d00-s-tac-pos", i/60, i%60), "20250601-000000-d-tac-sub")
		seed.Readers = append(seed.Readers, model.ReaderRecord{Pair: pair, Verdict: model.ReaderVerdict{Code: model.ReaderReferenced}})
		seed.Scores = append(seed.Scores, model.ScoreRecord{Pair: pair, Score: model.FilterScore{Judge: judge, Score: 200}})
	}
	for i := range 100 {
		pair := model.NewRelevancePair(fmt.Sprintf("20250201-%02d%02d00-s-tac-aud", i/60, i%60), fmt.Sprintf("20250701-%02d%02d00-d-tac-sub", i/60, i%60))
		seed.Readers = append(seed.Readers, model.ReaderRecord{Pair: pair, Verdict: model.ReaderVerdict{Code: model.ReaderReferenced, Audit: true}})
		seed.Scores = append(seed.Scores, model.ScoreRecord{Pair: pair, Score: model.FilterScore{Judge: judge, Score: 220}})
	}
	store, proofs := local.NewMemoryRelevanceStore(), provenThreshold(t, judge)
	if err := store.Append(t.Context(), relevance.Encode(seed)); err != nil {
		t.Fatal(err)
	}
	world, session := newCaptureWorld(t, "grounding-tally",
		proctest.WithGrounding(sdd.GroundingPolicy{Enforce: true, Prefilter: true, PrefilterFrom: 1}),
		proctest.WithRelevance(store), proctest.WithProofs(proofs), proctest.WithPrefilter(sdd.Prefilter{Scorer: &countingScorer{score: 0}, Judge: judge}))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, map[string]any{"body": "# Tactical gap fixture observes n6867\n\nA tactical gap: the fixture observes something.", "entryKind": "gap"})
	session.Gather(t, instance)
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	entry := confirmCapture(t, world, session, instance)

	if steps := foldLedger(t, store).Steps(); len(steps) != 0 {
		t.Fatalf("steps %+v: no drift rule steps a threshold down", steps)
	}
	segments, err := proofs.Segments(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	records, err := relevance.FoldProofs(segments)
	if err != nil {
		t.Fatal(err)
	}
	if len(records.Tallies) != 1 || records.Tallies[0].Capture != entry.ID || len(records.Tallies[0].Rules) == 0 {
		t.Fatalf("tallies %+v: the publish should tally its check", records.Tallies)
	}
	threshold := records.Tallies[0].Rules[0]
	if threshold.Rule != model.RuleThreshold || threshold.Step != model.StepFull || len(threshold.Hidden) == 0 || !slices.Contains(threshold.Hidden, captureRef2ID) {
		t.Fatalf("tally %+v: the threshold should hold its full step and name what it set aside", threshold)
	}
}

// A one-direction judge, as the Cohere reranker is, stores its scores from the
// draft to each candidate: they answer that direction and leave the reverse
// pair undecided unless they rate it relevant.
func TestCaptureGrounding_OneDirectionScoresAnswerOnlyFromTheDraft(t *testing.T) {
	store := local.NewMemoryRelevanceStore()
	scorer := &countingScorer{score: 0.02, forward: true}
	world, session := newCaptureWorld(t, "grounding-forward",
		proctest.WithGrounding(sdd.GroundingPolicy{Enforce: true, Prefilter: true, PrefilterFrom: 1}),
		proctest.WithRelevance(store), proctest.WithPrefilter(sdd.Prefilter{Scorer: scorer, Judge: "test:forward"}))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, map[string]any{"body": "# Tactical gap fixture observes n6867\n\nA tactical gap: the fixture observes something.", "entryKind": "gap"})
	session.Gather(t, instance)
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	entry := confirmCapture(t, world, session, instance)

	segments, err := store.Segments(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ledger, err := relevance.Fold(segments)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ledger.Score(model.NewRelevancePair(entry.ID, captureRef2ID), entry.ID, "test:forward"); !ok {
		t.Fatal("the score should answer from the new entry to the candidate")
	}
	if _, ok := ledger.Score(model.NewRelevancePair(entry.ID, captureRef2ID), captureRef2ID, "test:forward"); ok {
		t.Fatal("a one-direction score should not answer from the candidate to the new entry")
	}
	thresholds := model.RelevanceThresholds{Valid: true, SetAside: 0.1, Relevant: 0.9}
	if got := ledger.Lookup(entry.ID, captureRef2ID, "test:forward", thresholds); got != model.RelevanceNotRelevant {
		t.Fatalf("lookup from the draft = %v: its low score should set the pair aside", got)
	}
	if got := ledger.Lookup(captureRef2ID, entry.ID, "test:forward", thresholds); got != model.RelevanceUndecided {
		t.Fatalf("lookup in reverse = %v: a low one-direction score should leave the reverse undecided", got)
	}
}

// A late entry the consumer already holds in full lists as its pointer while
// the session cuts repeats, as the MCP surface serves, and as its brief
// line otherwise.
func TestCaptureGrounding_LateEntryHeldPrintsAsItsPointer(t *testing.T) {
	for _, tc := range []struct {
		name string
		cut  bool
	}{
		{"cuts on", true},
		{"cuts off", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			world, session := newGroundingWorld(t, "grounding-late-held")
			if tc.cut {
				session.WF.CutRepeats()
			}
			world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "grounding", Observation: "the draft names no evidence"}}
			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			session.Gather(t, instance)
			serve = session.Report(t, instance, captureDraft())
			proctest.RequireStep(t, serve, "playback")
			serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
			proctest.RequireStep(t, serve, "reviseOrOverride")

			late := &model.Entry{ID: "20260603-090000-s-tac-lat", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical,
				Summary: "A gap that landed after the confirm.", Content: "A gap that landed after the confirm."}
			proctest.WriteEntry(t, world.GraphDir, late)
			session.WF.BeginCall("", nil)
			session.WF.ServeEntry(late.ID, model.EntryHash(late), late.Content)

			serve = session.Answer(t, instance, "reviseOrOverride", "override", nil, "write it anyway")
			proctest.RequireStep(t, serve, "lateEntries")
			pointed := strings.Contains(serve.Instructions, late.ID+" — A gap that landed after the confirm. (served in full")
			if pointed != tc.cut {
				t.Fatalf("the held late entry should list as its pointer only while cuts are on:\n%s", serve.Instructions)
			}
		})
	}
}

// answerMarked adds to fields a verdict for every line a graph check marked
// that the fixture draft does not reference.
func answerMarked(text string, fields map[string]any) map[string]any {
	var ids []any
	for _, id := range markedLines(text) {
		if id != captureRefID {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		fields["verdicts"] = []any{map[string]any{"ids": ids, "code": model.VerdictCovered}}
	}
	return fields
}

// Inside a begun reading, a check naming only IDs opens those entries in
// full and runs no search, listing or judge call.
func TestCaptureGrounding_OpeningByIDRunsNothingElse(t *testing.T) {
	scorer := &countingScorer{score: 0.25}
	_, session := newCaptureWorld(t, "grounding-open",
		proctest.WithGrounding(sdd.GroundingPolicy{Enforce: true, Prefilter: true, PrefilterFrom: 1}),
		proctest.WithPrefilter(sdd.Prefilter{Scorer: scorer, Judge: "test:counting"}))
	instance := session.Start(t, "capture", nil).Instance
	session.Report(t, instance, map[string]any{"body": "# Tactical gap fixture observes n6867\n\nA tactical gap: the fixture observes something.", "entryKind": "gap", "topics": []any{"cli/ux"}})
	session.Gather(t, instance)
	paid := scorer.scored
	opened := session.Open(t, instance, captureRef2ID, captureRefID)
	if scorer.scored != paid || len(opened.FullIDs) != 2 || len(opened.SummaryIDs) != 0 || strings.Contains(opened.Text, "reads: ") {
		t.Fatalf("full %v, lines %v, %d judge calls: opening by ID should serve both entries and run nothing else:\n%s", opened.FullIDs, opened.SummaryIDs, scorer.scored-paid, opened.Text)
	}
}
