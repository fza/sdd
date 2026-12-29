package model

import "strings"

// EntryBrief is an entry's brief: the first line of its summary, else of its
// body. Never cut.
func EntryBrief(e *Entry) string {
	brief := strings.TrimSpace(e.Summary)
	if i := strings.IndexAny(brief, "\n"); i >= 0 {
		brief = brief[:i]
	}
	if brief == "" {
		brief = strings.TrimSpace(e.Content)
		if i := strings.IndexAny(brief, "\n"); i >= 0 {
			brief = brief[:i]
		}
	}
	return brief
}
