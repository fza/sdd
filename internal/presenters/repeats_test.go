package presenters_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/pkg/application/types"
)

func heldOnly(ids ...string) *presenters.Repeats {
	return &presenters.Repeats{Held: func(id, _ string) bool { return slices.Contains(ids, id) }}
}

// Every view renderer prints a held entry as its pointer and keeps the rest.
func TestRenderView_HeldEntryPrintsAsPointer(t *testing.T) {
	held := entry("20260101-100000-d-tac-hld", withKind(model.KindDirective), withParticipants("Christopher"), withSummary("Held entry."))
	other := entry("20260101-110000-d-tac-oth", withKind(model.KindDirective), withParticipants("Christopher"), withSummary("Other entry."))
	focus := entry("20260101-120000-d-prc-foc", withKind(model.KindFocus), withParticipants("Christopher"), withSummary("Held focus."))
	actor := entry("20260424-100000-s-prc-act", withKind(model.KindActor), withCanonical("Christopher"), withParticipants("Christopher"), withSummary("Held actor."))
	role := entry("20260424-110000-d-prc-rol", withKind(model.KindRole), withActor("Christopher"), withParticipants("Christopher"), withSummary("Held role."))
	g := model.NewGraph([]*model.Entry{held, other, focus, actor, role})

	cases := []struct {
		name    string
		section query.SectionResult
		held    []*model.Entry
	}{
		{"as-grouped", query.SectionResult{Render: "as-grouped", Data: model.Grouped{Field: "kind", Groups: []model.Group{{Key: "directive", Entries: []*model.Entry{held, other}}}}}, []*model.Entry{held}},
		{"as-focus-block header", query.SectionResult{Render: "as-focus-block", Data: model.FocusBlock{Focuses: []model.FocusGroup{{Focus: focus, Targets: []model.FocusTarget{{Target: other, State: model.FocusStateDriving}}}}}}, []*model.Entry{focus}},
		{"as-focus-block target", query.SectionResult{Render: "as-focus-block", Data: model.FocusBlock{Focuses: []model.FocusGroup{{Focus: focus, Targets: []model.FocusTarget{{Target: held, State: model.FocusStateDriving}, {Target: other, State: model.FocusStateDriving}}}}}}, []*model.Entry{held}},
		{"as-participants-block", query.SectionResult{Render: "as-participants-block", Data: model.ParticipantsBlock{Groups: []model.ParticipantsGroup{{Actor: actor, Roles: []*model.Entry{role}}}}}, []*model.Entry{actor, role}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ids []string
			for _, e := range tc.held {
				ids = append(ids, e.ID)
			}
			var buf bytes.Buffer
			sections := (&query.ViewResult{Graph: g, Sections: []query.SectionResult{tc.section}}).ViewSections("")
			presenters.RenderView(&buf, sections, heldOnly(ids...))
			got := buf.String()
			for _, e := range tc.held {
				if !strings.Contains(got, heldPointer(e)) {
					t.Errorf("a held entry should print as its pointer:\n%s", got)
				}
			}
			if strings.Contains(got, other.ID) && (!strings.Contains(got, "Other entry.") || strings.Contains(got, heldPointer(other))) {
				t.Errorf("an entry not held should print its own line:\n%s", got)
			}
			if !strings.Contains(got, presenters.GatherWayBack) {
				t.Errorf("a serve printing a pointer should name the way back:\n%s", got)
			}
		})
	}
}

// A held entry on a show chain prints as its pointer on the bullet.
func TestRenderShow_HeldChainEntryPrintsAsPointer(t *testing.T) {
	basis := entry("20260410-100000-s-stg-aaa", withSummary("Basis signal."))
	primary := entry("20260410-100200-d-tac-ccc", withContent("Decision on the basis."), withRefs(basis.ID))
	g := model.NewGraph([]*model.Entry{basis, primary})
	result, err := finders.New(finders.Options{}).OnGraph(g).Show(query.ShowQuery{IDs: []string{primary.ID}, UpDepth: query.DefaultUpDepth, DownDepth: query.DefaultDownDepth})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	presenters.RenderShow(&buf, result.Structured(), presenters.ShowOptions{Repeats: heldOnly(basis.ID)})
	got := buf.String()
	if !strings.Contains(got, heldPointer(basis)) {
		t.Fatalf("a held chain entry should print as its pointer:\n%s", got)
	}
	if !strings.Contains(got, "# body") || !strings.Contains(got, "Decision on the basis.") {
		t.Fatalf("the primary not held should print in full:\n%s", got)
	}
}

// A held local hit prints as its pointer; a hit without a brief, one of a
// connected repo's graph, keeps its line and citations.
func TestRenderSearch_HeldHitPrintsAsPointer(t *testing.T) {
	local := types.SearchHit{Entry: types.GraphEntry{DisplayID: "20260101-100000-d-tac-hld", Layer: "tactical", Type: "decision", Brief: "Held entry."},
		Citations: []types.SearchCitation{{Snippet: "local-snippet", IsSummary: true, Score: 0.9}}}
	remote := types.SearchHit{Entry: types.GraphEntry{DisplayID: "example.com/team/dep:20260101-110000-d-tac-rem", Layer: "tactical", Type: "decision"},
		Citations: []types.SearchCitation{{Snippet: "remote-snippet", IsSummary: true, Score: 0.8}}}
	var buf bytes.Buffer
	presenters.RenderSearch(&buf, []types.SearchHit{local, remote}, heldOnly(local.Entry.DisplayID, remote.Entry.DisplayID))
	got := buf.String()
	if !strings.Contains(got, local.Entry.DisplayID+" — Held entry. (served in full") || strings.Contains(got, "local-snippet") {
		t.Errorf("a held local hit should print as its pointer without citations:\n%s", got)
	}
	if !strings.Contains(got, "remote-snippet") || strings.Contains(got, remote.Entry.DisplayID+" — ") {
		t.Errorf("a hit without a brief should keep its line and citations:\n%s", got)
	}
}

// Every entry served in full is recorded with the body it prints; a held one
// is not, and no body carries a mark.
func TestShowText_RecordsEntriesServedInFull(t *testing.T) {
	first := types.ShownEntry{Entry: types.GraphEntry{DisplayID: "20260101-100000-d-tac-one", Type: "decision", Layer: "tactical", Kind: "directive",
		Body: "Later the reviewer and the approver merge drafts.", Brief: "First entry."}}
	held := types.ShownEntry{Entry: types.GraphEntry{DisplayID: "20260101-120000-d-tac-hld", Type: "decision", Layer: "tactical", Kind: "directive",
		Body: "Nothing more.", Brief: "The approver queue stalls."}}
	served := map[string]string{}
	r := &presenters.Repeats{
		Held:   func(id, _ string) bool { return id == held.Entry.DisplayID },
		Served: func(id, _, body string) { served[id] = body },
	}
	got := presenters.ShowText([]types.ShownEntry{first, held}, r)
	if !strings.Contains(got, first.Entry.Body) || strings.Contains(got, held.Entry.Body) {
		t.Fatalf("precondition: the first entry should print in full, the held one as its pointer:\n%s", got)
	}
	if served[first.Entry.DisplayID] != first.Entry.Body {
		t.Errorf("the entry served in full should be recorded with its body, got %q", served[first.Entry.DisplayID])
	}
	if _, ok := served[held.Entry.DisplayID]; ok {
		t.Error("a held entry should not be recorded as served in full")
	}
}

// heldPointer is the pointer an entry heldOnly holds prints as.
func heldPointer(e *model.Entry) string {
	return e.ID + " — " + model.EntryBrief(e) + " (served in full"
}

// Show and search key the no-repeat rule on the hash an entry carries: an
// entry held under another hash, one changed since it was served, prints in
// full again, and a serve records the hash it printed under.
func TestRepeats_KeyOnTheEntryHash(t *testing.T) {
	entry := types.GraphEntry{DisplayID: "20260101-100000-d-tac-one", Type: "decision", Layer: "tactical", Kind: "directive",
		Body: "The body as served.", Brief: "Served entry.", Hash: "current"}
	for _, tc := range []struct {
		name     string
		heldHash string
		held     bool
	}{
		{name: "held under its hash", heldHash: "current", held: true},
		{name: "held under an earlier hash", heldHash: "earlier"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var servedHash string
			r := &presenters.Repeats{
				Held:   func(id, hash string) bool { return id == entry.DisplayID && hash == tc.heldHash },
				Served: func(_, hash, _ string) { servedHash = hash },
			}
			shown := presenters.ShowText([]types.ShownEntry{{Entry: entry}}, r)
			if strings.Contains(shown, entry.Body) == tc.held {
				t.Errorf("show should print the body only when the entry is not held under its hash:\n%s", shown)
			}
			if !tc.held && servedHash != entry.Hash {
				t.Errorf("a serve should record the hash the entry carries, got %q", servedHash)
			}
			searched := presenters.SearchText([]types.SearchHit{{Entry: entry}}, &presenters.Repeats{Held: r.Held})
			if strings.Contains(searched, "(served in full") != tc.held {
				t.Errorf("search should print a pointer only for an entry held under its hash:\n%s", searched)
			}
		})
	}
}
