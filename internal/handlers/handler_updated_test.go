package handlers_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/model"
)

// stampTime is the injected clock's time, off UTC and below the second, so a
// stamp shows it was normalized.
var stampTime = time.Date(2026, 11, 30, 11, 30, 15, 500, time.FixedZone("CET", 3600))

const stampLine = "\nupdated: 2026-11-30T10:30:15Z\n"

func stampingHandler(graphDir string) *handlers.Handler {
	return handlers.New(handlers.Options{
		GraphDir:  graphDir,
		Reader:    &graphReader{},
		Committer: &recordingCommitter{},
		Mover:     &recordingMover{},
		LLMRunner: &stubRunner{text: "A generated summary sentence."},
		Now:       func() time.Time { return stampTime },
	})
}

func assertStamped(t *testing.T, graphDir, id string) {
	t.Helper()
	if content := readEntryFile(t, graphDir, id); !strings.Contains(content, stampLine) {
		t.Errorf("%s should carry the injected clock's time as updated:\n%s", id, content)
	}
}

func assertUnstamped(t *testing.T, graphDir, id string) {
	t.Helper()
	if content := readEntryFile(t, graphDir, id); strings.Contains(content, "updated:") {
		t.Errorf("%s was not rewritten and should carry no updated key:\n%s", id, content)
	}
}

func TestSummarizeStampsUpdated(t *testing.T) {
	text := "Hand-written summary."
	title := "A hand-written entry title"
	tests := []struct {
		name       string
		cmd        command.SummarizeCmd
		stamped    []string
		notStamped []string
	}{
		{name: "named entries", cmd: command.SummarizeCmd{EntryIDs: []string{summarizedEntry}}, stamped: []string{summarizedEntry}, notStamped: []string{emptyEntry, titledEntry}},
		{name: "all", cmd: command.SummarizeCmd{}, stamped: []string{summarizedEntry, emptyEntry}, notStamped: []string{titledEntry}},
		{name: "all forced", cmd: command.SummarizeCmd{Force: true}, stamped: []string{summarizedEntry, emptyEntry, titledEntry}},
		{name: "title backfill", cmd: command.SummarizeCmd{Backfill: true}, stamped: []string{summarizedEntry, emptyEntry}, notStamped: []string{titledEntry}},
		{name: "explicit text", cmd: command.SummarizeCmd{EntryIDs: []string{emptyEntry}, ExplicitText: &text}, stamped: []string{emptyEntry}, notStamped: []string{summarizedEntry, titledEntry}},
		{name: "explicit title", cmd: command.SummarizeCmd{EntryIDs: []string{emptyEntry}, ExplicitTitle: &title}, stamped: []string{emptyEntry}, notStamped: []string{summarizedEntry, titledEntry}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			graphDir := t.TempDir()
			writeSummarizePair(t, graphDir)
			writeTitledEntry(t, graphDir)

			cmd := tt.cmd
			if err := stampingHandler(graphDir).Summarize(context.Background(), &cmd); err != nil {
				t.Fatalf("Summarize: %v", err)
			}
			for _, id := range tt.stamped {
				assertStamped(t, graphDir, id)
			}
			for _, id := range tt.notStamped {
				assertUnstamped(t, graphDir, id)
			}
		})
	}
}

func TestRewriteEntryStampsUpdated(t *testing.T) {
	graphDir := t.TempDir()
	writeEntryFile(t, graphDir, "20260418-101837-s-tac-r8l", "---\ntype: signal\nlayer: tactical\nkind: gap\n---\n\nThe target.\n")
	writeEntryFile(t, graphDir, "20260419-090000-d-cpt-inb", "---\ntype: decision\nlayer: conceptual\nkind: directive\nrefs:\n  - 20260418-101837-s-tac-r8l\n---\n\nRefs the target.\n")
	writeEntryFile(t, graphDir, "20260419-090001-d-cpt-sup", "---\ntype: decision\nlayer: conceptual\nkind: directive\nsupersedes:\n  - 20260418-101837-s-tac-r8l\n---\n\nSupersedes the target.\n")
	writeEntryFile(t, graphDir, "20260419-090002-d-cpt-cls", "---\ntype: decision\nlayer: conceptual\nkind: directive\ncloses:\n  - 20260418-101837-s-tac-r8l\n---\n\nCloses the target.\n")
	writeEntryFile(t, graphDir, "20260419-090003-s-cpt-unr", "---\ntype: signal\nlayer: conceptual\nkind: gap\n---\n\nUnrelated.\n")

	err := stampingHandler(graphDir).RewriteEntry(context.Background(), &command.RewriteEntryCmd{
		EntryID: "20260418-101837-s-tac-r8l",
		NewType: model.TypeDecision,
		NewKind: model.KindActivity,
	})
	if err != nil {
		t.Fatalf("RewriteEntry: %v", err)
	}
	for _, id := range []string{"20260418-101837-d-tac-r8l", "20260419-090000-d-cpt-inb", "20260419-090001-d-cpt-sup", "20260419-090002-d-cpt-cls"} {
		assertStamped(t, graphDir, id)
	}
	assertUnstamped(t, graphDir, "20260419-090003-s-cpt-unr")
}

func TestLintFixStampsUpdated(t *testing.T) {
	graphDir := t.TempDir()
	writeEntryFile(t, graphDir, "20260414-120000-d-tac-abc", "---\ntype: decision\nlayer: tactical\nconfidence: high\n---\n\nA decision without kind.\n")
	writeEntryFile(t, graphDir, "20260414-120001-d-tac-def", "---\ntype: decision\nlayer: tactical\nkind: directive\nconfidence: high\n---\n\nA decision with kind.\n")

	if err := stampingHandler(graphDir).LintFix(context.Background(), &command.LintFixCmd{}); err != nil {
		t.Fatalf("LintFix: %v", err)
	}
	assertStamped(t, graphDir, "20260414-120000-d-tac-abc")
	assertUnstamped(t, graphDir, "20260414-120001-d-tac-def")
}

// A writer whose change leaves an entry as it was neither rewrites the file
// nor stamps it. Each file is laid out unlike sdd would write it, so a rewrite
// shows even where every value stays.
func TestWritersLeaveAnUnchangedEntryUntouched(t *testing.T) {
	const (
		summarized = "20260101-120000-s-prc-aaa"
		target     = "20260418-101837-s-tac-r8l"
		inbound    = "20260419-090000-d-cpt-inb"
	)
	same, sameTitle := "An existing summary sentence.", storedTitle
	summarizedFile := "---\nkind: gap\ntype: signal\nlayer: process\ntitle: " + storedTitle + "\nsummary: " + same + "\nupdated: 2026-11-29T08:00:00Z\n---\n\nHas a summary already.\n"
	tests := []struct {
		name        string
		entries     map[string]string
		run         func(*handlers.Handler) error
		untouched   string
		wantCommits int
	}{
		{
			name:    "summarize regenerating the same summary",
			entries: map[string]string{summarized: summarizedFile},
			run: func(h *handlers.Handler) error {
				return h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{summarized}})
			},
			untouched: summarized,
		},
		{
			name:    "summarize with the same text",
			entries: map[string]string{summarized: summarizedFile},
			run: func(h *handlers.Handler) error {
				return h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{summarized}, ExplicitText: &same})
			},
			untouched: summarized,
		},
		{
			name:    "summarize with the same title",
			entries: map[string]string{summarized: summarizedFile},
			run: func(h *handlers.Handler) error {
				return h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{summarized}, ExplicitTitle: &sameTitle})
			},
			untouched: summarized,
		},
		{
			name: "rewrite of a kind leaving inbound refs as they were",
			entries: map[string]string{
				target:  "---\ntype: signal\nlayer: tactical\nkind: gap\n---\n\nThe target.\n",
				inbound: "---\nkind: directive\ntype: decision\nlayer: conceptual\nrefs:\n  - 20260418-101837-s-tac-r8l\nsummary: Refs the target.\n---\n\nRefs the target.\n",
			},
			run: func(h *handlers.Handler) error {
				return h.RewriteEntry(context.Background(), &command.RewriteEntryCmd{EntryID: target, NewType: model.TypeSignal, NewKind: model.KindInsight})
			},
			untouched:   inbound,
			wantCommits: 1,
		},
		{
			name: "lint fix with nothing to fix",
			entries: map[string]string{
				"20260414-120001-d-tac-def": "---\nkind: directive\ntype: decision\nlayer: tactical\nconfidence: high\nupdated: yesterday\n---\n\nA decision with kind.\n",
			},
			run: func(h *handlers.Handler) error {
				return h.LintFix(context.Background(), &command.LintFixCmd{})
			},
			untouched: "20260414-120001-d-tac-def",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			graphDir := t.TempDir()
			for id, content := range tt.entries {
				writeEntryFile(t, graphDir, id, content)
			}
			committer := &recordingCommitter{}
			h := handlers.New(handlers.Options{
				GraphDir:  graphDir,
				Reader:    &graphReader{},
				Committer: committer,
				Mover:     &recordingMover{},
				LLMRunner: &stubRunner{text: same},
				Now:       func() time.Time { return stampTime },
			})

			if err := tt.run(h); err != nil {
				t.Fatal(err)
			}
			if got := readEntryFile(t, graphDir, tt.untouched); got != tt.entries[tt.untouched] {
				t.Errorf("an entry the change leaves as it was should keep its file byte for byte, got:\n%s", got)
			}
			if committer.calls != tt.wantCommits {
				t.Errorf("only a changed entry should be committed, got %d commits", committer.calls)
			}
		})
	}
}

// Summarize reports an entry whose summary and title came out as they were as
// unchanged, never as summarized or titled.
func TestSummarizeReportsAnUnchangedSummaryAsUnchanged(t *testing.T) {
	same := "An existing summary sentence."
	other := "Another summary sentence here."
	sameTitle := storedTitle
	otherTitle := "Another stored title"
	tests := []struct {
		name           string
		cmd            command.SummarizeCmd
		wantSummarized []string
		wantTitled     []string
		wantUnchanged  []string
	}{
		{name: "named entry", cmd: command.SummarizeCmd{EntryIDs: []string{summarizedEntry}}, wantUnchanged: []string{summarizedEntry}},
		{name: "all", cmd: command.SummarizeCmd{}, wantSummarized: []string{emptyEntry}},
		{name: "all forced", cmd: command.SummarizeCmd{Force: true}, wantSummarized: []string{emptyEntry}, wantUnchanged: []string{summarizedEntry}},
		{name: "same text", cmd: command.SummarizeCmd{EntryIDs: []string{summarizedEntry}, ExplicitText: &same}, wantUnchanged: []string{summarizedEntry}},
		{name: "same title", cmd: command.SummarizeCmd{EntryIDs: []string{summarizedEntry}, ExplicitTitle: &sameTitle}, wantUnchanged: []string{summarizedEntry}},
		{name: "other text", cmd: command.SummarizeCmd{EntryIDs: []string{summarizedEntry}, ExplicitText: &other}, wantSummarized: []string{summarizedEntry}},
		{name: "other title", cmd: command.SummarizeCmd{EntryIDs: []string{summarizedEntry}, ExplicitTitle: &otherTitle}, wantTitled: []string{summarizedEntry}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			graphDir := t.TempDir()
			writeEntryFile(t, graphDir, summarizedEntry, "---\ntype: signal\nlayer: process\nkind: gap\ntitle: "+storedTitle+"\nsummary: "+same+"\n---\n\nHas a summary already.\n")
			writeEntryFile(t, graphDir, emptyEntry, "---\ntype: signal\nlayer: process\nkind: gap\n---\n\nNeeds a summary.\n")
			h := handlers.New(handlers.Options{
				GraphDir:  graphDir,
				Reader:    &graphReader{},
				Committer: &recordingCommitter{},
				LLMRunner: &stubRunner{text: same},
				Now:       func() time.Time { return stampTime },
			})

			var mu sync.Mutex
			var summarized, titled, unchanged []string
			record := func(list *[]string) func(string) {
				return func(id string) {
					mu.Lock()
					defer mu.Unlock()
					*list = append(*list, id)
				}
			}
			cmd := tt.cmd
			cmd.OnSummarized = func(id, _ string) { record(&summarized)(id) }
			cmd.OnTitled = func(id, _ string) { record(&titled)(id) }
			cmd.OnUnchanged = record(&unchanged)
			if err := h.Summarize(context.Background(), &cmd); err != nil {
				t.Fatalf("Summarize: %v", err)
			}
			if !slices.Equal(summarized, tt.wantSummarized) || !slices.Equal(titled, tt.wantTitled) {
				t.Errorf("only entries whose summary or title changed should be reported summarized or titled, got %v and %v", summarized, titled)
			}
			if !slices.Equal(unchanged, tt.wantUnchanged) {
				t.Errorf("entries whose summary and title came out as they were should be reported unchanged, got %v", unchanged)
			}
		})
	}
}
