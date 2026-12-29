package handlers

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/networkteam/slogutils"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/model"
)

// RewriteEntry executes a RewriteEntryCmd: resolves the target entry, computes
// its new ID from the requested type, walks the graph for inbound references,
// renames the file (and attachment directory) when the type changes, rewrites
// frontmatter on the target and every inbound entry, and commits atomically.
// Bypasses pre-flight per the plan: rewrite is a mechanical operation, not a
// capture.
//
// DryRun returns without touching disk after reporting intended changes via
// the OnRewritten callback. NoCommit writes to disk but skips the git commit.
func (h *Handler) RewriteEntry(ctx context.Context, cmd *command.RewriteEntryCmd) error {
	if err := cmd.Validate(); err != nil {
		return fmt.Errorf("invalid command: %w", err)
	}

	logger := slogutils.FromContext(ctx)

	graph, err := h.reader.CurrentGraph(h.graphDir)
	if err != nil {
		return fmt.Errorf("loading graph: %w", err)
	}

	resolvedID, err := graph.ResolveID(cmd.EntryID)
	if err != nil {
		return fmt.Errorf("resolving entry id: %w", err)
	}

	target, ok := graph.ByID[resolvedID]
	if !ok {
		return fmt.Errorf("entry not found: %s", cmd.EntryID)
	}
	if target.Embedded {
		return fmt.Errorf("%s is an embedded base entry — it ships with the binary and cannot be rewritten; supersede it through capture instead", resolvedID)
	}

	newID, err := model.RewriteID(resolvedID, cmd.NewType)
	if err != nil {
		return fmt.Errorf("computing new id: %w", err)
	}

	// No-op guard: same type and same kind means nothing to rewrite.
	if newID == resolvedID && target.Kind == cmd.NewKind {
		return fmt.Errorf("rewrite is a no-op: entry already has type %s kind %s", cmd.NewType, cmd.NewKind)
	}

	if newID != resolvedID {
		if _, collides := graph.ByID[newID]; collides {
			return fmt.Errorf("rewrite would collide: entry %s already exists", newID)
		}
	}

	// Inbound reference walk: every entry that refs/closes/supersedes the
	// target will have that pointer rewritten to newID. Graph.Downstream
	// provides this directly — see d-cpt-e7i plan "inbound-reference finder".
	// Dry run and real run report the same set: the entries whose file changes.
	now := h.now()
	inbound := inboundRewrites(graph.Downstream(resolvedID), resolvedID, newID, now)
	inboundIDs := make([]string, 0, len(inbound))
	for _, e := range inbound {
		inboundIDs = append(inboundIDs, e.ID)
	}
	sort.Strings(inboundIDs)

	logger.Info("rewrite plan",
		"old_id", resolvedID,
		"new_id", newID,
		"new_kind", cmd.NewKind,
		"inbound_updates", len(inbound),
	)

	if cmd.DryRun {
		if cmd.OnRewritten != nil {
			cmd.OnRewritten(resolvedID, newID, inboundIDs)
		}
		return nil
	}

	// Prepare the rewritten target entry. Summary is invalidated by the type/
	// kind change — clear it and let a later `sdd summarize` repopulate.
	rewritten := *target
	rewritten.ID = newID
	rewritten.Type = cmd.NewType
	rewritten.Kind = cmd.NewKind
	rewritten.Summary = ""
	rewritten.MarkUpdated(now)

	oldRelPath, err := model.IDToRelPath(resolvedID)
	if err != nil {
		return fmt.Errorf("computing old path for %s: %w", resolvedID, err)
	}
	newRelPath, err := model.IDToRelPath(newID)
	if err != nil {
		return fmt.Errorf("computing new path for %s: %w", newID, err)
	}
	oldFilePath := filepath.Join(h.graphDir, oldRelPath)
	newFilePath := filepath.Join(h.graphDir, newRelPath)

	var commitPaths []string

	// Move the main file and (if present) attachment directory when the
	// on-disk path changes — i.e. the type character flipped.
	if newFilePath != oldFilePath {
		if h.mover == nil {
			return fmt.Errorf("Mover is required for rewrites that change entry type")
		}
		if err := h.mover.Move(oldFilePath, newFilePath); err != nil {
			return fmt.Errorf("moving entry file: %w", err)
		}

		oldAttachRel, err := model.AttachDirRelPath(resolvedID)
		if err == nil {
			oldAttachDir := filepath.Join(h.graphDir, oldAttachRel)
			if info, statErr := os.Stat(oldAttachDir); statErr == nil && info.IsDir() {
				newAttachRel, err := model.AttachDirRelPath(newID)
				if err != nil {
					return fmt.Errorf("computing new attachment dir: %w", err)
				}
				newAttachDir := filepath.Join(h.graphDir, newAttachRel)
				if err := h.mover.Move(oldAttachDir, newAttachDir); err != nil {
					return fmt.Errorf("moving attachment directory: %w", err)
				}
				// Refresh attachment paths on the rewritten entry so they point
				// at the new directory when frontmatter is serialized.
				for i, p := range rewritten.Attachments {
					rewritten.Attachments[i] = filepath.Join(newAttachRel, filepath.Base(p))
				}
			}
		}
	}

	// Persist the rewritten target at its new location.
	targetContent := model.FormatFrontmatter(&rewritten) + "\n" + rewritten.Content + "\n"
	if err := os.WriteFile(newFilePath, []byte(targetContent), 0644); err != nil {
		return fmt.Errorf("writing %s: %w", newFilePath, err)
	}
	commitPaths = append(commitPaths, newFilePath)

	for _, e := range inbound {
		relPath, err := model.IDToRelPath(e.ID)
		if err != nil {
			return fmt.Errorf("computing path for inbound %s: %w", e.ID, err)
		}
		inboundPath := filepath.Join(h.graphDir, relPath)
		if err := os.WriteFile(inboundPath, []byte(model.FormatEntryFile(e)), 0644); err != nil {
			return fmt.Errorf("writing inbound %s: %w", inboundPath, err)
		}
		commitPaths = append(commitPaths, inboundPath)
	}

	if !cmd.NoCommit && h.committer != nil {
		msg := cmd.Message
		if msg == "" {
			msg = fmt.Sprintf("sdd: rewrite %s → %s (%s %s)", resolvedID, newID, cmd.NewType, cmd.NewKind)
		}
		if err := h.commitGraphOrFail(ctx, msg, commitPaths...); err != nil {
			return err
		}
	}

	if cmd.OnRewritten != nil {
		cmd.OnRewritten(resolvedID, newID, inboundIDs)
	}
	return nil
}

// inboundRewrites returns copies of the inbound entries whose file changes
// when their pointers to oldID move to newID, stamped at now and with the
// summary computed from the old references cleared.
func inboundRewrites(inbound []*model.Entry, oldID, newID string, now time.Time) []*model.Entry {
	var changed []*model.Entry
	for _, e := range inbound {
		before := model.FormatEntryFile(e)
		rewritten := *e
		rewritten.Refs = slices.Clone(e.Refs)
		rewritten.Closes = slices.Clone(e.Closes)
		rewritten.Supersedes = slices.Clone(e.Supersedes)
		rewritten.Approves = slices.Clone(e.Approves)
		rewriteRefs(&rewritten, oldID, newID)
		if !rewritten.MarkUpdatedIfChanged(before, now) {
			continue
		}
		rewritten.Summary = ""
		changed = append(changed, &rewritten)
	}
	return changed
}

// rewriteRefs replaces every occurrence of oldID with newID across the entry's
// refs, closes, supersedes and approves fields.
func rewriteRefs(e *model.Entry, oldID, newID string) {
	for i, ref := range e.Refs {
		if ref.ID == oldID {
			e.Refs[i].ID = newID
		}
	}
	for i, id := range e.Closes {
		if id == oldID {
			e.Closes[i] = newID
		}
	}
	for i, id := range e.Supersedes {
		if id == oldID {
			e.Supersedes[i] = newID
		}
	}
	for i, id := range e.Approves {
		if id == oldID {
			e.Approves[i] = newID
		}
	}
}
