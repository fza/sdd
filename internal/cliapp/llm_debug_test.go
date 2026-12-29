package cliapp_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLLMDebugWritesATranscriptPerCall(t *testing.T) {
	const answer = "A summary written by the fake model."
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"small","choices":[{"message":{"role":"assistant","content":"{\"title\":\"Graph reads through the command line\",\"summary\":\"` + answer + `\"}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":7}}`))
	}))
	defer model.Close()

	cases := []struct {
		name        string
		local       string
		committed   string
		transcripts bool
		warned      bool
	}{
		{name: "unset"},
		{name: "on in the machine-local config", local: "  debug: true\n", transcripts: true},
		{name: "on in the committed config only", committed: "llm:\n  debug: true\n", warned: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newAppFixture(t)
			f.write(t, ".sdd/config.yaml", "repo_id: example.test/cli\ngraph_dir: decisions\ndefault_branch: main\n"+tc.committed)
			f.write(t, ".sdd/config.local.yaml", "participant: Local Author\nllm:\n  provider: openai\n  model: small\n  endpoint: "+model.URL+"\n  api_keys:\n    openai: test\n"+tc.local)
			runGit(t, f.root, "init", "-q")

			result := f.run(t, "summarize", appEntryID)
			if result.err != nil {
				t.Fatalf("the summary should be written: %v\n%s", result.err, result.stderr)
			}
			if warned := strings.Contains(result.stderr, "llm.debug"); warned != tc.warned {
				t.Errorf("a warning should name llm.debug only where it is ignored, got %v:\n%s", warned, result.stderr)
			}

			dir := filepath.Join(f.root, ".sdd", "tmp", "llm-debug")
			files, err := os.ReadDir(dir)
			if !tc.transcripts {
				if !os.IsNotExist(err) {
					t.Fatalf("no transcript should be written, got %v (%v)", files, err)
				}
				return
			}
			if err != nil || len(files) != 1 {
				t.Fatalf("one call should leave one transcript, got %v (%v)", files, err)
			}
			transcript, err := os.ReadFile(filepath.Join(dir, files[0].Name()))
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"- provider: openai", "## User prompt", appBody, "## Response", answer} {
				if !strings.Contains(string(transcript), want) {
					t.Errorf("the transcript should carry %q:\n%s", want, transcript)
				}
			}
		})
	}
}

func TestConfigNamesAnIgnoredLLMDebug(t *testing.T) {
	f := newAppFixture(t)
	f.write(t, ".sdd/config.yaml", "graph_dir: decisions\nllm:\n  debug: true\n")

	result := f.run(t, "config")
	if result.err != nil {
		t.Fatal(result.err)
	}
	assertContainsOutput(t, "stderr", result.stderr, "not honored where they stand", "llm.debug", "config.local.yaml may set it")
	for line := range strings.Lines(result.stdout) {
		if strings.Contains(line, "llm.debug") && (!strings.Contains(line, "false") || !strings.Contains(line, "default")) {
			t.Errorf("the committed value should not count, got %q", line)
		}
	}
}
