package presenters_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
)

// The export names who decided, approved and gave an entry's reason and
// intent, under the frontmatter's field names.
func TestRenderExportJSON_Authorship(t *testing.T) {
	agent := entry("20260410-100000-d-tac-agt", withIntent(model.IntentPending))
	agent.DecidedBy, agent.RunBy, agent.Reason = model.DecidedByAgent, "Ada", "It fails one run in ten."
	approved := entry("20260410-110000-d-tac-apr", withIntent(model.IntentSettled))
	approved.Approves = []string{agent.ID}
	approved.Reason, approved.ApprovedBy, approved.ReasonBy, approved.IntentBy = "Agreed.", "Ada", "Grace", "Linus"

	var out bytes.Buffer
	require.NoError(t, presenters.RenderExportJSON(&out, &query.ExportResult{Repos: []query.ExportRepo{{Entries: []query.ExportEntry{{Entry: agent}, {Entry: approved}}}}}))
	var got struct {
		Repos []struct {
			Entries []map[string]any `json:"entries"`
		} `json:"repos"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	require.Len(t, got.Repos, 1)
	require.Len(t, got.Repos[0].Entries, 2)

	fields := []string{"approves", "decided_by", "run_by", "reason", "approved_by", "reason_by", "intent_by"}
	named := func(exported map[string]any) map[string]any {
		found := map[string]any{}
		for _, field := range fields {
			if value, ok := exported[field]; ok {
				found[field] = value
			}
		}
		return found
	}
	assert.Equal(t, map[string]any{"decided_by": "agent", "run_by": "Ada", "reason": "It fails one run in ten."}, named(got.Repos[0].Entries[0]))
	assert.Equal(t, map[string]any{"approves": []any{agent.ID}, "reason": "Agreed.", "approved_by": "Ada", "reason_by": "Grace", "intent_by": "Linus"}, named(got.Repos[0].Entries[1]))
}
