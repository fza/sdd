package presenters

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
)

// RenderInfo writes the session-framing header — participant, language
// (when configured), search capability and contribution mode (when on), then
// the update notice when one is known. These lines are what skill
// session-start injections read for framing.
func RenderInfo(w io.Writer, result *query.InfoResult, updateNotice string) {
	writeInfoHeader(w, result.LocalParticipant, result.Language, result.Search)
	if result.Contribution != "" {
		fmt.Fprintf(w, "Mode: contribution (%s)\n", result.Contribution)
	}
	if updateNotice != "" {
		fmt.Fprintln(w, updateNotice)
	}
}

// writeInfoHeader emits the canonical session-header lines.
func writeInfoHeader(w io.Writer, localParticipant, language, search string) {
	if localParticipant != "" {
		fmt.Fprintf(w, "Local participant: %s\n", localParticipant)
	} else {
		fmt.Fprintln(w, "Local participant: (not configured — run sdd init)")
	}
	if language != "" {
		fmt.Fprintf(w, "Language: %s\n", language)
	}
	if search != "" {
		fmt.Fprintf(w, "Search: %s\n", search)
	}
}

// RenderSyncBlocked emits the blocked-sync record and the steps that clear
// it, or, while an agent session's lease on the fix is live at now, who owns
// it.
func RenderSyncBlocked(w io.Writer, block *model.SyncBlocked, now time.Time) {
	if block == nil {
		return
	}
	fmt.Fprintf(w, "Sync blocked: %s since %s\n", block.Kind, block.Since.Local().Format(time.RFC3339))
	paths := make([]string, 0, len(block.Paths))
	for _, path := range block.Paths {
		paths = append(paths, strconv.Quote(path))
	}
	detail := ""
	if block.Detail != "" {
		detail = strconv.Quote(block.Detail)
	}
	for _, field := range []struct{ label, value string }{
		{"Upstream", block.Upstream}, {"Source", block.Source}, {"Destination", block.Destination},
		{"Paths", strings.Join(paths, ", ")}, {"Detail", detail}, {"Owner", block.Owner},
	} {
		if field.value != "" {
			fmt.Fprintf(w, "  %s: %s\n", field.label, field.value)
		}
	}
	if owner := block.LiveOwner(now); owner != "" {
		fmt.Fprintf(w, "Agent session %s owns the fix; leave it to that agent.\n", owner)
		return
	}
	fmt.Fprintln(w, block.Steps())
}
