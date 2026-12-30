// Package presenters renders structured query results as text for CLI
// output. Presenters take pure data from finders plus an io.Writer and
// formatting parameters; they have no IO of their own beyond the writer.
//
// The package isolates the view layer from finders (data) and from CLI
// command plumbing — separating concerns so each can be tested in
// isolation.
package presenters

import (
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/application/types"
)

// writeEntryLine writes the entry line every listing shares, view entries and
// search hits alike; a NaN score omits the score segment.
//
// Format: `<id> <layer> <kind>? <type> [confidence: <conf>]? [intent: guiding]? [decided-by: agent]? [run-by: <participant>]? [approved-by: <participant>]? [reason-by: <who>]? (<participants>) {status: <status>}? {agent-reasoned via <root>, <n> steps}? {score: <score>}? <topics>? <summary>`
// Kind renders as a qualifier alongside layer/type — it's identity, not an
// attribute (d-cpt-omm's two-type redesign makes every entry carry a kind).
// Square brackets denote stored attributes (confidence; intent, but only its
// guiding value — pending/unspecified stay quiet and settled shows via status);
// curly braces
// denote derived attributes computed from graph relationships (d-tac-3yi);
// angle brackets denote topic membership (also derived — inline topics merged
// with annotation declarations). Participants are always present — empty is
// rendered as `()`. Status is present for signals and decisions; omitted for
// done signals (terminal). Topics are omitted entirely when the effective set
// is empty. Score is per-rendering, computed by a rank algorithm (slice 3 —
// d-tac-uww). An entry with no summary shows its body excerpt.
func writeEntryLine(w io.Writer, line types.ListedEntry, score float64) {
	var sb strings.Builder
	sb.WriteString("  ")
	sb.WriteString(line.ID)
	sb.WriteString(" ")
	sb.WriteString(line.Layer)
	if line.Kind != "" {
		sb.WriteString(" ")
		sb.WriteString(line.Kind)
	}
	sb.WriteString(" ")
	sb.WriteString(line.Type)
	if line.Confidence != "" {
		sb.WriteString(" ")
		sb.WriteString(FormatConfidence(line.Confidence))
	}
	if in := FormatIntent(model.Intent(line.Intent)); in != "" {
		sb.WriteString(" ")
		sb.WriteString(in)
	}
	if line.DecidedBy != "" {
		sb.WriteString(" [decided-by: " + line.DecidedBy + "]")
	}
	if line.RunBy != "" {
		sb.WriteString(" [run-by: " + line.RunBy + "]")
	}
	writeApprovalMark(&sb, line)
	sb.WriteString(" (")
	sb.WriteString(strings.Join(line.Participants, ", "))
	sb.WriteString(")")
	if v := statusTrailValue(line.DerivedStatus.Kind, line.DerivedStatus.By, nil); v != "" {
		sb.WriteString(" ")
		sb.WriteString("{status: " + v + "}")
	}
	if mark := FormatAgentMark(line.AgentMark); mark != "" {
		sb.WriteString(" {" + mark + "}")
	}
	if !math.IsNaN(score) {
		sb.WriteString(" ")
		sb.WriteString(FormatScore(score))
	}
	if topics := formatTopics(line.Topics); topics != "" {
		sb.WriteString(" ")
		sb.WriteString(topics)
	}
	sb.WriteString(" ")
	if line.Summary != "" {
		sb.WriteString(line.Summary)
	} else {
		sb.WriteString(line.BodyExcerpt)
	}
	sb.WriteString("\n")
	fmt.Fprint(w, sb.String())
}

// writeApprovalMark writes who approved the entry and who gave its reason
// (model.Entry.Approved).
func writeApprovalMark(sb *strings.Builder, line types.ListedEntry) {
	if line.ApprovedBy != "" {
		sb.WriteString(" [approved-by: " + line.ApprovedBy + "]")
	}
	if line.ReasonBy != "" {
		sb.WriteString(" [reason-by: " + line.ReasonBy + "]")
	}
}

// briefTitleWidth bounds the listing title on the brief line — for an untitled
// entry its first summary sentence. The remaining columns are fixed-width identity, so an
// unbounded sentence is the only thing that can push a line past a terminal.
const briefTitleWidth = 110

// writeEntryLineBrief writes the compact entry line the `brief` layout
// modifier selects: identity qualifiers plus the first summary sentence, with
// every attribute segment (confidence, intent, participants, status, score,
// topics) dropped but the authorship marks. Built for injection surfaces
// where full lines cost context without informing the decision at hand.
//
// Format: `<id> <layer> <kind>? <type> [decided-by: agent]? [approved-by: <participant>]? [reason-by: <who>]? <first summary sentence>`
func writeEntryLineBrief(w io.Writer, line types.ListedEntry) {
	var sb strings.Builder
	sb.WriteString("  ")
	sb.WriteString(line.ID)
	sb.WriteString(" ")
	sb.WriteString(line.Layer)
	if line.Kind != "" {
		sb.WriteString(" ")
		sb.WriteString(line.Kind)
	}
	sb.WriteString(" ")
	sb.WriteString(line.Type)
	if line.DecidedBy != "" {
		sb.WriteString(" [decided-by: " + line.DecidedBy + "]")
	}
	writeApprovalMark(&sb, line)
	sb.WriteString(" ")
	sb.WriteString(model.ShortTitle(line.ListingTitle, briefTitleWidth))
	sb.WriteString("\n")
	fmt.Fprint(w, sb.String())
}

// writeListedEntry writes the brief or the full entry line, unscored.
func writeListedEntry(w io.Writer, line types.ListedEntry, brief bool) {
	if brief {
		writeEntryLineBrief(w, line)
	} else {
		writeEntryLine(w, line, math.NaN())
	}
}

// hitEntry is a search hit as the entry line reads it.
func hitEntry(hit types.SearchHit) types.ListedEntry {
	e := hit.Entry
	return types.ListedEntry{
		ID: e.DisplayID, Type: string(e.Type), Kind: string(e.Kind), Layer: string(e.Layer),
		Status: statusTrailValue(e.Status.Kind, e.Status.By, nil), DerivedStatus: e.Status,
		Confidence: string(e.Confidence), Intent: string(e.Intent), Participants: e.Participants,
		DecidedBy: e.DecidedBy, RunBy: e.RunBy, ApprovedBy: e.ApprovedBy, ReasonBy: e.ReasonBy, AgentMark: e.AgentMark,
		Topics: topicLabels(e.Topics), Summary: e.Summary, BodyExcerpt: model.ShortText(e.Body, 200),
	}
}

// FormatScore renders a per-rendering rank score in curly-brace notation
// alongside the other derived-attribute segments. Three decimal places
// balance precision with line length — heat scores are typically small
// floats (a few units) and three places preserves enough resolution to
// distinguish similar entries.
func FormatScore(score float64) string {
	return fmt.Sprintf("{score: %.3f}", score)
}

// formatTopics renders an entry's effective topic labels in angle-bracket
// notation (`<label1, label2>`). Returns the empty string when the set is
// empty so callers can omit the segment entirely.
func formatTopics(labels []string) string {
	if len(labels) == 0 {
		return ""
	}
	return "<" + strings.Join(labels, ", ") + ">"
}

// FormatAgentMark names where the agent reasoning an entry rests on starts,
// as in `agent-reasoned via d-tac-agt, 2 steps`; "" for an unmarked entry or
// a chain's origin, whose decided-by says it.
func FormatAgentMark(mark *types.AgentMark) string {
	if mark == nil || mark.Hops == 0 {
		return ""
	}
	roots := make([]string, 0, len(mark.Roots))
	for _, root := range mark.Roots {
		roots = append(roots, model.ShortID(root))
	}
	steps := "steps"
	if mark.Hops == 1 {
		steps = "step"
	}
	return fmt.Sprintf("agent-reasoned via %s, %d %s", strings.Join(roots, " and "), mark.Hops, steps)
}

// FormatConfidence renders a stored confidence attribute in square-bracket notation.
func FormatConfidence(c string) string {
	return "[confidence: " + c + "]"
}

// FormatIntent renders the stored directive intent as a square-bracket
// attribute — but only for guiding, the one posture a reader cannot read off
// the derived status. Pending and unspecified stay quiet (the action-on
// default), and settled surfaces through its derived {status: settled}.
// Returns "" when no bracket should render.
func FormatIntent(in model.Intent) string {
	if in == model.IntentGuiding {
		return "[intent: guiding]"
	}
	return ""
}

// FormatStatus renders a derived status in curly-brace notation. Returns the
// empty string for StatusNone so callers can omit the attribute. Compound
// states use a space separator in the value (`closed-by <id>`) to avoid
// ambiguity with the outer `{key: value}` delimiter.
func FormatStatus(s model.Status) string {
	if s.Kind == model.StatusNone {
		return ""
	}
	if s.By != "" {
		return "{status: " + string(s.Kind) + " " + s.By + "}"
	}
	return "{status: " + string(s.Kind) + "}"
}

// formatStatusTrail renders the status segment for a ref sub-line, expanding a
// superseded target into its full supersede trail through to the live head:
// `{status: superseded-by <hop1> → … → <head>}`. SupersedePath is the resolved
// origin→head path (model.ResolveRef(...).Path()); its first element is the
// origin (the sub-line's own entry) and is dropped, so the rendered hops are
// the superseders ending at the head. When the target is not superseded
// (path length ≤ 1) this is identical to FormatStatus — only ref sub-lines,
// where a reader is traversing a reference, surface the intermediate hops;
// flat surfaces keep the head-only form.
func formatStatusTrail(s types.Status) string {
	v := statusTrailValue(s.Kind, s.By, s.SupersedePath)
	if v == "" {
		return ""
	}
	return "{status: " + v + "}"
}

// statusTrailValue is the brace-less status value shared by the
// curly-brace flat surfaces (via formatStatusTrail) and the bracket-less
// contexts — the show envelope's `status:` field and the show tree's
// `(<kind>, <status>)` slot. StatusNone (done signals) yields the empty
// string so callers omit the segment. A superseded target with a multi-hop
// trail expands to `superseded-by <hop1> → … → <head>` (the path's first
// element is the origin and is dropped); other compound states render
// `<kind> <head-id>`.
func statusTrailValue(kind types.StatusKind, by string, supersedePath []string) string {
	if kind == types.StatusNone || kind == "" {
		return ""
	}
	if kind == types.StatusSupersededBy && len(supersedePath) > 1 {
		return "superseded-by " + strings.Join(supersedePath[1:], " → ")
	}
	if by != "" {
		return string(kind) + " " + by
	}
	return string(kind)
}

// LayerOrder returns the display order for layers (strategic → process).
func LayerOrder() []model.Layer {
	return []model.Layer{
		model.LayerStrategic,
		model.LayerConceptual,
		model.LayerTactical,
		model.LayerOperational,
		model.LayerProcess,
	}
}

// GroupByLayer groups entries by layer for display. Returns a map from
// layer to entries; iterate with LayerOrder to render in canonical order.
func GroupByLayer(entries []*model.Entry) map[model.Layer][]*model.Entry {
	m := make(map[model.Layer][]*model.Entry)
	for _, e := range entries {
		m[e.Layer] = append(m[e.Layer], e)
	}
	return m
}
