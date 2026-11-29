package mcpapp_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	mcpserver "github.com/networkteam/sdd/pkg/mcpapp"
)

var updateBlockWaits = regexp.MustCompile(`framing blocks wait[^)]*\bupdate\b`)

// An update block that waits for room in the result stays unsent: the call
// that has room serves it, and after that no session gets it.
func TestAWaitingUpdateNoticeStaysUnsent(t *testing.T) {
	notice := "sdd 0.18.0 is available. " + strings.Repeat("Tell the user. ", int(model.DefaultResultBound.Serve())*3/4/15)
	updates := &updateNotices{notice: notice}
	env := newTestServer(t, nil, t.TempDir(), "", func(o *testServerOptions) { o.MCP.Updates = updates })
	cs := connect(t, env.srv)

	first := openSession(t, cs)
	if strings.Contains(first.Framing, notice) || !updateBlockWaits.MatchString(first.Instructions) {
		t.Fatalf("an update block past the result bound should wait, got %.600q", first.Instructions)
	}
	var rest mcpserver.ServeResult
	call(t, cs, "next", map[string]any{"session": first.Session, "instance": first.Instance}, &rest)
	if !strings.Contains(rest.Framing, notice) {
		t.Fatalf("the call serving the waiting blocks should carry the notice no result carried, got %.300q", rest.Instructions)
	}
	other := openSession(t, connect(t, env.srv))
	if strings.Contains(other.Framing, notice) || updateBlockWaits.MatchString(other.Instructions) {
		t.Errorf("a notice a result carried should not serve again, got %.600q", other.Instructions)
	}
}
