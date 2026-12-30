package llmops

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"strings"
	"text/template"
	"unicode"

	"github.com/networkteam/slogutils"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/llm"
)

//go:embed summary_templates/*.tmpl
var summaryTemplates embed.FS

// ErrLongFirstSentence is returned when a summary's first sentence still
// exceeds MaxFirstSentenceWords after a fresh generation and its repair call.
var ErrLongFirstSentence = errors.New("summary's first sentence is too long")

// ErrEmptySummary is returned for a summary still under MinSummaryWords words,
// such as three dots, after the repair call.
var ErrEmptySummary = errors.New("model answered with an empty summary")

// MaxFirstSentenceWords bounds the sentence brief listings render alone as the
// entry's name.
const MaxFirstSentenceWords = 25

// MinSummaryWords is the fewest words, each holding a letter or a digit, a
// summary carries; below it the summary counts as empty.
const MinSummaryWords = 3

// SummarizeResult holds the generated summary.
type SummarizeResult struct {
	Summary string
}

// Summarize generates a summary for a single entry using the LLM runner.
// Summaries are derived on demand with no staleness tracking (d-cpt-4qi), so
// this always regenerates — the caller decides when to invoke it.
// configuredLanguage is the graph's authoring language locale code from config
// (empty = English default); the summary is written in it regardless of the
// source material's language.
func Summarize(ctx context.Context, runner llm.Runner, entry *model.Entry, graph *model.Graph, configuredLanguage string) (*SummarizeResult, error) {
	req, err := RenderSummaryPrompt(entry, graph, configuredLanguage)
	if err != nil {
		return nil, fmt.Errorf("rendering summary prompt: %w", err)
	}

	summary, err := RunSummary(ctx, runner, req)
	if err != nil {
		return nil, err
	}
	return &SummarizeResult{Summary: summary}, nil
}

// RunSummary makes the call RenderSummaryPrompt rendered and returns its
// summary. An empty summary, or a first sentence over MaxFirstSentenceWords,
// gets one repair call; a first sentence the repair leaves too long gets one
// fresh generation with its own repair call.
func RunSummary(ctx context.Context, runner llm.Runner, req llm.Request) (string, error) {
	summary, words, err := generateSummary(ctx, runner, req)
	if errors.Is(err, ErrLongFirstSentence) {
		slogutils.FromContext(ctx).Info("summary's first sentence too long after the repair call, generating a fresh summary", "words", words, "limit", MaxFirstSentenceWords)
		summary, words, err = generateSummary(ctx, runner, req)
		if errors.Is(err, ErrLongFirstSentence) {
			return "", fmt.Errorf("%w: %d words after a fresh generation and its repair call, limit %d; running it again generates a new summary", ErrLongFirstSentence, words, MaxFirstSentenceWords)
		}
	}
	return summary, err
}

// generateSummary makes one call and, where its answer is empty or opens with
// a sentence over the limit, one repair call naming the defect. On
// ErrLongFirstSentence it reports the repaired first sentence's word count.
func generateSummary(ctx context.Context, runner llm.Runner, req llm.Request) (string, int, error) {
	output, err := runner.Run(ctx, req)
	if err != nil {
		return "", 0, fmt.Errorf("running summary generator: %w", err)
	}
	words, err := checkSummary(output.Text)
	if err == nil {
		return strings.TrimSpace(output.Text), 0, nil
	}

	repair, err := repairRequest(req, output.Text, err, words)
	if err != nil {
		return "", 0, err
	}
	output, err = runner.Run(ctx, repair)
	if err != nil {
		return "", 0, fmt.Errorf("running summary repair call: %w", err)
	}
	words, err = checkSummary(output.Text)
	if err != nil {
		return "", words, fmt.Errorf("after the repair call: %w", err)
	}
	return strings.TrimSpace(output.Text), 0, nil
}

// checkSummary holds an answer to the word limits, returning its first
// sentence's word count.
func checkSummary(answer string) (int, error) {
	words := len(strings.Fields(model.FirstSentence(answer, "")))
	if summaryWords(answer) < MinSummaryWords {
		return words, fmt.Errorf("%w: %q holds fewer than %d words", ErrEmptySummary, strings.TrimSpace(answer), MinSummaryWords)
	}
	if words > MaxFirstSentenceWords {
		return words, fmt.Errorf("%w: %d words, limit %d", ErrLongFirstSentence, words, MaxFirstSentenceWords)
	}
	return words, nil
}

func summaryWords(summary string) int {
	n := 0
	for _, field := range strings.Fields(summary) {
		if strings.IndexFunc(field, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0 {
			n++
		}
	}
	return n
}

// repairRequest is req with the refused answer and its defect appended.
func repairRequest(req llm.Request, answer string, defect error, words int) (llm.Request, error) {
	name := "summary_repair_user"
	if errors.Is(defect, ErrEmptySummary) {
		name = "summary_empty_repair_user"
	}
	tmpl, err := template.ParseFS(summaryTemplates, "summary_templates/*.tmpl")
	if err != nil {
		return llm.Request{}, fmt.Errorf("parsing summary templates: %w", err)
	}
	var repair strings.Builder
	err = tmpl.ExecuteTemplate(&repair, name, struct {
		Answer   string
		Words    int
		Limit    int
		MinWords int
	}{Answer: strings.TrimSpace(answer), Words: words, Limit: MaxFirstSentenceWords, MinWords: MinSummaryWords})
	if err != nil {
		return llm.Request{}, fmt.Errorf("executing %s template: %w", name, err)
	}
	req.UserPrompt += "\n\n" + strings.TrimSpace(repair.String())
	return req, nil
}

// summaryContext holds all data needed to render the summary prompt template.
type summaryContext struct {
	EntryContent   string
	RelatedEntries string
	// ConfiguredLanguage is the graph authoring language locale code from
	// config (empty = English default). Stable per repo, so the system-prompt
	// prefix stays byte-stable across a graph's captures.
	ConfiguredLanguage string
}

// RenderSummaryPrompt renders the summary prompt for an entry. Returns a
// Request with the full rendered prompt in UserPrompt; the system/user split
// is introduced when templates are refactored (see the plan decision).
func RenderSummaryPrompt(entry *model.Entry, graph *model.Graph, configuredLanguage string) (llm.Request, error) {
	sctx := &summaryContext{
		EntryContent:       FormatEntryForPrompt(entry),
		ConfiguredLanguage: configuredLanguage,
	}

	// Collect direct refs, closes, and supersedes entries.
	var parts []string
	seen := make(map[string]bool)

	addRelated := func(ids []string, relation string) {
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			e, ok := graph.ByID[id]
			if !ok {
				continue
			}
			// Use summary if available, otherwise full content. Render the
			// layer/kind/type triple (e.g. "strategic insight signal") so the
			// LLM can route on kind — carrying only the bare type would hide
			// whether a referenced signal is a gap, insight, question, etc.
			if e.Summary != "" {
				triple := e.LayerLabel()
				if e.Kind != "" {
					triple += " " + string(e.Kind)
				}
				triple += " " + e.TypeLabel()
				parts = append(parts, fmt.Sprintf("[%s] %s (ID: %s)\nSummary: %s", relation, triple, e.ID, e.Summary))
			} else {
				parts = append(parts, fmt.Sprintf("[%s] %s", relation, FormatEntryForPrompt(e)))
			}
		}
	}

	addRelated(model.RefIDs(entry.Refs), "refs")
	addRelated(entry.Closes, "closes")
	addRelated(entry.Supersedes, "supersedes")

	if len(parts) > 0 {
		sctx.RelatedEntries = strings.Join(parts, "\n\n---\n\n")
	}

	tmpl, err := template.ParseFS(summaryTemplates, "summary_templates/*.tmpl")
	if err != nil {
		return llm.Request{}, fmt.Errorf("parsing summary templates: %w", err)
	}

	var sysB, userB strings.Builder
	if err := tmpl.ExecuteTemplate(&sysB, "summary_system", sctx); err != nil {
		return llm.Request{}, fmt.Errorf("executing summary_system template: %w", err)
	}
	if err := tmpl.ExecuteTemplate(&userB, "summary_user", sctx); err != nil {
		return llm.Request{}, fmt.Errorf("executing summary_user template: %w", err)
	}

	return llm.Request{
		Purpose:      llm.PurposeSummarize,
		SystemPrompt: strings.TrimSpace(sysB.String()),
		UserPrompt:   strings.TrimSpace(userB.String()),
	}, nil
}

// FormatEntryForPrompt formats an entry as readable text for inclusion in a prompt.
//
// Refs rendering is conditional on the entry's ref shape, per d-tac-4ub:
//
//   - All-legacy (every ref has Kind == RefKindUnknown — bare-string YAML
//     fallback): render the flat `Refs: id1, id2` format. Legacy refs carry no
//     kind or desc, so the object form would only add empty `(kind: unknown)`
//     noise.
//   - Object-form (any ref carries a capturable kind): render multi-line
//     `  - id (kind: K): desc` so the LLM sees ref metadata, enabling the
//     ref-meta consistency check (see ref_meta_consistency.tmpl).
//
// Mixed entries (some refs legacy, some object) get the multi-line form —
// the presence of any object-form ref signals an entry authored under the
// new contract; rendering uniformly preserves clarity.
//
// This renders canonical (parse-resolved) ref kinds — the single form both
// pre-flight and summary generation consume.
func FormatEntryForPrompt(e *model.Entry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "ID: %s\n", e.ID)
	fmt.Fprintf(&b, "Type: %s\n", e.Type)
	fmt.Fprintf(&b, "Layer: %s\n", e.Layer)
	if e.Kind != "" {
		fmt.Fprintf(&b, "Kind: %s\n", e.Kind)
	}
	if len(e.Refs) > 0 {
		if allLegacyRefs(e.Refs) {
			fmt.Fprintf(&b, "Refs: %s\n", strings.Join(model.RefIDs(e.Refs), ", "))
		} else {
			b.WriteString("Refs:\n")
			for _, r := range e.Refs {
				fmt.Fprintf(&b, "  - %s (kind: %s)", r.ID, r.Kind)
				if r.Desc != "" {
					fmt.Fprintf(&b, ": %s", r.Desc)
				}
				b.WriteByte('\n')
			}
		}
	}
	if len(e.Closes) > 0 {
		fmt.Fprintf(&b, "Closes: %s\n", strings.Join(e.Closes, ", "))
	}
	if len(e.Supersedes) > 0 {
		fmt.Fprintf(&b, "Supersedes: %s\n", strings.Join(e.Supersedes, ", "))
	}
	if e.Confidence != "" {
		fmt.Fprintf(&b, "Confidence: %s\n", e.Confidence)
	}
	if len(e.Attachments) > 0 {
		fmt.Fprintf(&b, "Attachments: %s\n", strings.Join(e.Attachments, ", "))
	}
	fmt.Fprintf(&b, "\n%s", e.Content)
	return b.String()
}

// allLegacyRefs reports whether every ref in the slice is a legacy bare-string
// ref (Kind == RefKindUnknown). Used by FormatEntryForPrompt to fall back to
// the flat ref rendering for such entries, whose refs carry no kind/desc worth
// showing in object form.
func allLegacyRefs(refs []model.Ref) bool {
	for _, r := range refs {
		if r.Kind != model.RefKindUnknown {
			return false
		}
	}
	return true
}
