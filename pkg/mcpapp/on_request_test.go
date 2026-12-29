package mcpapp_test

import (
	"sync/atomic"
	"testing"
)

// The server reports each request as it arrives: background work that yields
// to live calls measures its idle time by them.
func TestOnRequest_ReportsEachRequestAsItArrives(t *testing.T) {
	var requests atomic.Int64
	env := newTestServer(t, nil, "", "", func(options *testServerOptions) {
		options.MCP.OnRequest = func() { requests.Add(1) }
	})
	cs := connect(t, env.srv)
	connected := requests.Load()

	if _, err := cs.ListTools(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load() - connected; got != 1 {
		t.Fatalf("one request should be reported once, got %d", got)
	}
}
