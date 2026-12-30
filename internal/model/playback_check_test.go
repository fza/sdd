package model_test

import (
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

func TestPlaybackCheck_LineNamesTheCheckAndWhenItRuns(t *testing.T) {
	deepProject := model.VerifyConfig{Mode: model.VerifyDeep}
	cases := []struct {
		name  string
		check model.PlaybackCheck
		want  string
	}{
		{
			"guided off",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyOff, Dialogue: model.DialogueGuided},
			"Check for this gap: off (pre-flight against the referenced entries only), after the user confirms.",
		},
		{
			"guided grounding",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyGrounding, Dialogue: model.DialogueGuided},
			"Check for this gap: grounding (the grounding reading, then pre-flight against the referenced entries only), after the user confirms.",
		},
		{
			"guided prose",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyProse, Dialogue: model.DialogueGuided},
			"Check for this gap: prose (grounding, then pre-flight), after the user confirms.",
		},
		{
			"guided deep",
			model.PlaybackCheck{Kind: "directive", Mode: model.VerifyDeep, DeepElsewhere: true, Dialogue: model.DialogueGuided},
			"Check for this directive: deep (grounding, then pre-flight's mechanical checks and the deep verifier), after the user confirms.",
		},
		{
			"guided deep weighed",
			model.PlaybackCheck{Kind: "directive", Mode: model.VerifyDeep, SkipWeighed: true, Dialogue: model.DialogueGuided},
			"Check for this directive: deep (grounding, then pre-flight's mechanical checks and the deep verifier, unless the user skips it when asked), after the user confirms.",
		},
		{
			"guided done capped under a deep project",
			model.PlaybackCheck{Kind: "done", Mode: deepProject.ModeFor("done"), DeepElsewhere: true, Dialogue: model.DialogueGuided},
			"Check for this done: prose (grounding, then pre-flight), after the user confirms; no deep reading for this kind.",
		},
		{
			"guided kind named grounding beside a deep kind",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyGrounding, DeepElsewhere: true, Dialogue: model.DialogueGuided},
			"Check for this gap: grounding (the grounding reading, then pre-flight against the referenced entries only), after the user confirms; no deep reading for this kind.",
		},
		{
			"guided served again after the checks ran over the current draft",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyProse, Current: true, Dialogue: model.DialogueGuided},
			"Check for this gap: prose (grounding, then pre-flight), ran after the last confirm.",
		},
		{
			"guided deep weighed served again",
			model.PlaybackCheck{Kind: "directive", Mode: model.VerifyDeep, SkipWeighed: true, Current: true, Dialogue: model.DialogueGuided},
			"Check for this directive: deep (grounding, then pre-flight's mechanical checks and the deep verifier, unless the user skips it when asked), ran after the last confirm.",
		},
		{
			"auto off with the checks current",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyOff, Current: true, Dialogue: model.DialogueAuto},
			"Check for this gap: off (pre-flight against the referenced entries only), after you confirm.",
		},
		{
			"assisted with the checks current",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyProse, Current: true, Dialogue: model.DialogueAssisted},
			"Check for this gap: prose (grounding, then pre-flight), ran before this playback.",
		},
		{
			"auto off",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyOff, Dialogue: model.DialogueAuto},
			"Check for this gap: off (pre-flight against the referenced entries only), after you confirm.",
		},
		{
			"auto grounding",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyGrounding, Dialogue: model.DialogueAuto},
			"Check for this gap: grounding (the grounding reading, then pre-flight against the referenced entries only), after you confirm.",
		},
		{
			"auto prose",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyProse, Dialogue: model.DialogueAuto},
			"Check for this gap: prose (grounding, then pre-flight), ran before this playback.",
		},
		{
			"auto deep weighed runs without a person to weigh it",
			model.PlaybackCheck{Kind: "directive", Mode: model.VerifyDeep, SkipWeighed: true, Dialogue: model.DialogueAuto},
			"Check for this directive: deep (grounding, then pre-flight's mechanical checks and the deep verifier), ran before this playback.",
		},
		{
			"auto done capped under a deep project",
			model.PlaybackCheck{Kind: "done", Mode: deepProject.ModeFor("done"), DeepElsewhere: true, Dialogue: model.DialogueAuto},
			"Check for this done: prose (grounding, then pre-flight), ran before this playback; no deep reading for this kind.",
		},
		{
			"assisted off",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyOff, Dialogue: model.DialogueAssisted},
			"Check for this gap: off (pre-flight against the referenced entries only), ran before this playback.",
		},
		{
			"assisted grounding",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyGrounding, Dialogue: model.DialogueAssisted},
			"Check for this gap: grounding (the grounding reading, then pre-flight against the referenced entries only), ran before this playback.",
		},
		{
			"assisted prose",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyProse, Dialogue: model.DialogueAssisted},
			"Check for this gap: prose (grounding, then pre-flight), ran before this playback.",
		},
		{
			"assisted deep",
			model.PlaybackCheck{Kind: "directive", Mode: model.VerifyDeep, Dialogue: model.DialogueAssisted},
			"Check for this directive: deep (grounding, then pre-flight's mechanical checks and the deep verifier), ran before this playback.",
		},
		{
			"assisted insight capped under a deep project",
			model.PlaybackCheck{Kind: "insight", Mode: deepProject.ModeFor("insight"), DeepElsewhere: true, Dialogue: model.DialogueAssisted},
			"Check for this insight: prose (grounding, then pre-flight), ran before this playback; no deep reading for this kind.",
		},
		{
			"unset dialogue mode reads as guided",
			model.PlaybackCheck{Kind: "gap", Mode: model.VerifyProse},
			"Check for this gap: prose (grounding, then pre-flight), after the user confirms.",
		},
		{
			"no kind yet",
			model.PlaybackCheck{Mode: model.VerifyProse, Dialogue: model.DialogueGuided},
			"Check for this draft: prose (grounding, then pre-flight), after the user confirms.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.check.Line(); got != tc.want {
				t.Fatalf("the line should name the check, its timing and any missing deep reading:\ngot  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestPlaybackCheck_BeforeFollowsTheDialogueAndTheVerifier(t *testing.T) {
	cases := []struct {
		dialogue model.DialogueMode
		mode     model.VerifyMode
		want     bool
	}{
		{model.DialogueGuided, model.VerifyDeep, false},
		{model.DialogueGuided, model.VerifyOff, false},
		{model.DialogueAuto, model.VerifyOff, false},
		{model.DialogueAuto, model.VerifyGrounding, false},
		{model.DialogueAuto, model.VerifyProse, true},
		{model.DialogueAuto, model.VerifyDeep, true},
		{model.DialogueAssisted, model.VerifyOff, true},
		{model.DialogueAssisted, model.VerifyGrounding, true},
	}
	for _, tc := range cases {
		t.Run(string(tc.dialogue)+"/"+string(tc.mode), func(t *testing.T) {
			check := model.PlaybackCheck{Mode: tc.mode, Dialogue: tc.dialogue}
			if got := check.Before(); got != tc.want {
				t.Fatalf("the checks should run before the playback only in an autonomous dialogue whose verifier is on, or in assisted; got %v", got)
			}
		})
	}
}

func TestLongestPlaybackCheckLineHoldsTheLongestServedLine(t *testing.T) {
	longest := model.LongestPlaybackCheckLine()
	for _, kind := range append(model.SignalKindValues(), model.DecisionKindValues()...) {
		for _, mode := range model.VerifyMode("").AllowedValues() {
			for _, dialogue := range model.DialogueModes() {
				reServed := model.PlaybackCheck{Kind: kind, Mode: model.VerifyMode(mode), DeepElsewhere: true, SkipWeighed: true, Current: true, Dialogue: dialogue}
				if got := len(reServed.Line()); got > longest {
					t.Errorf("a re-served %s %s line under %s is %d bytes, beyond the %d-byte bound", dialogue, kind, mode, got, longest)
				}
			}
		}
	}
}
