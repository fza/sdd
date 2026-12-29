package cliapp

import (
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

// A project without any config resolves to the defaults, prose included.
func TestVerifierPolicyWithoutConfigResolvesTheDefaults(t *testing.T) {
	policy := verifierPolicy(nil)

	if policy.Mode != string(model.VerifierProse) || policy.Skip != string(model.VerifierSkipFailure) {
		t.Fatalf("no config should resolve to prose with a skip after a failure, got %+v", policy)
	}
}
