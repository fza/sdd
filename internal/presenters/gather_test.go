package presenters_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
)

// Only a line marked likely bearing owes a verdict or a reference, so a line
// in doubt comes under a heading that asks for none.
func TestRenderGather_LinesInDoubtOweNoVerdict(t *testing.T) {
	marked, doubt := entry("20260101-100000-s-tac-aaa"), entry("20260101-110000-s-tac-bbb")
	result := &query.GatherResult{
		Graph: model.NewGraph([]*model.Entry{marked, doubt}),
		Lines: model.Lines{
			Bearing: []model.Line{{Entry: marked, Marked: true}},
			Doubt:   []model.Line{{Entry: doubt}},
		},
	}
	var out bytes.Buffer
	presenters.RenderGather(&out, result)
	text := out.String()
	if !strings.Contains(text, "## likely bearing (1) — each owes a verdict or a reference\n") {
		t.Errorf("the marked lines should open under a heading that names what they owe:\n%s", text)
	}
	_, inDoubt, ok := strings.Cut(text, "## in doubt (1)\n")
	if !ok || strings.Contains(inDoubt, "owe") {
		t.Errorf("the lines in doubt should come under a heading that asks for no verdict:\n%s", text)
	}
	if strings.Contains(text, "to judge") {
		t.Errorf("the serve should not ask to judge each line:\n%s", text)
	}
}

// A line names the newer entry that refines its entry, and never which reads
// found it.
func TestRenderGather_LineNamesTheRefinementNotTheReads(t *testing.T) {
	target := &model.Entry{ID: "20260101-100000-d-tac-tgt", Type: model.TypeDecision, Kind: model.KindDirective, Summary: "The target.",
		Time: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	refining := &model.Entry{ID: "20260102-100000-d-tac-rfn", Type: model.TypeDecision, Kind: model.KindDirective, Summary: "Refines it.",
		Time: time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC), Refs: []model.Ref{{ID: target.ID, Kind: model.RefKindRefines}}}
	g := model.NewGraph([]*model.Entry{target, refining})
	var out bytes.Buffer
	presenters.RenderGather(&out, &query.GatherResult{Graph: g, Reads: []model.GroundingRead{{Mode: model.GroundingKeyword, Text: "x"}},
		Lines: model.Lines{Doubt: []model.Line{{Entry: target}}}})
	_, inDoubt, _ := strings.Cut(out.String(), "## in doubt (1)\n")
	if !strings.Contains(inDoubt, "refined by "+refining.ID) {
		t.Errorf("the line should name the newer refinement:\n%s", out.String())
	}
	if strings.Contains(inDoubt, "found by") || strings.Contains(inDoubt, "keyword") {
		t.Errorf("the line should not say which reads found the entry:\n%s", out.String())
	}
}
