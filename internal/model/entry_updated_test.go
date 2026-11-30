package model_test

import (
	"strings"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/model"
)

const updatedEntryID = "20260101-120000-s-tac-abc"

func TestEntryUpdatedRoundTrips(t *testing.T) {
	e, err := model.ParseEntry(updatedEntryID+".md", "---\ntype: signal\nlayer: tactical\nkind: gap\n---\n\nBody.\n")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(model.FormatFrontmatter(e), "updated") {
		t.Errorf("an entry sdd never rewrote should carry no updated key:\n%s", model.FormatFrontmatter(e))
	}

	e.MarkUpdated(time.Date(2026, 11, 30, 11, 30, 15, 999, time.FixedZone("CET", 3600)))
	written := model.FormatFrontmatter(e)
	if !strings.Contains(written, "\nupdated: 2026-11-30T10:30:15Z\n") {
		t.Errorf("updated should be written plain in UTC to the second:\n%s", written)
	}

	reread, err := model.ParseEntry(updatedEntryID+".md", written+"\nBody.\n")
	if err != nil {
		t.Fatal(err)
	}
	if !reread.Updated.Equal(e.Updated) {
		t.Errorf("updated should read back as written, got %v", reread.Updated)
	}
}

func TestEntryUnparseableUpdatedWarns(t *testing.T) {
	e, err := model.ParseEntry(updatedEntryID+".md", "---\ntype: signal\nlayer: tactical\nkind: gap\nupdated: yesterday\n---\n\nBody.\n")
	if err != nil {
		t.Fatalf("an unparseable updated value should not fail the parse: %v", err)
	}
	if !e.Updated.IsZero() {
		t.Errorf("an unparseable updated value should leave Updated zero, got %v", e.Updated)
	}
	var warned bool
	for _, w := range e.Warnings {
		warned = warned || w.Field == "updated"
	}
	if !warned {
		t.Errorf("an unparseable updated value should warn, got %+v", e.Warnings)
	}
}
