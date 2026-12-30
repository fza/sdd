package llmops_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/networkteam/slogutils"

	"github.com/networkteam/sdd/internal/llmops"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/llm"
)

// scriptedRunner answers each call with the next reply and records its request.
type scriptedRunner struct {
	replies  []string
	requests []llm.Request
}

func (r *scriptedRunner) Run(_ context.Context, req llm.Request) (llm.Result, error) {
	r.requests = append(r.requests, req)
	if len(r.requests) > len(r.replies) {
		return llm.Result{}, fmt.Errorf("unscripted call %d", len(r.requests))
	}
	return llm.Result{Text: r.replies[len(r.requests)-1]}, nil
}

func summarize(ctx context.Context, runner llm.Runner) (string, error) {
	entry := &model.Entry{ID: "20260101-100000-d-tac-dmn", Type: model.TypeDecision, Kind: model.KindDirective, Layer: model.LayerTactical, Content: "The daemon project goes."}
	result, err := llmops.Summarize(ctx, runner, entry, model.NewGraph([]*model.Entry{entry}), "")
	if err != nil {
		return "", err
	}
	return result.Summary, nil
}

func sentenceOfWords(n int) string {
	return strings.TrimSpace(strings.Repeat("word ", n)) + "."
}

func TestSummarizeTakesAnAnswerWithinTheLimitsAsItIs(t *testing.T) {
	for _, answer := range []string{sentenceOfWords(llmops.MaxFirstSentenceWords), "Release 0.18 ships."} {
		runner := &scriptedRunner{replies: []string{"  " + answer + "\n"}}
		got, err := summarize(context.Background(), runner)
		if err != nil {
			t.Fatalf("Summarize(%q): %v", answer, err)
		}
		if got != answer || len(runner.requests) != 1 {
			t.Errorf("an answer within the limits should stand after one call, got %q after %d calls", got, len(runner.requests))
		}
	}
}

func TestSummarizeRepairsALongFirstSentence(t *testing.T) {
	long := sentenceOfWords(llmops.MaxFirstSentenceWords+5) + " It relates to s-tac-rel."
	short := "The daemon project is removed. It relates to s-tac-rel."
	runner := &scriptedRunner{replies: []string{long, short}}

	got, err := summarize(context.Background(), runner)
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if got != short {
		t.Errorf("the repaired summary should be used, got %q", got)
	}
	repair := runner.requests[1].UserPrompt
	for _, want := range []string{runner.requests[0].UserPrompt, fmt.Sprintf("%d words", llmops.MaxFirstSentenceWords+5), fmt.Sprintf("%d-word", llmops.MaxFirstSentenceWords), long} {
		if !strings.Contains(repair, want) {
			t.Errorf("the repair call should carry the entry, the sentence's length, the limit and the answer it repairs (%q):\n%s", want, repair)
		}
	}
}

func TestSummarizeGeneratesAFreshSummaryWhenTheRepairLeavesItLong(t *testing.T) {
	long := sentenceOfWords(llmops.MaxFirstSentenceWords + 1)
	short := "The daemon project is removed."
	runner := &scriptedRunner{replies: []string{long, long, short}}
	var logs bytes.Buffer
	ctx := slogutils.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)))

	got, err := summarize(ctx, runner)
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if got != short {
		t.Errorf("the fresh generation's summary should be used, got %q", got)
	}
	if runner.requests[2].UserPrompt != runner.requests[0].UserPrompt {
		t.Errorf("the fresh generation should send the first call's request again")
	}
	if !strings.Contains(logs.String(), fmt.Sprintf("words=%d", llmops.MaxFirstSentenceWords+1)) {
		t.Errorf("the fresh generation should leave a trace naming the word count:\n%s", logs.String())
	}
}

func TestSummarizeRefusesAFirstSentenceTheFreshGenerationLeavesLong(t *testing.T) {
	long := sentenceOfWords(llmops.MaxFirstSentenceWords + 1)
	runner := &scriptedRunner{replies: []string{long, long, long, long}}

	_, err := summarize(context.Background(), runner)
	if !errors.Is(err, llmops.ErrLongFirstSentence) {
		t.Fatalf("a first sentence still too long after the fresh generation should fail the summary, got %v", err)
	}
	if !strings.Contains(err.Error(), "running it again generates a new summary") {
		t.Errorf("the error should say that trying again can help, got %v", err)
	}
	if len(runner.requests) != 4 {
		t.Errorf("one fresh generation with its own repair call should be made, got %d calls", len(runner.requests))
	}
}

func TestSummarizeRegeneratesAnEmptySummary(t *testing.T) {
	const full = "The daemon project is removed."
	for _, empty := range []string{"...", "— … — !", "Daemon goes."} {
		runner := &scriptedRunner{replies: []string{empty, full}}
		got, err := summarize(context.Background(), runner)
		if err != nil {
			t.Fatalf("Summarize after %q: %v", empty, err)
		}
		if got != full {
			t.Errorf("the regenerated summary should replace %q, got %q", empty, got)
		}
		if repair := runner.requests[1].UserPrompt; !strings.Contains(repair, empty) || !strings.Contains(repair, fmt.Sprintf("fewer than %d words", llmops.MinSummaryWords)) {
			t.Errorf("the repair call should carry the answer it repairs and name the defect:\n%s", repair)
		}
	}
}

func TestSummarizeRefusesASummaryTheRepairLeavesEmpty(t *testing.T) {
	runner := &scriptedRunner{replies: []string{"...", "Removed."}}

	_, err := summarize(context.Background(), runner)
	if !errors.Is(err, llmops.ErrEmptySummary) {
		t.Fatalf("a summary still empty after the repair should fail, got %v", err)
	}
	if len(runner.requests) != 2 {
		t.Errorf("an empty repair should start no fresh generation, got %d calls", len(runner.requests))
	}
}
