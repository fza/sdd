package mcpapp_test

import (
	"context"
	"testing"
)

const failedBackfillNotice = "The background title backfill failed: a title call, a write or the commit failed."

// A host notice about the title backfill reaches the info tool under its own
// kind, so an agent hears of a failed background job when it asks.
func TestInfoCarriesTheTitleBackfillNotice(t *testing.T) {
	env := newTestServer(t, nil, "", "", func(opts *testServerOptions) {
		opts.Notices = func(context.Context) ([]string, error) { return []string{failedBackfillNotice}, nil }
	})
	cs := connect(t, env.srv)
	door := openSession(t, cs)
	var info struct {
		Notices struct {
			Titles string `json:"titles"`
		} `json:"notices"`
	}
	call(t, cs, "info", map[string]any{"session": door.Session}, &info)
	if info.Notices.Titles != failedBackfillNotice {
		t.Errorf("info should carry the title backfill notice, got %q", info.Notices.Titles)
	}
}
