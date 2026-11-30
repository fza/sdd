package model

import "strings"

// PlaybackCheck is what a capture's playback names as the draft's final
// check: the mode its kind is checked at, and whether the check ran before
// the playback, ran after the last confirm or runs after the next one.
type PlaybackCheck struct {
	Kind Kind
	// Mode is the mode the draft's kind is checked at (VerifyConfig.ModeFor).
	Mode VerifyMode
	// DeepElsewhere is whether verify.mode or another kind is checked deep.
	DeepElsewhere bool
	// SkipWeighed is verify.skip: weighed, under which a person weighs the
	// deep verifier before it runs.
	SkipWeighed bool
	// Current is whether the checks already ran over the current draft, as
	// when they left a point open and the playback is served again.
	Current  bool
	Dialogue DialogueMode
}

// Before reports whether the checks run before the playback: in an
// autonomous dialogue no dialogue edits follow, so they run first where the
// verifier is on, and always in assisted, whose person approves only a
// checked draft.
func (c PlaybackCheck) Before() bool {
	if !c.Dialogue.AgentAnswers() {
		return false
	}
	_, verifier := c.Mode.Settings()
	return c.Dialogue == DialogueAssisted || verifier != VerifierOff
}

// Line is the playback's line naming the check, for example "Check for this
// done: prose (grounding, then pre-flight), after the user confirms; no deep
// reading for this kind."
func (c PlaybackCheck) Line() string {
	subject := "this draft"
	if c.Kind != "" {
		subject = "this " + string(c.Kind)
	}
	var b strings.Builder
	b.WriteString("Check for " + subject + ": " + c.steps() + ", ")
	switch {
	case c.Before():
		b.WriteString("ran before this playback")
	case c.Dialogue.AgentAnswers():
		b.WriteString("after you confirm")
	case c.Current:
		b.WriteString("ran after the last confirm")
	default:
		b.WriteString("after the user confirms")
	}
	if c.DeepElsewhere && c.Mode != VerifyDeep {
		b.WriteString("; no deep reading for this kind")
	}
	b.WriteString(".")
	return b.String()
}

func (c PlaybackCheck) steps() string {
	switch c.Mode {
	case VerifyGrounding:
		return "grounding (the grounding reading, then pre-flight against the referenced entries only)"
	case VerifyProse:
		return "prose (grounding, then pre-flight)"
	case VerifyDeep:
		if c.SkipWeighed && !c.Dialogue.AgentAnswers() {
			return "deep (grounding, then pre-flight's mechanical checks and the deep verifier, unless the user skips it when asked)"
		}
		return "deep (grounding, then pre-flight's mechanical checks and the deep verifier)"
	}
	return "off (pre-flight against the referenced entries only)"
}

// LongestPlaybackCheckLine is the byte length of the longest line a
// PlaybackCheck can render, over every kind, mode, dialogue mode and flag.
func LongestPlaybackCheckLine() int {
	longest := 0
	for _, kind := range append(SignalKindValues(), DecisionKindValues()...) {
		for _, mode := range VerifyMode("").AllowedValues() {
			for _, dialogue := range DialogueModes() {
				for _, deepElsewhere := range []bool{false, true} {
					for _, skipWeighed := range []bool{false, true} {
						for _, current := range []bool{false, true} {
							check := PlaybackCheck{Kind: kind, Mode: VerifyMode(mode), DeepElsewhere: deepElsewhere, SkipWeighed: skipWeighed, Current: current, Dialogue: dialogue}
							longest = max(longest, len(check.Line()))
						}
					}
				}
			}
		}
	}
	return longest
}
