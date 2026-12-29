package proctest_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	verdicts "github.com/networkteam/sdd/internal/relevance"
	test "github.com/networkteam/sdd/internal/testsupport"
	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/llm/relevance"
	"github.com/networkteam/sdd/pkg/local"
)

// A check whose judge stays short of the minimum in a session without a
// person puts no choice: the agent judges from the lines, and the session
// log records the shortfall.
func TestCaptureGrounding_AnUnattendedCheckShortOfItsMinimumHasTheAgentJudge(t *testing.T) {
	failing := &test.ScriptedScorer{Script: func(context.Context, relevance.Request) error { return errors.New("provider unavailable") }}
	world := proctest.NewWorld(t, proctest.WithEntries(captureFixtureEntries()...),
		proctest.WithGrounding(sdd.GroundingPolicy{Enforce: true, Prefilter: true, PrefilterFrom: 1}),
		proctest.WithPrefilter(sdd.Prefilter{Scorer: failing, Judge: "test:scripted"}))
	world.SetDialogue("auto")
	session := world.Open(t, "claude-code")
	instance := session.Start(t, "capture", nil).Instance

	session.Report(t, instance, captureDraft())
	gathered := session.Gather(t, instance)
	if !strings.Contains(gathered.Text, "No person is at this check to choose: judge the lines yourself.") || strings.Contains(gathered.Text, "Put the choice") {
		t.Fatalf("an unattended check short of its minimum should leave the lines to the agent:\n%s", gathered.Text)
	}
	log, err := os.ReadFile(filepath.Join(world.SessionsDir, string(session.ID)+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), `"shortfall":{`) || !strings.Contains(string(log), `"unattended":true`) {
		t.Fatalf("the session log should record the shortfall:\n%s", log)
	}
}

const (
	hostJudge   = "test:host"
	gatherJudge = "test:gather"
)

// Under a Claude host the check ranks with the host's judge, under any other
// with the prefilter judge; the judge not picked scores nothing.
func TestCaptureGrounding_TheHostPicksTheRankingJudge(t *testing.T) {
	for _, tc := range []struct{ client, judge string }{
		{"claude-code", hostJudge},
		{"zed-agent", gatherJudge},
	} {
		t.Run(tc.client, func(t *testing.T) {
			scorers := map[string]*test.ScriptedScorer{hostJudge: {}, gatherJudge: {}}
			_, session := newCaptureWorld(t, tc.client,
				proctest.WithGrounding(sdd.GroundingPolicy{Enforce: true, Prefilter: true, PrefilterFrom: 1}),
				proctest.WithPrefilter(sdd.Prefilter{Scorer: scorers[gatherJudge], Judge: gatherJudge}),
				proctest.WithRanking(sdd.Ranking{ClaudeHost: sdd.Prefilter{Scorer: scorers[hostJudge], Judge: hostJudge}}))
			instance := session.Start(t, "capture", nil).Instance
			session.Gather(t, instance)
			proctest.RequireStep(t, session.Report(t, instance, captureDraft()), "playback")
			gathered := session.Gather(t, instance)
			if !strings.Contains(gathered.Text, "judge "+tc.judge+" scored ") {
				t.Fatalf("the check should score with %s:\n%s", tc.judge, gathered.Text)
			}
			for judge, scorer := range scorers {
				if judge != tc.judge && len(scorer.Scored()) != 0 {
					t.Fatalf("%s scored %v under %s", judge, scorer.Scored(), tc.client)
				}
			}
		})
	}
}

// A judge whose ranking recall over its referenced labels is below the bar
// doubles the lines in doubt a check lists.
func TestCaptureGrounding_AWeakJudgeWidensTheCheck(t *testing.T) {
	const candidates = 150
	listed := func(t *testing.T, recall uint8) int {
		store := local.NewMemoryRelevanceStore()
		var batch model.RelevanceBatch
		for i := range model.RankingRecallMinimum {
			pair := model.NewRelevancePair(fmt.Sprintf("20250101-%06d-s-tac-pos", i), "20250601-000000-d-tac-sub")
			batch.Readers = append(batch.Readers, model.ReaderRecord{Pair: pair, Verdict: model.ReaderVerdict{Code: model.ReaderReferenced}})
			batch.Scores = append(batch.Scores, model.ScoreRecord{Pair: pair, Score: model.FilterScore{Judge: gatherJudge, Score: recall}})
		}
		if err := store.Append(t.Context(), verdicts.Encode(batch)); err != nil {
			t.Fatal(err)
		}
		var entries []*model.Entry
		for i := range candidates {
			text := fmt.Sprintf("A listed gap, number %d.", i)
			entries = append(entries, &model.Entry{
				ID: fmt.Sprintf("20260501-10%02d%02d-s-tac-gap", i/60, i%60), Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical,
				Summary: text, Content: text, Topics: proctest.MustTopics("cli/ux"),
			})
		}
		_, session := newCaptureWorld(t, "weak-judge", proctest.WithEntries(entries...), proctest.WithRelevance(store),
			proctest.WithGrounding(sdd.GroundingPolicy{Enforce: true, Prefilter: true, PrefilterFrom: 1}),
			proctest.WithPrefilter(sdd.Prefilter{Scorer: &test.ScriptedScorer{Default: 0.1}, Judge: gatherJudge}))
		instance := session.Start(t, "capture", nil).Instance
		session.Gather(t, instance)
		session.Report(t, instance, captureDraft())
		text := session.Gather(t, instance).Text
		lines := 0
		for _, entry := range entries {
			if strings.HasPrefix(readingLine(text, entry.ID), "  .10") {
				lines++
			}
		}
		return lines
	}

	if sound := listed(t, 250); sound == 0 || sound > model.DoubtLines {
		t.Fatalf("a sound judge should leave at most %d lines in doubt, got %d", model.DoubtLines, sound)
	}
	if weak := listed(t, 10); weak <= model.DoubtLines {
		t.Fatalf("a weak judge should widen the check past %d lines in doubt, got %d", model.DoubtLines, weak)
	}
}
