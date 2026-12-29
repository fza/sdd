package model_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

var verifierFiles = map[model.ConfigValueSource]string{
	model.ConfigSourceGlobal:  "global.yaml",
	model.ConfigSourceProject: ".sdd/config.yaml",
	model.ConfigSourceLocal:   ".sdd/config.local.yaml",
}

// checkVerifyLayers is the first value HonoredVerifyLayers drops, as an
// error; nil when it drops none.
func checkVerifyLayers(global model.BaseConfig, committed, local *model.PerRepoConfig, files map[model.ConfigValueSource]string) error {
	_, _, _, dropped := model.HonoredVerifyLayers(global, committed, local, files)
	if len(dropped) == 0 {
		return nil
	}
	return errors.New(dropped[0].Reason)
}

// A read drops what a layer may not set where it stands and resolves the
// rest: the shared value stands in for a loosening local one.
func TestHonoredVerifyLayers_KeepsTheSharedValueForADroppedLocalOne(t *testing.T) {
	committed, local := verifyLayer(model.VerifyProse, ""), verifyLayer(model.VerifyGrounding, "")
	_, honoredCommitted, honoredLocal, dropped := model.HonoredVerifyLayers(model.BaseConfig{}, committed, local, verifierFiles)
	if len(dropped) != 1 || dropped[0].Key != "verify.mode" || dropped[0].Source != model.ConfigSourceLocal {
		t.Fatalf("the loosening local verify.mode should be dropped from the local layer, got %+v", dropped)
	}
	resolved := model.MergeConfig(honoredCommitted, honoredLocal)
	if resolved.Verify.Mode != model.VerifyProse || local.Verify.Mode != model.VerifyGrounding {
		t.Fatalf("the committed mode should resolve and the caller's layer stay untouched, got %q and %q", resolved.Verify.Mode, local.Verify.Mode)
	}
}

func verifyLayer(mode model.VerifyMode, skip model.VerifierSkip) *model.PerRepoConfig {
	cfg := &model.PerRepoConfig{}
	cfg.Verify = model.VerifyConfig{Mode: mode, Skip: skip}
	return cfg
}

// Each mode sets grounding enforcement and the verifier mode as one pair, and
// an unset mode is prose.
func TestVerifyModeSetsEnforcementAndVerifier(t *testing.T) {
	cases := []struct {
		mode     model.VerifyMode
		enforce  bool
		verifier model.VerifierMode
	}{
		{"", true, model.VerifierProse},
		{model.VerifyOff, false, model.VerifierOff},
		{model.VerifyGrounding, true, model.VerifierOff},
		{model.VerifyProse, true, model.VerifierProse},
	}
	for _, tc := range cases {
		t.Run(string(tc.mode), func(t *testing.T) {
			block := model.VerifyConfig{Mode: tc.mode}
			if got, _ := block.ResolvedMode().Settings(); got != tc.enforce {
				t.Errorf("grounding enforcement should follow the mode, got %v", got)
			}
			if got := block.VerifierPolicy().Mode; got != tc.verifier {
				t.Errorf("the verifier mode should follow the mode, got %s", got)
			}
			err := checkVerifyLayers(model.BaseConfig{}, verifyLayer(tc.mode, ""), nil, verifierFiles)
			if err != nil {
				t.Errorf("every mode should resolve: %v", err)
			}
		})
	}
}

func TestParseVerifyMode(t *testing.T) {
	for _, mode := range []string{"off", "grounding", "prose"} {
		parsed, err := model.ParseVerifyMode(mode)
		if err != nil || string(parsed) != mode {
			t.Errorf("mode %s should parse, got %q, %v", mode, parsed, err)
		}
	}
	_, err := model.ParseVerifyMode("light")
	if err == nil || !strings.Contains(err.Error(), `verify.mode "light"`) {
		t.Fatalf("a mode outside the set should be refused naming the key, got %v", err)
	}
}

func TestHonoredVerifyLayers_LocalMayOnlyTighten(t *testing.T) {
	committed := verifyLayer(model.VerifyProse, model.VerifierSkipNever)
	for _, tc := range []struct {
		name  string
		local *model.PerRepoConfig
		want  string
	}{
		{"lower mode", verifyLayer(model.VerifyGrounding, ""), "verify.mode grounding is refused in the machine-local config"},
		{"mode off", verifyLayer(model.VerifyOff, ""), "verify.mode off is refused in the machine-local config"},
		{"looser skip", verifyLayer("", model.VerifierSkipFailure), "verify.skip failure is refused in the machine-local config"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkVerifyLayers(model.BaseConfig{}, committed, tc.local, verifierFiles)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), ".sdd/config.local.yaml") || !strings.Contains(err.Error(), "in .sdd/config.yaml") {
				t.Fatalf("want a refusal naming %q and both files, got %v", tc.want, err)
			}
		})
	}

	unsetShared := checkVerifyLayers(model.BaseConfig{}, nil, verifyLayer(model.VerifyGrounding, ""), verifierFiles)
	if unsetShared == nil || !strings.Contains(unsetShared.Error(), "may only raise the prose the shared layers resolve to") {
		t.Fatalf("with no shared mode the default prose should bound the local layer, got %v", unsetShared)
	}

	raised := checkVerifyLayers(model.BaseConfig{}, verifyLayer(model.VerifyGrounding, model.VerifierSkipFailure), verifyLayer(model.VerifyProse, model.VerifierSkipNever), verifierFiles)
	if raised != nil {
		t.Fatalf("a local layer raising mode and tightening skip resolves: %v", raised)
	}
}

func TestHonoredVerifyLayers_CommittedWinsOverGlobal(t *testing.T) {
	global := model.BaseConfig{}
	global.Verify.Mode = model.VerifyProse
	committed := verifyLayer(model.VerifyGrounding, "")
	merged := model.MergeConfig(&model.PerRepoConfig{BaseConfig: global}, committed)
	if merged.Verify.ResolvedMode() != model.VerifyGrounding {
		t.Fatalf("the committed mode should win over the global one, got %s", merged.Verify.ResolvedMode())
	}
	err := checkVerifyLayers(global, committed, nil, verifierFiles)
	if err != nil {
		t.Fatalf("committed grounding over global prose resolves: %v", err)
	}
	err = checkVerifyLayers(global, committed, verifyLayer(model.VerifyGrounding, ""), verifierFiles)
	if err != nil {
		t.Fatalf("a local value equal to the committed one resolves: %v", err)
	}
}

func TestHonoredVerifyLayers_PassesUnknownValues(t *testing.T) {
	local := verifyLayer("prosee", "sometimes")
	var global model.BaseConfig
	global.Verify.Mode = "strict"
	for _, tc := range []struct {
		name             string
		global           model.BaseConfig
		committed, local *model.PerRepoConfig
	}{
		{"global", global, nil, nil},
		{"committed", model.BaseConfig{}, verifyLayer("strict", ""), nil},
		{"local under a prose committed mode", model.BaseConfig{}, verifyLayer(model.VerifyProse, model.VerifierSkipNever), local},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkVerifyLayers(tc.global, tc.committed, tc.local, verifierFiles)
			if err != nil {
				t.Fatalf("a read should pass a value it does not know: %v", err)
			}
		})
	}
}

func TestVerifyKeyRefusal_RefusesAnUnknownValueOnWrite(t *testing.T) {
	err := model.VerifyKeyRefusal("verify.mode", model.BaseConfig{}, verifyLayer("strict", ""), nil, verifierFiles)
	if err == nil || !strings.Contains(err.Error(), `.sdd/config.yaml: verify.mode "strict"`) {
		t.Fatalf("a write should refuse an unknown mode naming file and key, got %v", err)
	}
	err = model.VerifyKeyRefusal("verify.skip", model.BaseConfig{}, nil, verifyLayer("", "sometimes"), verifierFiles)
	if err == nil || !strings.Contains(err.Error(), `.sdd/config.local.yaml: verify.skip "sometimes"`) {
		t.Fatalf("a write should refuse an unknown skip naming file and key, got %v", err)
	}
}

func TestMergeBaseConfig_AnUnknownVerifyValueLeavesTheLayerBelow(t *testing.T) {
	var below, above model.BaseConfig
	below.Verify = model.VerifyConfig{Mode: model.VerifyGrounding, Skip: model.VerifierSkipNever}
	above.Verify = model.VerifyConfig{Mode: "prosee", Skip: "sometimes"}
	policy := model.MergeBaseConfig(below, above).Verify.VerifierPolicy()
	if got := model.MergeBaseConfig(below, above).Verify.ResolvedMode(); got != model.VerifyGrounding {
		t.Errorf("an unknown mode should leave the mode below, got %q", got)
	}
	if policy.Skip != model.VerifierSkipNever {
		t.Errorf("an unknown skip should leave the value below, got %+v", policy)
	}
	alone := model.MergeBaseConfig(above, model.BaseConfig{}).Verify
	if alone.ResolvedMode() != model.DefaultVerifyMode || alone.Skip != "" {
		t.Errorf("unknown values with no layer below should clear to unset, got %+v", alone)
	}
}

func TestVerifyConfig_UnknownValuesResolveAsUnset(t *testing.T) {
	block := model.VerifyConfig{Mode: "prosee", Skip: "sometimes"}
	if got := block.ResolvedMode(); got != model.DefaultVerifyMode {
		t.Errorf("an unknown mode should resolve to the default, got %q", got)
	}
	if got, want := block.VerifierPolicy(), (model.VerifyConfig{}).VerifierPolicy(); got.Skip != want.Skip {
		t.Errorf("unknown policy values should resolve to the defaults, got %+v", got)
	}
}

func TestIgnoredSettings_ReportsUnknownVerifyValues(t *testing.T) {
	var layer model.BaseConfig
	layer.Verify = model.VerifyConfig{Mode: "prosee", Skip: "sometimes"}
	reasons := map[string]string{}
	for _, s := range model.IgnoredSettings(layer, model.ConfigSourceProject) {
		reasons[s.Key] = s.Reason
	}
	for key, value := range map[string]string{"verify.mode": "prosee", "verify.skip": "sometimes"} {
		if !strings.Contains(reasons[key], `"`+value+`" is not`) {
			t.Errorf("%s should be reported with its unknown value, got %q", key, reasons[key])
		}
	}
}

func TestVerifierPolicyDefaults(t *testing.T) {
	policy := model.VerifyConfig{}.VerifierPolicy()
	if policy.Mode != model.VerifierProse || policy.Skip != model.VerifierSkipFailure {
		t.Fatalf("defaults are prose and failure, got %+v", policy)
	}
}
