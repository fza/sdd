package llmops_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/llmops"
	"github.com/networkteam/sdd/internal/model"
)

// Pre-flight and the summary read an approval's approves list and an agent's
// mark off the entry as the prompt formats it.
func TestFormatEntryForPromptCarriesTheMark(t *testing.T) {
	e := &model.Entry{ID: "20261101-090000-d-tac-agt", Type: model.TypeDecision, Layer: model.LayerTactical, Kind: model.KindPlan,
		DecidedBy: model.DecidedByAgent, RunBy: "Ada", Reason: "The build needs it.", Approves: []string{"20261101-080000-d-tac-old"}}
	got := llmops.FormatEntryForPrompt(e)
	for _, want := range []string{"Approves: 20261101-080000-d-tac-old\n", "Decided by: an agent alone, run by Ada\n", "Agent's reason: The build needs it.\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("the prompt form should carry %q, got:\n%s", want, got)
		}
	}
}
