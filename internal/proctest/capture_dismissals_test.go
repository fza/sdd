// Capture publish under grounding enforcement: every entry the reading
// showed ends in one of four states, and a later entry referencing both
// members of an implicitly dismissed pair flips it to bearing.
package proctest_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	"github.com/networkteam/sdd/internal/relevance"
	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/llm"
	"github.com/networkteam/sdd/pkg/local"
	"github.com/networkteam/sdd/test"
)

func foldLedger(t *testing.T, store sdd.RelevanceStore) *model.RelevanceLedger {
	t.Helper()
	segments, err := store.Segments(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ledger, err := relevance.Fold(segments)
	if err != nil {
		t.Fatal(err)
	}
	return ledger
}

// A brief the reading printed to judge and the capture left unanswered is
// stored as an implicit dismissal of the published entry.
func TestCaptureDismissals_UnansweredBriefIsDismissedImplicitly(t *testing.T) {
	store := local.NewMemoryRelevanceStore()
	world, session := newCaptureWorld(t, "dismissals-implicit", proctest.WithGroundingEnforced(), proctest.WithRelevance(store))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	gathered := session.Gather(t, instance)
	if !slices.Contains(gathered.SummaryIDs, captureRef2ID) {
		t.Fatalf("the small fixture graph should print every live brief to judge:\n%s", gathered.Text)
	}
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	entry := confirmCapture(t, world, session, instance)

	ledger := foldLedger(t, store)
	if verdict, ok := ledger.Reader(model.NewRelevancePair(entry.ID, captureRefID)); !ok || verdict.Code != model.ReaderReferenced {
		t.Fatalf("the ref should stay referenced, got %+v, %v", verdict, ok)
	}
	if verdict, ok := ledger.Reader(model.NewRelevancePair(entry.ID, captureRef2ID)); !ok || verdict.Code != model.ReaderImplicit {
		t.Fatalf("the brief left unanswered should be dismissed implicitly, got %+v, %v", verdict, ok)
	}
}

// provenThreshold holds 189 replayed checks by judge, each keeping its
// needed entry at score 200: a full proof of a threshold calibrated on
// positives at that score, which moves none of its thresholds.
func provenThreshold(t *testing.T, judge string) *local.MemoryProofStore {
	t.Helper()
	var records model.ProofRecords
	for i := range 189 {
		records.Replays = append(records.Replays, model.ReplayCheck{
			Subject: fmt.Sprintf("20250701-%06d-d-tac-rpl", i), Judge: judge, At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), GraphSize: 100000,
			Candidates: []model.ReplayCandidate{{ID: fmt.Sprintf("20250102-%06d-s-tac-ned", i), Score: 200, Needed: true}},
		})
	}
	segment, err := relevance.EncodeProofs(records)
	if err != nil {
		t.Fatal(err)
	}
	store := local.NewMemoryProofStore()
	if err := store.Append(t.Context(), segment); err != nil {
		t.Fatal(err)
	}
	return store
}

// Behind a calibrated prefilter whose threshold holds a proof the set-aside
// entries are listed only by ID and get no record, and none returns blind
// among the lines to judge.
func TestCaptureDismissals_SetAsidesStayUnlabelledAndNoneReturnsBlind(t *testing.T) {
	const judge = "test:counting"
	var seed model.RelevanceBatch
	for i := range 189 {
		pair := model.NewRelevancePair(fmt.Sprintf("20250101-%02d%02d00-s-tac-pos", i/60, i%60), "20250601-000000-d-tac-sub")
		seed.Readers = append(seed.Readers, model.ReaderRecord{Pair: pair, Verdict: model.ReaderVerdict{Code: model.ReaderReferenced}})
		seed.Scores = append(seed.Scores, model.ScoreRecord{Pair: pair, Score: model.FilterScore{Judge: judge, Score: 200}})
	}
	store := local.NewMemoryRelevanceStore()
	if err := store.Append(t.Context(), relevance.Encode(seed)); err != nil {
		t.Fatal(err)
	}
	world, session := newCaptureWorld(t, "dismissals-audit",
		proctest.WithGrounding(sdd.GroundingPolicy{Enforce: true, Prefilter: true, PrefilterFrom: 1}),
		proctest.WithRelevance(store), proctest.WithProofs(provenThreshold(t, judge)), proctest.WithPrefilter(sdd.Prefilter{Scorer: &countingScorer{score: 0}, Judge: judge}))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, map[string]any{"body": "# Tactical gap fixture observes n6867\n\nA tactical gap: the fixture observes something.", "entryKind": "gap"})
	gathered := session.Gather(t, instance)
	if shown := slices.DeleteFunc(slices.Clone(gathered.SummaryIDs), func(id string) bool { return id == captureRefID }); len(shown) > 0 {
		t.Fatalf("every candidate scored low, so none should return among the lines to judge, got %v:\n%s", shown, gathered.Text)
	}
	asides := []string{captureRef2ID}
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	entry := confirmCapture(t, world, session, instance)

	ledger := foldLedger(t, store)
	for _, id := range asides {
		if verdict, ok := ledger.Reader(model.NewRelevancePair(entry.ID, id)); ok {
			t.Errorf("the set-aside %s was never shown and should get no record, got %+v", id, verdict)
		}
	}
}

// A published entry that references both members of an implicitly
// dismissed pair flips the pair to bearing.
func TestCaptureDismissals_PublishFlipsAPairTheEntryJoins(t *testing.T) {
	pair := model.NewRelevancePair(captureRefID, captureRef2ID)
	store := local.NewMemoryRelevanceStore()
	if err := store.Append(t.Context(), relevance.Encode(model.RelevanceBatch{Readers: []model.ReaderRecord{{Pair: pair, Verdict: model.ReaderVerdict{Code: model.ReaderImplicit}}}})); err != nil {
		t.Fatal(err)
	}
	world, session := newCaptureWorld(t, "dismissals-flip", proctest.WithGroundingEnforced(), proctest.WithRelevance(store))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Gather(t, instance, captureRef2ID)
	draft := captureDraft()
	draft["refs"] = append(draft["refs"].([]any), map[string]any{"id": captureRef2ID, "kind": "addresses", "desc": "observes it"})
	serve = session.Report(t, instance, draft)
	proctest.RequireStep(t, serve, "playback")
	confirmCapture(t, world, session, instance)

	verdict, ok := foldLedger(t, store).Reader(pair)
	if !ok || verdict.Code != model.ReaderImplicit || !verdict.Flipped || model.LabelKind(verdict) != model.LabelPositive {
		t.Fatalf("the implicit pair both refs join should flip to bearing, got %+v, %v", verdict, ok)
	}
}

// The deep verifier's reading marks an entry the drafter was shown and left
// unanswered as implicitly dismissed.
func TestCaptureDismissals_DeepReadingMarksImplicitDismissals(t *testing.T) {
	world, session := newDeepWorld(t, "dismissals-deep", sdd.VerifierPolicy{})
	x := startDeep(t, world, session, captureDraft())
	reading := verifierReading(t, x)
	if line := readingLine(reading, captureRef2ID); !strings.Contains(line, "A signal no fixture session has read in full.") || !strings.Contains(line, "drafter: shown, left unanswered") {
		t.Fatalf("the entry left unanswered should be a line naming what the drafter did, got %q:\n%s", line, reading)
	}
	if !strings.Contains(reading, "was shown it and left it unanswered") {
		t.Fatalf("the verifier's instructions should describe the implicit role:\n%s", reading)
	}
}

// The prose verifier's reading marks the same entries.
func TestCaptureDismissals_LightReadingMarksImplicitDismissals(t *testing.T) {
	world, session := newLightWorld(t, "dismissals-light")
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Gather(t, instance)
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	session.Answer(t, instance, "playback", "confirm", nil, "write it")
	prompt := world.LLM.Prompts(llm.PurposePreflight)[0].UserPrompt
	if !strings.Contains(prompt, "ID: "+captureRef2ID+"\n") || !strings.Contains(prompt, "Role in the reading: implicitly dismissed") {
		t.Fatalf("the light reading should mark the brief left unanswered:\n%s", prompt)
	}
}

// The assemble instructions ask a verdict or a ref only of a line marked
// likely bearing (20261121-223938-d-tac-rqi); any other line owes neither.
func TestCaptureDismissals_AssembleOwesAVerdictOnlyForMarkedLines(t *testing.T) {
	_, session := newGroundingWorld(t, "dismissals-served")
	serve := session.Start(t, "capture", nil)
	proctest.RequireStep(t, serve, "assemble")
	instructions := serve.Instructions
	if !strings.Contains(instructions, "a line marked `!` needs a verdict in `verdicts`") || !strings.Contains(instructions, "Any other line owes neither") {
		t.Fatalf("the assemble step should owe a verdict only for a marked line:\n%s", serve.Instructions)
	}
	if strings.Contains(instructions, "every entry shown ends") {
		t.Fatalf("the assemble step should not ask a state of every entry shown:\n%s", serve.Instructions)
	}
}

// The deep reading names on each line an entry the drafter was shown and
// left unanswered, the audit samples of the set-aside entries among them.
func TestCaptureDismissals_DeepLaneMarksImplicitDismissals(t *testing.T) {
	scorer := &test.ScriptedScorer{Scores: map[string]float64{laneRelevant: 0.9}}
	world, session := newDeepWorld(t, "dismissals-deep-lane", sdd.VerifierPolicy{}, proctest.WithEntries(laneEntries()...),
		proctest.WithRelevance(laneLedger(t, true)), proctest.WithPrefilter(sdd.Prefilter{Scorer: scorer, Judge: laneJudge}))
	x := startDeep(t, world, session, captureDraft())
	reading := verifierReading(t, x)
	var marked int
	for i := range 40 {
		id := fmt.Sprintf("20260603-1200%02d-d-tac-l%02d", i, i)
		line := readingLine(reading, id)
		if line == "" {
			continue
		}
		if !strings.Contains(line, "Low directive ") || !strings.HasSuffix(line, "drafter: shown, left unanswered") {
			t.Fatalf("a lane entry shown and left unanswered should say so on its line, got %q:\n%s", line, reading)
		}
		marked++
	}
	if marked == 0 {
		t.Fatalf("the lines should hold entries shown and left unanswered:\n%s", reading)
	}
}
