package model

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// VerifyMode is how carefully a capture is checked against the graph before
// it is written: it sets grounding enforcement and the draft verifier
// together, so no invalid pair can be chosen. The modes build up, so their
// order is the strictness a machine-local layer may only raise.
type VerifyMode string

const (
	VerifyOff       VerifyMode = "off"
	VerifyGrounding VerifyMode = "grounding"
	VerifyProse     VerifyMode = "prose"
)

// DefaultVerifyMode is the mode an unset verify.mode resolves to.
const DefaultVerifyMode = VerifyProse

// AllowedValues lists the modes, loosest first.
func (VerifyMode) AllowedValues() []string {
	return closedValues(VerifyOff, VerifyGrounding, VerifyProse)
}

// ParseVerifyMode reads a mode, refusing one outside the set.
func ParseVerifyMode(value string) (VerifyMode, error) {
	err := checkClosedValue("verify.mode", value, VerifyMode("").AllowedValues())
	if err != nil {
		return "", err
	}
	return VerifyMode(value), nil
}

// Settings returns whether the mode enforces grounding and the verifier mode
// it runs; an empty mode is off.
func (m VerifyMode) Settings() (enforce bool, verifier VerifierMode) {
	switch m {
	case VerifyGrounding:
		return true, VerifierOff
	case VerifyProse:
		return true, VerifierProse
	}
	return false, VerifierOff
}

// VerifierMode is how far the draft verifier checks a capture against its
// grounding reading.
type VerifierMode string

const (
	VerifierOff   VerifierMode = "off"
	VerifierProse VerifierMode = "prose"
)

// VerifierSkip is when a pre-flight the model did not judge, its answer cut
// at the token cap or its call timed out, may be skipped, ordered from the
// loosest to the strictest.
type VerifierSkip string

const (
	VerifierSkipFailure VerifierSkip = "failure"
	VerifierSkipNever   VerifierSkip = "never"
)

// AllowedValues lists the skips, loosest first.
func (VerifierSkip) AllowedValues() []string {
	return closedValues(VerifierSkipFailure, VerifierSkipNever)
}

// VerifyConfig is the `verify` block. Mode and skip are policy: the
// user-global and the committed config set them, the committed value wins,
// and the machine-local config may only tighten them. Pointers tell an unset
// grounding key from one a layer sets.
type VerifyConfig struct {
	Mode VerifyMode   `yaml:"mode,omitempty"`
	Skip VerifierSkip `yaml:"skip,omitempty"`
	// JudgeTimeout and JudgeMinimum bound the ranking judge of a graph
	// check (ResolvedJudgeTimeout, ResolvedJudgeMinimum).
	JudgeTimeout  JudgeDuration `yaml:"judge_timeout,omitempty"`
	JudgeMinimum  *int          `yaml:"judge_minimum,omitempty"`
	PrefilterFrom *int          `yaml:"prefilter_from,omitempty"`
	// Prefilter switches the prefilter on; on by default.
	Prefilter *bool `yaml:"prefilter,omitempty"`
	// AutoCalibrate lets `sdd serve` score the ranking judge's unscored
	// labelled pairs in the background; on by default.
	AutoCalibrate *bool `yaml:"auto_calibrate,omitempty"`
	// Kinds sets the mode per entry kind; see ModeFor.
	Kinds map[Kind]VerifyMode `yaml:"kinds,omitempty"`
}

// ModeFor is the mode a draft of kind is checked at: the mode Kinds names
// for it, else Mode.
func (c VerifyConfig) ModeFor(kind Kind) VerifyMode {
	c = c.KnownValues()
	if named, ok := c.Kinds[kind]; ok {
		return named
	}
	return c.ResolvedMode()
}

// StricterKinds lists the kinds checked more strictly than kind: those an
// unnamed kind's Mode or a named kind's own mode puts above it; nil when
// none is. The drafter picks the kind, so pre-flight tests that such a draft
// fits it (KindFit).
func (c VerifyConfig) StricterKinds(kind Kind) []Kind {
	own := c.ModeFor(kind)
	var stricter []Kind
	for _, other := range append(SignalKindValues(), DecisionKindValues()...) {
		if strictness(c.ModeFor(other)) > strictness(own) {
			stricter = append(stricter, other)
		}
	}
	return stricter
}

// KindFit asks pre-flight whether a draft fits its kind, for a kind the
// project checks less strictly than another: the drafter picks the kind,
// so a misfit would let a draft dodge the stricter check.
type KindFit struct {
	Kind     Kind
	Question string
	// Stricter are the kinds checked more strictly, each with the question
	// it answers.
	Stricter []KindTest
}

// KindTest is an entry kind and the one question it answers.
type KindTest struct {
	Kind     Kind
	Question string
}

// AllowedValues lists the entry kinds, signals first.
func (Kind) AllowedValues() []string {
	return closedValues(append(SignalKindValues(), DecisionKindValues()...)...)
}

// VerifierPolicy is the resolved verifier configuration of one project.
type VerifierPolicy struct {
	Mode VerifierMode
	Skip VerifierSkip
}

// VerifierPolicy resolves the block's verifier keys against the defaults.
func (c VerifyConfig) VerifierPolicy() VerifierPolicy {
	c = c.KnownValues()
	_, mode := c.ResolvedMode().Settings()
	return VerifierPolicy{Mode: mode, Skip: c.Skip}.WithDefaults()
}

// WithDefaults fills the unset values: off, skip on failure.
func (p VerifierPolicy) WithDefaults() VerifierPolicy {
	if p.Mode == "" {
		p.Mode = VerifierOff
	}
	if p.Skip == "" {
		p.Skip = VerifierSkipFailure
	}
	return p
}

// KnownValues clears every closed value outside its set, so a value a newer
// sdd wrote or a typo leaves its key to the layer below
// (20260921-174543-d-cpt-tv9); IgnoredSettings reports it.
func (c VerifyConfig) KnownValues() VerifyConfig {
	if !isClosedValue(c.Mode) {
		c.Mode = ""
	}
	if !isClosedValue(c.Skip) {
		c.Skip = ""
	}
	if !c.JudgeTimeout.Known() {
		c.JudgeTimeout = ""
	}
	if c.JudgeMinimum != nil && *c.JudgeMinimum < 1 {
		c.JudgeMinimum = nil
	}
	if len(c.Kinds) > 0 {
		known := make(map[Kind]VerifyMode, len(c.Kinds))
		for kind, mode := range c.Kinds {
			if isClosedValue(kind) && isClosedValue(mode) {
				known[kind] = mode
			}
		}
		c.Kinds = known
	}
	return c
}

func isClosedValue[S interface {
	~string
	ClosedValues
}](value S) bool {
	return slices.Contains(value.AllowedValues(), string(value))
}

// JudgeDuration is a verify.judge_timeout value: a duration such as 1m, or
// 0 for no limit.
type JudgeDuration string

// Known reports whether the value is unset or a duration of 0 or more.
func (d JudgeDuration) Known() bool {
	_, ok := d.Duration()
	return d == "" || ok
}

// Duration is the value as a duration of 0 or more; false when it is none.
func (d JudgeDuration) Duration() (time.Duration, bool) {
	value, err := time.ParseDuration(string(d))
	return value, err == nil && value >= 0
}

// The judge limits of a graph check while verify.judge_timeout and
// verify.judge_minimum are unset. A limit under MinJudgeTimeout reads as it:
// no shorter wait is useful.
const (
	DefaultJudgeTimeout = time.Minute
	MinJudgeTimeout     = 30 * time.Second
	DefaultJudgeMinimum = 50
)

// NoJudgeTimeout is the resolved limit of verify.judge_timeout 0: the judge
// runs until it is done.
const NoJudgeTimeout time.Duration = -1

// ResolvedJudgeTimeout is how long a graph check waits for its ranking
// judge: verify.judge_timeout, at least MinJudgeTimeout, NoJudgeTimeout for
// 0, else DefaultJudgeTimeout.
func (c VerifyConfig) ResolvedJudgeTimeout() time.Duration {
	d, ok := c.JudgeTimeout.Duration()
	switch {
	case !ok:
		return DefaultJudgeTimeout
	case d == 0:
		return NoJudgeTimeout
	}
	return max(d, MinJudgeTimeout)
}

// ResolvedJudgeMinimum is the count of candidates a graph check has the
// judge score before it goes on without it: verify.judge_minimum, else
// DefaultJudgeMinimum.
func (c VerifyConfig) ResolvedJudgeMinimum() int {
	if c.JudgeMinimum == nil || *c.JudgeMinimum < 1 {
		return DefaultJudgeMinimum
	}
	return *c.JudgeMinimum
}

func ignoredVerifyValues(c VerifyConfig) []IgnoredSetting {
	var ignored []IgnoredSetting
	for _, setting := range []struct {
		key, value string
		allowed    []string
	}{
		{"verify.mode", string(c.Mode), c.Mode.AllowedValues()},
		{"verify.skip", string(c.Skip), c.Skip.AllowedValues()},
	} {
		if setting.value != "" && !slices.Contains(setting.allowed, setting.value) {
			ignored = append(ignored, IgnoredSetting{Key: setting.key, Reason: fmt.Sprintf("%q is not %s", setting.value, oneOf(setting.allowed))})
		}
	}
	if !c.JudgeTimeout.Known() {
		ignored = append(ignored, IgnoredSetting{Key: "verify.judge_timeout", Reason: fmt.Sprintf("%q is no duration such as 1m, nor 0", c.JudgeTimeout)})
	}
	if c.JudgeMinimum != nil && *c.JudgeMinimum < 1 {
		ignored = append(ignored, IgnoredSetting{Key: "verify.judge_minimum", Reason: fmt.Sprintf("%d is no count of 1 or more", *c.JudgeMinimum)})
	}
	for _, kind := range slices.Sorted(maps.Keys(c.Kinds)) {
		mode, key := c.Kinds[kind], "verify.kinds."+string(kind)
		switch {
		case !isClosedValue(kind):
			ignored = append(ignored, IgnoredSetting{Key: key, Reason: fmt.Sprintf("%q is not an entry kind", kind)})
		case !isClosedValue(mode):
			ignored = append(ignored, IgnoredSetting{Key: key, Reason: fmt.Sprintf("%q is not %s", mode, oneOf(mode.AllowedValues()))})
		}
	}
	return ignored
}

func mergeVerifyConfig(base, overlay VerifyConfig) VerifyConfig {
	out := base.KnownValues()
	overlay = overlay.KnownValues()
	if overlay.Mode != "" {
		out.Mode = overlay.Mode
	}
	if overlay.Skip != "" {
		out.Skip = overlay.Skip
	}
	if overlay.JudgeTimeout != "" {
		out.JudgeTimeout = overlay.JudgeTimeout
	}
	if overlay.JudgeMinimum != nil {
		out.JudgeMinimum = overlay.JudgeMinimum
	}
	if len(overlay.Kinds) > 0 {
		// KnownValues gave out a map of its own, so base stays unchanged.
		if out.Kinds == nil {
			out.Kinds = make(map[Kind]VerifyMode, len(overlay.Kinds))
		}
		maps.Copy(out.Kinds, overlay.Kinds)
	}
	if overlay.Prefilter != nil {
		out.Prefilter = overlay.Prefilter
	}
	if overlay.AutoCalibrate != nil {
		out.AutoCalibrate = overlay.AutoCalibrate
	}
	if overlay.PrefilterFrom != nil {
		out.PrefilterFrom = overlay.PrefilterFrom
	}
	return out
}

func knownVerifyLayer(layer *PerRepoConfig) *PerRepoConfig {
	if layer == nil {
		return nil
	}
	known := *layer
	known.Verify = layer.Verify.KnownValues()
	return &known
}

// LayerSetting is an ignored setting with the layer it stands in.
type LayerSetting struct {
	Source ConfigValueSource
	IgnoredSetting
}

// HonoredVerifyLayers drops the known verify values a layer may not set where
// it stands: a machine-local value loosening what the user-global and
// committed layers set. A read resolves the rest and warns of each one it
// dropped, so one misplaced value never stops sdd for everyone reading the
// layer (20260921-174543-d-cpt-tv9); a write refuses it
// (VerifyKeyRefusal). files names the file behind each layer; each reason
// names the key and the files it judges.
func HonoredVerifyLayers(global BaseConfig, committed, local *PerRepoConfig, files map[ConfigValueSource]string) (BaseConfig, *PerRepoConfig, *PerRepoConfig, []LayerSetting) {
	global.Verify = global.Verify.KnownValues()
	committed, local = knownVerifyLayer(committed), knownVerifyLayer(local)
	var dropped []LayerSetting
	for {
		problems := verifyLayerProblems(global, committed, local, files)
		if len(problems) == 0 {
			return global, committed, local, dropped
		}
		problem := problems[0]
		source, ok := dropVerifyValue(problem.key, local)
		if !ok {
			return global, committed, local, dropped
		}
		dropped = append(dropped, LayerSetting{Source: source, IgnoredSetting: IgnoredSetting{Key: problem.key, Reason: problem.err.Error()}})
	}
}

// dropVerifyValue clears the value a verify layer problem under key stands
// on, in the layer holding it; false when no layer holds one to clear.
func dropVerifyValue(key string, local *PerRepoConfig) (ConfigValueSource, bool) {
	switch {
	case key == "verify.mode" && local != nil:
		local.Verify.Mode = ""
		return ConfigSourceLocal, true
	case key == "verify.skip" && local != nil:
		local.Verify.Skip = ""
		return ConfigSourceLocal, true
	case strings.HasPrefix(key, "verify.kinds.") && local != nil:
		kind := Kind(strings.TrimPrefix(key, "verify.kinds."))
		if _, ok := local.Verify.Kinds[kind]; !ok {
			return "", false
		}
		local.Verify.Kinds = maps.Clone(local.Verify.Kinds)
		delete(local.Verify.Kinds, kind)
		return ConfigSourceLocal, true
	}
	return "", false
}

// VerifyKeyRefusal is the write side of HonoredVerifyLayers, unknown values
// included, judging only key: the first refusal under key or a block holding
// it, so a value elsewhere never blocks a write to key
// (20260921-174543-d-cpt-tv9).
func VerifyKeyRefusal(key string, global BaseConfig, committed, local *PerRepoConfig, files map[ConfigValueSource]string) error {
	for _, problem := range verifyLayerProblems(global, committed, local, files) {
		if key == problem.key || strings.HasPrefix(key, problem.key+".") {
			return problem.err
		}
	}
	return nil
}

type verifyProblem struct {
	key string
	err error
}

func verifyLayerProblems(global BaseConfig, committed, local *PerRepoConfig, files map[ConfigValueSource]string) []verifyProblem {
	var problems []verifyProblem
	refuse := func(key string, err error) {
		problems = append(problems, verifyProblem{key: key, err: err})
	}
	layers := []struct {
		source ConfigValueSource
		cfg    BaseConfig
	}{{ConfigSourceGlobal, global}}
	if committed != nil {
		layers = append(layers, struct {
			source ConfigValueSource
			cfg    BaseConfig
		}{ConfigSourceProject, committed.BaseConfig})
	}
	if local != nil {
		layers = append(layers, struct {
			source ConfigValueSource
			cfg    BaseConfig
		}{ConfigSourceLocal, local.BaseConfig})
	}
	for _, layer := range layers {
		for _, unknown := range ignoredVerifyValues(layer.cfg.Verify) {
			refuse(unknown.Key, fmt.Errorf("%s: %s %s", layerFile(layer.source, files), unknown.Key, unknown.Reason))
		}
	}
	shared := MergeBaseConfig(global, BaseConfig{})
	if committed != nil {
		shared = MergeBaseConfig(shared, committed.BaseConfig)
	}
	if local != nil {
		lowerMode := shared.Verify.Mode
		if lowerMode == "" {
			lowerMode = DefaultVerifyMode
		}
		lowerSkip := shared.Verify.VerifierPolicy().Skip
		if mode := local.Verify.Mode; mode != "" && strictness(mode) < strictness(lowerMode) {
			refuse("verify.mode", fmt.Errorf("%s: verify.mode %s is refused in the machine-local config, which may only raise the %s the shared layers resolve to; lower it in %s",
				layerFile(ConfigSourceLocal, files), mode, lowerMode, sharedVerifyFile(global, committed, "mode", files)))
		}
		if skip := local.Verify.Skip; skip != "" && strictness(skip) < strictness(lowerSkip) {
			refuse("verify.skip", fmt.Errorf("%s: verify.skip %s is refused in the machine-local config, which may only tighten the %s the shared layers set toward never; loosen it in %s",
				layerFile(ConfigSourceLocal, files), skip, lowerSkip, sharedVerifyFile(global, committed, "skip", files)))
		}
		resolved := MergeBaseConfig(shared, local.BaseConfig)
		for _, kind := range append(SignalKindValues(), DecisionKindValues()...) {
			lower, raised := shared.Verify.ModeFor(kind), resolved.Verify.ModeFor(kind)
			if strictness(raised) < strictness(lower) {
				refuse("verify.kinds."+string(kind), fmt.Errorf("%s: verify.kinds.%s %s is refused in the machine-local config, which may only raise the %s the shared layers resolve %s to",
					layerFile(ConfigSourceLocal, files), kind, raised, lower, kind))
			}
		}
	}
	return problems
}

// strictness is a value's place in its type's AllowedValues, which lists the
// loosest first.
func strictness[S interface {
	~string
	ClosedValues
}](value S) int {
	return slices.Index(value.AllowedValues(), string(value))
}

func layerFile(source ConfigValueSource, files map[ConfigValueSource]string) string {
	if file := files[source]; file != "" {
		return file
	}
	return string(source) + " config"
}

// sharedVerifyFile names the shared layer whose value a local one would
// loosen: the committed config when it sets the key, else the user-global.
func sharedVerifyFile(global BaseConfig, committed *PerRepoConfig, key string, files map[ConfigValueSource]string) string {
	if committed != nil {
		if (key == "mode" && committed.Verify.Mode != "") || (key == "skip" && committed.Verify.Skip != "") {
			return layerFile(ConfigSourceProject, files)
		}
	}
	if (key == "mode" && global.Verify.Mode != "") || (key == "skip" && global.Verify.Skip != "") {
		return layerFile(ConfigSourceGlobal, files)
	}
	return layerFile(ConfigSourceProject, files)
}

// ResolvedMode is the block's mode, DefaultVerifyMode when unset or unknown.
func (c VerifyConfig) ResolvedMode() VerifyMode {
	if !isClosedValue(c.Mode) {
		return DefaultVerifyMode
	}
	return c.Mode
}
