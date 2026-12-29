package model_test

import (
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

// `sdd config` shows the defaults a run uses for the verify block.
func TestEffectiveConfigValues_ShowVerifyDefaults(t *testing.T) {
	values := verifyValuesByKey(model.EffectiveConfigValues(model.BaseConfig{}, nil, nil))
	for key, want := range map[string]string{
		"verify.mode": "prose",
		"verify.skip": "failure",
	} {
		if got := values[key]; got.Value != want || got.Source != model.ConfigSourceDefault {
			t.Errorf("%s = %+v, want the default %s", key, got, want)
		}
	}
}

func verifyValuesByKey(values []model.ConfigValue) map[string]model.ConfigValue {
	byKey := make(map[string]model.ConfigValue, len(values))
	for _, v := range values {
		byKey[v.Key] = v
	}
	return byKey
}
