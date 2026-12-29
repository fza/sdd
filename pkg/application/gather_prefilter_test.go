package application_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/relevance"
	sdd "github.com/networkteam/sdd/pkg/application"
	pkgllm "github.com/networkteam/sdd/pkg/llm"
	llmrelevance "github.com/networkteam/sdd/pkg/llm/relevance"
	localadapter "github.com/networkteam/sdd/pkg/local"
)

const gatherJudge = "test:scripted"

// scriptedScorer scores candidates from a table, 0.5 for any other, fails
// the candidates it is told to, holds slow ones until the call ends and
// reads no blind one.
type scriptedScorer struct {
	mu      sync.Mutex
	scores  map[string]float64
	fail    map[string]bool
	slow    map[string]bool
	blind   map[string]bool
	failAll bool
	// short answers one score fewer than asked, in every call or, with a
	// limit, in a call of more candidates than it.
	short    bool
	limit    int
	maxBatch int
	requests []llmrelevance.Request
}

func (s *scriptedScorer) Direction() llmrelevance.Direction { return llmrelevance.Both }
func (s *scriptedScorer) MaxBatch() int                     { return s.maxBatch }
func (s *scriptedScorer) MaxInputTokens() int               { return 0 }
func (s *scriptedScorer) MaxPairTokens() int                { return 0 }

func (s *scriptedScorer) Reads(candidate llmrelevance.Candidate) bool {
	return !s.blind[candidate.ID]
}

// carried reports whether a request held id.
func (s *scriptedScorer) carried(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, request := range s.requests {
		if slices.ContainsFunc(request.Candidates, func(c llmrelevance.Candidate) bool { return c.ID == id }) {
			return true
		}
	}
	return false
}

func (s *scriptedScorer) Score(ctx context.Context, request llmrelevance.Request) (llmrelevance.Result, error) {
	for _, candidate := range request.Candidates {
		if s.slow[candidate.ID] {
			<-ctx.Done()
			return llmrelevance.Result{}, ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, request)
	result := llmrelevance.Result{Identity: pkgllm.Identity{Provider: "test", Model: "scripted"}}
	for _, candidate := range request.Candidates {
		if s.failAll || s.fail[candidate.ID] {
			return llmrelevance.Result{}, errors.New("provider unavailable")
		}
		score, ok := s.scores[candidate.ID]
		if !ok {
			score = 0.5
		}
		result.Scores = append(result.Scores, score)
	}
	if s.short && len(request.Candidates) > s.limit {
		result.Scores = result.Scores[:len(result.Scores)-1]
	}
	return result, nil
}

func (s *scriptedScorer) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func prefilterFixture(t *testing.T, scorer *scriptedScorer) *gatherFixture {
	f := newGatherFixture(t)
	f.seed(t)
	f.prefilter = sdd.Prefilter{Scorer: scorer, Judge: gatherJudge}
	return f
}

func prefilterPolicy(from int) sdd.GroundingPolicy {
	return sdd.GroundingPolicy{Prefilter: true, PrefilterFrom: from}
}

func TestGather_PrefilterBelowItsThresholdRunsNoCall(t *testing.T) {
	scorer := &scriptedScorer{}
	f := prefilterFixture(t, scorer)
	application := f.app(t, prefilterPolicy(100), nil)
	result, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha."})
	if err != nil {
		t.Fatal(err)
	}
	if scorer.calls() != 0 {
		t.Fatalf("%d prefilter calls: below verify.prefilter_from the agent judges the lines", scorer.calls())
	}
	if !strings.Contains(result.Text, "pairs to judge, below verify.prefilter_from (100): judge the lines yourself") || !strings.Contains(result.Text, "prefilter: off: ") {
		t.Fatalf("the header should say why the prefilter did not run:\n%s", result.Text)
	}
	if strings.Contains(result.Text, "judge the briefs") {
		t.Fatalf("a check serves lines, so its header should name no briefs:\n%s", result.Text)
	}
}

func TestGather_PrefilterSwitchedOffRunsNoCall(t *testing.T) {
	scorer := &scriptedScorer{}
	f := prefilterFixture(t, scorer)
	policy := prefilterPolicy(1)
	policy.Prefilter = false
	application := f.app(t, policy, nil)
	if _, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha."}); err != nil {
		t.Fatal(err)
	}
	if scorer.calls() != 0 {
		t.Fatal("a switched-off prefilter should run no call even with a scorer configured")
	}
}

func TestGather_PrefilterReadsWholeEntries(t *testing.T) {
	scorer := &scriptedScorer{}
	f := prefilterFixture(t, scorer)
	long := strings.Repeat("A constraint that matters. ", 2000) + "The final clause."
	f.write(t, "20260101-100007-s-tac-lng", "gap", long, "")
	draft := strings.Repeat("Draft sentence. ", 1000) + "Draft end."
	application := f.app(t, prefilterPolicy(1), nil)
	if _, err := gather(t, application, sdd.GatherRequest{Draft: draft, Kind: "gap"}); err != nil {
		t.Fatal(err)
	}
	if scorer.calls() != 1 {
		t.Fatalf("%d calls: an unbounded scorer should take the reading in one call", scorer.calls())
	}
	request := scorer.requests[0]
	if !strings.Contains(request.Subject, draft) || !strings.HasPrefix(request.Subject, "kind: gap") {
		t.Fatalf("the subject should carry the draft's kind and its whole text")
	}
	found := false
	for _, candidate := range request.Candidates {
		if candidate.ID == "20260101-100007-s-tac-lng" {
			found = strings.Contains(candidate.Text, long) && strings.Contains(candidate.Text, "kind: gap")
		}
	}
	if !found {
		t.Fatal("the long entry should reach the prefilter whole, with its kind")
	}
}

func TestGather_PrefilterOnlySortsUntilTheRecallBoundHolds(t *testing.T) {
	scorer := &scriptedScorer{scores: map[string]float64{gatherAlpha: 0.9, gatherBeta: 0.0, gatherUnrelated: 0.01}}
	f := prefilterFixture(t, scorer)
	application := f.app(t, prefilterPolicy(1), nil)
	result, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha."})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Text, model.SetAsideFiltered) || len(result.FullIDs) != 0 {
		t.Fatalf("an uncalibrated prefilter should set nothing aside and serve nothing in full:\n%s", result.Text)
	}
	if !slices.Contains(result.SummaryIDs, gatherBeta) || result.SummaryIDs[0] != gatherAlpha || result.SummaryIDs[len(result.SummaryIDs)-1] != gatherBeta {
		t.Fatalf("to judge %v should hold every candidate by falling score", result.SummaryIDs)
	}
	if !strings.Contains(result.Text, "prefilter: ok: judge "+gatherJudge+" scored ") {
		t.Fatalf("the header and the lines should show the pass and its scores:\n%s", result.Text)
	}
}

func rankedID(i int) string { return fmt.Sprintf("20260102-%02d%02d00-s-tac-rnk", i/60, i%60) }

// Below the first recall stage the best five scores are marked and the
// scored candidates past the next DoubtLines are listed as lower ranks: listed, so
// a verdict may answer them, but not shown, so publish records no implicit
// dismissal for them.
func TestGather_UncalibratedPrefilterListsTheLowerRanksUnmarked(t *testing.T) {
	scorer := &scriptedScorer{scores: map[string]float64{}}
	f := prefilterFixture(t, scorer)
	for i := range model.FallbackMarks + model.DoubtLines + 15 {
		id := rankedID(i)
		f.write(t, id, "gap", fmt.Sprintf("Ranked gap %d.", i), "topics:\n  - testing/ranked\n")
		scorer.scores[id] = 0.99 - float64(i)/1000
		if i >= model.FallbackMarks {
			// Scores are kept in steps of 1/255: a smaller gap ties the last marked line with the next.
			scorer.scores[id] -= 0.01
		}
	}
	application := f.app(t, prefilterPolicy(1), nil)
	result, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about ranked gaps.", Topics: []string{"testing/ranked"}})
	if err != nil {
		t.Fatal(err)
	}
	last := rankedID(model.FallbackMarks + model.DoubtLines + 14)
	top := rankedID(0)
	if !slices.Contains(result.SummaryIDs, top) || slices.Contains(result.SummaryIDs, last) || len(result.SummaryIDs) != model.FallbackMarks+model.DoubtLines {
		t.Fatalf("%d shown: the five marked and the next lines in doubt should show and the rest go unshown:\n%s", len(result.SummaryIDs), result.Text)
	}
	if !strings.HasPrefix(lineOf(result.Text, top), "! .99") || !strings.HasPrefix(lineOf(result.Text, rankedID(model.FallbackMarks)), "  .") {
		t.Fatalf("the five best scores should carry the mark and the next none:\n%s", result.Text)
	}
	if !strings.Contains(result.Text, "\n## lower ranks (") || !strings.Contains(result.Text+"\n", "\n  "+last+"  Ranked gap 119.\n") {
		t.Fatalf("the lower ranks should be listed by ID and first summary sentence:\n%s", result.Text)
	}
}

func TestGather_CalibratedPrefilterSetsAsideAndMarks(t *testing.T) {
	scorer := &scriptedScorer{scores: map[string]float64{gatherAlpha: 0.95, gatherBeta: 0.0, gatherUnrelated: 0.01}}
	f := prefilterFixture(t, scorer)
	f.relevance, f.proofs = calibratedLedger(t), provenThreshold(t)
	application := f.app(t, prefilterPolicy(1), nil)
	result, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha."})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.FullIDs) != 0 || !strings.HasPrefix(lineOf(result.Text, gatherAlpha), "! .95") {
		t.Fatalf("full %v: a score above the relevant threshold should be a marked line, not served in full:\n%s", result.FullIDs, result.Text)
	}
	if slices.Contains(result.SummaryIDs, gatherBeta) || slices.Contains(result.SummaryIDs, gatherUnrelated) || setAsideCount(result.Text, model.SetAsideFiltered) < 2 {
		t.Fatalf("scores below the calibrated threshold should be set aside:\n%s", result.Text)
	}
	if strings.Contains(result.Text, gatherBeta) && !slices.Contains(result.SummaryIDs, gatherBeta) {
		t.Fatalf("a set-aside entry should be counted without its ID:\n%s", result.Text)
	}
}

func TestGather_PrefilterFailureLeavesEveryAffectedCandidateToJudge(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fail   map[string]bool
		all    bool
		short  bool
		status string
	}{
		{"provider down", map[string]bool{gatherAlpha: true, gatherBeta: true, gatherUnrelated: true}, true, false, "prefilter: failed"},
		{"a short answer", map[string]bool{gatherAlpha: true, gatherBeta: true, gatherUnrelated: true}, false, true, "prefilter: failed"},
		{"one call fails", map[string]bool{gatherBeta: true}, false, false, "prefilter: partial"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scorer := &scriptedScorer{fail: tc.fail, failAll: tc.all, short: tc.short, maxBatch: 1, scores: map[string]float64{gatherAlpha: 0.95, gatherBeta: 0.0, gatherUnrelated: 0.0}}
			f := prefilterFixture(t, scorer)
			f.relevance, f.proofs = calibratedLedger(t), provenThreshold(t)
			application := f.app(t, prefilterPolicy(1), nil)
			result, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha."})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(result.Text, tc.status) || !strings.Contains(result.Text, "unanswered and left to judge (") {
				t.Fatalf("the header should name the status and the unanswered count:\n%s", result.Text)
			}
			for id := range tc.fail {
				line := lineOf(result.Text, id)
				if line == "" || !strings.HasPrefix(line[1:], " ?") {
					t.Fatalf("failed candidate %s should be listed as a line, marked not judged:\n%s", id, result.Text)
				}
			}
		})
	}
}

func prefilterNote(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, "prefilter: ") {
			return line
		}
	}
	return ""
}

// The note says how many pairs the judge scored, and names the order by
// score only where a line to judge holds one.
func TestGather_PrefilterNoteNamesTheScoreOrderOnlyOverScores(t *testing.T) {
	const judge, order = "judge " + gatherJudge + " scored ", `; lines to judge run by falling score`
	for _, tc := range []struct {
		name    string
		failAll bool
		fail    map[string]bool
		note    string
	}{
		{name: "no pair scored", failAll: true, note: judge + `0 of \d+ pairs, \d+ unanswered and left to judge \(`},
		{name: "some pairs scored", fail: map[string]bool{gatherBeta: true}, note: judge + `[1-9]\d* of \d+ pairs` + order + `, 1 unanswered and left to judge \(`},
		{name: "every pair scored", note: judge + `[1-9]\d* of \d+ pairs` + order + `$`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scorer := &scriptedScorer{fail: tc.fail, failAll: tc.failAll, maxBatch: 1}
			f := prefilterFixture(t, scorer)
			application := f.app(t, prefilterPolicy(1), nil)
			result, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha."})
			if err != nil {
				t.Fatal(err)
			}
			note := prefilterNote(result.Text)
			if !regexp.MustCompile(tc.note).MatchString(note) {
				t.Errorf("the note should count the scored pairs and name the order by score only where a line holds a score: %s", note)
			}
		})
	}
}

// A scorer taking one pair per call, as chat does at the end of its
// halving, rates each candidate in a call of its own: a failed or slow
// call costs only its candidate, under a deadline of its own.
func TestGather_OnePairCallsLoseOnlyTheLostCall(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail map[string]bool
		slow map[string]bool
	}{
		{name: "one call fails", fail: map[string]bool{gatherBeta: true}},
		{name: "one call outlasts its deadline", slow: map[string]bool{gatherBeta: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inner := &scriptedScorer{fail: tc.fail, slow: tc.slow, maxBatch: 1, scores: map[string]float64{gatherAlpha: 0.95, gatherBeta: 0.0, gatherUnrelated: 0.0}}
			f := newGatherFixture(t)
			f.seed(t)
			f.prefilter = sdd.Prefilter{Scorer: llmrelevance.Bounded(inner, 200*time.Millisecond), Judge: gatherJudge}
			f.relevance, f.proofs = calibratedLedger(t), provenThreshold(t)
			application := f.app(t, prefilterPolicy(1), nil)
			result, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha."})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(result.Text, "prefilter: partial") || !strings.Contains(result.Text, ", 1 unanswered and left to judge (") {
				t.Fatalf("one lost call should cost only its candidate and leave the pass partial:\n%s", result.Text)
			}
			if !strings.HasPrefix(lineOf(result.Text, gatherAlpha), "! .95") {
				t.Fatalf("the answered calls should keep their scores:\n%s", result.Text)
			}
		})
	}
}

// calibratedLedger holds enough referenced labels by gatherJudge, all scored
// at 200, for the recall bound to hold.
func calibratedLedger(t *testing.T) *localadapter.MemoryRelevanceStore {
	t.Helper()
	var batch model.RelevanceBatch
	for i := range 189 {
		pair := model.NewRelevancePair(fmt.Sprintf("20250101-%06d-s-tac-pos", i), "20250601-000000-d-tac-sub")
		batch.Readers = append(batch.Readers, model.ReaderRecord{Pair: pair, Verdict: model.ReaderVerdict{Code: model.ReaderReferenced}})
		batch.Scores = append(batch.Scores, model.ScoreRecord{Pair: pair, Score: model.FilterScore{Judge: gatherJudge, Score: 200}})
	}
	store := localadapter.NewMemoryRelevanceStore()
	if err := store.Append(t.Context(), relevance.Encode(batch)); err != nil {
		t.Fatal(err)
	}
	return store
}

// provenThreshold holds 189 replayed checks by gatherJudge, each keeping its
// needed entry at calibratedLedger's score: a full proof of the threshold
// that moves none of its thresholds.
func provenThreshold(t *testing.T) *localadapter.MemoryProofStore {
	t.Helper()
	var records model.ProofRecords
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 189 {
		records.Replays = append(records.Replays, model.ReplayCheck{
			Subject: fmt.Sprintf("20250701-%06d-d-tac-rpl", i), Judge: gatherJudge, At: at, GraphSize: 100000,
			Candidates: []model.ReplayCandidate{{ID: fmt.Sprintf("20250102-%06d-s-tac-ned", i), Score: 200, Needed: true}},
		})
	}
	segment, err := relevance.EncodeProofs(records)
	if err != nil {
		t.Fatal(err)
	}
	store := localadapter.NewMemoryProofStore()
	if err := store.Append(t.Context(), segment); err != nil {
		t.Fatal(err)
	}
	return store
}

// lineOf returns the marked line that lists id, empty when none does.
func lineOf(text, id string) string {
	for _, line := range strings.Split(text, "\n") {
		if regexp.MustCompile(`^[! ] (\?|\.\d\d|1\.0) `).MatchString(line) && strings.Contains(line, "  "+id) {
			return line
		}
	}
	return ""
}

// setAsideCount returns the count a check gives reason, 0 when it names none.
func setAsideCount(text, reason string) int {
	for _, line := range strings.Split(text, "\n") {
		var count int
		if strings.HasSuffix(line, " "+reason) {
			_, err := fmt.Sscanf(strings.TrimSpace(line), "%d", &count)
			if err == nil {
				return count
			}
		}
	}
	return 0
}

// No set-aside returns among the lines to judge: the hiding rules rest on
// replay proofs, not on samples the agent answers.
func TestGather_ShowsNoSetAsideBlind(t *testing.T) {
	scorer := &scriptedScorer{scores: map[string]float64{gatherAlpha: 0.95}}
	f := prefilterFixture(t, scorer)
	f.relevance, f.proofs = calibratedLedger(t), provenThreshold(t)
	application := f.app(t, prefilterPolicy(1), nil)
	result, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha."})
	if err != nil {
		t.Fatal(err)
	}
	if setAsideCount(result.Text, model.SetAsideFiltered) == 0 || !slices.Equal(result.SummaryIDs, []string{gatherAlpha}) {
		t.Fatalf("every candidate below the cut should be set aside, none shown blind:\n%s", result.Text)
	}
}

// Without a proof the threshold hides nothing and the gather names what it
// would have set aside.
func TestGather_ThresholdWithoutAProofHidesNothing(t *testing.T) {
	scorer := &scriptedScorer{scores: map[string]float64{gatherAlpha: 0.95, gatherBeta: 0.0, gatherUnrelated: 0.01}}
	f := prefilterFixture(t, scorer)
	f.relevance = calibratedLedger(t)
	result, err := gather(t, f.app(t, prefilterPolicy(1), nil), sdd.GatherRequest{Draft: "A draft about alpha."})
	if err != nil {
		t.Fatal(err)
	}
	if setAsideCount(result.Text, model.SetAsideFiltered) != 0 || !slices.Contains(result.SummaryIDs, gatherBeta) || !slices.Contains(result.SummaryIDs, gatherUnrelated) {
		t.Fatalf("a threshold without a proof should set nothing aside:\n%s", result.Text)
	}
	if !regexp.MustCompile(`; the threshold holds no step to hide at and would set aside \d+`).MatchString(result.Text) {
		t.Fatalf("the prefilter note should name what the threshold would have set aside:\n%s", result.Text)
	}
	if !strings.HasPrefix(lineOf(result.Text, gatherAlpha), "! .95") {
		t.Fatalf("marking a line likely bearing hides nothing and holds without a proof:\n%s", result.Text)
	}
}

func TestGroundingStatus_ReportsTheJudgesCalibration(t *testing.T) {
	f := prefilterFixture(t, &scriptedScorer{})
	f.relevance, f.proofs = calibratedLedger(t), provenThreshold(t)
	application := f.app(t, prefilterPolicy(1), nil)
	status, err := application.GroundingStatus(t.Context(), sdd.RequestIdentity{Subject: "tester"}, gatherProject, sdd.GroundingStatusRequest{Verbose: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"judge: " + gatherJudge, "labels: 189 referenced", "thresholds: set aside below 0.784", "threshold: full · proof: 0 of 189 needed entries hidden in 189 replays", "precision: 189 of 189 live labelled pairs passed in full were referenced"} {
		if !strings.Contains(status.Text, want) {
			t.Errorf("status lacks %q:\n%s", want, status.Text)
		}
	}
}

// A judge change computes its recall bound from the stored labelled pairs once
// the new judge has scored them.
func TestUpdateGrounding_CalibratesANewJudgeFromStoredLabels(t *testing.T) {
	f := newGatherFixture(t)
	var batch model.RelevanceBatch
	subject := "20260201-000000-d-tac-sub"
	f.write(t, subject, "directive", "The subject decision.", "intent: pending\n")
	for i := range 189 {
		id := fmt.Sprintf("20260101-%02d%02d00-s-tac-pos", i/60, i%60)
		f.write(t, id, "gap", fmt.Sprintf("Referenced gap %d.", i), "")
		pair := model.NewRelevancePair(id, subject)
		batch.Readers = append(batch.Readers, model.ReaderRecord{Pair: pair, Verdict: model.ReaderVerdict{Code: model.ReaderReferenced}})
		batch.Scores = append(batch.Scores, model.ScoreRecord{Pair: pair, Score: model.FilterScore{Judge: "old:judge", Score: 220}})
	}
	store := localadapter.NewMemoryRelevanceStore()
	if err := store.Append(t.Context(), relevance.Encode(batch)); err != nil {
		t.Fatal(err)
	}
	f.relevance = store
	scorer := &scriptedScorer{scores: map[string]float64{}}
	f.prefilter = sdd.Prefilter{Scorer: scorer, Judge: "new:judge"}
	application := f.app(t, prefilterPolicy(1), nil)
	identity := sdd.RequestIdentity{Subject: "tester"}

	before, err := application.GroundingStatus(t.Context(), identity, gatherProject, sdd.GroundingStatusRequest{Verbose: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(before.Text, "unscored: 189 labelled pairs") || !strings.Contains(before.Text, "thresholds: none yet") {
		t.Fatalf("a new judge should start without thresholds and name the unscored pairs:\n%s", before.Text)
	}
	updated, err := application.UpdateGrounding(t.Context(), identity, gatherProject, sdd.GroundingUpdateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result := updated.Scored; result.Scored != 189 || scorer.calls() != 1 {
		t.Fatalf("result %+v after %d calls: one pass should score every labelled pair", result, scorer.calls())
	}
	if !strings.Contains(scorer.requests[0].Subject, "The subject decision.") {
		t.Fatal("each pair should be scored from its later entry, the one that judged it")
	}
	after, err := application.GroundingStatus(t.Context(), identity, gatherProject, sdd.GroundingStatusRequest{Verbose: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(after.Text, "thresholds: set aside below") || strings.Contains(after.Text, "unscored:") {
		t.Fatalf("after one pass the new judge should hold its bound:\n%s", after.Text)
	}
}

// A marked line whose entry the consumer already holds prints its pointer,
// and still counts as shown; opened by ID it is the way back and serves in
// full.
func TestGather_RelevantEntryTheConsumerHoldsPrintsAsItsPointer(t *testing.T) {
	scorer := &scriptedScorer{scores: map[string]float64{gatherAlpha: 0.95, gatherBeta: 0.0, gatherUnrelated: 0.01}}
	f := prefilterFixture(t, scorer)
	f.relevance, f.proofs = calibratedLedger(t), provenThreshold(t)
	application := f.app(t, prefilterPolicy(1), nil)
	held := func(id, _ string) bool { return id == gatherAlpha }
	pointer := gatherAlpha + " — The alpha entry is about alpha matters. (served in full above or in the result before)"

	result, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha.", Held: held})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Text, pointer) || strings.Contains(result.Text, "id: "+gatherAlpha) {
		t.Fatalf("a relevant entry the consumer holds should print as its pointer:\n%s", result.Text)
	}
	if !strings.Contains(result.Text, presenters.GatherWayBack) {
		t.Fatalf("the pointer should name the way back:\n%s", result.Text)
	}
	if !slices.Contains(result.SummaryIDs, gatherAlpha) {
		t.Fatalf("the pointed entry should still count as shown: %v", result.SummaryIDs)
	}

	opened, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha.", IDs: []string{gatherAlpha}, Held: held})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(opened.Text, pointer) || strings.Contains(opened.Text, "id: "+gatherAlpha) {
		t.Fatalf("an entry opened by ID that the consumer holds should print as its pointer:\n%s", opened.Text)
	}
	if !slices.Contains(opened.FullIDs, gatherAlpha) {
		t.Fatalf("the opened entry should count as read in full: %v", opened.FullIDs)
	}

	notHeld := func(string, string) bool { return false }
	reopened, err := gather(t, application, sdd.GatherRequest{Draft: "A draft about alpha.", IDs: []string{gatherAlpha}, Held: notHeld})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reopened.Text, "id: "+gatherAlpha) {
		t.Fatalf("an entry opened by ID without its proof should serve in full:\n%s", reopened.Text)
	}
}
