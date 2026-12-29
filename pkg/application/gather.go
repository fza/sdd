package application

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/internal/textsplitter"
	"github.com/networkteam/sdd/pkg/llm"
	"github.com/networkteam/sdd/pkg/llm/embed"
)

// GroundingPolicy is a project's grounding configuration.
type GroundingPolicy struct {
	// Enforce requires a capture to read the graph before it is written.
	Enforce bool
}

// gatherSearchLimit is how many hits one grounding search lists. Listings are
// never bounded: a topic's live population is the read.
const gatherSearchLimit = 20

// GatherRequest asks for a grounding serve. Draft and Topics describe the
// draft; IDs opens entries in full; Query and Terms are the agent's
// searches, run beside the search with the draft's own text.
type GatherRequest struct {
	SyncMode          SearchSyncMode
	Branch            string
	BranchFromSession bool
	Draft             string
	Topics            []string
	IDs               []string
	Query             string
	Terms             []string
	// Answered names entries the capture already answered (its refs and
	// verdicts), which gather sets aside instead of asking again.
	Answered []string
	// References names the entries the draft references (refs, supersedes,
	// closes): the entries one step from them carry the hop flag. Without
	// them a Subject's own references stand in.
	References []string
	// Subject names an existing entry the reading grounds: its body and
	// topics stand in for an empty draft.
	Subject string
	// Held reports whether the consumer already holds an entry in full; such
	// a candidate prints as a pointer. Nil serves every line in full,
	// as the CLI does. Served records a body served in full.
	Held   func(id, hash string) bool
	Served func(id, hash, body string)
	// reading is the capture's reading; the live entries its corpus mark
	// lacks are listed as landed since the reading began.
	reading *model.Reading
	// openOnly opens the IDs alone in a capture whose draft fills the
	// request: no search and no listing.
	openOnly bool
	// markLanded has an open-only call mark the landed entries it lists
	// (WorkflowSession.listLanded).
	markLanded bool
	// alsoListed are topics the agent asked a capture's check to list beside
	// the draft's own, which alone describe the draft.
	alsoListed []string
}

// GatherResult is the rendered serve and the entries it served.
type GatherResult struct {
	Project    ProjectRef
	Text       string
	FullIDs    []string
	SummaryIDs []string
	payload    model.ReadPayload
}

// Gather serves the reading of a draft: the semantic search with the draft's
// text, the agent's searches and the live topic listings, each run once on
// one snapshot, or the entries named by ID alone. It credits nothing; a
// capture is credited through WorkflowSession.Gather.
func (a *Application) Gather(ctx context.Context, identity RequestIdentity, project ProjectID, request GatherRequest) (result GatherResult, err error) {
	if !request.SyncMode.Valid() {
		return GatherResult{}, &ApplicationError{Code: ErrorInvalidArgument, Message: "sdd: search synchronization mode is required: none, local, or all"}
	}
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return GatherResult{}, err
	}
	selected, err := acquireSnapshotForSearch(ctx, runtime, request.Branch, "")
	if err != nil {
		return GatherResult{}, withSessionBindingTargetError(request.Branch, request.BranchFromSession, err)
	}
	defer selected.releaseInto(&err)
	return a.gatherOn(ctx, selected.runtime, selected, request)
}

func (a *Application) gatherOn(ctx context.Context, runtime *ProjectRuntime, selected *readSnapshotSelection, request GatherRequest) (GatherResult, error) {
	graph := selected.snapshot.graph
	live := model.GroundingPopulation(graph)
	liveIDs := make([]string, len(live))
	for i, e := range live {
		liveIDs[i] = e.ID
	}

	opened, err := resolveOpened(graph, request.IDs)
	if err != nil {
		return GatherResult{}, err
	}
	openOnly := request.openOnly || request.reading == nil && len(opened) > 0 && strings.TrimSpace(request.Draft) == "" && request.Query == "" &&
		len(request.Terms) == 0 && len(request.Topics) == 0 && request.Subject == ""
	if request.Subject != "" {
		request, err = withSubject(graph, request)
		if err != nil {
			return GatherResult{}, err
		}
	}

	var reads []model.GroundingRead
	switch {
	case openOnly:
	case strings.TrimSpace(request.Draft) != "" || request.Query != "" || len(request.Terms) > 0:
		reads, err = a.searchesAndListings(ctx, runtime, selected, request, live)
		if err != nil {
			return GatherResult{}, err
		}
	case len(opened) == 0:
		return GatherResult{}, &ApplicationError{Code: ErrorInvalidArgument, Message: "sdd: gather needs the draft, a search or ids to open: the reading searches from the draft's text"}
	}
	var landed []string
	if request.reading != nil {
		landed = request.reading.Corpus.Since(liveIDs)
	}
	if openOnly {
		landed = slices.DeleteFunc(landed, request.reading.IsListed)
	}
	if len(landed) > 0 {
		reads = append(reads, model.GroundingRead{Mode: model.GroundingNew, IDs: landed})
	}
	if len(opened) > 0 {
		reads = append(reads, model.GroundingRead{Mode: model.GroundingOpened, IDs: opened})
	}

	candidates, setAside := model.GatherCandidates(graph, live, reads, opened, request.Answered)
	candidates = slices.DeleteFunc(candidates, func(e *model.Entry) bool { return e.ID == request.Subject })
	var similarity map[string]float64
	if text := cmp.Or(strings.TrimSpace(request.Draft), request.Query); text != "" {
		similarity, err = runtime.draftSimilarity(ctx, text, model.Unsearched(candidates, reads))
		if err != nil {
			return GatherResult{}, fmt.Errorf("sdd: gather: similarity to the draft: %w", err)
		}
	}
	candidates = model.OrderGatherCandidates(graph, candidates, reads, similarity, request.References)
	marks := 0
	if strings.TrimSpace(request.Draft) != "" && (!openOnly || request.markLanded) {
		marks = model.FallbackMarks
	}
	lines := model.PlaceLines(candidates, model.RefHops(graph, request.References), marks)

	served := &query.GatherResult{
		Graph: graph, Reads: reads, Corpus: model.NewCorpusMark(liveIDs),
		Found: len(candidates), Lines: lines, SetAside: setAside,
		NoMeaningSearch: !openOnly && !runtime.searchesByMeaning(),
	}
	if request.Held != nil {
		served.Held, served.Served = request.Held, request.Served
	}
	if len(opened) > 0 {
		served.Opened, err = selected.snapshot.finder.Show(query.ShowQuery{IDs: opened})
		if err != nil {
			return GatherResult{}, err
		}
	}
	var rendered bytes.Buffer
	presenters.RenderGather(&rendered, served)

	return GatherResult{
		Project: runtime.options.Project, Text: strings.TrimRight(rendered.String(), "\n"),
		FullIDs: slices.Clone(opened), SummaryIDs: lines.Shown(),
		payload: model.ReadPayload{Reads: reads, Full: slices.Clone(opened), Shown: lines.Shown(), Marked: lines.MarkedIDs(), Corpus: served.Corpus},
	}, nil
}

// resolveOpened returns the full IDs of the entries a gather opens, each once.
func resolveOpened(graph *model.Graph, ids []string) ([]string, error) {
	resolved, err := graph.ResolveIDs(ids)
	if err != nil {
		return nil, err
	}
	opened := uniqueIDs(resolved)
	for _, id := range opened {
		if graph.ByID[id] == nil {
			return nil, fmt.Errorf("sdd: gather: entry %s does not resolve", id)
		}
	}
	return opened, nil
}

// withSubject fills what the request leaves open from its subject
// (GatherRequest.Subject).
func withSubject(graph *model.Graph, request GatherRequest) (GatherRequest, error) {
	resolved, err := graph.ResolveIDs([]string{request.Subject})
	if err != nil {
		return GatherRequest{}, err
	}
	subject := graph.ByID[resolved[0]]
	if subject == nil {
		return GatherRequest{}, fmt.Errorf("sdd: gather: subject %s does not resolve", request.Subject)
	}

	request.Subject = subject.ID
	if len(request.References) == 0 {
		request.References = slices.Concat(model.RefIDs(subject.Refs), subject.Supersedes, subject.Closes)
	}
	if strings.TrimSpace(request.Draft) != "" {
		return request, nil
	}
	request.Draft = subject.Content
	if len(request.Topics) == 0 {
		for _, topic := range graph.EffectiveTopics(subject) {
			request.Topics = append(request.Topics, topic.String())
		}
	}
	return request, nil
}

// searchesAndListings runs the request's searches among live and lists every
// live entry under each of its topics.
func (a *Application) searchesAndListings(ctx context.Context, runtime *ProjectRuntime, selected *readSnapshotSelection, request GatherRequest, live []*model.Entry) ([]model.GroundingRead, error) {
	candidate := make(map[string]bool, len(live))
	for _, e := range live {
		candidate[e.ID] = true
	}
	reads, err := a.gatherSearches(ctx, runtime, selected, request, candidate)
	if err != nil {
		return nil, err
	}

	for _, label := range uniqueIDs(slices.Concat(request.Topics, request.alsoListed)) {
		path, err := model.ParseTopicPath(label)
		if err != nil {
			return nil, fmt.Errorf("sdd: gather: topic %q: %w", label, err)
		}
		listed := model.TopicListing(selected.snapshot.graph, live, path)
		ids := make([]string, len(listed))
		for i, e := range listed {
			ids[i] = e.ID
		}
		reads = append(reads, model.GroundingRead{Mode: model.GroundingListing, Text: path.String(), IDs: ids})
	}
	return reads, nil
}

// gatherSearches runs the semantic search with the draft's own text, the
// agent's semantic search and its keyword searches. Each search lists up to
// gatherSearchLimit hits among candidate, the live entries that can become
// candidates, so closed entries and records of who takes part never take a
// slot.
func (a *Application) gatherSearches(ctx context.Context, runtime *ProjectRuntime, selected *readSnapshotSelection, request GatherRequest, candidate map[string]bool) ([]model.GroundingRead, error) {
	draft := strings.TrimSpace(request.Draft)
	phrase := request.Query
	if !runtime.searchesByMeaning() {
		draft, phrase = "", ""
	} else if draft != "" || phrase != "" {
		if err := checkEmbedder(ctx, runtime); err != nil {
			return nil, err
		}
	}
	target := SearchTarget{state: &searchTargetState{members: []*searchTargetMember{{runtime: runtime, selected: selected}}, mode: request.SyncMode}}
	defer target.state.closed.Store(true)
	run := func(q query.SearchQuery) ([]string, error) {
		q.SyncMode = request.SyncMode
		// Hits outside candidate are dropped after the search, so it fetches a
		// margin over the slots it fills.
		q.Limit = gatherSearchLimit * 5
		found, _, err := a.searchTarget(ctx, target, q)
		if err != nil {
			return nil, err
		}
		// Equal scores come in no fixed order, so the ID breaks them: a repeated
		// check reads alike.
		slices.SortStableFunc(found.Entries, func(x, y query.SearchEntry) int {
			switch {
			case x.Score > y.Score:
				return -1
			case x.Score < y.Score:
				return 1
			}
			if x.Entry == nil || y.Entry == nil {
				return 0
			}
			return strings.Compare(x.Entry.ID, y.Entry.ID)
		})
		var ids []string
		for _, hit := range found.Entries {
			if hit.Entry != nil && candidate[hit.Entry.ID] && len(ids) < gatherSearchLimit {
				ids = append(ids, hit.Entry.ID)
			}
		}
		return ids, nil
	}
	var reads []model.GroundingRead
	if draft != "" {
		ids, err := run(query.SearchQuery{Phrase: draftQuery(draft)})
		if err != nil {
			return nil, fmt.Errorf("sdd: gather: semantic search with the draft's text: %w", err)
		}
		reads = append(reads, model.GroundingRead{Mode: model.GroundingSemantic, IDs: ids})
	}
	if phrase != "" {
		ids, err := run(query.SearchQuery{Phrase: phrase})
		if err != nil {
			return nil, fmt.Errorf("sdd: gather: semantic search: %w", err)
		}
		reads = append(reads, model.GroundingRead{Mode: model.GroundingSemantic, Text: phrase, IDs: ids})
	}
	for _, term := range request.Terms {
		ids, err := run(query.SearchQuery{Terms: []string{regexp.QuoteMeta(term)}, WholeWords: true})
		if err != nil {
			return nil, fmt.Errorf("sdd: gather: keyword search %q: %w", term, err)
		}
		reads = append(reads, model.GroundingRead{Mode: model.GroundingKeyword, Text: term, IDs: ids})
	}
	return reads, nil
}

// draftQuery cuts a draft to the size the search index chunks entries at, so
// an embedding model takes it whole.
func draftQuery(draft string) string {
	if runes := []rune(draft); len(runes) > textsplitter.DefaultChunkSize {
		return string(runes[:textsplitter.DefaultChunkSize])
	}
	return draft
}

// draftSimilarity is the search index's vector score of each of ids against
// draft, read without reconciling the index; an entry the nearest hits do
// not reach has none, and nothing without an embedder.
func (r *ProjectRuntime) draftSimilarity(ctx context.Context, draft string, ids []string) (map[string]float64, error) {
	if r.options.Embedder == nil || r.options.SearchIndex == nil || len(ids) == 0 {
		return nil, nil
	}
	namespace, err := r.indexNamespace()
	if err != nil {
		return nil, err
	}
	embedded, err := r.options.Embedder.Embed(ctx, embed.Request{Purpose: embed.PurposeQuery, Texts: []string{draftQuery(draft)}})
	if err != nil {
		return nil, err
	}
	if len(embedded.Vectors) != 1 || len(embedded.Vectors[0]) == 0 {
		return nil, fmt.Errorf("sdd: embedder returned an invalid query vector")
	}
	hits, err := r.options.SearchIndex.Nearest(ctx, []IndexNamespace{namespace}, embedded.Vectors[0], max(similarityHitsPerEntry*len(ids), similarityMinHits))
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	similarity := map[string]float64{}
	for _, hit := range hits {
		if wanted[hit.EntryID] {
			if held, ok := similarity[hit.EntryID]; !ok || hit.Score > held {
				similarity[hit.EntryID] = hit.Score
			}
		}
	}
	return similarity, nil
}

// The nearest chunks a similarity read asks for: an entry owns several, so
// per entry wanted, with a floor for a short list.
const (
	similarityHitsPerEntry = 20
	similarityMinHits      = 200
)

// The reachability probe gather embeds before any search: its text, and its
// time limit, long enough for a cold model load and short against
// embedding.timeout.
const (
	embedProbeText    = "grounding reachability probe"
	embedProbeTimeout = 30 * time.Second
)

// searchesByMeaning reports whether the project has an embedding model and a
// search index: without them a check runs its keyword searches and topic
// listings alone.
func (r *ProjectRuntime) searchesByMeaning() bool {
	return r.options.Embedder != nil && r.options.SearchIndex != nil
}

// checkEmbedder fails fast when the configured embedding model does not
// answer within embedProbeTimeout, naming the model and its host.
func checkEmbedder(ctx context.Context, runtime *ProjectRuntime) error {
	probe, cancel := context.WithTimeout(ctx, embedProbeTimeout)
	defer cancel()
	_, err := runtime.options.Embedder.Embed(probe, embed.Request{Purpose: embed.PurposeQuery, Texts: []string{embedProbeText}})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
		return fmt.Errorf("sdd: gather: the embedding model%s did not answer within %s: %w", embedderAt(err), embedProbeTimeout, err)
	}
	return fmt.Errorf("sdd: gather: the embedding model%s does not answer: %w", embedderAt(err), err)
}

// embedderAt names the model an embedding error is attributed to, with a
// leading space; empty when it carries none.
func embedderAt(err error) string {
	attributed, ok := errors.AsType[*llm.Error](err)
	if !ok || attributed.Identity.Model == "" {
		return ""
	}
	return " " + attributed.Identity.Provider + "/" + attributed.Identity.Model
}

// WarmEmbedder embeds gather's reachability probe once, so a local model is
// loaded before the first capture reads; nothing without an embedding model.
func (a *Application) WarmEmbedder(ctx context.Context, identity RequestIdentity, project ProjectID) error {
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return err
	}
	if runtime.options.Embedder == nil {
		return nil
	}
	_, err = runtime.options.Embedder.Embed(ctx, embed.Request{Purpose: embed.PurposeQuery, Texts: []string{embedProbeText}})
	if err != nil {
		return fmt.Errorf("sdd: warming the embedding model%s: %w", embedderAt(err), err)
	}
	return nil
}

func uniqueIDs(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
