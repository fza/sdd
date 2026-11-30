package handlers_test

import (
	"context"
	"strings"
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
