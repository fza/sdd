package model_test

import (
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

// `sdd config` shows the defaults a run uses for the verify block.
func TestEffectiveConfigValues_ShowVerifyDefaults(t *testing.T) {
	values := verifyValuesByKey(model.EffectiveConfigValues(model.BaseConfig{}, nil, nil))
	for key, want := range map[string]string{
		"verify.mode":      "prose",
		"verify.skip":      "failure",
		"verify.prefilter": "true",
	} {
		if got := values[key]; got.Value != want || got.Source != model.ConfigSourceDefault {
			t.Errorf("%s = %+v, want the default %s", key, got, want)
		}
	}
}

func TestEffectiveConfigValues_PrefilterSetOffShowsFalse(t *testing.T) {
	off := false
	project := &model.PerRepoConfig{}
	project.Verify.Prefilter = &off
	if got := verifyValuesByKey(model.EffectiveConfigValues(model.BaseConfig{}, project, nil))["verify.prefilter"]; got.Value != "false" || got.Source != model.ConfigSourceProject {
		t.Fatalf("a prefilter switched off should show false from the project, got %+v", got)
	}
}

func verifyValuesByKey(values []model.ConfigValue) map[string]model.ConfigValue {
	byKey := make(map[string]model.ConfigValue, len(values))
	for _, v := range values {
		byKey[v.Key] = v
	}
	return byKey
}

func TestGroundingPolicy_PrefilterOnByDefault(t *testing.T) {
	if !(model.VerifyConfig{}).GroundingPolicy().Prefilter {
		t.Fatal("an unset verify.prefilter should be on")
	}
	off := false
	if (model.VerifyConfig{Prefilter: &off}).GroundingPolicy().Prefilter {
		t.Fatal("verify.prefilter false should switch it off")
	}
}

// Without an llm_prefilter block the prefilter runs on the llm provider and
// model; every value llm_prefilter sets wins.
func TestResolvedPrefilter(t *testing.T) {
	llm := model.LLMConfig{Provider: "openai", Model: "gpt-x", Timeout: "5m", Concurrency: 2, APIKeys: map[string]string{"openai": "k"}}

	derived := model.BaseConfig{LLM: llm}.ResolvedPrefilter()
	if derived.Provider != "openai" || derived.Model != "gpt-x" {
		t.Errorf("no block should derive the llm provider and model, got %+v", derived)
	}
	if derived.Timeout != "" || derived.Concurrency != 0 || derived.APIKeys["openai"] != "k" {
		t.Errorf("the derived block should keep the prefilter's own bounds and the llm connection, got %+v", derived)
	}

	set := model.BaseConfig{LLM: llm, LLMPrefilter: model.LLMPrefilterConfig{LLMConfig: model.LLMConfig{Model: "gpt-mini", Timeout: "45s"}}}.ResolvedPrefilter()
	if set.Provider != "openai" || set.Model != "gpt-mini" || set.Timeout != "45s" {
		t.Errorf("values llm_prefilter sets should win, got %+v", set)
	}
}

// verify.auto_calibrate is on unless a layer switches it off, and the
// machine-local layer wins.
func TestGroundingPolicy_AutoCalibrateOnByDefault(t *testing.T) {
	if !(model.VerifyConfig{}).GroundingPolicy().AutoCalibrate {
		t.Fatal("an unset verify.auto_calibrate should be on")
	}
	off, on := false, true
	project := &model.PerRepoConfig{}
	project.Verify.AutoCalibrate = &on
	local := &model.PerRepoConfig{}
	local.Verify.AutoCalibrate = &off
	got := verifyValuesByKey(model.EffectiveConfigValues(model.BaseConfig{}, project, local))["verify.auto_calibrate"]
	if got.Value != "false" || got.Source != model.ConfigSourceLocal {
		t.Fatalf("verify.auto_calibrate = %+v: the local layer should switch it off", got)
	}
}

// Without an llm_prefilter block a reading under a Claude host ranks with
// Haiku through the claude CLI; any llm_prefilter value leaves ranking to the
// configured prefilter.
func TestClaudeHostRanking(t *testing.T) {
	llm := model.LLMConfig{Provider: "openai", Model: "gpt-5.5"}
	ranking, ok := model.BaseConfig{LLM: llm}.ClaudeHostRanking()
	if !ok || ranking.Provider != "claude-cli" || ranking.Model != "claude-haiku-5-5" {
		t.Fatalf("no block should rank with Haiku on the claude CLI, got %+v, %v", ranking, ok)
	}
	set := model.LLMPrefilterConfig{LLMConfig: model.LLMConfig{Model: "haiku"}}
	if _, ok := (model.BaseConfig{LLM: llm, LLMPrefilter: set}).ClaudeHostRanking(); ok {
		t.Fatal("a configured llm_prefilter should win over the Claude host default")
	}
}
