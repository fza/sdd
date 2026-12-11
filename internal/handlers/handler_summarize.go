package handlers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/llmops"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/secrets"
)

// Summarize executes a SummarizeCmd: loads the graph, determines which
// entries to (re)generate, generates them via the LLM, and writes updated
// frontmatter back to disk. Summaries are derived on demand with no staleness
// tracking (d-cpt-4qi): named entries always regenerate, while --all fills
// only entries that have no summary yet (--force regenerates every entry).
// Batch runs use an errgroup with SetLimit(concurrency) — for remote providers
// the factory applies a rate limiter on top. A short-lived mutex guards graph
// reads and writes; the LLM call itself runs without the lock.
//
// One call writes an entry's summary and title together. An --all run that
// finds a summary without a title asks for the title alone, so a summary
// corrected by hand survives the fill.
//
// When cmd.ExplicitText or cmd.ExplicitTitle is set, the LLM is bypassed
// entirely: the supplied text is written on a single named entry.
func (h *Handler) Summarize(ctx context.Context, cmd *command.SummarizeCmd) (err error) {
	graph, err := h.reader.CurrentGraph(h.graphDir)
	if err != nil {
		return fmt.Errorf("loading graph: %w", err)
	}

	// Whether this is an --all run (no entry IDs) is decided before ID
	// resolution reassigns cmd.EntryIDs below.
	isAll := len(cmd.EntryIDs) == 0

	err = h.checkWriteSchema(ctx)
	if err != nil {
		return err
	}

	// Explicit-text path: single entry, no LLM call.
	if cmd.ExplicitText != nil || cmd.ExplicitTitle != nil {
		if len(cmd.EntryIDs) != 1 {
			return fmt.Errorf("--text and --title require exactly one entry ID (no --all, no multi-entry batches)")
		}
		return h.summarizeExplicit(ctx, graph, cmd.EntryIDs[0], cmd)
	}

	// Determine which entries to process.
	var entries []*model.Entry
	if cmd.Backfill {
		entries = model.UntitledNewestFirst(graph.Entries, model.TitleBackfillBatch)
	} else if len(cmd.EntryIDs) > 0 {
		resolvedIDs, err := graph.ResolveIDs(cmd.EntryIDs)
		if err != nil {
			return err
		}
		cmd.EntryIDs = resolvedIDs
		for _, id := range resolvedIDs {
			e, ok := graph.ByID[id]
			if !ok {
				return fmt.Errorf("entry not found: %s", id)
			}
			if e.Embedded {
				return fmt.Errorf("%s is an embedded base entry — its summary ships with the binary and cannot be regenerated here", id)
			}
			entries = append(entries, e)
		}
	} else {
		// --all: process in topological order. Embedded base entries have no
		// file to write a summary into — their summaries ship with the binary.
		for _, e := range graph.TopologicalOrder() {
			if e.Embedded {
				continue
			}
			entries = append(entries, e)
		}
	}

	concurrency := cmd.Concurrency
	if concurrency < 1 {
		concurrency = model.DefaultLLMConcurrency
	}

	var (
		graphMu     sync.RWMutex
		pathsMu     sync.Mutex
		commitPaths []string
	)

	// Plain errgroup (not WithContext): a single entry's timeout must not
	// cancel the siblings. g.Wait still returns the first error, but
	// in-flight workers complete or time out individually using ctx.
	var g errgroup.Group
	g.SetLimit(concurrency)

	// --all fills only what is missing unless --force regenerates every
	// entry; named entries always regenerate. Decided before any worker
	// writes, so the planned count is known up front.
	var planned []*model.Entry
	for _, entry := range entries {
		if isAll && !cmd.Force && entry.Summary != "" && entry.Title != "" {
			if cmd.OnSkipped != nil {
				cmd.OnSkipped(entry.ID)
			}
			continue
		}
		planned = append(planned, entry)
	}
	if cmd.OnPlanned != nil {
		cmd.OnPlanned(len(planned))
	}

	var finder *finders.SearchFinder
	if len(planned) > 0 {
		var closeSearch func() error
		finder, closeSearch, err = h.openTitleSearch(ctx, graph)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, closeSearch()) }()
	}

	for _, entry := range planned {
		regenerate := !isAll || cmd.Force
		g.Go(func() error {

			// Search and render under read lock — other workers may be
			// writing their own entries' summaries and titles concurrently,
			// and those feed this prompt and the search's candidates.
			graphMu.RLock()
			titles, searchErr := similarTitles(ctx, finder, entry)
			var description *llmops.Description
			var renderErr error
			if searchErr == nil {
				description, renderErr = llmops.NewDescription(entry, graph, h.language, regenerate, titles)
			}
			graphMu.RUnlock()
			if searchErr != nil {
				return searchErr
			}
			if renderErr != nil {
				return fmt.Errorf("rendering summary for %s: %w", entry.ID, renderErr)
			}
			titleOnly := description.TitleOnly()

			// LLM calls without the graph lock; the injected runner bounds them.
			// The entry is stored, so the prompts carry no new parts; the
			// generated title and summary are checked before the write.
			stored := secrets.WithNoNewParts(ctx)
			result, err := description.Run(stored, h.llmRunner)
			if err != nil {
				return fmt.Errorf("summarizing %s: %w", entry.ID, err)
			}
			graphMu.RLock()
			retitle, err := description.Retitle(result)
			graphMu.RUnlock()
			if err != nil {
				return fmt.Errorf("rendering title for %s: %w", entry.ID, err)
			}
			if retitle != nil {
				retitled, err := retitle.Run(stored, h.llmRunner)
				if err != nil {
					return fmt.Errorf("titling %s: %w", entry.ID, err)
				}
				result.Title = retitled.Title
			}
			err = secrets.CheckText("title", result.Title)
			if err == nil && !titleOnly {
				err = secrets.CheckText("summary", result.Summary)
			}
			if err != nil {
				return fmt.Errorf("summarizing %s: %w", entry.ID, err)
			}

			relPath, err := model.IDToRelPath(entry.ID)
			if err != nil {
				return fmt.Errorf("computing path for %s: %w", entry.ID, err)
			}
			filePath := filepath.Join(h.graphDir, relPath)

			var written bool
			if cmd.Backfill {
				written, err = h.writeBackfilledTitle(ctx, entry.ID, filePath, result, titleOnly)
				if err != nil || !written {
					return err
				}
			} else {
				// Other workers render this entry's title and summary into their
				// prompts.
				graphMu.Lock()
				before := model.FormatEntryFile(entry)
				entry.Title = result.Title
				patch := []entryField{{"title", result.Title}}
				if !titleOnly {
					entry.Summary = result.Summary
					patch = append(patch, entryField{"summary", result.Summary})
				}
				written = entry.MarkUpdatedIfChanged(before, h.now())
				updated := entry.Updated
				graphMu.Unlock()

				if !written {
					if cmd.OnUnchanged != nil {
						cmd.OnUnchanged(entry.ID)
					}
					return nil
				}

				if err := patchEntryFile(filePath, patch, updated); err != nil {
					return err
				}
			}

			pathsMu.Lock()
			commitPaths = append(commitPaths, filePath)
			pathsMu.Unlock()

			switch {
			case titleOnly && cmd.OnTitled != nil:
				cmd.OnTitled(entry.ID, result.Title)
			case !titleOnly && cmd.OnSummarized != nil:
				cmd.OnSummarized(entry.ID, result.Summary)
			}
			return nil
		})
	}

	// A failed or cancelled entry still commits what the others wrote: a
	// rerun skips entries already filled, so an uncommitted file would never
	// be committed. Only the local commit outlives ctx, not the publish.
	runErr := g.Wait()
	if h.committer != nil && len(commitPaths) > 0 {
		msg := fmt.Sprintf("sdd: summarize %d entries", len(commitPaths))
		if len(cmd.EntryIDs) == 1 {
			msg = fmt.Sprintf("sdd: summarize %s", cmd.EntryIDs[0])
		}
		if err := h.commitUnderGraphLock(context.WithoutCancel(ctx), msg, commitPaths...); err != nil {
			return errors.Join(runErr, fmt.Errorf("git commit: %w", err))
		}
		if err := h.afterGraphCommit(ctx, msg); err != nil {
			return errors.Join(runErr, err)
		}
	}
	return runErr
}

// writeBackfilledTitle writes a backfilled title under the graph lock onto the
// entry as it is on disk now, and reports false for an entry that gained a
// title since the backfill read it, which keeps that title.
func (h *Handler) writeBackfilledTitle(ctx context.Context, id, filePath string, result llmops.DescriptionResult, titleOnly bool) (bool, error) {
	release, err := h.lockGraph(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	data, err := os.ReadFile(filePath)
	if err != nil {
		return false, fmt.Errorf("re-reading %s: %w", filePath, err)
	}
	current, err := model.ParseEntry(id+".md", string(data))
	if err != nil {
		return false, fmt.Errorf("re-reading %s: %w", filePath, err)
	}
	if current.Title != "" {
		return false, nil
	}
	before := model.FormatEntryFile(current)
	current.Title = result.Title
	patch := []entryField{{"title", result.Title}}
	if !titleOnly && current.Summary == "" {
		current.Summary = result.Summary
		patch = append(patch, entryField{"summary", result.Summary})
	}
	if !current.MarkUpdatedIfChanged(before, h.now()) {
		return false, nil
	}
	if err := patchEntryFile(filePath, patch, current.Updated); err != nil {
		return false, err
	}
	return true, nil
}

// summarizeExplicit writes a user-supplied summary, title or both on a single
// entry, bypassing the LLM.
func (h *Handler) summarizeExplicit(ctx context.Context, graph *model.Graph, idArg string, cmd *command.SummarizeCmd) error {
	resolved, err := graph.ResolveIDs([]string{idArg})
	if err != nil {
		return err
	}
	id := resolved[0]
	entry, ok := graph.ByID[id]
	if !ok {
		return fmt.Errorf("entry not found: %s", id)
	}
	if entry.Embedded {
		return fmt.Errorf("%s is an embedded base entry — its summary ships with the binary and cannot be replaced here", id)
	}

	before := model.FormatEntryFile(entry)
	if cmd.ExplicitText != nil {
		summary := strings.TrimSpace(*cmd.ExplicitText)
		if summary == "" {
			return fmt.Errorf("--text value is empty after trimming whitespace")
		}
		err := secrets.CheckText("summary", summary)
		if err != nil {
			return err
		}
		entry.Summary = summary
	}
	if cmd.ExplicitTitle != nil {
		title := model.NormalizeTitle(*cmd.ExplicitTitle)
		if title == "" {
			return fmt.Errorf("--title value is empty after trimming whitespace and trailing punctuation")
		}
		if strings.ContainsAny(title, "\r\n") {
			return fmt.Errorf("--title value spans more than one line")
		}
		err := secrets.CheckText("title", title)
		if err != nil {
			return err
		}
		entry.Title = title
	}
	if !entry.MarkUpdatedIfChanged(before, h.now()) {
		if cmd.OnUnchanged != nil {
			cmd.OnUnchanged(entry.ID)
		}
		return nil
	}

	relPath, err := model.IDToRelPath(entry.ID)
	if err != nil {
		return fmt.Errorf("computing path for %s: %w", entry.ID, err)
	}
	filePath := filepath.Join(h.graphDir, relPath)

	var patch []entryField
	if cmd.ExplicitTitle != nil {
		patch = append(patch, entryField{"title", entry.Title})
	}
	if cmd.ExplicitText != nil {
		patch = append(patch, entryField{"summary", entry.Summary})
	}
	if err := patchEntryFile(filePath, patch, entry.Updated); err != nil {
		return err
	}

	if h.committer != nil {
		msg := fmt.Sprintf("sdd: summarize %s (manual)", entry.ID)
		if err := h.commitGraphOrFail(ctx, msg, filePath); err != nil {
			return err
		}
	}

	if cmd.ExplicitText != nil && cmd.OnSummarized != nil {
		cmd.OnSummarized(entry.ID, entry.Summary)
	}
	if cmd.ExplicitTitle != nil && cmd.OnTitled != nil {
		cmd.OnTitled(entry.ID, entry.Title)
	}
	return nil
}

// entryField is one top-level frontmatter key and the value patched into it.
type entryField struct {
	key   string
	value string
}

// patchEntryFile patches fields and the updated stamp into the entry file,
// leaving the rest of its frontmatter as it is on disk.
func patchEntryFile(filePath string, fields []entryField, updated time.Time) error {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", filePath, err)
	}
	for _, f := range fields {
		content, err = model.SetEntryField(content, f.key, f.value)
		if err != nil {
			return fmt.Errorf("patching %s into %s: %w", f.key, filePath, err)
		}
	}
	content, err = model.SetEntryUpdated(content, updated)
	if err != nil {
		return fmt.Errorf("patching updated into %s: %w", filePath, err)
	}
	err = os.WriteFile(filePath, content, 0644)
	if err != nil {
		return fmt.Errorf("writing %s: %w", filePath, err)
	}
	return nil
}
