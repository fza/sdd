package mcpapp

import "testing"

// The view tool renders what it serves with the session's repeats, so the
// request it sends leaves the application's own text unrendered. The request
// is built behind the session a tool call attaches, hence here.
func TestViewToolRequestDataOnly(t *testing.T) {
	if !(ViewArgs{Layout: "as-list"}).request("", false).DataOnly {
		t.Error("view request renders text the tool does not serve")
	}
}
