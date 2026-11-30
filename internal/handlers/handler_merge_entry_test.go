package handlers_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/git"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/test"
)

// mergeEntry runs the merge driver over base.md and two fixture versions the
// way git hands them over and returns the merged content and the handler's
// error.
func mergeEntry(t *testing.T, ours, theirs string) (string, error) {
	t.Helper()
	return mergeEntryOver(t, "base.md", ours, theirs)
}

// mergeEntryOver is mergeEntry against another base fixture.
func mergeEntryOver(t *testing.T, base, ours, theirs string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	paths := map[string]string{"base": base, "ours": ours, "theirs": theirs}
	for name, fixture := range paths {
		err := os.WriteFile(filepath.Join(dir, name), []byte(test.MergeEntryFixture(t, fixture)), 0o644)
		if err != nil {
			t.Fatal(err)
		}
	}
	h := handlers.New(handlers.Options{FileMerger: git.CLI{}})
	mergeErr := h.MergeEntry(context.Background(), &command.MergeEntryCmd{
		BasePath:   filepath.Join(dir, "base"),
		OursPath:   filepath.Join(dir, "ours"),
		TheirsPath: filepath.Join(dir, "theirs"),
	})
	merged, err := os.ReadFile(filepath.Join(dir, "ours"))
	if err != nil {
		t.Fatal(err)
	}
	return string(merged), mergeErr
}

func TestMergeEntryResolvesDerivedFields(t *testing.T) {
	tests := []struct {
		name         string
		ours, theirs string
		want         string
	}{
		{name: "both changed the summary: the value sorting first", ours: "summary-b.md", theirs: "summary-a.md", want: "summary-a.md"},
		{name: "only theirs changed the summary", ours: "base.md", theirs: "summary-b.md", want: "summary-b.md"},
		{name: "only ours changed the title", ours: "title-changed.md", theirs: "base.md", want: "title-changed.md"},
		{name: "a summary and a title change combine", ours: "summary-b.md", theirs: "title-changed.md", want: "summary-b-title-changed.md"},
		{name: "an unknown key changed beside a summary survives byte for byte", ours: "summary-b.md", theirs: "key-changed.md", want: "summary-b-key-changed.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := test.MergeEntryFixture(t, tt.want)

			merged, err := mergeEntry(t, tt.ours, tt.theirs)
			if err != nil {
				t.Fatalf("MergeEntry: %v", err)
			}
			if merged != want {
				t.Errorf("merged entry should carry both sides' changes:\n%s\nwant\n%s", merged, want)
			}

			reversed, err := mergeEntry(t, tt.theirs, tt.ours)
			if err != nil {
				t.Fatalf("MergeEntry, reversed: %v", err)
			}
			if reversed != merged {
				t.Errorf("merging from the other side should yield the same file:\n%s\nagainst\n%s", reversed, merged)
			}
		})
	}
}

func TestMergeEntryLeavesConflictMarkersOnOtherLines(t *testing.T) {
	merged, err := mergeEntry(t, "body-ours.md", "body-theirs.md")
	if !errors.Is(err, handlers.ErrEntryConflict) {
		t.Fatalf("a conflicting body line should report a conflict, got %v", err)
	}
	for _, marker := range []string{"<<<<<<< ours", "=======", ">>>>>>> theirs", "Second line, ours.", "Second line, theirs."} {
		if !strings.Contains(merged, marker) {
			t.Errorf("merged entry should hold the conflict with both sides, missing %q:\n%s", marker, merged)
		}
	}
}

// A side whose frontmatter is gone gives no field to resolve against, so the
// whole file merges as text and the removal meets the other side's change.
func TestMergeEntryWithOneSideLackingFrontmatterMergesAsText(t *testing.T) {
	_, err := mergeEntry(t, "body-only.md", "summary-b.md")
	if !errors.Is(err, handlers.ErrEntryConflict) {
		t.Errorf("a removed frontmatter against a changed summary should conflict, got %v", err)
	}
}

type failingMerger struct{}

func (failingMerger) MergeFile(context.Context, string, string, string, int) (bool, error) {
	return false, errors.New("merge-file failed")
}

// The driver command falls back to git's text merge on any failure, which
// needs git's file exactly as git handed it over.
func TestMergeEntryFailureLeavesOursUntouched(t *testing.T) {
	dir := t.TempDir()
	paths := map[string]string{"base": "base.md", "ours": "summary-b.md", "theirs": "summary-a.md"}
	for name, fixture := range paths {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(test.MergeEntryFixture(t, fixture)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h := handlers.New(handlers.Options{FileMerger: failingMerger{}})
	err := h.MergeEntry(context.Background(), &command.MergeEntryCmd{
		BasePath:   filepath.Join(dir, "base"),
		OursPath:   filepath.Join(dir, "ours"),
		TheirsPath: filepath.Join(dir, "theirs"),
	})
	if err == nil || errors.Is(err, handlers.ErrEntryConflict) {
		t.Fatalf("a failed merge should report a failure, not a conflict, got %v", err)
	}
	ours, err := os.ReadFile(filepath.Join(dir, "ours"))
	if err != nil {
		t.Fatal(err)
	}
	if string(ours) != test.MergeEntryFixture(t, "summary-b.md") {
		t.Errorf("ours should stay as git handed it over:\n%s", ours)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Errorf("no staged result should be left beside ours, found %d files", len(entries))
	}
}

func TestMergeEntryWithoutFrontmatterMergesAsText(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cmd := &command.MergeEntryCmd{
		BasePath:   write("base", "a\nb\nc\n"),
		OursPath:   write("ours", "A\nb\nc\n"),
		TheirsPath: write("theirs", "a\nb\nC\n"),
	}
	h := handlers.New(handlers.Options{FileMerger: git.CLI{}})
	if err := h.MergeEntry(context.Background(), cmd); err != nil {
		t.Fatalf("MergeEntry: %v", err)
	}
	merged, err := os.ReadFile(cmd.OursPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(merged) != "A\nb\nC\n" {
		t.Errorf("a file without frontmatter should merge as plain text, got %q", merged)
	}
}

// Both sides adding the summary at different lines keep one statement of it,
// the first in file order, whichever side the merge runs from.
func TestMergeEntryKeepsACommentBelowAResolvedField(t *testing.T) {
	want := test.MergeEntryFixture(t, "summary-b-comment-below.md")
	for _, sides := range [][2]string{
		{"summary-b.md", "comment-below-summary.md"},
		{"comment-below-summary.md", "summary-b.md"},
	} {
		merged, err := mergeEntry(t, sides[0], sides[1])
		if err != nil {
			t.Fatalf("MergeEntry %s into %s: %v", sides[1], sides[0], err)
		}
		if merged != want {
			t.Errorf("merging %s into %s should keep the changed summary and the comment below it:\n%s\nwant\n%s", sides[1], sides[0], merged, want)
		}
	}
}

func TestMergeEntryKeepsOneStatementOfAFieldBothSidesAdded(t *testing.T) {
	want := test.MergeEntryFixture(t, "summary-added-after-kind.md")
	for _, sides := range [][2]string{
		{"summary-added-after-kind.md", "summary-added-after-title.md"},
		{"summary-added-after-title.md", "summary-added-after-kind.md"},
	} {
		merged, err := mergeEntryOver(t, "no-summary.md", sides[0], sides[1])
		if err != nil {
			t.Fatalf("MergeEntry %s into %s: %v", sides[1], sides[0], err)
		}
		if merged != want {
			t.Errorf("merging %s into %s should state the summary once:\n%s\nwant\n%s", sides[1], sides[0], merged, want)
		}
	}
}

// A conflicted merge of two versions both stamped by sdd keeps the version it
// rewrote later, byte for byte, whichever side that is.
func TestMergeEntryConflictKeepsTheNewerVersion(t *testing.T) {
	tests := []struct {
		name               string
		base, ours, theirs string
		want               string
	}{
		{name: "a body conflict, ours newer", base: "base.md", ours: "body-ours-updated-later.md", theirs: "body-theirs-updated-earlier.md", want: "body-ours-updated-later.md"},
		{name: "a body conflict, theirs newer", base: "base.md", ours: "body-theirs-updated-earlier.md", theirs: "body-ours-updated-later.md", want: "body-ours-updated-later.md"},
		{name: "both sides changed updated alone", base: "base-updated.md", ours: "summary-b-updated-later.md", theirs: "key-changed-updated-earlier.md", want: "summary-b-updated-later.md"},
		{name: "both sides changed updated alone, reversed", base: "base-updated.md", ours: "key-changed-updated-earlier.md", theirs: "summary-b-updated-later.md", want: "summary-b-updated-later.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merged, err := mergeEntryOver(t, tt.base, tt.ours, tt.theirs)
			if err != nil {
				t.Fatalf("a conflict between stamped versions should merge clean, got %v", err)
			}
			if merged != test.MergeEntryFixture(t, tt.want) {
				t.Errorf("merged entry should be the newer version as git handed it over:\n%s", merged)
			}
		})
	}
}

// Without two parseable, differing stamps a conflict stays a conflict.
func TestMergeEntryConflictWithoutNewerVersionKeepsMarkers(t *testing.T) {
	tests := []struct {
		name         string
		ours, theirs string
	}{
		{name: "no stamp on either side", ours: "body-ours.md", theirs: "body-theirs.md"},
		{name: "no stamp on theirs", ours: "body-ours-updated-later.md", theirs: "body-theirs.md"},
		{name: "no stamp on ours", ours: "body-ours.md", theirs: "body-theirs-updated-earlier.md"},
		{name: "equal stamps", ours: "body-ours-updated-later.md", theirs: "body-theirs-updated-later.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merged, err := mergeEntry(t, tt.ours, tt.theirs)
			if !errors.Is(err, handlers.ErrEntryConflict) {
				t.Fatalf("a conflict without a newer version should report a conflict, got %v", err)
			}
			for _, marker := range []string{"<<<<<<< ours", ">>>>>>> theirs", "Second line, ours.", "Second line, theirs."} {
				if !strings.Contains(merged, marker) {
					t.Errorf("merged entry should hold the conflict with both sides, missing %q:\n%s", marker, merged)
				}
			}
		})
	}
}

// A merge without conflict combines both sides as before, even when only one
// of them is stamped later.
func TestMergeEntryWithoutConflictIgnoresTheStamps(t *testing.T) {
	merged, err := mergeEntryOver(t, "base-updated.md", "summary-b-updated-later.md", "body-theirs-updated-base.md")
	if err != nil {
		t.Fatalf("MergeEntry: %v", err)
	}
	if merged != test.MergeEntryFixture(t, "summary-b-updated-later-body-theirs.md") {
		t.Errorf("merged entry should carry both sides' changes:\n%s", merged)
	}
}
