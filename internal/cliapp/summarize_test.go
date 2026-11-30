package cliapp_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const appEntryRel = "decisions/2026/09/14-020000-s-tac-cli.md"

// newFillFixture is the app fixture in a git repository, its one entry
// summarized and untitled, its LLM a local listener answering every call with
// a title and a summary.
func newFillFixture(t *testing.T) *appFixture {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/generate" {
			_, _ = w.Write([]byte(`{"models":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"model":"m","response":"{\"title\":\"filled fixture title\",\"summary\":\"A generated summary.\"}","done":true}`))
	}))
	t.Cleanup(srv.Close)

	f := newAppFixture(t)
	f.write(t, ".sdd/config.yaml", "repo_id: example.test/cli\ngraph_dir: decisions\ndefault_branch: main\nllm:\n  provider: ollama\n  model: m\n  ollama_endpoint: "+srv.URL+"\n")
	runGit(t, f.root, "init", "-q", "-b", "main")
	runGit(t, f.root, "config", "user.email", "test@example.com")
	runGit(t, f.root, "config", "user.name", "Test")
	runGit(t, f.root, "config", "commit.gpgsign", "false")
	runGit(t, f.root, "add", ".sdd", "decisions")
	runGit(t, f.root, "commit", "-q", "-m", "graph")
	return f
}

func (f *appFixture) read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSummarizeCostLine(t *testing.T) {
	cases := []struct {
		name         string
		args         []string
		wantCostLine bool
		wantLine     string
		wantSummary  string
	}{
		{name: "a fill states its cost and keeps the stored summary", args: []string{"summarize", "--all"}, wantCostLine: true, wantLine: "  titled " + appEntryID, wantSummary: "summary: " + appSummary},
		{name: "--force regenerates without a fill's cost line", args: []string{"summarize", "--all", "--force"}, wantLine: "  summarized " + appEntryID, wantSummary: "summary: A generated summary."},
		{name: "a named entry regenerates without a fill's cost line", args: []string{"summarize", appEntryID}, wantLine: "  summarized " + appEntryID, wantSummary: "summary: A generated summary."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFillFixture(t)
			result := f.run(t, tc.args...)
			if result.err != nil {
				t.Fatalf("sdd summarize: %v\n%s", result.err, result.stderr)
			}
			costLine := "Filling: 1 entries get a title, 0 entries get a summary, 0 entries get a summary and a title -> 1 model calls."
			if strings.Contains(result.stderr, costLine) != tc.wantCostLine {
				t.Errorf("only a fill should state its cost before it runs:\n%s", result.stderr)
			}
			if !strings.Contains(result.stderr, tc.wantLine) {
				t.Errorf("off a terminal each filled entry should get its own line:\n%s", result.stderr)
			}
			entry := f.read(t, appEntryRel)
			if !strings.Contains(entry, "title: Filled fixture title") || !strings.Contains(entry, tc.wantSummary) {
				t.Errorf("the entry should gain its title beside the expected summary:\n%s", entry)
			}
			if status := runGit(t, f.root, "status", "--porcelain", "--", "decisions"); status != "" {
				t.Errorf("the filled entry should be committed:\n%s", status)
			}
		})
	}
}

func TestSummarizeCostLineCountsAStoredTitle(t *testing.T) {
	f := newFillFixture(t)
	f.write(t, appEntryRel, strings.Replace(f.read(t, appEntryRel), "summary: "+appSummary, "title: Hand title", 1))
	runGit(t, f.root, "commit", "-q", "-am", "titled by hand")

	result := f.run(t, "summarize", "--all")
	if result.err != nil {
		t.Fatalf("summarize --all: %v\n%s", result.err, result.stderr)
	}
	costLine := "Filling: 0 entries get a title, 1 entries get a summary, 0 entries get a summary and a title -> 1 model calls."
	if !strings.Contains(result.stderr, costLine) {
		t.Errorf("the cost line should count a titled entry as getting its summary alone:\n%s", result.stderr)
	}
	if entry := f.read(t, appEntryRel); !strings.Contains(entry, "title: Hand title") || !strings.Contains(entry, "summary: A generated summary.") {
		t.Errorf("the fill should add the summary beside the stored title:\n%s", entry)
	}
}

func TestSummarizeOnlyRefusals(t *testing.T) {
	f := newAppFixture(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "unknown value", args: []string{"summarize", "--only", "body", appEntryID}, want: "--only takes title, summary or title,summary"},
		{name: "with --title", args: []string{"summarize", "--only", "summary", "--title", "A title", appEntryID}, want: "--only cannot be combined with --text or --title"},
		{name: "with --text", args: []string{"summarize", "--only", "title", "--text", "A summary.", appEntryID}, want: "--only cannot be combined with --text or --title"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if result := f.run(t, tc.args...); result.err == nil || !strings.Contains(result.err.Error(), tc.want) {
				t.Errorf("the --only value should be refused naming why, got %v", result.err)
			}
		})
	}
}

// readRecorder records whether the command read it.
type readRecorder struct{ read bool }

func (r *readRecorder) Read([]byte) (int, error) {
	r.read = true
	return 0, io.EOF
}

func TestSummarizeOnlyIsRefusedBeforeStdinIsRead(t *testing.T) {
	f := newAppFixture(t)
	stdin := &readRecorder{}
	var stdout, stderr bytes.Buffer
	err := f.command(stdin, &stdout, &stderr).Run(t.Context(), []string{"sdd", "summarize", "--only", "title", "--text", "-", appEntryID})
	if err == nil || !strings.Contains(err.Error(), "--only cannot be combined with --text or --title") {
		t.Fatalf("the conflict should be refused, got %v", err)
	}
	if stdin.read {
		t.Error("the refusal should come before stdin is read")
	}
}

func TestSummarizeAllOnlyTitleCostLine(t *testing.T) {
	f := newFillFixture(t)
	result := f.run(t, "summarize", "--all", "--only", "title")
	if result.err != nil {
		t.Fatalf("summarize --all --only title: %v\n%s", result.err, result.stderr)
	}
	if !strings.Contains(result.stderr, "Filling: 1 entries get a title, 0 entries get a summary, 0 entries get a summary and a title -> 1 model calls.") {
		t.Errorf("the cost line should count the titles the fill writes:\n%s", result.stderr)
	}
	if entry := f.read(t, appEntryRel); !strings.Contains(entry, "title: Filled fixture title") || !strings.Contains(entry, "summary: "+appSummary) {
		t.Errorf("the fill should add the title beside the stored summary:\n%s", entry)
	}
}

func TestSummarizeTitleNeedsOneEntry(t *testing.T) {
	f := newAppFixture(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "--all", args: []string{"summarize", "--title", "A title", "--all"}, want: "--title cannot be combined with --all"},
		{name: "two entries", args: []string{"summarize", "--title", "A title", appEntryID, appEntryID}, want: "--title requires exactly one entry ID"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if result := f.run(t, tc.args...); result.err == nil || !strings.Contains(result.err.Error(), tc.want) {
				t.Errorf("--title should need exactly one entry, got %v", result.err)
			}
		})
	}
}

// sdd summarize names an entry whose summary and title came out as they were
// unchanged, leaving its file and the history as they were; a changed one is
// written, committed and named summarized or titled.
func TestSummarizeNamesAnUnchangedEntryUnchanged(t *testing.T) {
	const (
		title        = "Filled fixture title"
		otherSummary = "Another summary of the configured CLI read."
	)
	reply := func(title, summary string) string {
		data, err := json.Marshal(map[string]string{"title": title, "summary": summary})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	tests := []struct {
		name  string
		reply string
		args  []string
		want  string
	}{
		{name: "named entry", reply: reply(title, appSummary), args: []string{appEntryID}, want: "unchanged"},
		{name: "all forced", reply: reply(title, appSummary), args: []string{"--all", "--force"}, want: "unchanged"},
		{name: "same text", args: []string{"--text", appSummary, appEntryID}, want: "unchanged"},
		{name: "same title", args: []string{"--title", title, appEntryID}, want: "unchanged"},
		{name: "same text and title", args: []string{"--text", appSummary, "--title", title, appEntryID}, want: "unchanged"},
		{name: "named entry with a new summary", reply: reply(title, otherSummary), args: []string{appEntryID}, want: "summarized"},
		{name: "other text", args: []string{"--text", otherSummary, appEntryID}, want: "summarized"},
		{name: "other title", args: []string{"--title", "Another fixture title", appEntryID}, want: "titled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAppFixture(t)
			server := httptest.NewServer(&fakeOpenAI{reply: tt.reply})
			t.Cleanup(server.Close)
			f.write(t, ".sdd/config.local.yaml", "participant: Local Author\nllm:\n  provider: openai\n  model: test-model\n  endpoint: "+server.URL+
				"\n  api_keys:\n    openai: op-notarealkeyaaaaaaaaaa\n  retry:\n    max_attempts: 1\n")
			f.write(t, appEntryRel, strings.Replace(f.read(t, appEntryRel), "summary: "+appSummary, "title: "+title+"\nsummary: "+appSummary, 1))
			initRepo(t, f.root)
			gitIn(t, f.root, "add", ".sdd", "decisions")
			gitIn(t, f.root, "commit", "-q", "-m", "fixture")
			before := f.read(t, appEntryRel)

			result := f.run(t, append([]string{"summarize"}, tt.args...)...)
			if result.err != nil {
				t.Fatalf("sdd summarize: %v\n%s", result.err, result.stderr)
			}

			var reported []string
			for _, line := range strings.Split(result.stderr, "\n") {
				if word, id, ok := strings.Cut(strings.TrimSpace(line), " "); ok && id == appEntryID {
					reported = append(reported, word)
				}
			}
			if !slices.Equal(reported, []string{tt.want}) {
				t.Errorf("the entry should be reported %s alone, got %v:\n%s", tt.want, reported, result.stderr)
			}
			written := f.read(t, appEntryRel) != before || headSubject(t, f.root) != "fixture"
			if written != (tt.want != "unchanged") {
				t.Errorf("only a changed entry should be written and committed, written %v", written)
			}
		})
	}
}
