package presenters

import (
	"fmt"
	"io"
	"strings"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
)

// GatherInstruction is the duty a graph check states, word for word.
const GatherInstruction = "Open every entry you would reference and every entry that could contradict the draft. Then open those that look like bearing on the topic."

// GatherRecheckInstruction is the duty a check states beside
// GatherInstruction: its lines answer the draft it ran on.
const GatherRecheckInstruction = "Whenever a change gives the draft a fundamentally different shape, run a new graph check."

// NoMeaningSearchNote is what a check without an embedding model states.
const NoMeaningSearchNote = "no search by meaning ran: no embedding model is set (embedding.provider)"

// RenderGather writes a graph check: the header, the instruction, the
// entries opened by ID in full, the lines likely bearing, in doubt and of
// lower rank, and one count per set-aside reason. Nothing is cut: every line
// prints whole.
func RenderGather(w io.Writer, result *query.GatherResult) {
	renderGather(w, result, &Repeats{Held: result.Held, Served: result.Served})
}

func renderGather(w io.Writer, result *query.GatherResult, repeats *Repeats) {
	g := result.Graph
	lines := result.Lines
	setAside := 0
	for _, group := range result.SetAside {
		setAside += len(group.IDs)
	}
	fmt.Fprintf(w, "# graph check   %d candidates · %d shown · %d set aside\n", result.Found, len(lines.Bearing)+len(lines.Doubt), setAside)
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
	if result.NoMeaningSearch {
		fmt.Fprintln(w, NoMeaningSearchNote)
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

// writeMarkedLine writes one line (markedLine). A held entry prints its
// pointer in place of ID, status and summary sentence.
func writeMarkedLine(w io.Writer, g *model.Graph, line model.Line, repeats *Repeats) {
	e := line.Entry
	if pointer, held := repeats.pointer(e); held {
		fmt.Fprintf(w, "%s  %s\n", lineMarks(line), pointer)
		return
	}
	fmt.Fprint(w, markedLine(g, line))
}

// markedLine renders one line of a reading: its marks, ID, status and first
// summary sentence, then a newer refinement.
func markedLine(g *model.Graph, line model.Line) string {
	e := line.Entry
	var b strings.Builder
	b.WriteString(lineMarks(line) + "  " + e.ID)
	if status := lineStatus(g.DerivedStatus(e)); status != "" {
		b.WriteString(" " + status)
	}
	b.WriteString("  " + e.FirstSummarySentence())
	if refiner := model.NewerRefiner(g, e.ID); refiner != "" {
		fmt.Fprintf(&b, " → refined by %s (newer)", refiner)
	}
	b.WriteString("\n")
	return b.String()
}

// lineMarks is the mark column of a line: `!` for likely bearing and `~ref`
// for one reference step from an entry the draft references.
func lineMarks(line model.Line) string {
	mark := " "
	if line.Marked {
		mark = "!"
	}
	hop := "    "
	if line.Hop {
		hop = "~ref"
	}
	return mark + " " + hop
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

func gatherLine(g *model.Graph, e *model.Entry, r *Repeats) string {
	var line strings.Builder
	line.WriteString("- ")
	if pointer, held := r.pointer(e); held {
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
	if topics := FormatTopics(g.EffectiveTopics(e)); topics != "" {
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
