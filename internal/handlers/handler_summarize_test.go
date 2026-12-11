package handlers_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/model"
)

// messageRecordingCommitter captures commit messages so summarize tests can
// assert that the manual marker is present in the explicit-text path. The
// shared recordingCommitter only counts calls, which isn't enough here.
type messageRecordingCommitter struct {
	messages []string
}

func (m *messageRecordingCommitter) Commit(message string, paths ...string) error {
	m.messages = append(m.messages, message)
	return nil
}

// TestSummarize_ExplicitText_WritesSummary verifies the --text path: the
// supplied summary is written verbatim (after trim), no summary_hash is
// emitted, and the LLM runner is never invoked.
func TestSummarize_ExplicitText_WritesSummary(t *testing.T) {
	graphDir := t.TempDir()

	id := "20260427-120000-s-prc-tx1"
	writeEntryFile(t, graphDir, id, `---
type: signal
layer: process
kind: gap
participants:
  - Christopher
---

Some body content describing the gap.
`)

	committer := &messageRecordingCommitter{}
	h := handlers.New(handlers.Options{
		GraphDir:  graphDir,
		Reader:    &graphReader{},
		Committer: committer,
		// LLMRunner intentionally nil — explicit-text path must not call it.
	})

	var cbID, cbSummary string
	manualSummary := "  Hand-authored summary that should be written verbatim.  "
	scmd := &command.SummarizeCmd{
		EntryIDs:     []string{id},
		ExplicitText: &manualSummary,
		OnSummarized: func(id, summary string) {
			cbID = id
			cbSummary = summary
		},
	}
	if err := h.Summarize(context.Background(), scmd); err != nil {
		t.Fatalf("Summarize: %v", err)
	}

	if cbID != id {
		t.Errorf("callback id = %q, want %q", cbID, id)
	}
	wantTrimmed := strings.TrimSpace(manualSummary)
	if cbSummary != wantTrimmed {
		t.Errorf("callback summary = %q, want %q", cbSummary, wantTrimmed)
	}

	// File must contain the trimmed summary and no summary_hash.
	rel := filepath.Join("2026", "04", "27-120000-s-prc-tx1.md")
	data, err := os.ReadFile(filepath.Join(graphDir, rel))
	if err != nil {
		t.Fatalf("reading entry: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "summary: '"+wantTrimmed+"'") &&
		!strings.Contains(text, "summary: "+wantTrimmed) {
		t.Errorf("file missing summary line:\n%s", text)
	}
	if strings.Contains(text, "summary_hash:") {
		t.Errorf("file must not contain summary_hash:\n%s", text)
	}

	// Commit was made with a manual marker.
	if len(committer.messages) != 1 {
		t.Fatalf("commit count = %d, want 1", len(committer.messages))
	}
	if !strings.Contains(committer.messages[0], "manual") {
		t.Errorf("commit msg = %q, expected to mention 'manual'", committer.messages[0])
	}
}

// TestSummarize_ExplicitText_RejectsMultiEntry covers the constraint that
// --text requires exactly one entry ID.
func TestSummarize_ExplicitText_RejectsMultiEntry(t *testing.T) {
	graphDir := t.TempDir()
	writeEntryFile(t, graphDir, "20260427-120200-s-prc-aa1", "---\ntype: signal\nlayer: process\nkind: gap\n---\n\nA.\n")
	writeEntryFile(t, graphDir, "20260427-120201-s-prc-aa2", "---\ntype: signal\nlayer: process\nkind: gap\n---\n\nB.\n")

	h := handlers.New(handlers.Options{
		GraphDir: graphDir,
		Reader:   &graphReader{},
	})

	manual := "Summary."
	err := h.Summarize(context.Background(), &command.SummarizeCmd{
		EntryIDs:     []string{"20260427-120200-s-prc-aa1", "20260427-120201-s-prc-aa2"},
		ExplicitText: &manual,
	})
	if err == nil {
		t.Fatal("expected error for multi-entry --text, got nil")
	}
	if !strings.Contains(err.Error(), "--text") {
		t.Errorf("error message %q does not mention --text", err.Error())
	}
}

// TestSummarize_ExplicitText_RejectsEmptyEntryIDs covers --all incompatibility:
// passing zero entry IDs (which the CLI uses for --all) is rejected when --text
// is set, because batch manual summary makes no sense.
func TestSummarize_ExplicitText_RejectsEmptyEntryIDs(t *testing.T) {
	graphDir := t.TempDir()

	h := handlers.New(handlers.Options{
		GraphDir: graphDir,
		Reader:   &graphReader{},
	})

	manual := "Summary."
	err := h.Summarize(context.Background(), &command.SummarizeCmd{
		EntryIDs:     nil, // simulates --all
		ExplicitText: &manual,
	})
	if err == nil {
		t.Fatal("expected error for empty EntryIDs with --text, got nil")
	}
}

func TestSummarize_ExplicitTitle(t *testing.T) {
	const id = "20260427-120300-s-prc-tt1"
	text := "  Hand-written summary.  "
	cases := []struct {
		name        string
		text        *string
		wantSummary string
	}{
		{name: "title alone keeps the stored summary", wantSummary: "summary: Stored summary."},
		{name: "title beside text writes both", text: &text, wantSummary: "summary: Hand-written summary."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			graphDir := t.TempDir()
			writeEntryFile(t, graphDir, id, "---\ntype: signal\nlayer: process\nkind: gap\nsummary: Stored summary.\n---\n\nBody.\n")
			h := handlers.New(handlers.Options{GraphDir: graphDir, Reader: &graphReader{}, Committer: &messageRecordingCommitter{}})

			title := "  hand-written title.  "
			var titled string
			err := h.Summarize(context.Background(), &command.SummarizeCmd{
				EntryIDs: []string{id}, ExplicitText: tc.text, ExplicitTitle: &title,
				OnTitled: func(_, title string) { titled = title },
			})
			if err != nil {
				t.Fatalf("Summarize: %v", err)
			}
			if titled != "Hand-written title" {
				t.Errorf("the title should be reported trimmed of its trailing punctuation and capitalized, got %q", titled)
			}
			written := readEntryFile(t, graphDir, id)
			if !strings.Contains(written, "title: Hand-written title") || !strings.Contains(written, tc.wantSummary) {
				t.Errorf("the written entry should carry the supplied title and the expected summary:\n%s", written)
			}
		})
	}
}

func TestSummarize_ExplicitTitleKeepsALeadingCodeSpan(t *testing.T) {
	const id = "20260427-120302-s-prc-tt3"
	graphDir := t.TempDir()
	writeEntryFile(t, graphDir, id, "---\ntype: signal\nlayer: process\nkind: gap\nsummary: Stored summary.\n---\n\nBody.\n")
	h := handlers.New(handlers.Options{GraphDir: graphDir, Reader: &graphReader{}, Committer: &messageRecordingCommitter{}})

	title := "`sdd` info JSON output"
	err := h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{id}, ExplicitTitle: &title})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	entry, err := model.ParseEntry(id+".md", readEntryFile(t, graphDir, id))
	if err != nil {
		t.Fatal(err)
	}
	if entry.Title != title {
		t.Errorf("a title opening with a code span should be stored as written, got %q", entry.Title)
	}
}

func TestSummarize_ExplicitTitleRefusesAnUnusableTitle(t *testing.T) {
	const id = "20260427-120301-s-prc-tt2"
	for name, title := range map[string]string{"multi-line": "first line\nsecond line", "blank": "   ", "punctuation only": " … "} {
		t.Run(name, func(t *testing.T) {
			graphDir := t.TempDir()
			writeEntryFile(t, graphDir, id, "---\ntype: signal\nlayer: process\nkind: gap\n---\n\nBody.\n")
			h := handlers.New(handlers.Options{GraphDir: graphDir, Reader: &graphReader{}})

			err := h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{id}, ExplicitTitle: &title})
			if err == nil || !strings.Contains(err.Error(), "--title") {
				t.Fatalf("an unusable title should be refused naming the flag, got %v", err)
			}
			if written := readEntryFile(t, graphDir, id); strings.Contains(written, "title:") {
				t.Errorf("a refused title should not be written:\n%s", written)
			}
		})
	}
}

func TestSummarize_ExplicitTitleKeepsAQuestionMark(t *testing.T) {
	const id = "20260427-120304-s-prc-tt5"
	graphDir := t.TempDir()
	writeEntryFile(t, graphDir, id, "---\ntype: signal\nlayer: process\nkind: question\nsummary: Stored summary.\n---\n\nBody.\n")
	h := handlers.New(handlers.Options{GraphDir: graphDir, Reader: &graphReader{}, Committer: &messageRecordingCommitter{}})

	title := "Should the daemon go?"
	err := h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{id}, ExplicitTitle: &title})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	entry, err := model.ParseEntry(id+".md", readEntryFile(t, graphDir, id))
	if err != nil {
		t.Fatal(err)
	}
	if entry.Title != title {
		t.Errorf("a closing question mark should be kept, got %q", entry.Title)
	}
}

// TestSummarize_ExplicitText_KeepsWhatTheModelDoesNotCarry covers a procedure
// whose spec does not decode (a step key this version does not know): the
// summary write must leave the spec and every other key on disk as it was.
func TestSummarize_ExplicitText_KeepsWhatTheModelDoesNotCarry(t *testing.T) {
	graphDir := t.TempDir()
	id := "20260427-120000-d-prc-tx2"
	const frontmatter = `---
type: decision
layer: process
kind: procedure
canonical: move
futureKey: kept
steps:
    - id: work
      timeout: 5
`
	const body = `---

A move.
`
	writeEntryFile(t, graphDir, id, frontmatter+body)

	h := handlers.New(handlers.Options{GraphDir: graphDir, Reader: &graphReader{}, Committer: &messageRecordingCommitter{}, Now: func() time.Time { return stampTime }})
	summary := "A move."
	if err := h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{id}, ExplicitText: &summary}); err != nil {
		t.Fatalf("Summarize: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(graphDir, "2026", "04", "27-120000-d-prc-tx2.md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := frontmatter + "summary: A move.\nupdated: 2026-11-30T10:30:15Z\n" + body; string(data) != want {
		t.Errorf("entry file:\n%s\nwant:\n%s", data, want)
	}
}
