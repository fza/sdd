package presenters

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
)

// RenderInfo writes the session-framing header — participant, language
// (when configured), and search capability, then the update notice when one
// is known. These lines are what skill session-start injections read for
// framing.
func RenderInfo(w io.Writer, result *query.InfoResult, updateNotice string) {
	writeInfoHeader(w, result.LocalParticipant, result.Language, result.Search)
	if line := SchemaLine(result.GraphSchema, result.BinarySchema); line != "" {
		fmt.Fprintln(w, line)
	}
	for _, notice := range result.Notices {
		fmt.Fprintf(w, "Notice: %s\n", notice)
	}
	if updateNotice != "" {
		fmt.Fprintln(w, updateNotice)
	}
}

type infoJSON struct {
	Participant  string                    `json:"participant"`
	Language     string                    `json:"language"`
	Search       string                    `json:"search"`
	GraphSchema  int                       `json:"graph_schema,omitempty"`
	BinarySchema int                       `json:"binary_schema"`
	Capabilities *model.SchemaCapabilities `json:"capabilities"`
	SyncBlocked  *syncBlockedJSON          `json:"sync_blocked,omitempty"`
	CachePrune   *cachePruneJSON           `json:"cache_prune,omitempty"`
	SecretRules  secretRulesJSON           `json:"secret_rules"`
	Notices      []string                  `json:"notices,omitempty"`
}

type syncBlockedJSON struct {
	Kind        string   `json:"kind"`
	Since       string   `json:"since"`
	Upstream    string   `json:"upstream,omitempty"`
	Detail      string   `json:"detail,omitempty"`
	Source      string   `json:"source,omitempty"`
	Destination string   `json:"destination,omitempty"`
	Paths       []string `json:"paths,omitempty"`
	Owner       string   `json:"owner,omitempty"`
}

// RenderInfoJSON writes the session framing as one JSON object for tools
// that drive sdd, with what blocks automatic sync
// when block is set. Its owner is named only while the lease is live, as in
// RenderSyncBlocked.
func RenderInfoJSON(w io.Writer, result *query.InfoResult, block *model.SyncBlocked, prune model.CachePruneStatus, rules model.SecretRulesStatus, now time.Time) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	info := infoJSON{
		Participant:  result.LocalParticipant,
		Language:     result.Language,
		Search:       result.Search,
		GraphSchema:  result.GraphSchema,
		BinarySchema: result.BinarySchema,
		Capabilities: result.Capabilities,
		CachePrune:   cachePruneValue(prune),
		SecretRules:  secretRulesValue(rules),
		Notices:      result.Notices,
	}
	if block != nil {
		info.SyncBlocked = &syncBlockedJSON{
			Kind: string(block.Kind), Since: block.Since.Format(time.RFC3339), Upstream: block.Upstream, Detail: block.Detail,
			Source: block.Source, Destination: block.Destination, Paths: block.Paths, Owner: block.LiveOwner(now),
		}
	}
	err := encoder.Encode(info)
	if err != nil {
		return fmt.Errorf("encoding info as JSON: %w", err)
	}
	return nil
}

// SchemaLine names the graph's schema and, when the graph is older than the
// binary, that writes keep the graph's schema. Empty when
// the graph's schema is unknown.
func SchemaLine(graph, binary int) string {
	if graph == 0 {
		return ""
	}
	if graph < binary {
		return fmt.Sprintf("Schema: graph %d, binary %d (writes keep schema %d)", graph, binary, graph)
	}
	return fmt.Sprintf("Schema: %d", graph)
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
