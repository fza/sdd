package model_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/model"
)

func lineCandidates(ids ...string) []*model.Entry {
	var candidates []*model.Entry
	for _, id := range ids {
		candidates = append(candidates, &model.Entry{ID: id})
	}
	return candidates
}

func lineIDs(lines []model.Line) []string {
	var out []string
	for _, line := range lines {
		out = append(out, line.Entry.ID)
	}
	return out
}

// The first candidates carry the mark in their given order and the rest stand
// in doubt, a done entry behind every other.
func TestPlaceLines_MarksTheFirstLines(t *testing.T) {
	candidates := lineCandidates("done", "a", "b", "c", "d", "e", "f", "g")
	candidates[0].Kind = model.KindDone
	placed := model.PlaceLines(candidates, nil, model.FallbackMarks)
	if got := lineIDs(placed.Bearing); !slices.Equal(got, []string{"a", "b", "c", "d", "e"}) {
		t.Fatalf("marked %v: the first five lines should carry the mark, done entries passed over", got)
	}
	if got := lineIDs(placed.Doubt); !slices.Equal(got, []string{"f", "g", "done"}) {
		t.Fatalf("doubt %v: the rest should follow in order, the done entry last", got)
	}
	for _, line := range placed.Bearing {
		if !line.Marked {
			t.Fatalf("%s: a line likely bearing should carry the mark", line.Entry.ID)
		}
	}
	for _, line := range placed.Doubt {
		if line.Marked {
			t.Fatalf("%s: a line in doubt should carry no mark", line.Entry.ID)
		}
	}
	if got := placed.MarkedIDs(); !slices.Equal(got, []string{"a", "b", "c", "d", "e"}) {
		t.Fatalf("marked IDs %v: they should name the lines likely bearing", got)
	}
	if got := placed.Shown(); !slices.Equal(got, []string{"a", "b", "c", "d", "e", "f", "g", "done"}) {
		t.Fatalf("shown %v: the bearing and doubt lines should count as shown", got)
	}
}

func TestPlaceLines_MarksNoLineWhereNoneIsAsked(t *testing.T) {
	placed := model.PlaceLines(lineCandidates("a", "b"), nil, 0)
	if len(placed.Bearing) != 0 || !slices.Equal(lineIDs(placed.Doubt), []string{"a", "b"}) {
		t.Fatalf("bearing %v, doubt %v: every line should stand in doubt", lineIDs(placed.Bearing), lineIDs(placed.Doubt))
	}
}

// The entries in doubt show as at most 100 lines, then at most 300 lower
// ranks, and the rest are counted.
func TestPlaceLines_LimitsTheEntriesInDoubt(t *testing.T) {
	var ids []string
	for i := range 450 {
		ids = append(ids, fmt.Sprintf("c%04d", i))
	}
	for _, marks := range []int{0, model.FallbackMarks} {
		t.Run(fmt.Sprintf("%d marks", marks), func(t *testing.T) {
			placed := model.PlaceLines(lineCandidates(ids...), nil, marks)
			if len(placed.Bearing) != marks || len(placed.Doubt) != 100 || len(placed.Lower) != 300 {
				t.Fatalf("%d marked, %d lines and %d titles: the limits should hold", len(placed.Bearing), len(placed.Doubt), len(placed.Lower))
			}
			if !slices.Equal(placed.Counted, ids[marks+400:]) {
				t.Fatalf("%d counted: what passes the title limit should be counted", len(placed.Counted))
			}
		})
	}
}

// A hop keeps its flag on every class.
func TestPlaceLines_FlagsHops(t *testing.T) {
	placed := model.PlaceLines(lineCandidates("near", "far", "doubt-near"), map[string]bool{"near": true, "doubt-near": true}, 1)
	if !placed.Bearing[0].Hop {
		t.Fatal("the marked line should keep its hop flag")
	}
	if placed.Doubt[0].Hop || !placed.Doubt[1].Hop {
		t.Fatalf("doubt %+v: only the entry one step away should carry the flag", placed.Doubt)
	}
}

func TestNewerRefiner_NamesTheNewestLiveRefiner(t *testing.T) {
	const (
		base    = "20260101-000000-d-tac-bas"
		older   = "20251231-000000-d-tac-old"
		refines = "20260102-000000-d-tac-ref"
		newest  = "20260103-000000-d-tac-nwe"
		retired = "20260104-000000-d-tac-ret"
		closer  = "20260105-000000-s-tac-cls"
		cites   = "20260106-000000-d-tac-cit"
	)
	at := func(id string) model.Entry {
		stamp, err := time.Parse("20060102-150405", id[:15])
		if err != nil {
			t.Fatal(err)
		}
		return model.Entry{ID: id, Type: model.TypeDecision, Kind: model.KindPlan, Time: stamp}
	}
	entry := func(id string, refs ...model.Ref) *model.Entry {
		e := at(id)
		e.Refs = refs
		return &e
	}
	refining := model.Ref{ID: base, Kind: model.RefKindRefines}
	closing := entry(closer)
	closing.Type, closing.Kind, closing.Closes = model.TypeSignal, model.KindDone, []string{retired}
	g := model.NewGraph([]*model.Entry{
		entry(base), entry(older, refining), entry(refines, refining), entry(newest, refining), entry(retired, refining), closing,
		entry(cites, model.Ref{ID: base, Kind: model.RefKindBuildsOn}),
	})
	if got := model.NewerRefiner(g, base); got != newest {
		t.Fatalf("refiner %q: the newest live entry refining the base should be named", got)
	}
	if got := model.NewerRefiner(g, cites); got != "" {
		t.Fatalf("refiner %q: an entry nobody refines should name none", got)
	}
}

func TestRefHops_TakesBothDirections(t *testing.T) {
	g := model.NewGraph([]*model.Entry{
		{ID: "target", Refs: []model.Ref{{ID: "out"}}},
		{ID: "out"},
		{ID: "in", Refs: []model.Ref{{ID: "target"}}},
		{ID: "far", Refs: []model.Ref{{ID: "in"}}},
	})
	hops := model.RefHops(g, []string{"target"})
	if !hops["out"] || !hops["in"] || hops["far"] {
		t.Fatalf("hops %v: one reference step in either direction, no further", hops)
	}
}
