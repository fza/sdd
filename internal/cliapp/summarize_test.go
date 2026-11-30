package cliapp_test

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// sdd summarize names an entry whose summary came out as it was unchanged,
// leaving its file and the history as they were; a changed summary is written,
// committed and named summarized.
func TestSummarizeNamesAnUnchangedEntryUnchanged(t *testing.T) {
	const otherSummary = "Another summary of the configured CLI read."
	tests := []struct {
		name        string
		reply       string
		args        []string
		wantChanged bool
	}{
		{name: "named entry", reply: appSummary, args: []string{appEntryID}},
		{name: "all forced", reply: appSummary, args: []string{"--all", "--force"}},
		{name: "same text", args: []string{"--text", appSummary, appEntryID}},
		{name: "named entry with a new summary", reply: otherSummary, args: []string{appEntryID}, wantChanged: true},
		{name: "other text", args: []string{"--text", otherSummary, appEntryID}, wantChanged: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAppFixture(t)
			server := httptest.NewServer(&fakeOpenAI{reply: tt.reply})
			t.Cleanup(server.Close)
			f.write(t, ".sdd/config.local.yaml", "participant: Local Author\nllm:\n  provider: openai\n  model: test-model\n  endpoint: "+server.URL+
				"\n  api_keys:\n    openai: op-notarealkeyaaaaaaaaaa\n  retry:\n    max_attempts: 1\n")
			initRepo(t, f.root)
			gitIn(t, f.root, "add", ".sdd", "decisions")
			gitIn(t, f.root, "commit", "-q", "-m", "fixture")
			entryFile := filepath.Join(f.root, "decisions", "2026", "09", "14-020000-s-tac-cli.md")
			before := readFile(t, entryFile)

			result := f.run(t, append([]string{"summarize"}, tt.args...)...)
			if result.err != nil {
				t.Fatalf("sdd summarize: %v\n%s", result.err, result.stderr)
			}

			unchanged := "  unchanged " + appEntryID + "\n"
			summarized := "  summarized " + appEntryID + "\n"
			if tt.wantChanged {
				if !strings.Contains(result.stderr, summarized) || strings.Contains(result.stderr, unchanged) {
					t.Errorf("a changed summary should be reported summarized, got:\n%s", result.stderr)
				}
				if readFile(t, entryFile) == before || headSubject(t, f.root) == "fixture" {
					t.Error("a changed summary should be written and committed")
				}
				return
			}
			if !strings.Contains(result.stderr, unchanged) || strings.Contains(result.stderr, summarized) {
				t.Errorf("a summary that came out as it was should be reported unchanged, got:\n%s", result.stderr)
			}
			if readFile(t, entryFile) != before || headSubject(t, f.root) != "fixture" {
				t.Error("a summary that came out as it was should leave the file and the history as they were")
			}
		})
	}
}
