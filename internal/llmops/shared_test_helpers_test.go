package llmops_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/networkteam/sdd/internal/basefacts"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/viewlayout"
	"github.com/networkteam/sdd/pkg/llm"
)

type lightFinding struct {
	Observation string   `json:"observation"`
	Basis       []string `json:"basis"`
	Category    string   `json:"category"`
	Severity    string   `json:"severity"`
}

// lightRunner records every light call's prompt and answers each with the
// findings answer returns for it.
type lightRunner struct {
	mu      sync.Mutex
	prompts []llm.Request
	answer  func(req llm.Request) []lightFinding
}

func (r *lightRunner) Run(_ context.Context, req llm.Request) (llm.Result, error) {
	r.mu.Lock()
	r.prompts = append(r.prompts, req)
	r.mu.Unlock()
	var findings []lightFinding
	if r.answer != nil {
		findings = r.answer(req)
	}
	if findings == nil {
		findings = []lightFinding{}
	}
	data, err := json.Marshal(map[string]any{"findings": findings})
	return llm.Result{Text: string(data), Identity: llm.Identity{Provider: "test", Model: "m"}}, err
}

func lightGraph(t *testing.T, extra ...*model.Entry) *model.Graph {
	t.Helper()
	facts, err := basefacts.Entries(viewlayout.Vocabulary{})
	if err != nil {
		t.Fatal(err)
	}
	return model.NewGraph(append(facts, extra...))
}

func readingEntry(id, summary, content string, topics ...string) *model.Entry {
	parts, err := model.ParseID(id)
	if err != nil {
		panic(err)
	}
	e := &model.Entry{ID: id, Type: model.TypeFromAbbrev[parts.TypeCode], Layer: model.LayerFromAbbrev[parts.LayerCode],
		Kind: model.KindGap, Summary: summary, Content: content, Time: parts.Time}
	for _, label := range topics {
		path, err := model.ParseTopicPath(label)
		if err != nil {
			panic(err)
		}
		e.Topics = append(e.Topics, path)
	}
	return e
}
