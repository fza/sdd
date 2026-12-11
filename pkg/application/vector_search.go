package application

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/networkteam/sdd/internal/chunking"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/pkg/llm/embed"
)

// vectorSearch answers a phrase or hybrid search against the machine-global
// persistent index. The index is the monotonic union of chunks derived from
// immutable graph entries (d-cpt-e1i); graph revision is never a freshness
// token (d-cpt-65i). Every search:
//
//  1. resolves the embedding fingerprint and repository namespace;
//  2. optionally reconciles the index so missing entries are derived and embedded
//     once (including Markdown attachments) — nothing is ever deleted here;
//  3. embeds the query once and runs nearest-neighbor search;
//  4. resolves each hit's entry against the current graph and applies filter,
//     status, supersession, and embedded-entry rules at read time;
//  5. renders citations from stored hit metadata; fuses with text for hybrid.
func (r *ProjectRuntime) vectorSearch(ctx context.Context, snapshot *Snapshot, attachments GraphStore, request query.SearchQuery) (*query.SearchResult, error) {
	namespace, err := r.indexNamespace()
	if err != nil {
		return nil, err
	}

	if request.SyncMode != query.SearchSyncNone {
		if err := r.fillForSearch(ctx, snapshot, attachments, namespace); err != nil {
			return nil, err
		}
	}

	candidates := candidateSet(snapshot.graph, request, r.options.ExcludeEmbeddedFromIndex)
	candidateCount := len(candidates)
	limit := request.EffectiveLimit()
	var vector *query.SearchResult
	if candidateCount == 0 {
		vector = &query.SearchResult{Mode: query.SearchModeVector}
	} else {
		embedded, err := r.options.Embedder.Embed(ctx, embed.Request{Purpose: embed.PurposeQuery, Texts: []string{request.Phrase}})
		if err != nil {
			return nil, err
		}
		if len(embedded.Vectors) != 1 || len(embedded.Vectors[0]) == 0 {
			return nil, fmt.Errorf("sdd: embedder returned an invalid query vector")
		}
		// Read before the search, so a fill settling its cap meanwhile still
		// leaves the caps the hits were written under.
		caps, err := r.storedMaxRunes(ctx, namespace)
		if err != nil {
			return nil, err
		}

		targetLimit := min(limit, candidateCount)
		filteredStore, hasFiltered := r.options.SearchIndex.(SearchIndexFilteredStore)
		var entryIDs []string
		useFiltered := hasFiltered && !request.Filter.IsZero()
		if useFiltered {
			entryIDs = make([]string, 0, candidateCount)
			for id := range candidates {
				entryIDs = append(entryIDs, id)
			}
			slices.Sort(entryIDs)
		}
		// Filters drop hits after the index's cut when the store cannot filter
		// itself, so the chunk count widens until the ranking is final (see
		// model.VectorRankingFinal).
		asked := model.VectorChunkLimit(targetLimit, !request.Filter.IsZero() && !useFiltered)
		hashes := map[string]string{}
		for {
			var hits []ScoredChunkHit
			if useFiltered {
				hits, err = filteredStore.NearestFiltered(ctx, []IndexNamespace{namespace}, embedded.Vectors[0], ChunkFilter{EntryIDs: entryIDs}, asked)
			} else {
				hits, err = r.options.SearchIndex.Nearest(ctx, []IndexNamespace{namespace}, embedded.Vectors[0], asked)
			}
			if err != nil {
				return nil, err
			}
			var entries []*model.Entry
			for _, hit := range hits {
				if entry, ok := candidates[hit.EntryID]; ok && hit.EntryHash != "" {
					entries = append(entries, entry)
					delete(candidates, hit.EntryID)
				}
			}
			added, err := r.readableEntryHashes(ctx, entries, attachments, caps, hits)
			if err != nil {
				return nil, err
			}
			maps.Copy(hashes, added)
			vector = r.vectorResult(snapshot.graph, request, hits, hashes)
			scores := make([]float32, len(vector.Entries))
			for i, e := range vector.Entries {
				scores[i] = e.Score
			}
			if model.VectorRankingFinal(scores, targetLimit, asked, len(hits), model.VectorScoreBound(lowestHitScore(hits), minStatusMultiplier, 1)) {
				break
			}
			asked *= 2
		}
	}
	if len(request.Terms) == 0 {
		return vector, nil
	}
	text, err := findTextForHybrid(ctx, snapshot.graph, request)
	if err != nil {
		return nil, err
	}
	return hybridResult(text, vector, limit, request.EffectiveMaxCitations()), nil
}

// similarTitles returns the titles of the titled entries nearest entry's body,
// searched without reconciling the index; none without an embedder.
func (r *ProjectRuntime) similarTitles(ctx context.Context, snapshot *Snapshot, attachments GraphStore, entry *model.Entry) ([]string, error) {
	if r.options.Embedder == nil || r.options.SearchIndex == nil {
		return nil, nil
	}
	request, ok := query.SimilarTitles(entry)
	if !ok {
		return nil, nil
	}
	result, err := r.vectorSearch(ctx, snapshot, attachments, request)
	if err != nil {
		return nil, fmt.Errorf("searching titles similar to the draft: %w", err)
	}
	return result.Titles(), nil
}

// fillForSearch embeds the entries the namespace's store lacks before a
// search, unless another process is filling it: the search then reads the
// index as it stands.
func (r *ProjectRuntime) fillForSearch(ctx context.Context, snapshot *Snapshot, attachments GraphStore, namespace IndexNamespace) (err error) {
	release, busy, err := r.beginFill(ctx, namespace, false)
	if err != nil || busy {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	maxRunes, err := r.fillRunes(ctx, namespace)
	if err != nil {
		return err
	}
	hashes, err := r.currentEntryHashes(ctx, snapshot.graph.Entries, attachments, maxRunes)
	if err != nil {
		return err
	}
	return r.reconcileSearchSnapshot(ctx, snapshot, attachments, namespace, hashes, maxRunes, ReconcileSearchIndexCmd{})
}

// storedMaxRunes are the rune caps the namespace's store reads under, newest
// first. A store without the SearchIndexRunes capability reads uncapped.
func (r *ProjectRuntime) storedMaxRunes(ctx context.Context, namespace IndexNamespace) ([]int, error) {
	runes, ok := r.options.SearchIndex.(SearchIndexRunes)
	if !ok {
		return []int{0}, nil
	}
	return runes.ReadMaxRunes(ctx, namespace)
}

// fillRunes is the rune cap a write chunks under, recorded on the store before
// the write so later reads hash under the same cap.
func (r *ProjectRuntime) fillRunes(ctx context.Context, namespace IndexNamespace) (int, error) {
	maxRunes, err := r.fillMaxRunes(ctx)
	if err != nil {
		return 0, err
	}
	stored, err := r.storedMaxRunes(ctx, namespace)
	if err != nil {
		return 0, err
	}
	if stored[0] == maxRunes {
		return maxRunes, nil
	}
	recorder, ok := r.options.SearchIndex.(SearchIndexRunesRecorder)
	if !ok {
		return 0, errors.New("sdd: the search index store cannot record the rune cap its rows are chunked under")
	}
	if err := recorder.RecordMaxRunes(ctx, namespace, maxRunes); err != nil {
		return 0, fmt.Errorf("sdd: recording the rune cap: %w", err)
	}
	return maxRunes, nil
}

// settleRunes drops the cap a fill under maxRunes replaced, once the fill has
// published every entry of its snapshot.
func (r *ProjectRuntime) settleRunes(ctx context.Context, namespace IndexNamespace, maxRunes int) error {
	stored, err := r.storedMaxRunes(ctx, namespace)
	if err != nil {
		return err
	}
	if len(stored) < 2 {
		return nil
	}
	recorder, ok := r.options.SearchIndex.(SearchIndexRunesRecorder)
	if !ok {
		return errors.New("sdd: the search index store reads under a replaced rune cap it cannot settle")
	}
	if err := recorder.SettleMaxRunes(ctx, namespace, maxRunes); err != nil {
		return fmt.Errorf("sdd: settling the rune cap: %w", err)
	}
	return nil
}

// fillMaxRunes is the rune cap a fill chunks and hashes under. It refuses to
// return zero: a fill that cannot resolve a cap fails before writing, so no
// uncapped rows reach the store.
func (r *ProjectRuntime) fillMaxRunes(ctx context.Context) (int, error) {
	if r.options.RuneCap == nil {
		return 0, errors.New("sdd: a search fill needs the embedding endpoint's rune cap, and the runtime has no RuneCap")
	}
	maxRunes, err := r.options.RuneCap(ctx)
	if err != nil {
		return 0, fmt.Errorf("sdd: resolving the embedding endpoint's rune cap: %w", err)
	}
	if maxRunes <= 0 {
		return 0, fmt.Errorf("sdd: embedding endpoint resolved rune cap %d, a fill refuses to write uncapped rows", maxRunes)
	}
	return maxRunes, nil
}

// Reconciliation needs the full graph; no-sync search verifies only candidate
// versions so unrelated attachments do not contribute to search I/O.
func (r *ProjectRuntime) currentEntryHashes(ctx context.Context, entries []*model.Entry, store GraphStore, maxRunes int) (map[string]string, error) {
	attachments := graphStoreAttachmentReader{store: store}
	hashes := make(map[string]string, len(entries))
	for _, entry := range entries {
		if !chunking.IncludeEntry(entry, r.options.ExcludeEmbeddedFromIndex) {
			continue
		}
		hash, err := chunking.EntryStateHashCapped(ctx, entry, attachments, maxRunes)
		if err != nil {
			return nil, err
		}
		hashes[entry.ID] = hash
	}
	return hashes, nil
}

// readableEntryHashes maps entries to the version a search reads
// (chunking.ReadableEntryHash): of the caps read before the search, the newest
// whose version is among the search's own hits. Judging by the hits, not by a
// later look at the store, keeps a fill that commits meanwhile from making
// the hits look stale.
func (r *ProjectRuntime) readableEntryHashes(ctx context.Context, entries []*model.Entry, store GraphStore, caps []int, hits []ScoredChunkHit) (map[string]string, error) {
	found := map[string]map[string]bool{}
	for _, hit := range hits {
		if found[hit.EntryID] == nil {
			found[hit.EntryID] = map[string]bool{}
		}
		found[hit.EntryID][hit.EntryHash] = true
	}
	attachments := graphStoreAttachmentReader{store: store}
	hashes := make(map[string]string, len(entries))
	for _, entry := range entries {
		if !chunking.IncludeEntry(entry, r.options.ExcludeEmbeddedFromIndex) {
			continue
		}
		hash, err := chunking.ReadableEntryHash(ctx, entry, attachments, caps, func(hash string) (bool, error) {
			return found[entry.ID][hash], nil
		})
		if err != nil {
			return nil, err
		}
		hashes[entry.ID] = hash
	}
	return hashes, nil
}

// vectorResult rolls chunk hits up to per-entry results, resolving each hit's
// entry against the current graph and applying the stale-version, filter,
// status, supersession, and embedded-entry rules at read time. A stored hit
// whose entry no longer exists, is filtered out, or belongs to a superseded
// version is ignored — the store is never mutated here.
func (r *ProjectRuntime) vectorResult(graph *model.Graph, request query.SearchQuery, hits []ScoredChunkHit, hashes map[string]string) *query.SearchResult {
	candidates := candidateSet(graph, request, r.options.ExcludeEmbeddedFromIndex)
	byEntry := map[string]*query.SearchEntry{}
	for _, hit := range hits {
		entry, ok := candidates[hit.EntryID]
		if !ok {
			continue
		}
		// Stale-version gate: keep the hit only when its version equals the
		// entry's current state. A hit whose version the store could not
		// resolve (empty EntryHash) is not filtered — a third-party store
		// without version identity degrades to entry-presence only.
		if hit.EntryHash != "" && hit.EntryHash != hashes[hit.EntryID] {
			continue
		}
		score := float32(hit.Score) * publicStatusMultiplier(graph.DerivedStatus(entry).Kind)
		row := byEntry[entry.ID]
		if row == nil {
			row = &query.SearchEntry{Entry: entry, Owner: graph, Score: score}
			byEntry[entry.ID] = row
		}
		if score > row.Score {
			row.Score = score
		}
		if request.EffectiveMaxCitations() > 0 {
			row.Citations = append(row.Citations, query.Citation{
				Breadcrumb:           hit.Breadcrumb,
				Snippet:              publicSnippet(hit.Body),
				SourceAttachmentPath: hit.SourceAttachmentPath,
				IsSummary:            hit.IsSummary,
				IsAttachment:         hit.IsAttachment,
				Score:                score,
			})
		}
	}
	result := &query.SearchResult{Mode: query.SearchModeVector}
	for _, row := range byEntry {
		sort.Slice(row.Citations, func(i, j int) bool { return row.Citations[i].Score > row.Citations[j].Score })
		if len(row.Citations) > request.EffectiveMaxCitations() {
			row.Citations = row.Citations[:request.EffectiveMaxCitations()]
		}
		result.Entries = append(result.Entries, *row)
	}
	sortHits(result.Entries)
	if len(result.Entries) > request.EffectiveLimit() {
		result.Entries = result.Entries[:request.EffectiveLimit()]
	}
	return result
}

// candidateSet applies the read-time filter (type/layer/kind), the
// supersession gate, and the embedded-entry rule, keyed by entry ID for hit
// resolution. Entries not represented (filtered, superseded, excluded, or
// gone) are simply absent, so their stored hits are ignored.
func candidateSet(graph *model.Graph, request query.SearchQuery, excludeEmbedded bool) map[string]*model.Entry {
	out := map[string]*model.Entry{}
	for _, entry := range graph.Filter(request.Filter) {
		if !chunking.IncludeEntry(entry, excludeEmbedded) || !request.Admits(entry) {
			continue
		}
		if !request.IncludeSuperseded && graph.DerivedStatus(entry).Kind == model.StatusSupersededBy {
			continue
		}
		out[entry.ID] = entry
	}
	return out
}

// graphStoreAttachmentReader reads attachment bytes by paging the GraphStore,
// so the application derives the same attachment content the CLI reads from
// disk. It is a pure read over the canonical graph authority.
type graphStoreAttachmentReader struct {
	store AttachmentPageReader
}

// attachmentPageSize is the page size for assembling an attachment's full
// bytes; attachments are small (Markdown design notes), so one or two pages
// cover them.
const attachmentPageSize = 1 << 20

func (r graphStoreAttachmentReader) ReadAttachment(ctx context.Context, entry *model.Entry, relPath string) ([]byte, error) {
	filename := path.Base(relPath)
	var content []byte
	offset := int64(0)
	for {
		page, err := r.store.ReadAttachmentPage(ctx, entry.ID, filename, offset, attachmentPageSize)
		if err != nil {
			return nil, err
		}
		content = append(content, page.Content...)
		if !page.More {
			break
		}
		if page.NextOffset <= offset {
			return nil, fmt.Errorf("sdd: attachment %s made no progress at offset %d", relPath, offset)
		}
		offset = page.NextOffset
	}
	return content, nil
}

func findTextForHybrid(ctx context.Context, graph *model.Graph, request query.SearchQuery) (*query.SearchResult, error) {
	return finders.NewSearchFinder(finders.SearchFinderOptions{Graph: graph}).Search(ctx, query.SearchQuery{
		Terms: request.Terms, WholeWords: request.WholeWords, Filter: request.Filter, IncludeSuperseded: request.IncludeSuperseded,
		Limit: request.Limit, MaxCitationsPerEntry: request.MaxCitationsPerEntry,
	})
}

func hybridResult(text, vector *query.SearchResult, limit, maxCitations int) *query.SearchResult {
	rows := map[string]*query.SearchEntry{}
	for _, source := range []struct {
		result *query.SearchResult
		weight float32
	}{{text, 1}, {vector, 1}} {
		for rank, entry := range source.result.Entries {
			row := rows[entry.Entry.ID]
			if row == nil {
				copy := entry
				copy.Score = 0
				copy.Citations = nil
				row = &copy
				rows[entry.Entry.ID] = row
			}
			row.Score += source.weight / float32(60+rank+1)
			row.Citations = append(row.Citations, entry.Citations...)
		}
	}
	result := &query.SearchResult{Mode: query.SearchModeHybrid}
	for _, row := range rows {
		row.Citations = distinctCitations(row.Citations, maxCitations)
		result.Entries = append(result.Entries, *row)
	}
	sortHits(result.Entries)
	if len(result.Entries) > limit {
		result.Entries = result.Entries[:limit]
	}
	return result
}

// sortHits orders hits by falling score and equal scores by entry ID, so the
// limit cuts a repeated search alike.
func sortHits(entries []query.SearchEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Score != entries[j].Score {
			return entries[i].Score > entries[j].Score
		}
		return entries[i].Entry.ID < entries[j].Entry.ID
	})
}

// distinctCitations keeps the first max citations, dropping one that cites
// the same chunk as an earlier one: both modes can cite it.
func distinctCitations(citations []query.Citation, max int) []query.Citation {
	type key struct {
		breadcrumb, snippet, attachment string
		summary, isAttachment           bool
	}
	seen := map[key]bool{}
	var out []query.Citation
	for _, c := range citations {
		if len(out) == max {
			break
		}
		k := key{strings.Join(c.Breadcrumb, "\x00"), c.Snippet, c.SourceAttachmentPath, c.IsSummary, c.IsAttachment}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
	}
	return out
}

func publicStatusMultiplier(kind model.StatusKind) float32 {
	switch kind {
	case model.StatusSupersededBy:
		return 0.25
	case model.StatusClosedBy, model.StatusCascadeClosedBy:
		return 0.5
	default:
		return 1
	}
}

func publicSnippet(body string) string {
	body = strings.Join(strings.Fields(body), " ")
	if len(body) > 180 {
		return body[:177] + "..."
	}
	return body
}

// minStatusMultiplier is the smallest factor publicStatusMultiplier applies;
// the largest is 1.
const minStatusMultiplier = 0.25

func lowestHitScore(hits []ScoredChunkHit) float32 {
	if len(hits) == 0 {
		return 0
	}
	low := float32(hits[0].Score)
	for _, h := range hits[1:] {
		low = min(low, float32(h.Score))
	}
	return low
}
