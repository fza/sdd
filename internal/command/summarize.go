package command

import "time"

// SummarizeCmd captures intent to generate or regenerate entry summaries and
// titles, which one LLM call writes together.
type SummarizeCmd struct {
	// EntryIDs lists specific entries to summarize. Empty means --all.
	EntryIDs []string
	// Force, on an --all run, regenerates every entry rather than filling
	// only what is missing: an entry without a summary gets both, an entry
	// with a summary but no title gets a title and keeps its summary. Named
	// entries always regenerate both, so Force has no effect on them.
	Force bool
	// Model is the LLM model to use for summary generation.
	Model string
	// Concurrency bounds the worker pool for batch summarize. Zero falls
	// back to model.DefaultLLMConcurrency.
	Concurrency int
	// ExplicitText, when non-nil, is written as the entry's summary directly
	// without invoking the LLM. Single entry only — handler rejects when set
	// alongside multiple EntryIDs or empty EntryIDs (--all).
	ExplicitText *string
	// ExplicitTitle, when non-nil, is written as the entry's title directly,
	// under the same single-entry rule as ExplicitText and combinable with it.
	ExplicitTitle *string
	// OnPlanned is called once, before any generation, with the number of
	// entries the run will fill.
	OnPlanned func(n int)
	// OnSummarized is called for each entry whose new summary was written.
	OnSummarized func(id, summary string)
	// OnTitled is called for each entry whose new title was written while it
	// kept its summary.
	OnTitled func(id, title string)
	// OnUnchanged is called for each entry whose summary and title came out
	// as they were, leaving its file untouched.
	OnUnchanged func(id string)
	// OnSkipped is called for each --all entry skipped because it already has
	// a summary and a title.
	OnSkipped func(id string)
	// Backfill titles only untitled entries, newest first and at most
	// model.TitleBackfillBatch of them; each is re-read under the graph lock
	// before it is written and skipped when it gained a title meanwhile.
	Backfill bool
}

// CommitStrandedTitlesCmd captures intent to commit entry files that hold a
// title on disk but not at HEAD.
type CommitStrandedTitlesCmd struct {
	// OnCommitted fires after the stranded files were committed, carrying
	// their count.
	OnCommitted func(count int)
}

// BackfillTitlesCmd captures intent to title the graph's untitled entries in
// the background and record a failure for the sync notice.
type BackfillTitlesCmd struct {
	// Enabled is the titles.backfill switch. Off, nothing is titled, and a
	// recorded failure is dropped, since nothing retries it.
	Enabled bool
	SDDDir  string
	// Cooldown skips the backfill when the last one is more recent; zero
	// always runs.
	Cooldown time.Duration
	// OnSkipped is invoked when the cooldown or a backfill already running
	// in the checkout kept this one from running.
	OnSkipped func()
}
