package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/chunking"
	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/index"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/llm"
	"github.com/networkteam/sdd/pkg/llm/embed"
)

const (
	describedEntry = "20260201-100000-s-tac-sel"
	untitledNear   = "20260201-100009-s-tac-unt"
	describedBody  = "The index segments are mapped once per process."
)

// nearestIDs ranks the search index's hits: the described entry itself first,
// then an untitled entry, then six titled neighbours.
var nearestIDs = []string{
	describedEntry, untitledNear,
	"20260201-100001-s-tac-nb1", "20260201-100002-s-tac-nb2", "20260201-100003-s-tac-nb3",
	"20260201-100004-s-tac-nb4", "20260201-100005-s-tac-nb5", "20260201-100006-s-tac-nb6",
}

var nearestTitles = []string{"Neighbour title 1", "Neighbour title 2", "Neighbour title 3", "Neighbour title 4", "Neighbour title 5"}

// rankedIndex answers every query with nearestIDs, best first.
type rankedIndex struct{}

func (rankedIndex) Query(context.Context, []float32, int) ([]index.Hit, error) {
	hits := make([]index.Hit, 0, len(nearestIDs))
	for i, id := range nearestIDs {
		hits = append(hits, index.Hit{EntryID: id, ChunkID: id + "#0", Score: 1 - float32(i)/100})
	}
	return hits, nil
}

func (rankedIndex) Path() string { return "" }

// indexOpener hands out its index, none when it holds none.
type indexOpener struct {
	index          finders.VectorIndex
	opened, closed int
}

func (o *indexOpener) OpenSearchIndex(context.Context) (finders.VectorIndex, func() error, error) {
	o.opened++
	if o.index == nil {
		return nil, nil, nil
	}
	return o.index, func() error { o.closed++; return nil }, nil
}

// queryEmbedder records the texts it embeds, or fails with err.
type queryEmbedder struct {
	mu    sync.Mutex
	texts []string
	err   error
}

func (e *queryEmbedder) embedder() embed.Embedder {
	return embed.EmbedderFunc{Space: "fake/v1/4", Run: func(_ context.Context, req embed.Request) (embed.Result, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.err != nil {
			return embed.Result{}, e.err
		}
		e.texts = append(e.texts, req.Texts...)
		vectors := make([][]float32, len(req.Texts))
		for i := range vectors {
			vectors[i] = []float32{1, 0, 0, 0}
		}
		return embed.Result{Vectors: vectors}, nil
	}}
}

// promptRunner answers its titles in call order, the last one repeated, and
// records every request.
type promptRunner struct {
	mu       sync.Mutex
	titles   []string
	requests []llm.Request
}

func (r *promptRunner) Run(_ context.Context, request llm.Request) (llm.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, request)
	answer := map[string]string{"title": r.titles[min(len(r.requests), len(r.titles))-1]}
	if request.Purpose == llm.PurposeSummarize {
		answer["summary"] = "A fresh summary."
	}
	data, err := json.Marshal(answer)
	if err != nil {
		return llm.Result{}, err
	}
	return llm.Result{Text: string(data)}, nil
}

// listedTitles reads the similar-titles list out of a prompt, nil when the
// prompt has no such section.
func listedTitles(prompt string) []string {
	_, section, ok := strings.Cut(prompt, "## Titles of the most similar entries")
	if !ok {
		return nil
	}
	var titles []string
	for _, line := range strings.Split(section, "\n") {
		if title, ok := strings.CutPrefix(line, "- "); ok {
			titles = append(titles, title)
		}
	}
	return titles
}

func neighbourEntries() []*model.Entry {
	var entries []*model.Entry
	for i, id := range nearestIDs[2:] {
		entries = append(entries, &model.Entry{
			ID: id, Type: model.TypeSignal, Layer: model.LayerTactical, Kind: model.KindGap,
			Title: fmt.Sprintf("Neighbour title %d", i+1), Summary: "A neighbour.", Content: "A neighbour.",
		})
	}
	return append(entries, &model.Entry{
		ID: untitledNear, Type: model.TypeSignal, Layer: model.LayerTactical, Kind: model.KindGap,
		Summary: "No title yet.", Content: "No title yet.",
	})
}

// writeTitleGraph writes the neighbours and the described entry, which holds
// a title and a summary.
func writeTitleGraph(t *testing.T, graphDir string) {
	t.Helper()
	for _, e := range neighbourEntries() {
		writeEntryFile(t, graphDir, e.ID, model.FormatFrontmatter(e)+"\n"+e.Content+"\n")
	}
	writeEntryFile(t, graphDir, describedEntry, "---\ntype: signal\nlayer: tactical\nkind: gap\ntitle: Segment mapping\nsummary: Segments map once.\n---\n\n"+describedBody+"\n")
}

func summarizeDescribed(t *testing.T, runner llm.Runner, embedder embed.Embedder, opener handlers.SearchIndexOpener) error {
	t.Helper()
	graphDir := t.TempDir()
	writeTitleGraph(t, graphDir)
	h := handlers.New(handlers.Options{
		GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: runner, Embedder: embedder, SearchIndex: opener,
	})
	return h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{describedEntry}})
}

func TestSummarize_ShowsTheTitlesOfTheFiveNearestTitledEntries(t *testing.T) {
	runner := &promptRunner{titles: []string{"Fresh fixture title"}}
	embedder := &queryEmbedder{}
	opener := &indexOpener{index: rankedIndex{}}
	err := summarizeDescribed(t, runner, embedder.embedder(), opener)
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if !slices.Equal(embedder.texts, []string{describedBody}) {
		t.Errorf("the search should embed the entry's body, got %q", embedder.texts)
	}
	if len(runner.requests) != 1 {
		t.Fatalf("a title repeating no other should cost one call, got %d", len(runner.requests))
	}
	if got := listedTitles(runner.requests[0].UserPrompt); !slices.Equal(got, nearestTitles) {
		t.Errorf("the prompt should list the five nearest titled entries other than the entry, got %q", got)
	}
	if opener.closed != opener.opened || opener.opened != 1 {
		t.Errorf("the index should be opened once and closed, opened %d closed %d", opener.opened, opener.closed)
	}
}

func TestSummarize_RerunsARepeatedTitleOnce(t *testing.T) {
	runner := &promptRunner{titles: []string{"neighbour title 3", "Distinct fixture title"}}
	embedder := &queryEmbedder{}
	graphDir := t.TempDir()
	writeTitleGraph(t, graphDir)
	h := handlers.New(handlers.Options{
		GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: runner, Embedder: embedder.embedder(), SearchIndex: &indexOpener{index: rankedIndex{}},
	})
	err := h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{describedEntry}})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if len(runner.requests) != 2 || runner.requests[1].Purpose != llm.PurposeTitle {
		t.Fatalf("a repeated title should be re-run once by the title-only call, got %d calls", len(runner.requests))
	}
	want := []string{"Neighbour title 3", "Neighbour title 1", "Neighbour title 2", "Neighbour title 4", "Neighbour title 5"}
	if got := listedTitles(runner.requests[1].UserPrompt); !slices.Equal(got, want) {
		t.Errorf("the re-run should list the repeated title first, got %q", got)
	}
	text := readEntryFile(t, graphDir, describedEntry)
	if !strings.Contains(text, "title: Distinct fixture title") || !strings.Contains(text, "summary: A fresh summary.") {
		t.Errorf("the re-run's title should be stored beside the paired call's summary:\n%s", text)
	}
}

func TestTitleCalls_WithoutEmbedderOrIndex_ShowNoSimilarTitles(t *testing.T) {
	cases := []struct {
		name       string
		embedder   *queryEmbedder
		opener     *indexOpener
		wantOpened int
	}{
		{name: "no embedder", opener: &indexOpener{index: rankedIndex{}}},
		{name: "no index", embedder: &queryEmbedder{}, opener: &indexOpener{}, wantOpened: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var embedder embed.Embedder
			if tc.embedder != nil {
				embedder = tc.embedder.embedder()
			}
			runner := &promptRunner{titles: []string{"Fresh fixture title"}}
			err := summarizeDescribed(t, runner, embedder, tc.opener)
			if err != nil {
				t.Fatalf("Summarize: %v", err)
			}
			if len(runner.requests) != 1 || strings.Contains(runner.requests[0].Combined(), "most similar entries") {
				t.Errorf("the title call should run without a similar-titles section")
			}
			if tc.opener.opened != tc.wantOpened {
				t.Errorf("the index should be opened only beside an embedder, opened %d", tc.opener.opened)
			}
			if tc.embedder != nil && len(tc.embedder.texts) != 0 {
				t.Errorf("nothing should be embedded without an index, got %q", tc.embedder.texts)
			}
		})
	}
}

func TestSummarize_FailsWhenTheSimilarSearchFails(t *testing.T) {
	runner := &promptRunner{titles: []string{"Fresh fixture title"}}
	embedder := &queryEmbedder{err: errors.New("embedding provider down")}
	err := summarizeDescribed(t, runner, embedder.embedder(), &indexOpener{index: rankedIndex{}})
	if err == nil || !strings.Contains(err.Error(), "embedding provider down") {
		t.Fatalf("a failed search should fail the summary, got %v", err)
	}
	if len(runner.requests) != 0 {
		t.Errorf("no title call should run without its similar titles, got %d", len(runner.requests))
	}
}

func TestSearchIndexDir_OpensNoIndexWhereNoneIsBuilt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "index")
	store, closeStore, err := handlers.SearchIndexDir{Dir: dir}.OpenSearchIndex(context.Background())
	if err != nil || store != nil || closeStore != nil {
		t.Fatalf("a missing index should open as none, got %v, %v", store, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("opening a missing index should not create it, got %v", err)
	}
}

func TestSummarize_OpensNoIndexWithNothingToDescribe(t *testing.T) {
	graphDir := t.TempDir()
	writeTitledEntry(t, graphDir)
	opener := &indexOpener{index: rankedIndex{}}
	embedder := &queryEmbedder{}
	h := handlers.New(handlers.Options{
		GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: &promptRunner{titles: []string{"Fresh fixture title"}}, Embedder: embedder.embedder(), SearchIndex: opener,
	})
	err := h.Summarize(context.Background(), &command.SummarizeCmd{})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if opener.opened != 0 {
		t.Errorf("a run with nothing to describe should not open the index, opened %d", opener.opened)
	}
}

func TestSummarize_LeavesTheLinkedEntriesOutOfTheSimilarTitles(t *testing.T) {
	graphDir := t.TempDir()
	writeTitleGraph(t, graphDir)
	linked := &model.Entry{
		ID: describedEntry, Type: model.TypeSignal, Layer: model.LayerTactical, Kind: model.KindGap,
		Title: "Segment mapping", Summary: "Segments map once.", Content: describedBody,
		Refs: []model.Ref{{ID: nearestIDs[2], Kind: model.RefKindRelated, Desc: "the first neighbour"}},
	}
	writeEntryFile(t, graphDir, describedEntry, model.FormatFrontmatter(linked)+"\n"+linked.Content+"\n")
	runner := &promptRunner{titles: []string{"Fresh fixture title"}}
	embedder := &queryEmbedder{}
	h := handlers.New(handlers.Options{
		GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: runner, Embedder: embedder.embedder(), SearchIndex: &indexOpener{index: rankedIndex{}},
	})
	err := h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{describedEntry}})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	want := []string{"Neighbour title 2", "Neighbour title 3", "Neighbour title 4", "Neighbour title 5", "Neighbour title 6"}
	if got := listedTitles(runner.requests[0].UserPrompt); !slices.Equal(got, want) {
		t.Errorf("a ref'd entry should be listed as linked only, not among the similar titles, got %q", got)
	}
	if !strings.Contains(runner.requests[0].UserPrompt, "Title: Neighbour title 1") {
		t.Errorf("the ref'd entry should still be listed as linked:\n%s", runner.requests[0].UserPrompt)
	}
}

// savedIndex writes the titled neighbours to an index on disk, each version
// recorded at its graph state so its hits stay fresh, and opens it as the CLI
// does.
func savedIndex(t *testing.T, graphDir string) *index.Index {
	t.Helper()
	ctx := context.Background()
	graph, err := (&graphReader{}).CurrentGraph(graphDir)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err = index.WriteStore(ctx, dir, func(idx *index.Index) error {
		manifest, err := index.LoadManifest(dir)
		if err != nil {
			return err
		}
		for i, id := range nearestIDs[2:] {
			hash, err := chunking.EntryStateHash(ctx, graph.ByID[id], chunking.DiskAttachmentReader{GraphDir: graphDir})
			if err != nil {
				return err
			}
			row := index.Row{
				EntryID: id, EntryHash: hash, ChunkID: index.SummaryChunkID(id), Text: id, Body: id, IsSummary: true,
				ModelFingerprint: "fake/v1/4", Embedding: []float32{1, 0.1 * float32(i+2), 0, 0},
			}
			if err := idx.UpsertEntry(ctx, id, nil, []index.Row{row}); err != nil {
				return err
			}
			manifest.AddVersion(id, index.EntryVersion{Hash: hash, Fingerprint: "fake/v1/4", ChunkIDs: []string{row.ChunkID}})
		}
		return manifest.Save(dir)
	})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := index.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// Every worker of a default parallel fill embeds before any searches, so all
// of them query the saved index's read view together.
func TestSummarize_ParallelFillsShareASavedIndex(t *testing.T) {
	graphDir := t.TempDir()
	for _, e := range neighbourEntries() {
		writeEntryFile(t, graphDir, e.ID, model.FormatFrontmatter(e)+"\n"+e.Content+"\n")
	}
	for i := range model.DefaultLLMConcurrency - 1 {
		id := fmt.Sprintf("20260401-10000%d-s-tac-fl%d", i, i)
		writeEntryFile(t, graphDir, id, fmt.Sprintf("---\ntype: signal\nlayer: tactical\nkind: gap\n---\n\nFill %d.\n", i))
	}
	var planned, arrived atomic.Int32
	searching := make(chan struct{})
	embedder := embed.EmbedderFunc{Space: "fake/v1/4", Run: func(_ context.Context, req embed.Request) (embed.Result, error) {
		if arrived.Add(1) == planned.Load() {
			close(searching)
		}
		select {
		case <-searching:
		case <-time.After(2 * time.Second):
			return embed.Result{}, errors.New("the fills should embed together")
		}
		return embed.Result{Vectors: [][]float32{{1, 0, 0, 0}}}, nil
	}}
	runner := &promptRunner{titles: []string{"Fill title 1", "Fill title 2", "Fill title 3", "Fill title 4"}}
	h := handlers.New(handlers.Options{
		GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: runner, Embedder: embedder, SearchIndex: &indexOpener{index: savedIndex(t, graphDir)},
	})
	err := h.Summarize(context.Background(), &command.SummarizeCmd{OnPlanned: func(n int) { planned.Store(int32(n)) }})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if n := planned.Load(); n != model.DefaultLLMConcurrency {
		t.Fatalf("the run should fill one entry per worker, planned %d", n)
	}
	if len(runner.requests) != model.DefaultLLMConcurrency {
		t.Fatalf("each fill should cost one call, got %d", len(runner.requests))
	}
	for _, request := range runner.requests {
		if got := listedTitles(request.UserPrompt); !slices.Equal(got, nearestTitles) {
			t.Errorf("each fill should list the saved index's five nearest titles, got %q", got)
		}
	}
}

type capturedBeside struct {
	graphDir, id, stderr string
}

// newEntryBesideNeighbours captures an entry titled heading against the ranked
// index.
func newEntryBesideNeighbours(t *testing.T, embedder embed.Embedder, opener handlers.SearchIndexOpener, runner llm.Runner, heading string) (capturedBeside, error) {
	t.Helper()
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}
	stderr := &bytes.Buffer{}
	h := handlers.New(handlers.Options{
		GraphDir: tmp, SDDDir: sddDir, Reader: &fakeReader{graph: model.NewGraph(neighbourEntries())},
		Committer: &recordingCommitter{}, LLMRunner: runner, Stderr: stderr,
		Embedder: embedder, SearchIndex: opener,
	})
	var id string
	err := h.NewEntry(context.Background(), &command.NewEntryCmd{
		Type: model.TypeSignal, Layer: model.LayerTactical, Kind: model.KindGap, Description: "# " + heading + "\n\n" + describedBody,
		SkipPreflight: true, OnNewEntry: func(newID, _ string) { id = newID },
	})
	return capturedBeside{graphDir: tmp, id: id, stderr: stderr.String()}, err
}

// A title heading repeating another entry's title is refused beside the
// titles of the five entries nearest the body, or the search's error when it
// fails; without an embedder the refusal names the clash alone.
func TestNewEntry_RefusesARepeatedTitleBesideTheNearestTitles(t *testing.T) {
	clash := fmt.Sprintf("error: %s: %s is titled %q\n", model.ErrRepeatedTitle, nearestIDs[4], "Neighbour title 3")
	cases := []struct {
		name           string
		embedder       *queryEmbedder
		want, unwanted []string
	}{
		{
			name:     "search",
			embedder: &queryEmbedder{},
			want:     []string{clash + "titles of the entries nearest the draft:\n- Neighbour title 1\n- Neighbour title 2\n- Neighbour title 3\n- Neighbour title 4\n- Neighbour title 5\n"},
			unwanted: []string{"nearest titles unavailable"},
		},
		{
			name:     "failed search",
			embedder: &queryEmbedder{err: errors.New("embedding provider down")},
			want:     []string{clash + "nearest titles unavailable: ", "embedding provider down\n"},
			unwanted: []string{"- Neighbour title"},
		},
		{
			name:     "no embedder",
			want:     []string{clash},
			unwanted: []string{"- Neighbour title", "nearest titles unavailable"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var embedder embed.Embedder
			if tc.embedder != nil {
				embedder = tc.embedder.embedder()
			}
			runner := &promptRunner{titles: []string{"Fresh fixture title"}}
			captured, err := newEntryBesideNeighbours(t, embedder, &indexOpener{index: rankedIndex{}}, runner, "neighbour title 3")
			if err == nil || captured.id != "" {
				t.Fatalf("the repeated title should be refused without a write, got %v, %q", err, captured.id)
			}
			for _, want := range tc.want {
				if !strings.Contains(captured.stderr, want) {
					t.Errorf("the refusal should name the clash with the nearest titles or the search's error, missing %q:\n%s", want, captured.stderr)
				}
			}
			for _, unwanted := range tc.unwanted {
				if strings.Contains(captured.stderr, unwanted) {
					t.Errorf("the refusal should not show %q:\n%s", unwanted, captured.stderr)
				}
			}
			if len(runner.requests) != 0 {
				t.Errorf("a refused entry should cost no model call, got %d", len(runner.requests))
			}
		})
	}
}

// A new entry is titled by its heading, so it writes no title to keep apart
// from its neighbours': nothing is searched, and a broken embedder costs
// nothing.
func TestNewEntry_SearchesNoSimilarTitles(t *testing.T) {
	runner := &promptRunner{titles: []string{"Fresh fixture title"}}
	embedder := &queryEmbedder{err: errors.New("embedding provider down")}
	opener := &indexOpener{index: rankedIndex{}}
	captured, err := newEntryBesideNeighbours(t, embedder.embedder(), opener, runner, "Segment mapping per process")
	if err != nil {
		t.Fatalf("NewEntry: %v", err)
	}
	if opener.opened != 0 || len(embedder.texts) != 0 {
		t.Errorf("no similar-title search should run, opened %d, embedded %q", opener.opened, embedder.texts)
	}
	if len(runner.requests) != 1 || strings.Contains(runner.requests[0].Combined(), "most similar entries") {
		t.Fatalf("one summary call without similar titles should run, got %d", len(runner.requests))
	}
	entry, err := model.ParseEntry(captured.id+".md", readEntryFile(t, captured.graphDir, captured.id))
	if err != nil {
		t.Fatal(err)
	}
	if entry.Title != "Segment mapping per process" || entry.Summary != "A fresh summary." {
		t.Errorf("the entry should carry its heading's title and the generated summary, got title %q summary %q", entry.Title, entry.Summary)
	}
}

func readWrittenEntry(t *testing.T, graphDir, id string) *model.Entry {
	t.Helper()
	entry, err := model.ParseEntry(id+".md", readEntryFile(t, graphDir, id))
	if err != nil {
		t.Fatal(err)
	}
	return entry
}
