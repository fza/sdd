package application

import (
	"context"
	"fmt"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/textsplitter"
	"github.com/networkteam/sdd/pkg/llm/embed"
)

// Ranking configures the ranking judge of a graph check. ClaudeHost, when
// set, ranks in place of Prefilter for a session whose MCP client is a Claude
// host (model.ClaudeClient), and, while ClaudeCLI reports its claude CLI
// installed, for a reading without a client.
type Ranking struct {
	ClaudeHost Prefilter
	ClaudeCLI  bool
}

// rankingJudge is the judge a session under the MCP client clientName ranks
// with, the empty name for a reading without a client; a nil Scorer for none.
func (r *ProjectRuntime) rankingJudge(clientName string) Prefilter {
	host := r.options.Ranking.ClaudeHost
	if host.Scorer != nil && (model.ClaudeClient(clientName) || clientName == "" && r.options.Ranking.ClaudeCLI) {
		return host
	}
	return r.options.Prefilter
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
