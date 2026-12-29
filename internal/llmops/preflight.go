package llmops

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"text/template"
	"unicode"

	"github.com/networkteam/sdd/internal/basefacts"
	"github.com/networkteam/sdd/internal/mdcompose"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/secrets"
	"github.com/networkteam/sdd/pkg/llm"
)

//go:embed preflight_templates/*.tmpl
var preflightTemplates embed.FS

// Severity classifies a pre-flight finding. Mirrored in the query package;
// templates describe severity in purely semantic terms.
type Severity string

const (
	SeverityHigh   Severity = "high"
	SeverityMedium Severity = "medium"
	SeverityLow    Severity = "low"
)

// Finding is a single observation from pre-flight validation.
type Finding struct {
	Severity    Severity
	Category    string
	Observation string
	// Quote locates the passage of the prompt the finding rests on.
	Quote string
	// Basis lists the entries a light finding rests on; empty outside light.
	Basis []string
}

// PreflightResult holds the parsed findings from a pre-flight validator run.
// An empty Findings slice means the validator reported no findings.
type PreflightResult struct {
	Findings []Finding
	// Calls is how many light calls the reading took; zero outside light.
	Calls int
	// Excerpted names the reading entries a light call judged on excerpts.
	Excerpted []string
}

// HasBlocking reports whether any finding blocks entry creation. Currently
// only SeverityHigh blocks.
func (r *PreflightResult) HasBlocking() bool {
	for _, f := range r.Findings {
		if f.Severity == SeverityHigh {
			return true
		}
	}
	return false
}

// Preflight runs the pre-flight validator against the given entry and graph.
// Returns the parsed result regardless of finding severity. Returns an error
// only for infrastructure failures (runner error, template error, parse error).
//
// Participant validation is handled by mechanical checks in the finders
// layer (see finders.mechanicalPreflight) — the LLM participant-drift
// rubric is retired per plan d-cpt-d34 AC 9.
//
// configuredLanguage is the graph authoring language (locale code) from
// `.sdd/config.yaml` (empty string when unset — English default). It feeds
// the language-drift check which flags entries whose description prose does
// not match the configured language.
func Preflight(ctx context.Context, runner llm.Runner, entry *model.Entry, graph *model.Graph, configuredLanguage string, kindFit *model.KindFit) (*PreflightResult, error) {
	ct := selectCheckType(entry, graph)

	vocab, err := refKindVocabulary(graph)
	if err != nil {
		return nil, err
	}
	pctx := assembleContext(entry, graph, ct, configuredLanguage)
	pctx.RefKindVocabulary = vocab
	pctx.KindFit = kindFit

	req, err := renderPreflightPrompt(ct, pctx)
	if err != nil {
		return nil, fmt.Errorf("rendering pre-flight prompt: %w", err)
	}

	result, err := runJSONCheck(secrets.WithNewParts(ctx, secrets.EntryParts(entry)...), runner, req, preflightExtraction, parsePreflightResult)
	if err != nil {
		return nil, fmt.Errorf("running pre-flight validator: %w", err)
	}
	result.Findings = flagUnlocated(result.Findings, req.Combined())
	result.Findings = flagKindFitUnnamed(result.Findings, kindFit)
	return result, nil
}

// KindFitUnnamedNote opens the observation of a kind-fit finding that names
// none of the stricter kinds: it states no misfit, so it does not block.
const KindFitUnnamedNote = "Names no other kind the body fits, so it does not block: "

// flagKindFitUnnamed marks such a finding and caps it at medium: the kind_fit
// rubric asks a finding to name the kind the body fits, yet a model can
// report the chosen kind fitting at high.
func flagKindFitUnnamed(findings []Finding, fit *model.KindFit) []Finding {
	if fit == nil {
		return findings
	}
	out := make([]Finding, 0, len(findings))
	for _, f := range findings {
		if f.Category == kindFitCategory && !namesAnyKind(f.Observation, fit.Stricter) {
			if f.Severity == SeverityHigh {
				f.Severity = SeverityMedium
			}
			f.Observation = KindFitUnnamedNote + f.Observation
		}
		out = append(out, f)
	}
	return out
}

const kindFitCategory = "kind-fit"

func namesAnyKind(text string, kinds []model.KindTest) bool {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r)
	})
	for _, k := range kinds {
		if slices.Contains(words, string(k.Kind)) {
			return true
		}
	}
	return false
}

// PreflightRubric renders the rules pre-flight would judge entry by, for a
// judge that runs in its place: the deep verifier (20261109-010000-d-prc-vfy).
// It carries the check the entry's shape selects with the universal rubrics,
// the active contracts and the prose verifier's axes over a reading. It
// leaves out the rules whose guard the entry fails; the entry with its
// referenced, closed and superseded entries, which the verifier's reading
// pages carry; and what only pre-flight's model reads: its role, its answer
// format, its severity scale and its reading's layout. It also leaves out
// what code decides before the verifier reads: the contracts code enforces,
// and the rules the Rubric guard drops. The ref-kind vocabulary comes as a
// pointer to its fact.
func PreflightRubric(entry *model.Entry, graph *model.Graph, configuredLanguage string) (string, error) {
	ct := selectCheckType(entry, graph)
	fact, _, err := graph.FactBody(basefacts.RefKindsFactID)
	if err != nil {
		return "", fmt.Errorf("loading ref-kind vocabulary fact: %w", err)
	}
	pctx := assembleContext(entry, graph, ct, configuredLanguage)
	pctx.RefKindFact = fact
	pctx.ActiveContracts = formatContracts(slices.DeleteFunc(graph.Contracts(), func(c *model.Entry) bool {
		return model.CodeEnforcesContract(c.ID)
	}))
	pctx.rubric = true
	for _, field := range []*string{&pctx.ProposedEntry, &pctx.ReferencedEntries, &pctx.ClosedEntries, &pctx.SupersededEntries} {
		if *field != "" {
			*field = readingMark
		}
	}
	req, err := renderPreflightPrompt(ct, pctx)
	if err != nil {
		return "", fmt.Errorf("rendering pre-flight prompt: %w", err)
	}
	tmpl, err := parsedPreflightTemplates()
	if err != nil {
		return "", err
	}
	var axes strings.Builder
	err = tmpl.ExecuteTemplate(&axes, "light_axes", lightAxes{Rubric: true})
	if err != nil {
		return "", fmt.Errorf("rendering the prose verifier axes: %w", err)
	}
	return req.SystemPrompt + "\n\n" + dropSectionsHolding(req.UserPrompt, readingMark) + "\n\n" + strings.TrimSpace(axes.String()), nil
}

// lightAxes is what the prose verifier's axes render for: one part of a split
// reading, or the rubric.
type lightAxes struct{ Partial, Rubric bool }

// readingMark stands in for an entry the rubric leaves to the reading pages,
// so the sections carrying one drop whole.
const readingMark = "\x1ereading\x1e"

func dropSectionsHolding(prompt, mark string) string {
	var kept []string
	for section := range strings.SplitSeq(prompt, "\n## ") {
		if !strings.Contains(section, mark) {
			kept = append(kept, section)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n## "))
}

// --- internal helpers ---

// checkType identifies which pre-flight check to run. Templates organize per
// check transaction, not per kind — dispatch is kind-aware but the rendered
// prompt stays scoped to the shape of the operation.
type checkType int

const (
	checkClosingDone       checkType = iota // done signal (or legacy action) closing a decision
	checkClosingDecision                    // decision closing signals or stable-kind entries
	checkDecisionRefs                       // decision with refs, no closes
	checkShortLoop                          // done signal (or legacy action) closing a signal directly
	checkDissolution                        // fact/insight signal closing only questions
	checkClosingSignal                      // any other non-done signal closure — stated-why check (20260820-215529-d-tac-4yb)
	checkAspirationCapture                  // aspiration decision captured without closes
	checkSignalCapture                      // signal validation
	checkSupersedes                         // supersedes operation
	checkActorCapture                       // kind: actor signal capture
	checkRoleCapture                        // kind: role decision capture
	checkAnnotationCapture                  // kind: annotation signal capture
	checkFocusCapture                       // kind: focus decision capture
)

func (c checkType) String() string {
	switch c {
	case checkClosingDone:
		return "closing-done"
	case checkClosingDecision:
		return "closing-decision"
	case checkDecisionRefs:
		return "decision-refs"
	case checkShortLoop:
		return "short-loop"
	case checkDissolution:
		return "dissolution"
	case checkClosingSignal:
		return "closing-signal"
	case checkAspirationCapture:
		return "aspiration-capture"
	case checkSignalCapture:
		return "signal-capture"
	case checkSupersedes:
		return "supersedes"
	case checkActorCapture:
		return "actor-capture"
	case checkRoleCapture:
		return "role-capture"
	case checkAnnotationCapture:
		return "annotation-capture"
	case checkFocusCapture:
		return "focus-capture"
	default:
		return fmt.Sprintf("unknown(%d)", int(c))
	}
}

// checkTypeTemplates maps each check type to its template basename. The render
// function derives the system and user template names by appending _system and
// _user. Each check-template file defines both blocks.
var checkTypeTemplates = map[checkType]string{
	checkClosingDone:       "closing_done",
	checkClosingDecision:   "closing_decision",
	checkDecisionRefs:      "decision_refs",
	checkShortLoop:         "short_loop",
	checkDissolution:       "dissolution",
	checkClosingSignal:     "closing_signal",
	checkAspirationCapture: "aspiration_capture",
	checkSignalCapture:     "signal_capture",
	checkSupersedes:        "supersedes",
	checkActorCapture:      "actor_capture",
	checkRoleCapture:       "role_capture",
	checkAnnotationCapture: "annotation_capture",
	checkFocusCapture:      "focus_capture",
}

// preflightContext holds all data needed to render a pre-flight prompt template.
// Acceptance criteria live inline in plan decision descriptions (as a
// `## Acceptance criteria` markdown section), so they flow through
// ProposedEntry and ClosedEntries without extra fields.
//
// ConfiguredLanguage feeds the language-drift rubric (see language.tmpl).
// Empty means no language check (English default); a locale code like "de"
// activates the check against the proposed entry's description prose.
type preflightContext struct {
	ProposedEntry      string
	ReferencedEntries  string
	ClosedEntries      string
	SupersededEntries  string
	ActiveContracts    string
	ActiveAspirations  string
	ConfiguredLanguage string
	// RefKindVocabulary is the canonical ref-kind definitions, rendered from
	// the graph's ref-kind fact (set by Preflight, not assembleContext — the
	// load is failable). The ref-meta consistency rubric renders it instead of
	// restating the kinds, so the vocabulary is defined once.
	RefKindVocabulary string
	// RefKindFact is the ID of the ref-kind fact's live head, which the rules
	// page names in place of the vocabulary.
	RefKindFact string

	// rubric marks the rules page PreflightRubric renders: the guard methods
	// below then hold only when the entry meets the guard. Pre-flight's own
	// prompt carries every rule and lets its model apply the guards.
	rubric       bool
	entry        *model.Entry
	closedKinds  []model.Kind
	unusualClose bool
	KindFit      *model.KindFit
}

// ProposedKind guards a rule on the proposed entry's kind and, when layers
// are given, its layer.
func (p *preflightContext) ProposedKind(kind string, layers ...string) bool {
	if !p.rubric {
		return true
	}
	return string(p.entry.Kind) == kind && (len(layers) == 0 || slices.Contains(layers, string(p.entry.Layer)))
}

// ClosesKind guards a rule on the kind of an entry the proposed entry closes.
func (p *preflightContext) ClosesKind(kinds ...string) bool {
	if !p.rubric {
		return true
	}
	return slices.ContainsFunc(p.closedKinds, func(k model.Kind) bool { return slices.Contains(kinds, string(k)) })
}

// Rubric reports the rules page PreflightRubric renders. Rules that code
// decides before the verifier reads render only outside it.
func (p *preflightContext) Rubric() bool { return p.rubric }

// HasRefs guards a rule on the proposed entry carrying refs.
func (p *preflightContext) HasRefs() bool { return !p.rubric || len(p.entry.Refs) > 0 }

// UnusualCloses guards a rule on the proposed entry closing at least one
// entry outside the standard close patterns (model.StandardClose), or one
// that does not resolve.
func (p *preflightContext) UnusualCloses() bool { return !p.rubric || p.unusualClose }

// Settled guards a rule on the proposed entry being a settled directive.
func (p *preflightContext) Settled() bool { return !p.rubric || p.entry.IsSettled() }

// LayerGuide is the layer meanings the capture serves, so the layer check
// judges by the same definitions.
func (p *preflightContext) LayerGuide() string { return model.LayerGuide() }

// selectCheckType determines the pre-flight check type from entry properties and graph context.
// Dispatch is kind-aware: the same structural shape (signal with closes) routes to different
// templates based on the entry's kind and the closed target's kind.
func selectCheckType(entry *model.Entry, graph *model.Graph) checkType {
	// Identity / structural kinds take precedence — their rubrics focus on
	// frontmatter shape and per-kind prose conventions. Supersessions of
	// these kinds still route here rather than to the generic supersedes
	// template so the templates see kind-specific guidance.
	if entry.IsActor() {
		return checkActorCapture
	}
	if entry.IsRole() {
		return checkRoleCapture
	}
	if entry.IsAnnotation() {
		return checkAnnotationCapture
	}
	if entry.IsFocus() {
		return checkFocusCapture
	}

	if len(entry.Supersedes) > 0 {
		return checkSupersedes
	}

	// Done-kind signals closing entries route by target kind: closing_done for
	// decisions, short_loop for signals. Unusual close patterns within signal
	// closures get flagged by the unusual_close partial.
	isCompletionRecord := entry.Type == model.TypeSignal && entry.Kind == model.KindDone
	if isCompletionRecord && len(entry.Closes) > 0 {
		for _, id := range entry.Closes {
			if target, ok := graph.ByID[id]; ok && target.Type == model.TypeDecision {
				return checkClosingDone
			}
		}
		return checkShortLoop
	}

	// Remaining signal closures route by target kind: a fact or insight whose
	// targets are all questions is a dissolution; every other signal closure
	// runs the closing-signal stated-why check (20260820-215529-d-tac-4yb).
	if entry.Type == model.TypeSignal && len(entry.Closes) > 0 {
		if (entry.Kind == model.KindFact || entry.Kind == model.KindInsight) &&
			closesOnlyQuestions(entry, graph) {
			return checkDissolution
		}
		return checkClosingSignal
	}

	if entry.Type == model.TypeDecision && len(entry.Closes) > 0 {
		return checkClosingDecision
	}

	if entry.Type == model.TypeDecision {
		if entry.Kind == model.KindAspiration {
			return checkAspirationCapture
		}
		return checkDecisionRefs
	}

	return checkSignalCapture
}

// closesOnlyQuestions reports whether every closes target resolves to a
// question signal. An unresolvable target counts as non-question, so the
// closure runs the generic stated-why check rather than the dissolution
// rubric, whose framing assumes a question.
func closesOnlyQuestions(entry *model.Entry, graph *model.Graph) bool {
	for _, id := range entry.Closes {
		target, ok := graph.ByID[id]
		if !ok || target.Type != model.TypeSignal || target.Kind != model.KindQuestion {
			return false
		}
	}
	return true
}

// assembleContext gathers graph data needed for the pre-flight prompt.
// Attachments are NOT read — AC lives inline in plan descriptions (see
// preflightContext doc). FormatEntryForPrompt includes each entry's
// Attachments path list so the validator agent can optionally read them
// when it deems necessary; pre-flight itself stays prompt-only.
//
// configuredLanguage flows through unchanged.
func assembleContext(entry *model.Entry, graph *model.Graph, ct checkType, configuredLanguage string) *preflightContext {
	pctx := &preflightContext{
		ProposedEntry:      formatProposedEntryForPreflight(entry),
		ConfiguredLanguage: configuredLanguage,
		entry:              entry,
	}

	// Referenced entries. Each carries its derived status (active / closed /
	// superseded) so the ref-meta check can distinguish grounded-in (basis),
	// builds-on (closed or next-step), and refines (active, in-place) — those
	// three split on the target's status, which the entry text alone can't
	// reveal. Status is appended here (pre-flight only) rather than in the
	// shared FormatEntryForPrompt, so it stays out of the summary-generation
	// prompt, which does not use it.
	//
	// When a ref points at a superseded entry, the literal target is kept as
	// the referenced entry — its superseded status is what the ref-meta check
	// reasons against, so swapping in the active head would flip builds-on /
	// refines judgments. The live head's content is appended alongside (labeled)
	// so the validator can still reason about the current entity rather than
	// being stranded at a retired intermediate. A stale ref is expected under
	// concurrent supersession (the head an author reffed may already be replaced
	// by the time the entry lands), so this is context, not a finding.
	if len(entry.Refs) > 0 {
		var parts []string
		for _, ref := range entry.Refs {
			// A cross-repo ref resolves to the cached remote entry; status,
			// applicability, and head-walks then reason within the owning
			// graph. An unresolvable target is skipped here — the mechanical
			// resolve-or-block check owns that finding.
			e, owner, ok := graph.ResolveAcross(ref.ID)
			if !ok {
				continue
			}
			parts = append(parts, formatReferencedEntry(owner, e)+refApplicabilityLines(model.FitRef(graph, ref)))
			if rr := owner.ResolveRef(e.ID); rr.IsStale() {
				if head, ok := owner.ByID[rr.Head()]; ok {
					parts = append(parts, "(live head of "+ref.ID+")\n"+formatReferencedEntry(owner, head))
				}
			}
		}
		if len(parts) > 0 {
			pctx.ReferencedEntries = strings.Join(parts, "\n\n---\n\n")
		}
	}

	// Closed entries. The closed entry's description is included in full
	// via FormatEntryForPrompt — for plans, this carries the AC section
	// inline, so no separate extraction is needed.
	if len(entry.Closes) > 0 {
		var parts []string
		for _, id := range entry.Closes {
			e, ok := graph.ByID[id]
			if !ok || !model.StandardClose(entry.Type, entry.Kind, e.Type, e.Kind) {
				pctx.unusualClose = true
			}
			if !ok {
				continue
			}
			parts = append(parts, FormatEntryForPrompt(e))
			pctx.closedKinds = append(pctx.closedKinds, e.Kind)
		}
		if len(parts) > 0 {
			pctx.ClosedEntries = strings.Join(parts, "\n\n---\n\n")
		}
	}

	// Superseded entries
	if len(entry.Supersedes) > 0 {
		var parts []string
		for _, id := range entry.Supersedes {
			if e, ok := graph.ByID[id]; ok {
				parts = append(parts, FormatEntryForPrompt(e))
			}
		}
		if len(parts) > 0 {
			pctx.SupersededEntries = strings.Join(parts, "\n\n---\n\n")
		}
	}

	pctx.ActiveContracts = formatContracts(graph.Contracts())

	// Active aspirations (for aspiration-capture check — the constellation
	// the new aspiration is joining, used to detect tensions).
	if ct == checkAspirationCapture {
		aspirations := graph.Aspirations()
		if len(aspirations) > 0 {
			var parts []string
			for _, a := range aspirations {
				parts = append(parts, FormatEntryForPrompt(a))
			}
			pctx.ActiveAspirations = strings.Join(parts, "\n\n---\n\n")
		}
	}

	return pctx
}

// formatContracts renders the active contracts as entry blocks sorted by full
// ID: they live in the cached universal system preamble (d-tac-fah), so an
// unstable order would break prompt-cache reuse while the set is unchanged.
func formatContracts(contracts []*model.Entry) string {
	sort.Slice(contracts, func(i, j int) bool { return contracts[i].ID < contracts[j].ID })
	parts := make([]string, 0, len(contracts))
	for _, c := range contracts {
		parts = append(parts, FormatEntryForPrompt(c))
	}
	return strings.Join(parts, "\n\n---\n\n")
}

// formatProposedEntryForPreflight renders the proposed entry plus its stored
// intent. Intent is appended here — pre-flight only — rather than in the
// shared FormatEntryForPrompt, so it stays out of the summary-generation
// prompt, which has no use for it. The settled-justification rubric reads this
// line to decide whether its guard matches.
func formatProposedEntryForPreflight(e *model.Entry) string {
	s := FormatEntryForPrompt(e)
	if e.Intent != "" {
		s += "\nIntent: " + string(e.Intent)
	}
	return s
}

// formatReferencedEntry renders a ref target for the pre-flight prompt: the
// standard entry rendering plus a `Derived status:` line. The status lets the
// ref-meta consistency check tell grounded-in / builds-on / refines apart —
// kinds that split on whether the target is a basis, a closed prior step, or an
// active commitment refined in place. This is pre-flight only; the summary
// prompt uses FormatEntryForPrompt without the status line.
func formatReferencedEntry(graph *model.Graph, e *model.Entry) string {
	return FormatEntryForPrompt(e) + "\nDerived status: " + derivedStatusForPrompt(graph.DerivedStatus(e))
}

// refApplicabilityLines renders the matrix verdict for one ref beneath its
// target's entry block via the ref_applicability template (plan d-tac-tph
// AC 5): the admissible kinds for the target class and the chosen kind's
// cell. Go prepares the data; the prose lives in the template alongside the
// rest of the prompt surface. Kinds outside the capturable set render
// nothing (the mechanical check rejects them), and a template failure
// degrades to no lines rather than blocking capture — the templates are
// embedded, so neither is expected.
func refApplicabilityLines(fit model.RefFit) string {
	if !fit.Capturable {
		return ""
	}
	lines, err := refApplicability(fit)
	if err != nil {
		return ""
	}
	return "\n" + lines
}

// refApplicability renders a resolved, capturable fit through the
// ref_applicability template.
func refApplicability(fit model.RefFit) (string, error) {
	names := make([]string, len(fit.Admissible))
	for i, k := range fit.Admissible {
		names[i] = string(k)
	}
	tmpl, err := parsedPreflightTemplates()
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	err = tmpl.ExecuteTemplate(&sb, "ref_applicability", struct {
		Class      model.RefTargetClass
		Admissible string
		Chosen     model.RefKind
		Applicable bool
		Note       string
	}{
		Class:      fit.Class,
		Admissible: strings.Join(names, ", "),
		Chosen:     fit.Ref.Kind,
		Applicable: fit.Cell.Applicable,
		Note:       fit.Cell.Note,
	})
	if err != nil {
		return "", fmt.Errorf("rendering the applicability of ref %s: %w", fit.Ref.ID, err)
	}
	return strings.TrimSpace(sb.String()), nil
}

// DeepRefFit renders the deep verifier's ref fit: each ref of the draft
// under the applicability lines pre-flight reads beneath its target, or
// why it has none.
func DeepRefFit(fits []model.RefFit) (string, error) {
	if len(fits) == 0 {
		return "", nil
	}
	var b strings.Builder
	b.WriteString("\n## Ref fit\n")
	for i, fit := range fits {
		fmt.Fprintf(&b, "\nrefs[%d] %s (%s)\n", i, fit.Ref.ID, fit.Ref.Kind)
		switch {
		case !fit.Resolved:
			b.WriteString("Its target resolves in neither this graph nor a dependency.\n")
		case !fit.Capturable:
			b.WriteString("Its kind is outside the capturable set.\n")
		default:
			lines, err := refApplicability(fit)
			if err != nil {
				return "", err
			}
			b.WriteString(lines + "\n")
		}
	}
	return b.String(), nil
}

// derivedStatusForPrompt renders a Status as plain prose for the validator
// prompt (not the `{status: ...}` display notation, which is a view concern).
func derivedStatusForPrompt(s model.Status) string {
	switch s.Kind {
	case model.StatusActive:
		return "active"
	case model.StatusOpen:
		return "open"
	case model.StatusClosedBy:
		return "closed by " + s.By
	case model.StatusSupersededBy:
		return "superseded by " + s.By
	case model.StatusCascadeClosedBy:
		return "role retired (bound actor chain closed by " + s.By + ")"
	case model.StatusCascadeOrphan:
		return "orphan role (no matching actor chain)"
	case model.StatusNone:
		return "terminal (done signal — no lifecycle status)"
	default:
		return string(s.Kind)
	}
}

var (
	preflightTmplOnce sync.Once
	preflightTmpl     *template.Template
	preflightTmplErr  error
)

// parsedPreflightTemplates parses the embedded template set once and reuses
// it across renders — all partials (including ref_applicability, executed
// per ref during context assembly) resolve from the same set.
func parsedPreflightTemplates() (*template.Template, error) {
	preflightTmplOnce.Do(func() {
		preflightTmpl, preflightTmplErr = template.ParseFS(preflightTemplates, "preflight_templates/*.tmpl")
		if preflightTmplErr == nil {
			preflightTmpl, preflightTmplErr = preflightTmpl.ParseFS(sharedPromptTemplates, "shared_templates/*.tmpl")
		}
	})
	return preflightTmpl, preflightTmplErr
}

// refKindVocabulary renders the ref-kind rubric's framework knowledge from the
// graph's ref-kind fact, resolved to its live head and demoted under the
// rubric's heading level — the same consumer pattern as the writing guide
// (d-cpt-x7a). The read fails loud: a graph without a resolvable, non-empty
// fact blocks the check instead of quietly weakening the rubric (s-tac-7w6).
func refKindVocabulary(graph *model.Graph) (string, error) {
	_, body, err := graph.FactBody(basefacts.RefKindsFactID)
	if err != nil {
		return "", fmt.Errorf("loading ref-kind vocabulary fact: %w", err)
	}
	return mdcompose.DemoteTo(body, 3), nil
}

// renderPreflightPrompt renders the pre-flight prompt for the given check type
// and context as a two-part Request. The system block is a byte-stable,
// type-independent universal preamble (validator role, universal partials,
// ref-kind vocabulary, active contracts, output format) shared by every
// substantive check, so sequential captures within a session reuse Anthropic's
// prompt cache (d-tac-fah). The per-type task, rubric, and calibration — plus the
// proposed entry and its related entries — live in the _user block. The two
// structural checks (annotation, focus) keep a lighter bespoke system block:
// they are rare, carry intentionally light rubrics, and forcing the heavy
// universal partials on them risks false positives (e.g. unrelated_refs flagging
// an annotation's membership refs). All templates are parsed together so partials
// are available.
func renderPreflightPrompt(ct checkType, pctx *preflightContext) (llm.Request, error) {
	base, ok := checkTypeTemplates[ct]
	if !ok {
		return llm.Request{}, fmt.Errorf("no template for check type %s", ct)
	}

	tmpl, err := parsedPreflightTemplates()
	if err != nil {
		return llm.Request{}, fmt.Errorf("parsing templates: %w", err)
	}

	// Substantive checks share the universal preamble; the structural checks
	// keep their own light system block.
	systemTmpl := "universal_system"
	if ct == checkAnnotationCapture || ct == checkFocusCapture {
		systemTmpl = base + "_system"
	}

	var sysB, userB strings.Builder
	if err := tmpl.ExecuteTemplate(&sysB, systemTmpl, pctx); err != nil {
		return llm.Request{}, fmt.Errorf("executing template %s: %w", systemTmpl, err)
	}
	if err := tmpl.ExecuteTemplate(&userB, base+"_user", pctx); err != nil {
		return llm.Request{}, fmt.Errorf("executing template %s_user: %w", base, err)
	}
	if pctx.KindFit != nil {
		userB.WriteString("\n\n")
		if err := tmpl.ExecuteTemplate(&userB, "kind_fit", pctx.KindFit); err != nil {
			return llm.Request{}, fmt.Errorf("executing template kind_fit: %w", err)
		}
	}

	return llm.Request{
		Purpose:        llm.PurposePreflight,
		SystemPrompt:   strings.TrimSpace(sysB.String()),
		UserPrompt:     strings.TrimSpace(userB.String()),
		ResponseSchema: preflightSchema,
	}, nil
}

// parsePreflightResult parses the validator's JSON response, shaped by
// response_schemas/preflight.json, into a structured result. Empty findings
// array means "no findings". The parser tolerates prose
// surrounding the JSON object (LLM preambles, code fences) by scanning for
// a single valid JSON object. Malformed JSON, missing keys, unknown severity
// values — all return errors so infrastructure failures stay distinct from
// findings.
func parsePreflightResult(output string) (*PreflightResult, error) {
	jsonText, err := extractJSONObject(output)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Findings []struct {
			Severity    string `json:"severity"`
			Category    string `json:"category"`
			Observation string `json:"observation"`
			Quote       string `json:"quote"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(jsonText), &resp); err != nil {
		return nil, fmt.Errorf("parsing pre-flight JSON: %w", err)
	}

	if resp.Findings == nil {
		return nil, fmt.Errorf("findings must be a non-null array")
	}

	findings := make([]Finding, 0, len(resp.Findings))
	for i, f := range resp.Findings {
		sev, err := parseSeverity(f.Severity)
		if err != nil {
			return nil, fmt.Errorf("finding %d: %w", i, err)
		}
		if f.Category == "" {
			return nil, fmt.Errorf("finding %d: category is empty", i)
		}
		if f.Observation == "" {
			return nil, fmt.Errorf("finding %d: observation is empty", i)
		}
		findings = append(findings, Finding{
			Severity:    sev,
			Category:    f.Category,
			Observation: f.Observation,
			Quote:       f.Quote,
		})
	}

	return &PreflightResult{Findings: findings}, nil
}

// Balanced non-JSON literals are prose; multiple JSON objects are ambiguous.
// Inspect only outermost groups so nested findings cannot become the result.
func extractJSONObject(output string) (string, error) {
	output = strings.TrimSpace(output)
	if output == "" {
		return "", fmt.Errorf("empty LLM response")
	}

	start := 0
	var object string
	depth := 0
	inString := false
	escape := false
	for i := 0; i < len(output); i++ {
		c := output[i]
		if depth == 0 {
			if c == '{' {
				start = i
				depth = 1
			}
			continue
		}
		if escape {
			escape = false
			continue
		}
		if inString {
			switch c {
			case '\\':
				escape = true
			case '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				candidate := output[start : i+1]
				if json.Valid([]byte(candidate)) {
					if object != "" {
						return "", fmt.Errorf("multiple JSON objects found in LLM response")
					}
					object = candidate
				}
			}
		}
	}
	if depth != 0 {
		return "", fmt.Errorf("unbalanced JSON braces in LLM response: %q", output)
	}
	if object == "" {
		return "", fmt.Errorf("no JSON object found in LLM response: %q", output)
	}
	return object, nil
}

func parseSeverity(s string) (Severity, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "high":
		return SeverityHigh, nil
	case "medium":
		return SeverityMedium, nil
	case "low":
		return SeverityLow, nil
	default:
		return "", fmt.Errorf("unknown severity %q", s)
	}
}
