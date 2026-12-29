package presenters

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
)

// GatherInstruction is the duty a graph check states, word for word.
const GatherInstruction = "Open every entry you would reference and every entry that could contradict the draft. Then open those that look like bearing on the topic."

// GatherRecheckInstruction is the duty a check states beside
// GatherInstruction: the judgements a capture keeps answer earlier drafts.
const GatherRecheckInstruction = "Whenever a change gives the draft a fundamentally different shape, run a new graph check. Pass rejudge to have every candidate judged again against the draft as it stands."

// NoMeaningSearchNote is what a check without an embedding model states.
const NoMeaningSearchNote = "no search by meaning ran: no embedding model is set (embedding.provider)"

// RenderGather writes a graph check: the header, the instruction, the
// entries opened by ID in full, the lines likely bearing, in doubt and of
// lower rank, and one count per set-aside reason. Nothing is cut: every line
// prints whole.
func RenderGather(w io.Writer, result *query.GatherResult) {
	renderGather(w, result, &Repeats{Held: result.Held, Served: result.Served, Graph: result.Graph})
}

func renderGather(w io.Writer, result *query.GatherResult, repeats *Repeats) {
	g := result.Graph
	lines := result.Lines
	setAside := 0
	for _, group := range result.SetAside {
		setAside += len(group.IDs)
	}
	fmt.Fprintf(w, "# graph check   %d candidates · judged %d of %d · %d shown · %d set aside\n", result.Found, result.Judged, result.Found, len(lines.Bearing)+len(lines.Doubt), setAside)
	fmt.Fprintln(w)
	var reads []string
	for _, read := range result.Reads {
		if read.Mode != model.GroundingOpened {
			reads = append(reads, fmt.Sprintf("%s %d", gatherReadLabel(read), len(read.IDs)))
		}
	}
	if len(reads) > 0 {
		fmt.Fprintf(w, "reads: %s\n", strings.Join(reads, " · "))
	}
	if result.Corpus != nil {
		fmt.Fprintf(w, "corpus: %s live, mark %s\n", entryCount(result.Corpus.Count), shortHash(result.Corpus.Hash))
	}
	prefilter := result.Prefilter
	if prefilter == "" {
		prefilter = model.PrefilterOff
	}
	if result.PrefilterNote != "" {
		prefilter += ": " + result.PrefilterNote
	}
	fmt.Fprintf(w, "prefilter: %s\n", prefilter)
	if result.NoMeaningSearch {
		fmt.Fprintln(w, NoMeaningSearchNote)
	}
	if result.Shortfall != nil {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "# judged too few")
		fmt.Fprintln(w)
		fmt.Fprintln(w, JudgeShortfallText(*result.Shortfall))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, GatherInstruction+" Open entries with gather ids, several in one call.")
	fmt.Fprintln(w, GatherRecheckInstruction)

	wayBackShown := false
	if result.Opened != nil && len(result.Opened.Groups) > 0 {
		entries := result.Opened.Structured()
		fmt.Fprintln(w)
		fmt.Fprintf(w, "## opened (%d)\n", len(entries))
		fmt.Fprintln(w)
		RenderShow(w, entries, ShowOptions{Repeats: repeats})
		wayBackShown = repeats.Pointed()
	}

	if len(lines.Bearing) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "## likely bearing (%d) — each owes a verdict or a reference\n", len(lines.Bearing))
		for _, line := range lines.Bearing {
			writeMarkedLine(w, g, line, repeats)
		}
	}
	if len(lines.Doubt) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "## in doubt (%d)\n", len(lines.Doubt))
		for _, line := range lines.Doubt {
			writeMarkedLine(w, g, line, repeats)
		}
	}
	if len(lines.Lower) > 0 || len(lines.Counted) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "## lower ranks (%d)\n", len(lines.Lower))
		for _, line := range lines.Lower {
			fmt.Fprintf(w, "  %s  %s\n", line.Entry.ID, line.Entry.FirstSummarySentence())
		}
		if len(lines.Counted) > 0 {
			fmt.Fprintf(w, "  +%d more, not listed\n", len(lines.Counted))
		}
	}
	if !wayBackShown {
		repeats.WriteWayBack(w)
	}

	if setAside > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "## set aside (%d)\n", setAside)
		for _, group := range result.SetAside {
			fmt.Fprintf(w, "  %d %s\n", len(group.IDs), group.Reason)
		}
	}
}

// topicPathLabels is each topic path in its label form.
func topicPathLabels(paths []model.TopicPath) []string {
	labels := make([]string, 0, len(paths))
	for _, path := range paths {
		labels = append(labels, path.String())
	}
	return labels
}

// CheckPage is a later page of a graph check, built when asked for: the
// lines a late score marks as likely bearing, the held lines in doubt and
// of lower rank it serves, how many held lines a late score set aside, and how
// many the check counts without listing.
type CheckPage struct {
	Number   int
	Late     []model.Line
	Doubt    []model.Line
	Lower    []model.Line
	SetAside int
	Counted  int
}

// RenderCheckPage writes a later page of a graph check. Nothing is cut.
func RenderCheckPage(w io.Writer, g *model.Graph, page CheckPage, repeats *Repeats) {
	fmt.Fprintf(w, "# graph check, page %d   %d shown\n", page.Number, len(page.Late)+len(page.Doubt)+len(page.Lower))
	if len(page.Late) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "## likely bearing, scored since the last page (%d) — each owes a verdict or a reference\n", len(page.Late))
		for _, line := range page.Late {
			writeMarkedLine(w, g, line, repeats)
		}
	}
	if len(page.Doubt) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "## in doubt (%d)\n", len(page.Doubt))
		for _, line := range page.Doubt {
			writeMarkedLine(w, g, line, repeats)
		}
	}
	if len(page.Lower) > 0 || page.Counted > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "## lower ranks (%d)\n", len(page.Lower))
		for _, line := range page.Lower {
			fmt.Fprintf(w, "  %s  %s\n", line.Entry.ID, line.Entry.FirstSummarySentence())
		}
		if page.Counted > 0 {
			fmt.Fprintf(w, "  +%d more, not listed\n", page.Counted)
		}
	}
	repeats.WriteWayBack(w)
	if page.SetAside > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "## set aside since the last page (%d)\n", page.SetAside)
		fmt.Fprintf(w, "  %d %s\n", page.SetAside, model.SetAsideFiltered)
	}
}

// writeMarkedLine writes one line (MarkedLine). A held entry prints its
// pointer in place of ID, status and summary sentence.
func writeMarkedLine(w io.Writer, g *model.Graph, line model.Line, repeats *Repeats) {
	e := line.Entry
	if pointer, held := repeats.pointer(e.ID, model.EntryBrief(e)); held {
		fmt.Fprintf(w, "%s  %s\n", LineMarks(line), pointer)
		return
	}
	fmt.Fprint(w, MarkedLine(g, line, ""))
}

// MarkedLine renders one line of a reading: its marks, ID, status and first
// summary sentence, a newer refinement and the note after a dash.
func MarkedLine(g *model.Graph, line model.Line, note string) string {
	e := line.Entry
	var b strings.Builder
	b.WriteString(LineMarks(line) + "  " + e.ID)
	if status := lineStatus(g.DerivedStatus(e)); status != "" {
		b.WriteString(" " + status)
	}
	b.WriteString("  " + e.FirstSummarySentence())
	if refiner := model.NewerRefiner(g, e.ID); refiner != "" {
		fmt.Fprintf(&b, " → refined by %s (newer)", refiner)
	}
	if note != "" {
		b.WriteString(" — " + note)
	}
	b.WriteString("\n")
	return b.String()
}

// LineMarks is the mark column of a line: `!` for likely bearing, the
// judge's score or `?` for not judged, and `~ref` for one reference step
// from an entry the draft references.
func LineMarks(line model.Line) string {
	mark := " "
	if line.Marked {
		mark = "!"
	}
	score := "?  "
	if line.Score != nil {
		score = LineScore(*line.Score)
	}
	hop := "    "
	if line.Hop {
		hop = "~ref"
	}
	return mark + " " + score + " " + hop
}

// LineScore writes a judge's score in two decimals without the leading zero.
func LineScore(score float64) string {
	text := fmt.Sprintf("%.2f", score)
	if strings.HasPrefix(text, "0.") {
		return text[1:]
	}
	return "1.0"
}

func lineStatus(s model.Status) string {
	if s.Kind == model.StatusNone {
		return ""
	}
	if s.By != "" {
		return "{" + string(s.Kind) + " " + s.By + "}"
	}
	return "{" + string(s.Kind) + "}"
}

// RenderLateEntries writes the entries that landed after the assemble check
// as brief lines, one each, nothing cut; an entry held reports in full
// prints as its pointer.
func RenderLateEntries(w io.Writer, g *model.Graph, late []*model.Entry, repeats *Repeats) {
	for _, e := range late {
		fmt.Fprintln(w, gatherLine(g, e, repeats))
	}
	repeats.WriteWayBack(w)
}

// GatherPointer is the pointer a held entry prints as.
func GatherPointer(e *model.Entry) string {
	return pointerText(e.ID, model.EntryBrief(e))
}

func gatherLine(g *model.Graph, e *model.Entry, r *Repeats) string {
	var line strings.Builder
	line.WriteString("- ")
	if pointer, held := r.pointer(e.ID, model.EntryBrief(e)); held {
		line.WriteString(pointer)
		return line.String()
	}
	fmt.Fprintf(&line, "%s (%s %s %s)", e.ID, e.Kind, e.LayerLabel(), e.TypeLabel())
	if status := FormatStatus(g.DerivedStatus(e)); status != "" {
		line.WriteString(" ")
		line.WriteString(status)
	}
	line.WriteString(" — ")
	line.WriteString(model.EntryBrief(e))
	if topics := formatTopics(topicPathLabels(g.EffectiveTopics(e))); topics != "" {
		line.WriteString(" ")
		line.WriteString(topics)
	}
	return line.String()
}

func gatherReadLabel(read model.GroundingRead) string {
	switch read.Mode {
	case model.GroundingSemantic:
		if read.Text == "" {
			return "semantic, the draft's own text"
		}
		return fmt.Sprintf("semantic %q", read.Text)
	case model.GroundingKeyword:
		return fmt.Sprintf("keyword %q", read.Text)
	case model.GroundingListing:
		return fmt.Sprintf("listing topic(%s)", read.Text)
	case model.GroundingOpened:
		return "opened " + strings.Join(read.IDs, ", ")
	case model.GroundingNew:
		return "new since the reading began"
	}
	return string(read.Mode)
}

func entryCount(n int) string {
	if n == 1 {
		return "1 entry"
	}
	return fmt.Sprintf("%d entries", n)
}

func shortHash(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}

// JudgeShortfallText says how many candidates a check's judge scored of how
// many, why it scored too few, and how the check goes on: the choice the
// agent puts to the person, or, without a person, the agent judging from
// the lines. It suggests `sdd grounding update` only where the judge lacks
// a recall stage its labelled pairs would give.
func JudgeShortfallText(s model.JudgeShortfall) string {
	target := model.JudgeTarget(s.Listed, s.Minimum)
	var b strings.Builder
	fmt.Fprintf(&b, "Only %d of %d judged, below the %d the check waits for: ", s.Judged, s.Listed, target)
	switch s.Cause {
	case model.ShortfallFailed:
		fmt.Fprintf(&b, "the judge failed (%s).", strings.Join(s.Failures, "; "))
	case model.ShortfallCalibrating:
		fmt.Fprintf(&b, "background calibration is scoring with the judge, %d of %d pairs scored.", s.CalibrationScored, s.CalibrationOf)
	case model.ShortfallUncalibrated:
		stage := "no recall stage"
		if s.Stage > 0 {
			stage = fmt.Sprintf("recall stage %.2f", s.Stage)
		}
		fmt.Fprintf(&b, "the judge holds %s", stage)
		if s.Reachable > s.Stage {
			fmt.Fprintf(&b, ", and its %d unscored labelled pairs would give %.2f", s.Unscored, s.Reachable)
		}
		b.WriteString("; `sdd grounding update` calibrates it.")
	default:
		fmt.Fprintf(&b, "the judge answers, but too slowly for the list within %s.", s.Waited.Round(time.Second))
	}
	b.WriteString("\n")
	if s.Unattended {
		b.WriteString("No person is at this check to choose: judge the lines yourself.")
		return b.String()
	}
	fmt.Fprintf(&b, "Put the choice to the person: wait until %d are judged (call gather again with the same searches and wait), or go on and judge the lines yourself.", target)
	return b.String()
}
