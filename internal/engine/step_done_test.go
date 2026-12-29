package engine_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/networkteam/sdd/internal/engine"
)

// The host hears of each step an instance leaves, once, before the next one
// serves.
func TestStepDone_NamesEachStepAnInstanceLeaves(t *testing.T) {
	var left []string
	session, serve := dialogueSession(t, nil, autonomous(), engine.WithStepDone(func(instance, procedure, step string) error {
		left = append(left, instance+" "+procedure+" "+step)
		return nil
	}))
	if len(left) != 0 {
		t.Fatalf("left = %v: starting a move leaves no step", left)
	}
	if _, err := session.AnswerWith(serve.Instance, "pick", "go", nil, engine.AnswerWords{Reason: "obvious"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{serve.Instance + " lanesproc pick"}; !slices.Equal(left, want) {
		t.Fatalf("left = %v, want %v", left, want)
	}
}

func TestStepDone_AFailureHoldsTheStep(t *testing.T) {
	failure := errors.New("no judge")
	fail := true
	session, serve := dialogueSession(t, nil, autonomous(), engine.WithStepDone(func(string, string, string) error {
		if fail {
			return failure
		}
		return nil
	}))
	if _, err := session.AnswerWith(serve.Instance, "pick", "go", nil, engine.AnswerWords{Reason: "obvious"}); !errors.Is(err, failure) {
		t.Fatalf("err = %v, want the host's failure", err)
	}
	held, err := session.Serve(serve.Instance)
	if err != nil || held.Step != "pick" {
		t.Fatalf("step = %q, %v: the instance should stay at the step it could not leave", held.Step, err)
	}
	fail = false
	again, err := session.AnswerWith(serve.Instance, "pick", "go", nil, engine.AnswerWords{Reason: "obvious"})
	if err != nil || again.Step != "keep" || again.Status != engine.StatusRunning {
		t.Fatalf("step = %q, %v: the same answer should pass once the host succeeds", again.Step, err)
	}
}
