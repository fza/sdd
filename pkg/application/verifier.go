package application

import (
	"github.com/networkteam/sdd/internal/basefacts"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
)

// VerifierPolicy is how far the draft verifier checks a capture against its
// grounding reading.
type VerifierPolicy struct {
	// Mode is off or prose; empty means off.
	Mode string
	// Skip is never or failure; empty means failure.
	Skip string
	// Kinds is the verify mode (off, grounding or prose) each entry
	// kind is checked at (model.VerifyConfig.ModeFor); a kind it lacks takes
	// Mode and the grounding GroundingPolicy enforces.
	Kinds map[string]string
	// StricterKinds names, for each kind, the kinds checked more strictly
	// (model.VerifyConfig.StricterKinds): where it names any, pre-flight also
	// tests that the draft fits its kind.
	StricterKinds map[string][]string
}

// verifierFor is the resolved policy a draft of kind is checked under.
func (r *ProjectRuntime) verifierFor(kind string) model.VerifierPolicy {
	policy := r.options.Verifier.resolved()
	if mode, ok := r.options.Verifier.Kinds[kind]; ok {
		_, policy.Mode = model.VerifyMode(mode).Settings()
	}
	return policy
}

// enforcesGrounding reports whether a draft of kind owes a grounding reading.
func (r *ProjectRuntime) enforcesGrounding(kind string) bool {
	if mode, ok := r.options.Verifier.Kinds[kind]; ok {
		enforce, _ := model.VerifyMode(mode).Settings()
		return enforce
	}
	return r.options.Grounding.resolved().Enforce
}

// kindFit is the kind-fit check pre-flight adds for a draft of kind; nil
// where no kind is checked more strictly than it.
func (r *ProjectRuntime) kindFit(kind string) *model.KindFit {
	stricter := r.options.Verifier.StricterKinds[kind]
	if len(stricter) == 0 {
		return nil
	}
	fit := &model.KindFit{Kind: model.Kind(kind), Question: basefacts.KindQuestion(model.Kind(kind))}
	for _, name := range stricter {
		fit.Stricter = append(fit.Stricter, model.KindTest{Kind: model.Kind(name), Question: basefacts.KindQuestion(model.Kind(name))})
	}
	return fit
}

func (p VerifierPolicy) resolved() model.VerifierPolicy {
	return model.VerifierPolicy{Mode: model.VerifierMode(p.Mode), Skip: model.VerifierSkip(p.Skip)}.WithDefaults()
}

// lightPreflight builds the prose verifier's pre-flight over reading, sized
// by llm.context_tokens or the fixed default; nil when the verifier is off.
func (r *ProjectRuntime) lightPreflight(reading *captureReading, kind string) *query.LightPreflight {
	if r.verifierFor(kind).Mode == model.VerifierOff || reading == nil {
		return nil
	}
	budget := model.LightBudgetChars(r.options.ContextTokens)
	return &query.LightPreflight{Full: reading.full, Listed: reading.listed, SetAside: reading.setAside, Shown: reading.shown, BudgetChars: budget}
}

// captureReading is the grounding reading of one capture instance as a light
// pre-flight carries it.
type captureReading struct {
	full     []string
	listed   []string
	setAside []model.GroundingVerdict
	shown    []string
}
