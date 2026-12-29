package model_test

import (
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

// A structured entry carries the hash of its stored text, so a surface tells
// a changed entry from one it served, and the pointer brief for a local entry
// only.
func TestStructuredEntryCarriesItsHashAndBrief(t *testing.T) {
	e := &model.Entry{ID: "20260101-100000-d-tac-one", Type: model.TypeDecision, Layer: model.LayerTactical, Kind: model.KindDirective,
		Summary: "Batch the reindex.", Content: "Reindex in batches."}
	g := model.NewGraph([]*model.Entry{e})

	local := g.StructuredEntry(e, "", false)
	if local.Hash == "" || local.Hash != model.EntryHash(e) {
		t.Errorf("the entry should carry the hash of its stored text, got %q", local.Hash)
	}
	if local.Brief != model.EntryBrief(e) {
		t.Errorf("a local entry should carry its pointer brief, got %q", local.Brief)
	}
	if summaryOnly := g.StructuredEntry(e, "", true); summaryOnly.Hash != local.Hash {
		t.Errorf("an entry read summary-only should carry the same hash, got %q", summaryOnly.Hash)
	}

	connected := g.StructuredEntry(e, "example.com/team/dep", false)
	if connected.Brief != "" || connected.Hash != local.Hash {
		t.Errorf("an entry of a connected repo should carry its hash and no brief, got hash %q brief %q", connected.Hash, connected.Brief)
	}

	changed := *e
	changed.Summary = "Reindex all at once."
	if g.StructuredEntry(&changed, "", false).Hash == local.Hash {
		t.Error("a changed summary should change the hash")
	}
}
