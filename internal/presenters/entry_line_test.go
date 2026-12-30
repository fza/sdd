package presenters_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
)

// Format contract (d-tac-3yi, refined during implementation dialogue):
// `<id> <layer> <kind>? <type> [confidence: <conf>]? (<participants>) {status: <s>}? <summary>`
// Kind renders as a qualifier alongside layer/type (identity, not attribute).
// Square brackets = stored attrs (confidence); curly braces = derived attrs.

func TestEntryLine_DecisionPlan(t *testing.T) {
	e := entry("20260416-151058-d-tac-n6y",
		withKind(model.KindPlan),
		withConfidence("medium"),
		withParticipants("Christopher", "Claude"),
		withSummary("Add background sync awareness"))
	g := model.NewGraph([]*model.Entry{e})
	got := renderEntryLine(e, g)
	want := "  20260416-151058-d-tac-n6y tactical plan decision [confidence: medium] (Christopher, Claude) {status: active} Add background sync awareness\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEntryLine_DecisionDirectiveDefault(t *testing.T) {
	// entry() helper defaults decisions to KindDirective when no withKind is passed.
	e := entry("20260416-151058-d-tac-xyz",
		withConfidence("high"),
		withParticipants("Christopher", "Claude"),
		withSummary("A directive decision"))
	g := model.NewGraph([]*model.Entry{e})
	got := renderEntryLine(e, g)
	want := "  20260416-151058-d-tac-xyz tactical directive decision [confidence: high] (Christopher, Claude) {status: active} A directive decision\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEntryLine_GuidingDirectiveShowsIntent(t *testing.T) {
	// guiding is the one posture a reader cannot infer from status, so it
	// renders an explicit [intent: guiding] bracket; status stays active.
	e := entry("20260416-151058-d-stg-gid",
		withConfidence("medium"),
		withIntent(model.IntentGuiding),
		withParticipants("Christopher", "Claude"),
		withSummary("A standing directive"))
	g := model.NewGraph([]*model.Entry{e})
	got := renderEntryLine(e, g)
	want := "  20260416-151058-d-stg-gid strategic directive decision [confidence: medium] [intent: guiding] (Christopher, Claude) {status: active} A standing directive\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEntryLine_PendingDirectiveStaysQuiet(t *testing.T) {
	// pending is the action-on default — no bracket, status active.
	e := entry("20260416-151058-d-tac-pen",
		withConfidence("high"),
		withIntent(model.IntentPending),
		withParticipants("Christopher"),
		withSummary("Work to do"))
	g := model.NewGraph([]*model.Entry{e})
	got := renderEntryLine(e, g)
	want := "  20260416-151058-d-tac-pen tactical directive decision [confidence: high] (Christopher) {status: active} Work to do\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEntryLine_SettledDirectiveShowsViaStatus(t *testing.T) {
	// settled carries no bracket — it surfaces through {status: settled}.
	e := entry("20260416-151058-d-tac-set",
		withConfidence("high"),
		withIntent(model.IntentSettled),
		withParticipants("Christopher"),
		withSummary("Born terminal"))
	g := model.NewGraph([]*model.Entry{e})
	got := renderEntryLine(e, g)
	want := "  20260416-151058-d-tac-set tactical directive decision [confidence: high] (Christopher) {status: settled} Born terminal\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEntryLine_SignalGapDefault(t *testing.T) {
	// entry() helper defaults signals to KindGap.
	e := entry("20260416-190732-s-prc-omw",
		withConfidence("high"),
		withParticipants("Christopher", "Claude"),
		withSummary("Participant names are inconsistent"))
	g := model.NewGraph([]*model.Entry{e})
	got := renderEntryLine(e, g)
	want := "  20260416-190732-s-prc-omw process gap signal [confidence: high] (Christopher, Claude) {status: open} Participant names are inconsistent\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEntryLine_EmptyParticipants(t *testing.T) {
	// Empty participants still render `()` so the field is uniformly present.
	e := entry("20260407-144751-s-ops-gn0",
		withSummary("A signal with no participants recorded"))
	g := model.NewGraph([]*model.Entry{e})
	got := renderEntryLine(e, g)
	want := "  20260407-144751-s-ops-gn0 operational gap signal () {status: open} A signal with no participants recorded\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEntryLine_ClosedSignal(t *testing.T) {
	sig := entry("20260416-190732-s-prc-omw",
		withConfidence("high"),
		withParticipants("Christopher", "Claude"),
		withSummary("A closed signal"))
	closer := entry("20260417-093934-s-prc-fxn",
		withKind(model.KindDone),
		withCloses(sig.ID),
		withParticipants("Christopher"),
		withSummary("The closing done signal"))
	g := model.NewGraph([]*model.Entry{sig, closer})
	got := renderEntryLine(sig, g)
	want := "  20260416-190732-s-prc-omw process gap signal [confidence: high] (Christopher, Claude) {status: closed-by 20260417-093934-s-prc-fxn} A closed signal\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEntryLine_SupersededDecision(t *testing.T) {
	old := entry("20260410-100000-d-prc-old",
		withConfidence("medium"),
		withParticipants("Christopher"),
		withSummary("A superseded decision"))
	newer := entry("20260411-100000-d-prc-new",
		withSupersedes(old.ID),
		withParticipants("Christopher"),
		withSummary("The replacement"))
	g := model.NewGraph([]*model.Entry{old, newer})
	got := renderEntryLine(old, g)
	want := "  20260410-100000-d-prc-old process directive decision [confidence: medium] (Christopher) {status: superseded-by 20260411-100000-d-prc-new} A superseded decision\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func renderEntryLine(e *model.Entry, g *model.Graph) string {
	return renderAsList(g, model.FlatList{Entries: []*model.Entry{e}}, false)
}

func renderScoredEntryLine(e *model.Entry, g *model.Graph, score float64) string {
	return renderAsList(g, model.FlatList{Entries: []*model.Entry{e}, Scores: []float64{score}}, false)
}

// renderAsList renders the entries as the one as-list section of a view.
func renderAsList(g *model.Graph, flat model.FlatList, brief bool) string {
	result := &query.ViewResult{Graph: g, Sections: []query.SectionResult{{Render: "as-list", Data: flat, Brief: brief}}}
	var buf bytes.Buffer
	presenters.RenderView(&buf, result.ViewSections(""), nil)
	return buf.String()
}

func renderBriefEntryLine(e *model.Entry, g *model.Graph) string {
	return renderAsList(g, model.FlatList{Entries: []*model.Entry{e}}, true)
}

func TestEntryLineWithScore(t *testing.T) {
	// Score injection lands as `{score: X.XXX}` between status and
	// topics. Curly braces because score is per-rendering computed —
	// adjacent to status, the other graph-derived segment.
	e := entry("20260416-151058-d-tac-n6y",
		withKind(model.KindPlan),
		withConfidence("medium"),
		withParticipants("Christopher", "Claude"),
		withSummary("Add background sync awareness"))
	g := model.NewGraph([]*model.Entry{e})

	got := renderScoredEntryLine(e, g, 4.572)
	want := "  20260416-151058-d-tac-n6y tactical plan decision [confidence: medium] (Christopher, Claude) {status: active} {score: 4.572} Add background sync awareness\n"
	if got != want {
		t.Errorf("EntryLineWithScore mismatch:\n  got:  %q\n  want: %q", got, want)
	}
}

func TestEntryLineWithScore_Zero(t *testing.T) {
	// Score of 0 still renders — distinct from "no score". The score
	// segment appears whenever EntryLineWithScore is called.
	e := entry("20260101-100000-d-tac-zer",
		withKind(model.KindDirective),
		withParticipants("Christopher"),
		withSummary("zero score entry"))
	g := model.NewGraph([]*model.Entry{e})

	got := renderScoredEntryLine(e, g, 0)
	want := "  20260101-100000-d-tac-zer tactical directive decision (Christopher) {status: active} {score: 0.000} zero score entry\n"
	if got != want {
		t.Errorf("EntryLineWithScore zero mismatch:\n  got:  %q\n  want: %q", got, want)
	}
}

// The first sentence is the entry's name on a brief line, and a sentence
// written as a paragraph would push the identity columns off the terminal.
func TestEntryLineBrief_CapsTheTitle(t *testing.T) {
	long := "This entry commits to a very long and thoroughly qualified statement that keeps adding clauses well past the point where a reader scanning a list has stopped reading it entirely."
	e := entry("20260410-100000-s-tac-aaa", withSummary(long))
	g := model.NewGraph([]*model.Entry{e})

	line := renderBriefEntryLine(e, g)

	if !strings.Contains(line, "…") {
		t.Errorf("a cut title should say it was cut: %q", line)
	}
	if len([]rune(strings.TrimSpace(line))) > 200 {
		t.Errorf("brief line should stay bounded, got %d runes: %q", len([]rune(line)), line)
	}
}

// A short first sentence passes through whole, with no cut marker.
func TestEntryLineBrief_LeavesAShortTitleWhole(t *testing.T) {
	e := entry("20260410-100000-s-tac-aaa", withSummary("Graph commits follow the graph's repository."))
	g := model.NewGraph([]*model.Entry{e})

	line := renderBriefEntryLine(e, g)

	if !strings.Contains(line, "Graph commits follow the graph's repository.") {
		t.Errorf("short title should render whole: %q", line)
	}
	if strings.Contains(line, "…") {
		t.Errorf("nothing was cut, so no marker belongs: %q", line)
	}
}

func TestEntryLineBrief_NamesATitledEntryByItsTitle(t *testing.T) {
	cases := []struct {
		name  string
		title string
		want  string
	}{
		{name: "titled", title: "Graph commit placement", want: "  20260410-100000-s-tac-aaa tactical gap signal Graph commit placement\n"},
		{name: "untitled", want: "  20260410-100000-s-tac-aaa tactical gap signal This gap observes that graph commits follow the graph's repository.\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := entry("20260410-100000-s-tac-aaa", withSummary("This gap observes that graph commits follow the graph's repository. It names the cause."))
			e.Title = tc.title
			g := model.NewGraph([]*model.Entry{e})

			result := &query.ViewResult{Graph: g, Sections: []query.SectionResult{{Render: "as-list", Brief: true, Data: model.FlatList{Entries: []*model.Entry{e}}}}}
			var buf bytes.Buffer
			presenters.RenderView(&buf, result.ViewSections(""), nil)
			if got := buf.String(); got != tc.want {
				t.Errorf("a brief line should name the entry by its title, an untitled one by its first summary sentence, got %q", got)
			}
		})
	}
}
