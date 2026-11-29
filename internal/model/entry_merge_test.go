package model_test

import (
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

const mergeEntry = `---
type: signal
title: Old title
summary: 'Old summary: quoted'
future_key: kept
---

# body
`

func TestFrontmatterFields(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantOK  bool
		want    map[string]model.FrontmatterField
	}{
		{
			name:    "locates each key with its raw lines and decoded value",
			content: mergeEntry,
			wantOK:  true,
			want: map[string]model.FrontmatterField{
				"title":   {Present: true, Value: "Old title", Lines: "title: Old title\n"},
				"summary": {Present: true, Value: "Old summary: quoted", Lines: "summary: 'Old summary: quoted'\n"},
			},
		},
		{
			name:    "a multi-line value spans up to the next key",
			content: "---\nsummary: >-\n  first\n  second\ntype: signal\n---\n",
			wantOK:  true,
			want: map[string]model.FrontmatterField{
				"title":   {},
				"summary": {Present: true, Value: "first second", Lines: "summary: >-\n  first\n  second\n"},
			},
		},
		{
			name:    "the last key spans up to the closing delimiter",
			content: "---\ntype: signal\nsummary: last\n---\nbody\n",
			wantOK:  true,
			want: map[string]model.FrontmatterField{
				"title":   {},
				"summary": {Present: true, Value: "last", Lines: "summary: last\n"},
			},
		},
		{
			name:    "a leading byte order mark still opens the frontmatter",
			content: "\uFEFF---\ntitle: T\n---\n",
			wantOK:  true,
			want: map[string]model.FrontmatterField{
				"title": {Present: true, Value: "T", Lines: "title: T\n"},
			},
		},
		{
			name:    "a closing delimiter with trailing spaces ends the frontmatter",
			content: "---\ntitle: T\n---  \n\n---\nnot: frontmatter\n",
			wantOK:  true,
			want: map[string]model.FrontmatterField{
				"title": {Present: true, Value: "T", Lines: "title: T\n"},
			},
		},
		{
			name:    "a comment below a key stays out of its lines",
			content: "---\nsummary: s\n\n# note\ntype: signal\n---\n",
			wantOK:  true,
			want: map[string]model.FrontmatterField{
				"summary": {Present: true, Value: "s", Lines: "summary: s\n"},
			},
		},
		{
			name:    "a comment above the closing delimiter stays out of the last key's lines",
			content: "---\ntitle: T\n# note\n---\n",
			wantOK:  true,
			want: map[string]model.FrontmatterField{
				"title": {Present: true, Value: "T", Lines: "title: T\n"},
			},
		},
		{
			name:    "blank lines closing a kept block scalar stay with the key",
			content: "---\nsummary: |+\n  a\n\ntype: signal\n---\n",
			wantOK:  true,
			want: map[string]model.FrontmatterField{
				"summary": {Present: true, Value: "a\n\n", Lines: "summary: |+\n  a\n\n"},
			},
		},
		{
			name:    "an indented hash line in a block scalar is part of the value",
			content: "---\nsummary: |\n  a\n  # not a comment\ntype: signal\n---\n",
			wantOK:  true,
			want: map[string]model.FrontmatterField{
				"summary": {Present: true, Value: "a\n# not a comment\n", Lines: "summary: |\n  a\n  # not a comment\n"},
			},
		},
		{
			name:    "a flow-style mapping is not handled",
			content: "---\n{title: a, summary: b}\n---\n",
		},
		{
			name:    "content without frontmatter is not handled",
			content: "# just markdown\n",
		},
		{
			name:    "an unclosed frontmatter is not handled",
			content: "---\ntitle: x\n",
		},
		{
			name:    "a non-scalar value under a handled key is not handled",
			content: "---\ntitle:\n  - a\n---\n",
		},
		{
			name:    "frontmatter that is no mapping is not handled",
			content: "---\n- a\n---\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields, ok := model.FrontmatterFields(tt.content, model.MergeResolvedKeys)
			if ok != tt.wantOK {
				t.Fatalf("handled = %v, want %v", ok, tt.wantOK)
			}
			for key, want := range tt.want {
				if fields[key] != want {
					t.Errorf("field %s = %+v, want %+v", key, fields[key], want)
				}
			}
		})
	}
}

func TestResolveMergedField(t *testing.T) {
	field := func(value string) model.FrontmatterField {
		return model.FrontmatterField{Present: true, Value: value, Lines: "summary: " + value + "\n"}
	}
	absent := model.FrontmatterField{}

	tests := []struct {
		name               string
		base, ours, theirs model.FrontmatterField
		want               model.FrontmatterField
	}{
		{name: "only theirs changed", base: field("a"), ours: field("a"), theirs: field("b"), want: field("b")},
		{name: "only ours changed", base: field("a"), ours: field("c"), theirs: field("a"), want: field("c")},
		{name: "both changed, ours sorts first", base: field("a"), ours: field("b"), theirs: field("c"), want: field("b")},
		{name: "both changed, theirs sorts first", base: field("a"), ours: field("c"), theirs: field("b"), want: field("b")},
		{name: "byte order, not locale", base: field("a"), ours: field("b"), theirs: field("B"), want: field("B")},
		{name: "both added", base: absent, ours: field("y"), theirs: field("x"), want: field("x")},
		{name: "only theirs added", base: absent, ours: absent, theirs: field("x"), want: field("x")},
		{name: "a removal against a change keeps the removal", base: field("a"), ours: absent, theirs: field("b"), want: absent},
		{
			name:   "a requoted unchanged value yields to the change",
			base:   field("a"),
			ours:   model.FrontmatterField{Present: true, Value: "a", Lines: "summary: 'a'\n"},
			theirs: field("b"),
			want:   field("b"),
		},
		{
			name:   "an unchanged value requoted on one side resolves by its lines",
			base:   field("a"),
			ours:   model.FrontmatterField{Present: true, Value: "a", Lines: "summary: 'a'\n"},
			theirs: field("a"),
			want:   model.FrontmatterField{Present: true, Value: "a", Lines: "summary: 'a'\n"},
		},
		{
			name:   "equal values written differently resolve by their lines",
			base:   field("a"),
			ours:   model.FrontmatterField{Present: true, Value: "b", Lines: "summary: 'b'\n"},
			theirs: field("b"),
			want:   model.FrontmatterField{Present: true, Value: "b", Lines: "summary: 'b'\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := model.ResolveMergedField(tt.base, tt.ours, tt.theirs)
			if got != tt.want {
				t.Errorf("resolved %+v, want %+v", got, tt.want)
			}
			swapped := model.ResolveMergedField(tt.base, tt.theirs, tt.ours)
			if swapped != got {
				t.Errorf("resolution should not depend on the merge direction: %+v against %+v", swapped, got)
			}
		})
	}
}

func TestReplaceFrontmatterField(t *testing.T) {
	tests := []struct {
		name    string
		content string
		key     string
		lines   string
		want    string
	}{
		{
			name:    "replaces the key's lines and keeps every other byte",
			content: mergeEntry,
			key:     "summary",
			lines:   "summary: New\n",
			want:    "---\ntype: signal\ntitle: Old title\nsummary: New\nfuture_key: kept\n---\n\n# body\n",
		},
		{
			name:    "empty lines remove the key",
			content: mergeEntry,
			key:     "title",
			lines:   "",
			want:    "---\ntype: signal\nsummary: 'Old summary: quoted'\nfuture_key: kept\n---\n\n# body\n",
		},
		{
			name:    "a comment below the key stays in place",
			content: "---\ntitle: T\n# keep\nsummary: s\n---\n",
			key:     "title",
			lines:   "title: New\n",
			want:    "---\ntitle: New\n# keep\nsummary: s\n---\n",
		},
		{
			name:    "a missing key leaves the content alone",
			content: "---\ntype: signal\n---\n",
			key:     "title",
			lines:   "title: New\n",
			want:    "---\ntype: signal\n---\n",
		},
		{
			name:    "content without frontmatter stays as it is",
			content: "plain\n",
			key:     "title",
			lines:   "title: New\n",
			want:    "plain\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := model.ReplaceFrontmatterField(tt.content, tt.key, tt.lines)
			if got != tt.want {
				t.Errorf("content should carry the replacement and nothing else:\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

func TestResolveDerivedFields(t *testing.T) {
	t.Run("every version carries the resolved title and summary", func(t *testing.T) {
		base := "---\ntitle: T\nsummary: a\n---\nbody\n"
		ours := "---\ntitle: T\nsummary: c\n---\nbody\n"
		theirs := "---\ntitle: U\nsummary: b\n---\nbody\n"
		want := "---\ntitle: U\nsummary: b\n---\nbody\n"
		for i, got := range model.ResolveDerivedFields([3]string{base, ours, theirs}) {
			if got != want {
				t.Errorf("version %d should carry the resolved fields:\n%q\nwant\n%q", i, got, want)
			}
		}
	})

	t.Run("a version without frontmatter leaves all three as given", func(t *testing.T) {
		versions := [3]string{"---\nsummary: a\n---\n", "plain\n", "---\nsummary: b\n---\n"}
		if got := model.ResolveDerivedFields(versions); got != versions {
			t.Errorf("versions should be returned unchanged, got %q", got)
		}
	})
}

func TestDropRepeatedFrontmatterKeys(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "a repeated statement of a handled key goes, the first stays",
			content: "---\ntitle: T\nsummary: s\nkind: gap\nsummary: s\n---\nbody\n",
			want:    "---\ntitle: T\nsummary: s\nkind: gap\n---\nbody\n",
		},
		{
			name:    "a multi-line repeat goes with all its lines",
			content: "---\nsummary: >-\n  a\n  b\nkind: gap\nsummary: >-\n  a\n  b\n---\n",
			want:    "---\nsummary: >-\n  a\n  b\nkind: gap\n---\n",
		},
		{
			name:    "a repeat stating something else stays",
			content: "---\nsummary: s\nsummary: other\n---\n",
			want:    "---\nsummary: s\nsummary: other\n---\n",
		},
		{
			name:    "an unhandled key stays repeated",
			content: "---\nkind: gap\nkind: gap\n---\n",
			want:    "---\nkind: gap\nkind: gap\n---\n",
		},
		{
			name:    "content without frontmatter stays as it is",
			content: "summary: s\nsummary: s\n",
			want:    "summary: s\nsummary: s\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := model.DropRepeatedFrontmatterKeys(tt.content, model.MergeResolvedKeys)
			if got != tt.want {
				t.Errorf("content should keep one statement of each handled key:\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

func TestNewerMergeSide(t *testing.T) {
	version := func(updated string) string {
		return "---\ntype: signal\nsummary: S.\n" + updated + "---\n\n# body\n"
	}
	tests := []struct {
		name         string
		ours, theirs string
		want         model.MergeSide
	}{
		{name: "ours later", ours: version("updated: 2026-11-30T12:00:00Z\n"), theirs: version("updated: 2026-11-30T10:00:00Z\n"), want: model.MergeSideOurs},
		{name: "theirs later", ours: version("updated: 2026-11-30T10:00:00Z\n"), theirs: version("updated: 2026-11-30T10:00:01Z\n"), want: model.MergeSideTheirs},
		{name: "later by the instant, not the text", ours: version("updated: 2026-11-30T11:00:00+02:00\n"), theirs: version("updated: 2026-11-30T10:00:00Z\n"), want: model.MergeSideTheirs},
		{name: "quoted values compare too", ours: version("updated: \"2026-11-30T12:00:00Z\"\n"), theirs: version("updated: 2026-11-30T10:00:00Z\n"), want: model.MergeSideOurs},
		{name: "missing on ours", ours: version(""), theirs: version("updated: 2026-11-30T10:00:00Z\n"), want: model.MergeSideNone},
		{name: "missing on theirs", ours: version("updated: 2026-11-30T10:00:00Z\n"), theirs: version(""), want: model.MergeSideNone},
		{name: "missing on both", ours: version(""), theirs: version(""), want: model.MergeSideNone},
		{name: "unparseable on ours", ours: version("updated: yesterday\n"), theirs: version("updated: 2026-11-30T10:00:00Z\n"), want: model.MergeSideNone},
		{name: "unparseable on theirs", ours: version("updated: 2026-11-30T10:00:00Z\n"), theirs: version("updated: 2026-11-30\n"), want: model.MergeSideNone},
		{name: "no scalar value", ours: version("updated: [2026-11-30T10:00:00Z]\n"), theirs: version("updated: 2026-11-30T09:00:00Z\n"), want: model.MergeSideNone},
		{name: "equal values", ours: version("updated: 2026-11-30T10:00:00Z\n"), theirs: version("updated: 2026-11-30T10:00:00Z\n"), want: model.MergeSideNone},
		{name: "equal instants written differently", ours: version("updated: 2026-11-30T12:00:00+02:00\n"), theirs: version("updated: 2026-11-30T10:00:00Z\n"), want: model.MergeSideNone},
		{name: "no frontmatter on one side", ours: "# body\n", theirs: version("updated: 2026-11-30T10:00:00Z\n"), want: model.MergeSideNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := model.NewerMergeSide(tt.ours, tt.theirs)
			if got != tt.want {
				t.Errorf("newer side %d, want %d", got, tt.want)
			}
		})
	}
}
