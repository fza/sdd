package cliapp_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type servedBearer string

func (token servedBearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+string(token))
	return http.DefaultTransport.RoundTrip(req)
}

// hangingClaude puts a claude executable on PATH that starts a child of its
// own, records that child's PID in the returned file and never answers.
func hangingClaude(t *testing.T) (pidFile string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in binary is a shell script")
	}
	dir := t.TempDir()
	pidFile = filepath.Join(dir, "grandchild")
	script := "#!/bin/sh\nsleep 300 &\necho $! > '" + pidFile + ".tmp'\nmv '" + pidFile + ".tmp' '" + pidFile + "'\nwait\n"
	err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return pidFile
}

func awaitPID(t *testing.T, pidFile string) int {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(pidFile)
		if err == nil {
			pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			return pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("serve never called the claude CLI")
	return 0
}

// A stopped server leaves no claude process behind: a call past the shutdown's
// wait is killed with every process it started.
func TestServeKillsItsClaudeCallsAsItStops(t *testing.T) {
	f := newAppFixture(t)
	f.write(t, ".sdd/config.yaml", "repo_id: example.test/cli\ngraph_dir: decisions\ndefault_branch: main\nllm:\n  provider: claude-cli\nverify:\n  mode: \"off\"\n")
	pidFile := hangingClaude(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	err = listener.Close()
	if err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var stdout, stderr bytes.Buffer
	command := f.command(strings.NewReader(""), &stdout, &stderr)
	served := make(chan error, 1)
	go func() {
		served <- command.Run(ctx, []string{"sdd", "serve", "--transport", "http", "--addr", addr, "--auth-token", "secret"})
	}()
	client := connectHTTP(t, "http://"+addr, "secret")

	call := func(tool string, args map[string]any) map[string]any {
		t.Helper()
		result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: answered(tool, args)})
		if err != nil || result.IsError {
			t.Fatalf("%s: %v, %+v", tool, err, result)
		}
		served, _ := result.StructuredContent.(map[string]any)
		return served
	}
	session := call("start_session", map[string]any{})["session"]
	instance := call("start_procedure", map[string]any{"session": session, "canonical": "capture"})["instance"]
	call("next", map[string]any{"session": session, "instance": instance, "report": map[string]any{
		"body": "# Export drops undated rows\n\nThe export drops rows without a date.", "entryKind": "gap", "layer": "tactical", "confidence": "medium",
		"topics": []string{"export/rows"}, "widenReport": "nothing related",
	}})
	// The writing guide runs once the person confirmed the playback.
	go func() {
		_, _ = client.CallTool(context.WithoutCancel(ctx), &mcp.CallToolParams{Name: "next", Arguments: answered("next", map[string]any{
			"session": session, "instance": instance,
			"report": map[string]any{"chooser": "playback", "choice": "confirm", "userWords": "yes, write it"},
		})})
	}()
	grandchild := awaitPID(t, pidFile)

	stop()
	select {
	case <-served:
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not stop")
	}
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(grandchild, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("process %d of the claude call outlived serve", grandchild)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func connectHTTP(t *testing.T, endpoint, token string) *mcp.ClientSession {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		client, err := mcp.NewClient(&mcp.Implementation{Name: "cli-test", Version: "test"}, nil).Connect(t.Context(),
			&mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: servedBearer(token)}}, nil)
		if err == nil {
			return client
		}
		if time.Now().After(deadline) {
			t.Fatalf("connecting to serve: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
