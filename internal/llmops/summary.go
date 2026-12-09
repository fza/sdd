package llmops

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"text/template"
	"unicode"

	"github.com/networkteam/slogutils"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/secrets"
	"github.com/networkteam/sdd/pkg/llm"
)

//go:embed summary_templates/*.tmpl
var summaryTemplates embed.FS

// ErrDescribed is returned by NewDescription for an entry that already holds
// a title and a summary and is not to be regenerated.
var ErrDescribed = errors.New("entry already holds a title and a summary")

// ErrLongFirstSentence is returned when a summary's first sentence still
// exceeds MaxFirstSentenceWords after the one repair call.
var ErrLongFirstSentence = errors.New("summary's first sentence is too long")

// ErrEmptySummary is returned for a summary of fewer than MinSummaryWords
// words, such as three dots, after the one repair call.
var ErrEmptySummary = errors.New("summary answer carries an empty summary")

// MaxFirstSentenceWords bounds the sentence brief listings render alone as the
// entry's name. Above it the sentence is a paragraph, the lede-stuffing failure
// the summary contract exists to prevent.
const MaxFirstSentenceWords = 25

// MinSummaryWords is the fewest words, each holding a letter or a digit, a
// summary carries; below it the summary counts as empty.
const MinSummaryWords = 3

// DescriptionResult holds what a description call generated. A title-only
// answer leaves Summary empty: the stored summary stays as it is, since it may
// have been corrected by hand. A summary-only answer leaves Title empty.
type DescriptionResult struct {
	Title   string
	Summary string
	// refused is a first answer's title CheckTitle refused; Title stays
	// empty and Retitle re-runs the title once, naming the refusal.
	refused *refusedTitle
}

type refusedTitle struct {
	title string
	err   error
}

// Description is the one call that writes an entry's summary, its title when
// the entry has none, or both, so an untitled entry costs no extra call for
// its title. Rendering it is separate from running it so a caller can render
// under its graph lock and run the call outside it.
type Description struct {
	Request       llm.Request
	titleOnly     bool
	summaryOnly   bool
	entry         *model.Entry
	graph         *model.Graph
	language      string
	similarTitles []string
	// rerun marks Retitle's re-run: a title it writes that CheckTitle refuses
	// fails the call, since no further re-run follows.
	rerun bool
}

// NewDescription chooses the call an entry needs: with no summary, or with
// regenerate set, the summary call over the full entry, paired with its title
// when it has none; with a summary but no title, the title-only call over the
// stored summary. A stored title is kept: a caller replacing it passes the
// entry without it. configuredLanguage is the
// graph's authoring language locale code (empty = English default). similarTitles are the titles of the entries nearest the
// entry's body, which the new title must not conflict with.
func NewDescription(entry *model.Entry, graph *model.Graph, configuredLanguage string, regenerate bool, similarTitles []string) (*Description, error) {
	d := &Description{entry: entry, graph: graph, language: configuredLanguage, similarTitles: similarTitles}
	switch {
	case regenerate || entry.Summary == "":
		sctx := newSummaryContext(entry, graph, configuredLanguage)
		schema := summarySchema
		if d.summaryOnly = entry.Title != ""; d.summaryOnly {
			schema = summaryOnlySchema
		} else {
			sctx.WritesTitle, sctx.SimilarTitles = true, similarTitles
		}
		req, err := renderSummaryTemplates(llm.PurposeSummarize, "summary", schema, sctx)
		if err != nil {
			return nil, fmt.Errorf("rendering summary prompt: %w", err)
		}
		d.Request = req
		return d, nil
	case entry.Title == "":
		return d, d.renderTitleOnly(nil)
	default:
		return nil, fmt.Errorf("describing %s: %w", entry.ID, ErrDescribed)
	}
}

// renderTitleOnly renders the title-only call over d.entry's stored summary,
// naming a refused title when the call re-runs one.
func (d *Description) renderTitleOnly(refused *refusedTitle) error {
	sctx := newTitleContext(d.entry, d.graph, d.language)
	sctx.SimilarTitles = d.similarTitles
	if refused != nil {
		sctx.Refused = true
		sctx.RefusedTitle = refused.title
		sctx.Refusal = strings.ReplaceAll(refused.err.Error(), "\n", "; ")
	}
	req, err := renderSummaryTemplates(llm.PurposeTitle, "title", titleSchema, sctx)
	if err != nil {
		return fmt.Errorf("rendering title prompt: %w", err)
	}
	d.Request, d.titleOnly = req, true
	return nil
}

// Retitle is the one re-run of the title-only call an answer asks for: one
// whose title CheckTitle refused, the refusal named in the prompt, or one
// whose title repeats another entry's title in the graph, the repeated title
// leading the similar titles and the last of them dropped. The answer's
// summary, or the stored one, is what the re-run titles. Nil when the title
// needs neither. A re-run title CheckTitle refuses fails the re-run; a repeat
// after the re-run is stored as it is.
func (d *Description) Retitle(result DescriptionResult) (*Description, error) {
	if d.summaryOnly {
		return nil, nil
	}
	retitled := *d.entry
	retitled.Title = ""
	if result.Summary != "" {
		retitled.Summary = result.Summary
	}
	rerun := &Description{entry: &retitled, graph: d.graph, language: d.language, similarTitles: d.similarTitles, rerun: true}
	if result.refused != nil {
		return rerun, rerun.renderTitleOnly(result.refused)
	}
	repeated := d.graph.RepeatedTitle(result.Title, d.entry.ID, d.entry.Supersedes)
	if repeated == nil {
		return nil, nil
	}
	rerun.similarTitles = leadTitle(repeated.GivenTitle(), d.similarTitles)
	return rerun, rerun.renderTitleOnly(nil)
}

// leadTitle puts title first in titles, dropping a repeat of it and capping
// the list at model.SimilarTitleCount.
func leadTitle(title string, titles []string) []string {
	out := []string{title}
	for _, t := range titles {
		if !strings.EqualFold(strings.TrimSpace(t), strings.TrimSpace(title)) {
			out = append(out, t)
		}
	}
	return out[:min(len(out), model.SimilarTitleCount)]
}

// TitleOnly reports whether the call writes the title alone.
func (d *Description) TitleOnly() bool {
	return d.titleOnly
}

// Parse reads the call's answer. A title CheckTitle refuses fails a re-run;
// a first answer keeps its summary and leaves the refusal to Retitle.
func (d *Description) Parse(output string) (DescriptionResult, error) {
	var result DescriptionResult
	var given string
	var err error
	switch {
	case d.titleOnly:
		given, err = parseTitleResponse(output)
	case d.summaryOnly:
		result.Summary, err = parseSummaryOnlyResponse(output)
		return result, err
	default:
		given, result.Summary, err = parseSummaryResponse(output)
	}
	if err != nil {
		return DescriptionResult{}, err
	}
	title, err := model.ParseTitle(given)
	switch {
	case err == nil:
		result.Title = title
	case d.rerun:
		return DescriptionResult{}, fmt.Errorf("answer: %w", err)
	default:
		result.refused = &refusedTitle{title: model.NormalizeTitle(given), err: err}
	}
	return result, nil
}

// Describe builds, runs and parses an entry's description in one step, with
// the one title re-run Retitle asks for. Summaries are derived on demand with
// no staleness tracking (d-cpt-4qi): the caller decides when to regenerate.
// The entry is a draft new to the graph; a stored entry runs its Description
// under secrets.WithNoNewParts instead.
func Describe(ctx context.Context, runner llm.Runner, entry *model.Entry, graph *model.Graph, configuredLanguage string, regenerate bool, similarTitles []string) (DescriptionResult, error) {
	ctx = secrets.WithNewParts(ctx, secrets.EntryParts(entry)...)
	description, err := NewDescription(entry, graph, configuredLanguage, regenerate, similarTitles)
	if err != nil {
		return DescriptionResult{}, err
	}
	result, err := description.Run(ctx, runner)
	if err != nil {
		return DescriptionResult{}, err
	}
	retitle, err := description.Retitle(result)
	if err != nil || retitle == nil {
		return result, err
	}
	retitled, err := retitle.Run(ctx, runner)
	if err != nil {
		return DescriptionResult{}, err
	}
	result.Title = retitled.Title
	return result, nil
}

// Run makes the call and parses its answer. An empty summary
// (ErrEmptySummary), or a first sentence over MaxFirstSentenceWords, gets one
// repair call naming the defect. A first sentence the repair leaves too long
// gets one fresh generation with its own repair call (20261123-140726-d-tac-7he).
func (d *Description) Run(ctx context.Context, runner llm.Runner) (DescriptionResult, error) {
	result, words, err := d.generate(ctx, runner)
	if !errors.Is(err, ErrLongFirstSentence) {
		return result, err
	}
	slogutils.FromContext(ctx).Info("summary's first sentence too long after the repair call, generating a fresh summary", "words", words, "limit", MaxFirstSentenceWords)
	result, words, err = d.generate(ctx, runner)
	if errors.Is(err, ErrLongFirstSentence) {
		return DescriptionResult{}, fmt.Errorf("%w: %d words after a fresh generation and its repair call, limit %d; publishing again generates a new summary", ErrLongFirstSentence, words, MaxFirstSentenceWords)
	}
	return result, err
}

// generate makes one call with its one repair call; on ErrLongFirstSentence it
// reports the repaired first sentence's word count.
func (d *Description) generate(ctx context.Context, runner llm.Runner) (DescriptionResult, int, error) {
	output, err := runner.Run(ctx, d.Request)
	if err != nil {
		return DescriptionResult{}, 0, fmt.Errorf("running %s call: %w", d.Request.Purpose, err)
	}
	result, err := d.Parse(output.Text)
	words := firstSentenceWords(result.Summary)
	var repair llm.Request
	switch {
	case errors.Is(err, ErrEmptySummary):
		repair, err = d.repairRequest("summary_empty_repair_user", output.Text, 0)
	case err != nil:
		return DescriptionResult{}, 0, err
	case words <= MaxFirstSentenceWords:
		return result, 0, nil
	default:
		repair, err = d.repairRequest("summary_repair_user", output.Text, words)
	}
	if err != nil {
		return DescriptionResult{}, 0, err
	}

	output, err = runner.Run(ctx, repair)
	if err != nil {
		return DescriptionResult{}, 0, fmt.Errorf("running %s repair call: %w", d.Request.Purpose, err)
	}
	result, err = d.Parse(output.Text)
	if err != nil {
		return DescriptionResult{}, 0, fmt.Errorf("after the repair call: %w", err)
	}
	words = firstSentenceWords(result.Summary)
	if words > MaxFirstSentenceWords {
		return DescriptionResult{}, words, fmt.Errorf("%w: %d words after the repair call, limit %d", ErrLongFirstSentence, words, MaxFirstSentenceWords)
	}
	return result, 0, nil
}

func (d *Description) repairRequest(name, answer string, words int) (llm.Request, error) {
	tmpl, err := template.ParseFS(summaryTemplates, "summary_templates/*.tmpl")
	if err != nil {
		return llm.Request{}, fmt.Errorf("parsing summary templates: %w", err)
	}
	var repairB strings.Builder
	err = tmpl.ExecuteTemplate(&repairB, name, struct {
		Answer   string
		Words    int
		Limit    int
		MinWords int
	}{Answer: strings.TrimSpace(answer), Words: words, Limit: MaxFirstSentenceWords, MinWords: MinSummaryWords})
	if err != nil {
		return llm.Request{}, fmt.Errorf("executing %s template: %w", name, err)
	}
	repair := d.Request
	repair.UserPrompt = d.Request.UserPrompt + "\n\n" + strings.TrimSpace(repairB.String())
	return repair, nil
}

func firstSentenceWords(summary string) int {
	return len(strings.Fields(model.FirstSentence(summary)))
}

// summaryWords counts the words of a summary that hold a letter or a digit.
// summaryWords counts the words of a summary that hold a letter or a digit.
func summaryWords(summary string) int {
	n := 0
	for _, field := range strings.Fields(summary) {
		if strings.IndexFunc(field, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0 {
			n++
		}
	}
	return n
}

// parseSummaryResponse reads a paired call's answer: the title as given,
// which Parse checks, and the summary, required.
func parseSummaryResponse(output string) (title, summary string, err error) {
	jsonText, err := extractJSONObject(output)
	if err != nil {
		return "", "", fmt.Errorf("reading summary answer: %w", err)
	}
	var resp struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(jsonText), &resp); err != nil {
		return "", "", fmt.Errorf("parsing summary answer: %w", err)
	}
	summary = strings.TrimSpace(resp.Summary)
	if summaryWords(summary) < MinSummaryWords {
		return "", "", fmt.Errorf("%w: %q holds fewer than %d words", ErrEmptySummary, summary, MinSummaryWords)
	}
	return resp.Title, summary, nil
}

func parseSummaryOnlyResponse(output string) (string, error) {
	jsonText, err := extractJSONObject(output)
	if err != nil {
		return "", fmt.Errorf("reading summary answer: %w", err)
	}
	var resp struct {
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(jsonText), &resp); err != nil {
		return "", fmt.Errorf("parsing summary answer: %w", err)
	}
	summary := strings.TrimSpace(resp.Summary)
	if summaryWords(summary) < MinSummaryWords {
		return "", fmt.Errorf("%w: %q holds fewer than %d words", ErrEmptySummary, summary, MinSummaryWords)
	}
	return summary, nil
}

func parseTitleResponse(output string) (string, error) {
	jsonText, err := extractJSONObject(output)
	if err != nil {
		return "", fmt.Errorf("reading title answer: %w", err)
	}
	var resp struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(jsonText), &resp); err != nil {
		return "", fmt.Errorf("parsing title answer: %w", err)
	}
	return resp.Title, nil
}

// summaryContext holds all data needed to render the summary and title
// prompt templates.
type summaryContext struct {
	EntryContent   string
	RelatedEntries string
	// ConfiguredLanguage is the graph authoring language locale code from
	// config (empty = English default). Stable per repo, so the system-prompt
	// prefix stays byte-stable across a graph's captures.
	ConfiguredLanguage string
	StoredSummary      string
	TitleRule          string
	SimilarTitles      []string
	// WritesTitle pairs the summary call with the title of an entry that has
	// none.
	WritesTitle bool
	// Refused marks Retitle's re-run of a title CheckTitle refused:
	// RefusedTitle is that title, Refusal what the check said of it.
	Refused      bool
	RefusedTitle string
	Refusal      string
}

// newSummaryContext renders the entry without its title heading: the summary
// states what the body says, and a title shown beside it would offer the
// summary a shortcut around what the title leaves out.
func newSummaryContext(entry *model.Entry, graph *model.Graph, configuredLanguage string) *summaryContext {
	untitled := *entry
	untitled.Content = entry.Prose()
	sctx := &summaryContext{
		EntryContent:       FormatEntryForPrompt(&untitled),
		ConfiguredLanguage: configuredLanguage,
		TitleRule:          model.TitleRule,
	}

	var parts []string
	forEachRelated(entry, graph, func(relation string, e *model.Entry) {
		// Use summary if available, otherwise full content. Render the
		// layer/kind/type triple (e.g. "strategic insight signal") so the
		// LLM can route on kind — carrying only the bare type would hide
		// whether a referenced signal is a gap, insight, question, etc.
		if e.Summary == "" {
			parts = append(parts, fmt.Sprintf("[%s] %s", relation, FormatEntryForPrompt(e)))
			return
		}
		part := fmt.Sprintf("[%s] %s (ID: %s)\n", relation, entryTriple(e), e.ID)
		if e.Title != "" {
			part += "Title: " + e.Title + "\n"
		}
		parts = append(parts, part+"Summary: "+e.Summary)
	})
	if len(parts) > 0 {
		sctx.RelatedEntries = strings.Join(parts, "\n\n---\n\n")
	}
	return sctx
}

// newTitleContext carries only what a title names: the entry's type, layer
// and kind, its stored summary, and the titles of its direct refs, closes and
// supersedes entries. Neither the body nor any related summary is sent: the
// title names the subject the stored summary states, which may have been
// corrected by hand.
func newTitleContext(entry *model.Entry, graph *model.Graph, configuredLanguage string) *summaryContext {
	var head strings.Builder
	fmt.Fprintf(&head, "Type: %s\nLayer: %s\n", entry.Type, entry.Layer)
	if entry.Kind != "" {
		fmt.Fprintf(&head, "Kind: %s\n", entry.Kind)
	}
	sctx := &summaryContext{
		EntryContent:       strings.TrimSpace(head.String()),
		ConfiguredLanguage: configuredLanguage,
		StoredSummary:      entry.Summary,
		TitleRule:          model.TitleRule,
	}

	var lines []string
	forEachRelated(entry, graph, func(relation string, e *model.Entry) {
		if e.Title == "" {
			return
		}
		lines = append(lines, fmt.Sprintf("[%s] %s (ID: %s): %s", relation, entryTriple(e), e.ID, e.Title))
	})
	sctx.RelatedEntries = strings.Join(lines, "\n")
	return sctx
}

func forEachRelated(entry *model.Entry, graph *model.Graph, visit func(relation string, related *model.Entry)) {
	seen := make(map[string]bool)
	add := func(ids []string, relation string) {
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			e, ok := graph.ByID[id]
			if !ok {
				continue
			}
			visit(relation, e)
		}
	}
	add(model.RefIDs(entry.Refs), "refs")
	add(entry.Closes, "closes")
	add(entry.Supersedes, "supersedes")
	add(entry.Approves, "approves")
}

func entryTriple(e *model.Entry) string {
	triple := e.LayerLabel()
	if e.Kind != "" {
		triple += " " + string(e.Kind)
	}
	return triple + " " + e.TypeLabel()
}

func renderSummaryTemplates(purpose llm.Purpose, name string, schema json.RawMessage, sctx *summaryContext) (llm.Request, error) {
	tmpl, err := template.ParseFS(summaryTemplates, "summary_templates/*.tmpl")
	if err != nil {
		return llm.Request{}, fmt.Errorf("parsing summary templates: %w", err)
	}

	var sysB, userB strings.Builder
	if err := tmpl.ExecuteTemplate(&sysB, name+"_system", sctx); err != nil {
		return llm.Request{}, fmt.Errorf("executing %s_system template: %w", name, err)
	}
	if err := tmpl.ExecuteTemplate(&userB, name+"_user", sctx); err != nil {
		return llm.Request{}, fmt.Errorf("executing %s_user template: %w", name, err)
	}

	return llm.Request{
		Purpose:        purpose,
		SystemPrompt:   strings.TrimSpace(sysB.String()),
		UserPrompt:     strings.TrimSpace(userB.String()),
		ResponseSchema: schema,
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
	if len(e.Approves) > 0 {
		fmt.Fprintf(&b, "Approves: %s\n", strings.Join(e.Approves, ", "))
	}
	if e.AgentDecided() {
		fmt.Fprintf(&b, "Decided by: an agent alone, run by %s\n", e.RunBy)
	}
	switch {
	case e.Approved():
		writeApproval(&b, e)
	case e.Reason != "":
		fmt.Fprintf(&b, "Agent's reason: %s\n", e.Reason)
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
