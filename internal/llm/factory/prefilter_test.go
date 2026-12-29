package factory_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/llm/factory"
	"github.com/networkteam/sdd/internal/llmops"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/llm/relevance"
)

func TestNewPrefilter(t *testing.T) {
	chat, err := factory.NewPrefilter(model.LLMPrefilterConfig{LLMConfig: model.LLMConfig{Provider: "claude-cli", Model: "haiku"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if chat.Judge != "chat:haiku" || chat.Scorer.MaxBatch() != llmops.ChatBatch || chat.Scorer.Direction() != relevance.Both {
		t.Fatalf("judge %q: the chat judge should read both texts and score a batch per call", chat.Judge)
	}
	if relevance.Reads(chat.Scorer, relevance.Candidate{ID: "a", Text: "kind: gap\n\nA body."}) {
		t.Fatal("the composed chat judge should read no candidate without a line")
	}
	if chat.Revision != llmops.ChatRevision() || chat.Scan == nil {
		t.Fatal("the chat judge should name its prompt revision and carry the scan after writing")
	}
	sizes := &relevance.MemoryBatchSizes{}
	if err := sizes.Lower("chat:haiku", 25); err != nil {
		t.Fatal(err)
	}
	remembered, err := factory.NewPrefilter(model.LLMPrefilterConfig{LLMConfig: model.LLMConfig{Provider: "claude-cli", Model: "haiku"}}, nil, sizes)
	if err != nil {
		t.Fatal(err)
	}
	if remembered.Scorer.MaxBatch() != 25 {
		t.Fatalf("MaxBatch = %d: the judge should start at the size remembered for it", remembered.Scorer.MaxBatch())
	}
	_, err = factory.NewPrefilter(model.LLMPrefilterConfig{LLMConfig: model.LLMConfig{Provider: "claude-cli", Timeout: "soon"}}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "parsing timeout") {
		t.Fatalf("NewPrefilter = %v, should name the malformed timeout", err)
	}
}

// Without a model of its own the judge is named after the default model.
func TestNewPrefilter_DefaultModelNamesTheJudge(t *testing.T) {
	chat, err := factory.NewPrefilter(model.BaseConfig{}.ResolvedPrefilter(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if chat.Judge != "chat:"+model.DefaultLLMModel {
		t.Fatalf("judge %q should name the default model", chat.Judge)
	}
}
