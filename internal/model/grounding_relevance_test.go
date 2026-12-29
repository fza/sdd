package model_test

import (
	"slices"
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

// Every entry the reading showed ends in one state: referenced, dismissed
// with its code, opened when served in full, else dismissed implicitly; an
// entry only listed as a set-aside gets no record.
func TestCaptureRelevance_GivesEveryShownEntryOneState(t *testing.T) {
	const (
		entry     = "20261110-120000-d-tac-new"
		ref       = "20261101-120000-s-tac-ref"
		dismissed = "20261102-120000-s-tac-dis"
		opened    = "20261103-120000-s-tac-opn"
		left      = "20261104-120000-s-tac-lft"
		sample    = "20261105-120000-s-tac-aud"
		aside     = "20261106-120000-s-tac-asd"
	)
	reading := &model.Reading{}
	reading.Fold(model.ReadPayload{
		Reads:     []model.GroundingRead{{Mode: model.GroundingSemantic, IDs: []string{ref, dismissed, opened, left, sample, aside}}},
		Full:      []string{opened},
		Shown:     []string{ref, dismissed, left, sample, entry},
		Prefilter: &model.PrefilterPayload{Judge: "j", Audit: []string{sample}},
	})
	batch, err := model.CaptureRelevance(entry, reading, []string{ref}, []model.GroundingVerdict{{IDs: []string{dismissed}, Code: model.VerdictTopicOnly}})
	if err != nil {
		t.Fatal(err)
	}
	topicOnly, _ := model.VerdictReasonByte(model.VerdictTopicOnly)
	want := []model.ReaderRecord{
		{Pair: model.NewRelevancePair(entry, ref), Verdict: model.ReaderVerdict{Code: model.ReaderReferenced}},
		{Pair: model.NewRelevancePair(entry, dismissed), Verdict: model.ReaderVerdict{Code: model.ReaderDismissed, Reason: topicOnly}},
		{Pair: model.NewRelevancePair(entry, opened), Verdict: model.ReaderVerdict{Code: model.ReaderOpened}},
		{Pair: model.NewRelevancePair(entry, left), Verdict: model.ReaderVerdict{Code: model.ReaderImplicit}},
		{Pair: model.NewRelevancePair(entry, sample), Verdict: model.ReaderVerdict{Code: model.ReaderImplicit, Audit: true}},
	}
	if !slices.Equal(batch.Readers, want) {
		t.Fatalf("records %+v\nwant %+v", batch.Readers, want)
	}
}

// An audit sample of a far floor set-aside carries the floor bit beside the
// audit bit; a candidate below the floor that was no sample carries neither.
func TestRelevanceRecords_MarkAuditSamplesOfTheFloor(t *testing.T) {
	const (
		entry     = "20261110-120000-d-tac-new"
		floored   = "20261101-120000-s-tac-flr"
		threshold = "20261102-120000-s-tac-thr"
		unsampled = "20261103-120000-s-tac-uns"
	)
	reading := &model.Reading{}
	reading.Fold(model.ReadPayload{
		Reads: []model.GroundingRead{{Mode: model.GroundingSemantic, IDs: []string{floored, threshold, unsampled}}},
		Shown: []string{floored, threshold},
		Prefilter: &model.PrefilterPayload{Judge: "j", Subject: "s", Scores: map[string]uint8{floored: 3, threshold: 2, unsampled: 1},
			Below: []string{floored, unsampled}, Audit: []string{floored, threshold}},
	})
	batch, err := model.CaptureRelevance(entry, reading, []string{floored, unsampled}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ReaderRecord{
		{Pair: model.NewRelevancePair(entry, floored), Verdict: model.ReaderVerdict{Code: model.ReaderReferenced, Audit: true, Floor: true}},
		{Pair: model.NewRelevancePair(entry, unsampled), Verdict: model.ReaderVerdict{Code: model.ReaderReferenced}},
		{Pair: model.NewRelevancePair(entry, threshold), Verdict: model.ReaderVerdict{Code: model.ReaderImplicit, Audit: true}},
	}
	if !slices.Equal(batch.Readers, want) {
		t.Fatalf("records %+v\nwant %+v", batch.Readers, want)
	}
}

func TestRefPairs_PairsEachEntryWithWhatItAnswers(t *testing.T) {
	const (
		old    = "20260101-000000-d-tac-old"
		gap    = "20260101-000001-s-tac-gap"
		actor  = "20260101-000002-d-ops-act"
		newer  = "20260102-000000-d-tac-new"
		closer = "20260103-000000-s-tac-don"
	)
	g := model.NewGraph([]*model.Entry{
		{ID: old, Type: model.TypeDecision, Kind: model.KindDirective},
		{ID: gap, Type: model.TypeSignal, Kind: model.KindGap},
		{ID: actor, Type: model.TypeDecision, Kind: model.KindActor},
		{ID: newer, Type: model.TypeDecision, Kind: model.KindDirective, Refs: []model.Ref{{ID: gap}, {ID: actor}, {ID: "20250101-000000-s-tac-gon"}}, Supersedes: []string{old}},
		{ID: closer, Type: model.TypeSignal, Kind: model.KindDone, Refs: []model.Ref{{ID: gap}}, Closes: []string{newer, gap}},
		{ID: "20260104-000000-s-prc-bas", Type: model.TypeSignal, Kind: model.KindInsight, Embedded: true, Refs: []model.Ref{{ID: gap}}},
		{ID: "20260105-000000-s-tac-emb", Type: model.TypeSignal, Kind: model.KindGap, Refs: []model.Ref{{ID: "20260104-000000-s-prc-bas"}}},
	})
	want := []model.RelevancePair{model.NewRelevancePair(old, newer), model.NewRelevancePair(gap, newer), model.NewRelevancePair(gap, closer), model.NewRelevancePair(newer, closer)}
	if got := model.RefPairs(g); !slices.Equal(got, want) {
		t.Fatalf("pairs %v, want %v: each answered entry the graph holds once, no actor and no entry the binary ships", got, want)
	}
}
