// Configured hooks at the steps of the shipped procedures through the real
// application.
package proctest_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/networkteam/sdd/pkg/llm"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
)

const highFindingOutput = `{"findings": [{"severity": "high", "category": "prose-lint", "observation": "the opening sentence is passive"}]}`

func newHookedCaptureWorld(t *testing.T, hooks ...sdd.Hook) (*proctest.World, *proctest.Session, *proctest.ScriptedHooks) {
	t.Helper()
	scripted := &proctest.ScriptedHooks{Configured: hooks, Scripts: map[string]proctest.HookScript{}}
	world, session := newCaptureWorld(t, "hooks", proctest.WithHooks(scripted))
	return world, session, scripted
}

// openHookedServe opens a session with the hooks configured and returns its door
// serve.
func openHookedServe(t *testing.T, hooks ...sdd.Hook) *sdd.WorkflowServe {
	t.Helper()
	scripted := &proctest.ScriptedHooks{Configured: hooks}
	world := proctest.NewWorld(t, proctest.WithHooks(scripted))
	_, serve, err := world.App.OpenWorkflow(t.Context(), world.Identity, "proctest", sdd.WorkflowOpenRequest{ClientName: "hooks"})
	if err != nil {
		t.Fatalf("a hook's own problem should not fail opening a session: %v", err)
	}
	return serve
}

func TestHooks_PreflightFindingJoinsTheWriteGateAndRoutesToOverride(t *testing.T) {
	world, session, scripted := newHookedCaptureWorld(t,
		sdd.Hook{HookConfig: model.HookConfig{Event: "capture.preflight", Command: "lint", Findings: true}},
		sdd.Hook{HookConfig: model.HookConfig{Event: "entry.written", Command: "notify"}},
	)
	scripted.Scripts["lint"] = proctest.HookScript{Output: highFindingOutput}

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "reviseOrOverride")
	if !strings.Contains(serve.Instructions, "prose-lint: the opening sentence is passive") {
		t.Errorf("the hook's finding should join pre-flight's findings, served %q", serve.Instructions)
	}
	if runs := scripted.RunsAt("entry.written"); len(runs) != 0 {
		t.Fatalf("a blocked write should publish nothing, entry.written ran %d times", len(runs))
	}

	serve = session.Answer(t, instance, "reviseOrOverride", "override", nil, "the lint is wrong here")
	proctest.RequireStep(t, serve, "verifySummary")
	written := scripted.RunsAt("entry.written")
	if len(written) != 1 {
		t.Fatalf("entry.written should fire once after the publish, fired %d times", len(written))
	}
	serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
	if entryID := serve.Produced["entryId"]; written[0].Payload["entry"] != entryID {
		t.Errorf("entry.written should name the published entry, got %v", written[0].Payload["entry"])
	}
	proctest.LoadEntry(t, world.GraphDir, serve.Produced["entryId"].(string))
}

func TestHooks_AssembleHighFindingHoldsTheDraft(t *testing.T) {
	_, session, scripted := newHookedCaptureWorld(t, sdd.Hook{HookConfig: model.HookConfig{Event: "capture.assemble", Command: "lint", Findings: true}})
	scripted.Scripts["lint"] = proctest.HookScript{Output: highFindingOutput}

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "assemble")
	if !hasDiagnostic(serve, "the opening sentence is passive") {
		t.Fatalf("the held draft should name the hook's finding, diagnostics %v", serve.Diagnostics)
	}

	scripted.Scripts["lint"] = proctest.HookScript{}
	serve = session.Report(t, instance, map[string]any{"body": titledBody("A tactical gap: the fixture observes something, revised.")})
	proctest.RequireStep(t, serve, "playback")
}

func TestHooks_GuideHighFindingHoldsTheDraft(t *testing.T) {
	_, session, scripted := newHookedCaptureWorld(t, sdd.Hook{HookConfig: model.HookConfig{Event: "capture.guide", Command: "lint", Findings: true}})
	scripted.Scripts["lint"] = proctest.HookScript{Output: highFindingOutput}

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "guide")
	if !hasDiagnostic(serve, "the opening sentence is passive") {
		t.Fatalf("the held draft should name the hook's finding, diagnostics %v", serve.Diagnostics)
	}
}

func TestHooks_PayloadCarriesTheStepTheDraftAndItsFindings(t *testing.T) {
	_, session, scripted := newHookedCaptureWorld(t, sdd.Hook{HookConfig: model.HookConfig{Event: "capture.preflight", Command: "status"}})

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	session.Answer(t, instance, "playback", "confirm", nil, "capture it")

	runs := scripted.RunsAt("capture.preflight")
	if len(runs) != 1 {
		t.Fatalf("the hook should run once at capture.preflight, ran %d times", len(runs))
	}
	payload := runs[0].Payload
	for field, want := range map[string]any{
		"procedure": "capture", "instance": instance, "step": "preflight", "phase": "done",
		"transition": "checked", "project": "proctest", "branch": "main", "session": string(session.ID),
	} {
		if payload[field] != want {
			t.Errorf("payload %s = %v, want %v", field, payload[field], want)
		}
	}
	if _, err := time.Parse(time.RFC3339, payload["time"].(string)); err != nil {
		t.Errorf("payload time should be RFC 3339: %v", err)
	}
	if findings, ok := payload["findings"].([]any); !ok || len(findings) != 0 {
		t.Errorf("a step with a findings channel should carry its findings so far, got %v", payload["findings"])
	}
	draft, _ := payload["draft"].(map[string]any)
	if draft["type"] != "signal" || draft["kind"] != "gap" || draft["layer"] != "tactical" ||
		!strings.Contains(draft["body"].(string), "the fixture observes something") || len(draft["body_hash"].(string)) != 64 {
		t.Errorf("a capture event should carry the draft, got %v", draft)
	}
}

func TestHooks_PayloadDraftCarriesItsLifecycle(t *testing.T) {
	_, session, scripted := newHookedCaptureWorld(t, sdd.Hook{HookConfig: model.HookConfig{Event: "capture.preflight", Command: "status"}})
	session.LogRead(t, "show", []string{captureRef2ID}, nil)
	serve := session.Start(t, "capture", nil)
	draft := lifecycleDraft()
	draft["closes"] = []any{captureRefID}
	draft["supersedes"] = []any{captureRef2ID}
	session.Report(t, serve.Instance, draft)
	session.Answer(t, serve.Instance, "playback", "confirm", nil, "capture it")

	runs := scripted.RunsAt("capture.preflight")
	if len(runs) != 1 {
		t.Fatalf("the hook should run once at capture.preflight, ran %d times", len(runs))
	}
	payload, _ := runs[0].Payload["draft"].(map[string]any)
	if !slices.Equal(payloadStrings(payload["supersedes"]), []string{captureRef2ID}) || !slices.Equal(payloadStrings(payload["closes"]), []string{captureRefID}) {
		t.Errorf("the draft should carry what it supersedes and closes, got %v", payload)
	}
}

func payloadStrings(value any) []string {
	var out []string
	switch items := value.(type) {
	case []string:
		out = items
	case []any:
		for _, item := range items {
			text, _ := item.(string)
			out = append(out, text)
		}
	}
	return out
}

func TestHooks_WildcardMatchesEveryProcedureAndStep(t *testing.T) {
	_, session, scripted := newHookedCaptureWorld(t, sdd.Hook{HookConfig: model.HookConfig{Event: "*.*.start", Command: "status"}})
	session.Start(t, "capture", nil)
	for _, event := range []string{"user-dialogue.junction.start", "capture.assemble.start"} {
		if len(scripted.RunsAt(event)) != 1 {
			t.Errorf("*.*.start should match %s", event)
		}
	}
}

func TestHooks_RunInParallelAndFailTheCallOnceAllFinished(t *testing.T) {
	_, session, scripted := newHookedCaptureWorld(t,
		sdd.Hook{HookConfig: model.HookConfig{Event: "capture.assemble.start", Command: "broken"}},
		sdd.Hook{HookConfig: model.HookConfig{Event: "capture.assemble.start", Command: "slow"}},
	)
	scripted.Scripts["broken"] = proctest.HookScript{Err: errors.New("exit status 2")}
	scripted.Scripts["slow"] = proctest.HookScript{Delay: 300 * time.Millisecond}

	_, err := session.StartErr(t, "capture", nil)
	returned := time.Now()
	if err == nil || !strings.Contains(err.Error(), "hook broken (") || !strings.Contains(err.Error(), "exit status 2") {
		t.Fatalf("a failing hook should fail the call naming it, got %v", err)
	}
	slow := scripted.RunsAt("capture.assemble.start")
	if len(slow) != 2 || slow[1].Hook.Command != "slow" || slow[1].Finished.After(returned) {
		t.Fatalf("the sibling hook should run to completion before the call fails, runs %+v", slow)
	}

	scripted.Scripts["broken"] = proctest.HookScript{Delay: 300 * time.Millisecond}
	started := time.Now()
	session.Start(t, "capture", nil)
	if elapsed := time.Since(started); elapsed > 550*time.Millisecond {
		t.Errorf("two 300ms hooks on one event should run at once, took %s", elapsed)
	}
}

func TestHooks_TimeoutFailsTheCall(t *testing.T) {
	_, session, scripted := newHookedCaptureWorld(t, sdd.Hook{HookConfig: model.HookConfig{Event: "capture.assemble.start", Command: "hang", Timeout: 1}})
	scripted.Scripts["hang"] = proctest.HookScript{Block: true}
	_, err := session.StartErr(t, "capture", nil)
	if err == nil || !strings.Contains(err.Error(), "hook hang (") || !strings.Contains(err.Error(), "timed out after 1s") {
		t.Fatalf("a hook outliving its timeout should fail the call, got %v", err)
	}
}

func TestHooks_OutputMustBeEmptyOrDeclaredFindings(t *testing.T) {
	for _, tc := range []struct {
		name, output, want string
		findings           bool
	}{
		{name: "text", output: "all good", want: `output is neither empty nor {"findings": [...]}`},
		{name: "undeclared findings", output: highFindingOutput, want: "the hook does not declare findings"},
		{name: "unknown severity", output: `{"findings": [{"severity": "blocker", "category": "x", "observation": "y"}]}`, findings: true, want: `severity "blocker" is not high, medium or low`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, session, scripted := newHookedCaptureWorld(t, sdd.Hook{HookConfig: model.HookConfig{Event: "capture.assemble", Command: "lint", Findings: tc.findings}})
			scripted.Scripts["lint"] = proctest.HookScript{Output: tc.output}
			serve := session.Start(t, "capture", nil)
			_, err := session.ReportErr(t, serve.Instance, captureDraft())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the hook's answer should be refused, got %v", err)
			}
		})
	}
}

// Reopening playback on a stale confirmation bounces the gate back: the
// gate is not done, so its done hooks do not run, and playback's start
// hooks do.
func TestHooks_ReopenedPlaybackRaisesNoDoneEvent(t *testing.T) {
	world, session, scripted := newHookedCaptureWorld(t,
		sdd.Hook{HookConfig: model.HookConfig{Event: "capture.write", Command: "status"}},
		sdd.Hook{HookConfig: model.HookConfig{Event: "capture.playback.start", Command: "status"}},
	)
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "test-block", Observation: "blocked until override"}}
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "reviseOrOverride")
	arrivals := len(scripted.RunsAt("capture.playback.start"))

	session.Report(t, instance, map[string]any{"body": "Edited after confirmation is a stale draft."})
	serve = session.Answer(t, instance, "reviseOrOverride", "override", nil, "just write it")
	proctest.RequireStep(t, serve, "playback")
	if runs := scripted.RunsAt("capture.write"); len(runs) != 0 {
		t.Errorf("the write gate bounced back to playback is not done, yet its done hook ran %d times", len(runs))
	}
	if got := len(scripted.RunsAt("capture.playback.start")); got != arrivals+1 {
		t.Errorf("the reopened playback should raise its start event once, raised %d times", got-arrivals)
	}
}

// A hook naming an event no procedure raises never runs, which a notice
// says, listing the valid events.
func TestHooks_UnknownEventIsANotice(t *testing.T) {
	for _, event := range []string{"capture.asemble", "capture.verify.round"} {
		serve := openHookedServe(t, sdd.Hook{HookConfig: model.HookConfig{Event: event, Command: "lint"}})
		notices := strings.Join(serve.Notices, "\n")
		if !strings.Contains(notices, `unknown event "`+event+`"`) || !strings.Contains(notices, "capture.assemble") || !strings.Contains(serve.Instructions, notices) {
			t.Errorf("an unknown event should be a served notice listing the valid ones, got %q", serve.Notices)
		}
	}
	for _, event := range []string{"capture.assemble", "capture.guide", "capture.preflight"} {
		serve := openHookedServe(t, sdd.Hook{HookConfig: model.HookConfig{Event: event, Command: "lint", Findings: true}})
		if len(serve.Notices) > 0 {
			t.Errorf("%s has a findings channel, got notices %q", event, serve.Notices)
		}
	}
}

// A hook's own problem fails only the calls raising an event it matches.
func TestHooks_ABrokenHookFailsOnlyTheCallsReachingIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		hook sdd.Hook
		want string
	}{
		{"findings off a channel", sdd.Hook{HookConfig: model.HookConfig{Event: "capture.playback", Command: "lint", Findings: true}}, "capture.playback has no findings channel"},
		{"command file missing", sdd.Hook{HookConfig: model.HookConfig{Event: "capture.playback", Command: "lint"}, Err: errors.New(`command "lint" is not a file in .sdd/hooks`)}, "is not a file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, session, _ := newHookedCaptureWorld(t, tc.hook)
			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			serve = session.Report(t, instance, captureDraft())
			proctest.RequireStep(t, serve, "playback")
			_, err := session.AnswerErr(t, instance, "playback", "confirm", nil, "capture it")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the call leaving playback should fail on the hook, got %v", err)
			}
		})
	}
}

func TestHooks_DoneAliasMatchesTheBareStepEvent(t *testing.T) {
	_, session, scripted := newHookedCaptureWorld(t, sdd.Hook{HookConfig: model.HookConfig{Event: "capture.assemble.done", Command: "lint", Findings: true}})
	scripted.Scripts["lint"] = proctest.HookScript{Output: highFindingOutput}

	serve := session.Start(t, "capture", nil)
	serve = session.Report(t, serve.Instance, captureDraft())
	proctest.RequireStep(t, serve, "assemble")
	if !hasDiagnostic(serve, "the opening sentence is passive") {
		t.Fatalf("a hook on capture.assemble.done should join capture.assemble's findings, diagnostics %v", serve.Diagnostics)
	}
}

// A failing start hook on pre-flight keeps the pre-flight LLM call from
// running on every retry.
func TestHooks_FailingStartHookKeepsThePreflightCallFromRunning(t *testing.T) {
	world, session, scripted := newHookedCaptureWorld(t, sdd.Hook{HookConfig: model.HookConfig{Event: "capture.preflight.start", Command: "gate"}})
	scripted.Scripts["gate"] = proctest.HookScript{Err: errors.New("exit status 1")}

	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	if _, err := session.AnswerErr(t, instance, "playback", "confirm", nil, "capture it"); err == nil || !strings.Contains(err.Error(), "step preflight is held until its start hooks pass") {
		t.Fatalf("a failing start hook should fail the call naming the held step, got %v", err)
	}
	if _, err := session.ReportErr(t, instance, captureDraft()); err == nil || !strings.Contains(err.Error(), "held") {
		t.Fatalf("the retry should stay held, got %v", err)
	}
	if calls := world.LLM.Calls(llm.PurposePreflight); calls != 0 {
		t.Fatalf("a held pre-flight should make no LLM call, made %d", calls)
	}
	if runs := len(scripted.RunsAt("capture.preflight.start")); runs != 2 {
		t.Errorf("the start hook should run on every call, ran %d times", runs)
	}

	scripted.Scripts["gate"] = proctest.HookScript{}
	serve = session.Report(t, instance, captureDraft())
	proctest.RequireStep(t, serve, "verifySummary")
	if calls := world.LLM.Calls(llm.PurposePreflight); calls != 1 {
		t.Errorf("once the start hook passes pre-flight should run once, ran %d times", calls)
	}
}
