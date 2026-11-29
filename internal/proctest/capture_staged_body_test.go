package proctest_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/baseprocedures"
	"github.com/networkteam/sdd/internal/engine"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/application/types"
)

// stagedHeading opens the staged bodies with their title heading.
const stagedHeading = "# Fixture drafted in a file\n\n"

const stagedBodyFile = "---\nentryKind: gap\nlayer: tac\nkind: ignored-key\ntitle: anything\n---\n" + stagedHeading + "A tactical gap drafted in a reviewed file.\n"

func sha256Hex(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// stagedBodyDraft is captureDraft with its body taken from a staged handle.
func stagedBodyDraft(handle string) map[string]any {
	draft := captureDraft()
	delete(draft, "body")
	draft["bodyHandle"] = handle
	return draft
}

func TestCapture_BodyFromStagedFile(t *testing.T) {
	world, session := newCaptureWorld(t, "staged-body")
	staged := session.StageFile(t, "draft.md", []byte(stagedBodyFile))
	if staged.SHA256 != sha256Hex(stagedBodyFile) {
		t.Fatalf("staging should answer the sha256 of the raw bytes, got %q", staged.SHA256)
	}
	serve := session.Start(t, "capture", nil)
	serve = session.Report(t, serve.Instance, stagedBodyDraft(staged.Handle))
	proctest.RequireStep(t, serve, "playback")
	for _, option := range serve.PendingChooser.Options {
		if option.Choice == "adjust" && !slices.Contains(option.Collect, "bodyHandle?") {
			t.Errorf("an adjust should offer to name another staged body, got %v", option.Collect)
		}
	}

	serve = session.Answer(t, serve.Instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "verifySummary")
	serve = session.Answer(t, serve.Instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
	proctest.RequireStatus(t, serve, "completed")
	entryID, _ := serve.Produced["entryId"].(string)
	entry := proctest.LoadEntry(t, world.GraphDir, entryID)
	if !strings.Contains(entry.Content, "A tactical gap drafted in a reviewed file.") {
		t.Errorf("the entry body should be the staged text after its header, got %q", entry.Content)
	}
	if strings.Contains(entry.Content, "ignored-key") {
		t.Errorf("the header should stay out of the entry body, got %q", entry.Content)
	}
}

// The inline-body paragraph is for auto sessions only; a guided capture serves
// the staged-body guidance right after the body rules.
func TestCapture_GuidedSessionServesTheStagedBodyGuidance(t *testing.T) {
	_, session := newCaptureWorld(t, "staged-body-guided")
	serve := session.Start(t, "capture", nil)
	if !strings.Contains(serve.Instructions, "visible in the body's narrative. Body drafted in a file the user reviews?") {
		t.Errorf("a guided capture should serve the staged-body guidance after the body rules:\n%s", serve.Instructions)
	}
	if strings.Contains(serve.Instructions, "No user reviews the draft here") {
		t.Error("a guided capture should not serve the auto-mode inline-body paragraph")
	}
}

func TestCapture_NoServedSchemaNamesTheBodyHash(t *testing.T) {
	entries, err := baseprocedures.Entries()
	if err != nil {
		t.Fatal(err)
	}
	var spec *engine.Spec
	for _, entry := range entries {
		if entry.Canonical == "capture" {
			spec, err = engine.ParseSpec(entry)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if spec == nil {
		t.Fatal("the shipped capture procedure should load")
	}
	if _, declared := spec.State["bodyHash"]; !declared {
		t.Fatal("capture should still hold the body hash in its state")
	}
	for _, step := range spec.Steps {
		schemas := map[string]map[string]any{"report": spec.ReportSchemaForStep(step, nil)}
		if len(step.Options) > 0 {
			schemas["answer"] = spec.AnswerSchemaForStep(step, model.DialogueGuided, nil)
		}
		for kind, schema := range schemas {
			encoded, err := json.Marshal(schema)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), `"bodyHash"`) {
				t.Errorf("the %s schema of step %s should not name the body hash", kind, step.ID)
			}
		}
		for _, option := range step.Options {
			if slices.ContainsFunc(option.Collect, func(field engine.CollectField) bool { return field.Name == "bodyHash" }) {
				t.Errorf("option %s of step %s should not collect the body hash", option.Choice, step.ID)
			}
		}
		if slices.Contains(step.ServeDelta, "bodyHash") {
			t.Errorf("step %s should not play the body hash back", step.ID)
		}
	}
}

func TestCapture_StagedBodyServesNoHash(t *testing.T) {
	world, session := newCaptureWorld(t, "staged-body-no-hash")
	staged := session.StageFile(t, "draft.md", []byte(stagedBodyFile))
	serve := session.Start(t, "capture", nil)
	serve = session.Report(t, serve.Instance, stagedBodyDraft(staged.Handle))
	proctest.RequireStep(t, serve, "playback")
	encoded, err := json.Marshal(serve)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "bodyHash") || strings.Contains(string(encoded), staged.SHA256) {
		t.Errorf("playback should show neither the body hash field nor its value:\n%s", encoded)
	}

	_, resumed := world.Resume(t, session.ID, "staged-body-no-hash-resumed")
	for _, open := range resumed.Open {
		if _, shown := open.Collected["bodyHash"]; shown {
			t.Errorf("a resume should not hand the body hash back as collected state")
		}
	}
}

func TestCapture_StagedBodyRefusals(t *testing.T) {
	tests := []struct {
		name   string
		file   string
		report func(handle string) map[string]any
		want   string
	}{
		{
			name: "a body beside the handle",
			file: stagedBodyFile,
			report: func(handle string) map[string]any {
				draft := stagedBodyDraft(handle)
				draft["body"] = "inline"
				return draft
			},
			want: "not both",
		},
		{
			name: "a body patch beside the handle",
			file: stagedBodyFile,
			report: func(handle string) map[string]any {
				draft := stagedBodyDraft(handle)
				draft["bodyPatch"] = []any{map[string]any{"old": "gap", "new": "x"}}
				return draft
			},
			want: "not both",
		},
		{
			name:   "a handle naming no staged file",
			file:   stagedBodyFile,
			report: func(string) map[string]any { return stagedBodyDraft("missing.md") },
			want:   `"missing.md"`,
		},
		{
			name: "a reported hash",
			file: stagedBodyFile,
			report: func(handle string) map[string]any {
				draft := stagedBodyDraft(handle)
				draft["bodyHash"] = "abc"
				return draft
			},
			want: "cannot be reported",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, session := newCaptureWorld(t, "staged-body-refusal")
			handle := session.Stage(t, "draft.md", []byte(tt.file))
			serve := session.Start(t, "capture", nil)
			_, err := session.ReportErr(t, serve.Instance, tt.report(handle))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("the report should be refused naming what is wrong, got %v", err)
			}
		})
	}
}

func TestCapture_BoundStagedBodyRefusesInlineEdits(t *testing.T) {
	_, session := newCaptureWorld(t, "staged-body-bound")
	handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
	serve := session.Start(t, "capture", nil)
	serve = session.Report(t, serve.Instance, stagedBodyDraft(handle))
	proctest.RequireStep(t, serve, "playback")

	_, err := session.AnswerErr(t, serve.Instance, "playback", "adjust", map[string]any{
		"bodyPatch": []any{map[string]any{"old": "gap", "new": "repetition"}},
	}, "fix the wording")
	if err == nil || !strings.Contains(err.Error(), "patch the staged file") {
		t.Fatalf("a body patch on a staged body should be refused, got %v", err)
	}

	serve = session.Answer(t, serve.Instance, "playback", "adjust", map[string]any{"bodyHandle": nil, "body": stagedHeading + "Drafted inline instead."}, "draft it here")
	proctest.RequireStep(t, serve, "playback")
	if !strings.Contains(serve.Instructions, "Drafted inline instead.") {
		t.Errorf("clearing the handle should let the body be drafted inline:\n%s", serve.Instructions)
	}
	serve = session.Answer(t, serve.Instance, "playback", "adjust", map[string]any{
		"bodyPatch": []any{map[string]any{"old": "inline instead", "new": "inline after all"}},
	}, "fix the wording")
	if !strings.Contains(serve.Instructions, "Drafted inline after all.") {
		t.Errorf("a body drafted inline should take body patches again:\n%s", serve.Instructions)
	}
}

func TestCapture_RestagedBodyReopensConfirmedPlayback(t *testing.T) {
	tests := []struct {
		name     string
		restage  func(t *testing.T, session *proctest.Session, handle string)
		wantBody string
		// headerOnly leaves the drafted fields as they were: the confirm
		// reopens on the staged file's hash alone.
		headerOnly bool
	}{
		{
			name: "staged again whole",
			restage: func(t *testing.T, session *proctest.Session, handle string) {
				session.Stage(t, handle, []byte(strings.Replace(stagedBodyFile, "reviewed file", "revised file", 1)))
			},
			wantBody: "A tactical gap drafted in a revised file.",
		},
		{
			name: "patched in staging",
			restage: func(t *testing.T, session *proctest.Session, handle string) {
				if _, err := session.StageItem(t, sdd.StageItem{Name: handle, Patches: []types.PatchPair{{Old: "reviewed file", New: "patched file"}}}); err != nil {
					t.Fatal(err)
				}
			},
			wantBody: "A tactical gap drafted in a patched file.",
		},
		{
			name: "only the header changed",
			restage: func(t *testing.T, session *proctest.Session, handle string) {
				session.Stage(t, handle, []byte(strings.Replace(stagedBodyFile, "title: anything", "title: something else", 1)))
			},
			wantBody:   "A tactical gap drafted in a reviewed file.",
			headerOnly: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			world, session := newCaptureWorld(t, "staged-body-restage")
			world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "test-block", Observation: "Review this finding."}}
			handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
			serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
			proctest.RequireStep(t, serve, "reviseOrOverride")

			tt.restage(t, session, handle)
			world.LLM.PreflightFindings = nil
			serve = session.Answer(t, instance, "reviseOrOverride", "override", nil, "the finding does not apply")
			proctest.RequireStep(t, serve, "playback")
			if unchanged := strings.Contains(serve.Instructions, "Draft unchanged"); unchanged != tt.headerOnly {
				t.Errorf("the reopened playback should show what the staging changed to the draft, and only that:\n%s", serve.Instructions)
			}

			serve = session.Answer(t, instance, "playback", "confirm", nil, "capture the revision")
			proctest.RequireStep(t, serve, "verifySummary")
			serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
			entryID, _ := serve.Produced["entryId"].(string)
			if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, tt.wantBody) {
				t.Errorf("the entry should carry the body confirmed last, got %q", entry.Content)
			}
		})
	}
}

func TestCapture_HeaderDisagreeingAtTheConfirmIsRefused(t *testing.T) {
	// Hash lines in the block are YAML comments: a new body opens with its
	// title heading, so the block is a header wherever they stand.
	tests := []struct {
		name    string
		file    string
		wantKey string
	}{
		{name: "a plain header", file: "---\nconfidence: high\n---\n" + stagedHeading + "A tactical gap with a header.\n", wantKey: `"confidence"`},
		{name: "a comment line before the keys", file: "---\n# header\nentryKind: gap\nconfidence: high\n---\n" + stagedHeading + "A tactical gap.\n", wantKey: `"confidence"`},
		{name: "a comment line before a blank line", file: "---\n# c\n\nconfidence: high\n---\n" + stagedHeading + "A tactical gap.\n", wantKey: `"confidence"`},
		{name: "a comment line before an indented item", file: "---\nconfidence: high\nrefs:\n# c\n  - a\n---\n" + stagedHeading + "A tactical gap.\n", wantKey: `"confidence"`},
		{name: "a comment line before an item at the margin", file: "---\nconfidence: high\nrefs:\n# c\n- a\n---\n" + stagedHeading + "A tactical gap.\n", wantKey: `"confidence"`},
		{name: "a comment line before a quoted key", file: "---\n# c\n\"confidence\": high\n---\n" + stagedHeading + "A tactical gap.\n", wantKey: `"confidence"`},
		{name: "a heading before a line shaped like a key", file: "---\n# Context\nconfidence: high\n---\n" + stagedHeading + "Rest\n", wantKey: `"confidence"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, session := newCaptureWorld(t, "staged-body-header-confirm")
			handle := session.Stage(t, "draft.md", []byte(tt.file))
			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")

			_, err := session.AnswerErr(t, instance, "playback", "confirm", nil, "capture it")
			if err == nil || !strings.Contains(err.Error(), tt.wantKey) {
				t.Fatalf("a confirm over a header that disagrees or cannot be checked should be refused naming why, got %v", err)
			}
			position, err := session.WF.ServeAll(t.Context(), session.World.Identity)
			if err != nil {
				t.Fatal(err)
			}
			for _, open := range position.Open {
				if open.Instance == instance && open.Step != "playback" {
					t.Errorf("a refused confirm should leave the capture at playback, got %q", open.Step)
				}
			}
		})
	}
}

// answerPlayback answers playback, once more when the answer met a re-staged
// body not yet served and was turned into a fresh playback instead.
func answerPlayback(t *testing.T, session *proctest.Session, instance, choice string, fields map[string]any) *sdd.WorkflowServe {
	t.Helper()
	// Each choice carries its own words: verification refuses an answer
	// repeating the words of an earlier one.
	words := "as discussed: " + choice
	serve := session.Answer(t, instance, "playback", choice, fields, words)
	if hasDiagnostic(serve, "not answered") {
		serve = session.Answer(t, instance, "playback", choice, fields, words)
	}
	return serve
}

func TestCapture_HeaderFieldEditInEitherOrder(t *testing.T) {
	const restaged = "---\nentryKind: gap\nlayer: strategic\n---\n" + stagedHeading + "A strategic gap after the edit.\n"
	edits := map[string]func(t *testing.T, session *proctest.Session, instance, handle string){
		"re-stage first": func(t *testing.T, session *proctest.Session, instance, handle string) {
			session.Stage(t, handle, []byte(restaged))
			proctest.RequireStep(t, answerPlayback(t, session, instance, "adjust", map[string]any{"layer": "strategic"}), "playback")
		},
		"report first": func(t *testing.T, session *proctest.Session, instance, handle string) {
			proctest.RequireStep(t, answerPlayback(t, session, instance, "adjust", map[string]any{"layer": "strategic"}), "playback")
			session.Stage(t, handle, []byte(restaged))
		},
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			world, session := newCaptureWorld(t, "staged-body-header-edit")
			handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")

			edit(t, session, instance, handle)

			serve = answerPlayback(t, session, instance, "confirm", nil)
			proctest.RequireStep(t, serve, "verifySummary")
			serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
			entryID, _ := serve.Produced["entryId"].(string)
			if !strings.Contains(entryID, "-stg-") {
				t.Errorf("the entry should carry the edited layer, got %q", entryID)
			}
			if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, "A strategic gap after the edit.") {
				t.Errorf("the entry should carry the re-staged body, got %q", entry.Content)
			}
		})
	}
}

func TestCapture_AdjustNamesAnotherStagedBody(t *testing.T) {
	world, session := newCaptureWorld(t, "staged-body-switch")
	handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
	other := session.StageFile(t, "second.md", []byte(stagedHeading+"A second draft of the gap.\n"))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")

	serve = session.Answer(t, instance, "playback", "adjust", map[string]any{"bodyHandle": other.Handle}, "use the second draft")
	proctest.RequireStep(t, serve, "playback")
	if !strings.Contains(serve.Instructions, "A second draft of the gap.") {
		t.Errorf("playback should show the body of the newly named file:\n%s", serve.Instructions)
	}
	proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "capture it"), "verifySummary")
	serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
	entryID, _ := serve.Produced["entryId"].(string)
	if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, "A second draft of the gap.") {
		t.Errorf("the entry should carry the body of the file named last, got %q", entry.Content)
	}
}

const unseenStagedBody = stagedHeading + "A tactical gap in text not yet played back.\n"

func TestCapture_RestageAtPlaybackServesTheChangeBeforeAConfirm(t *testing.T) {
	world, session := newCaptureWorld(t, "staged-body-unseen")
	handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
	if staged := session.StageFile(t, handle, []byte(unseenStagedBody)); !slices.Equal(staged.Bound, []string{instance}) {
		t.Fatalf("the staging should name the capture it changed, got %v", staged.Bound)
	}

	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "playback")
	if !strings.Contains(serve.Instructions, "not yet played back") || !strings.Contains(serve.Instructions, "not answered") {
		t.Fatalf("a confirm over an unseen body should serve the body instead:\n%s", serve.Instructions)
	}
	proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "capture what I saw"), "verifySummary")
	serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
	entryID, _ := serve.Produced["entryId"].(string)
	if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, "not yet played back") {
		t.Errorf("the entry should carry the body played back last, got %q", entry.Content)
	}
}

func TestCapture_RefusedAnswerLeavesTheStagedBodyAlone(t *testing.T) {
	tests := []struct {
		name, chooser, choice string
	}{
		{name: "an option collecting nothing", chooser: "playback", choice: "confirm"},
		{name: "a chooser not pending", chooser: "reviseOrOverride", choice: "revise"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, session := newCaptureWorld(t, "staged-body-refused-answer")
			handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
			other := session.Stage(t, "other.md", []byte(unseenStagedBody))
			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")

			if _, err := session.AnswerErr(t, instance, tt.chooser, tt.choice, map[string]any{"bodyHandle": other}, "use the other file"); err == nil {
				t.Fatal("the answer should be refused")
			}
			resumed, err := session.WF.ServeAll(t.Context(), session.World.Identity)
			if err != nil {
				t.Fatal(err)
			}
			for _, open := range resumed.Open {
				if open.Instance == instance && strings.Contains(open.Instructions, "not yet played back") {
					t.Errorf("a refused answer should leave the body as it was:\n%s", open.Instructions)
				}
			}
		})
	}
}

func TestCapture_RestageDuringAnUnfinishedOperationIsRefused(t *testing.T) {
	_, session := newCaptureWorld(t, "staged-body-pending", proctest.WithFinalizers(&captureCompletionFailure{}))
	handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
	failed, err := session.AnswerErr(t, instance, "playback", "confirm", nil, "capture it")
	if err != nil || failed.PendingOperation == nil {
		t.Fatalf("the failing finalizer should leave the write unfinished, got %v", err)
	}

	if _, err := session.StageErr(t, handle, []byte(unseenStagedBody)); err == nil || !strings.Contains(err.Error(), "unfinished") {
		t.Fatalf("a re-stage while the write is unfinished should be refused, got %v", err)
	}
	page, _, err := session.WF.ReadStagedAttachment(t.Context(), session.World.Identity, handle, 0, 0)
	if err != nil || string(page.Content) != stagedBodyFile {
		t.Errorf("a refused re-stage should leave the staged file as it was, got %q (%v)", page.Content, err)
	}
}

// The MCP server replays the session before every call, so the served draft
// an unserved change is checked against must survive the replay.
func TestCapture_UnservedChangeIsPlayedBackAcrossRefreshes(t *testing.T) {
	t.Run("re-stage before the confirm", func(t *testing.T) {
		_, session := newCaptureWorld(t, "staged-body-refresh-restage")
		handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
		instance := session.Start(t, "capture", nil).Instance
		session.Refresh(t)
		proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
		session.Refresh(t)
		session.Stage(t, handle, []byte(unseenStagedBody))
		session.Refresh(t)

		serve := session.Answer(t, instance, "playback", "confirm", nil, "capture it")
		proctest.RequireStep(t, serve, "playback")
		if !hasDiagnostic(serve, "not answered") || !strings.Contains(serve.Instructions, "not yet played back") {
			t.Fatalf("a confirm after a re-stage should play the change back instead, got %v\n%s", serve.Diagnostics, serve.Instructions)
		}
		session.Refresh(t)
		proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "yes, that one"), "verifySummary")
	})
	t.Run("file edited before the confirm", func(t *testing.T) {
		world, session := newCaptureWorld(t, "staged-body-refresh-reread")
		path := filepath.Join(t.TempDir(), "draft.md")
		if err := os.WriteFile(path, []byte(stagedBodyFile), 0o644); err != nil {
			t.Fatal(err)
		}
		handle := session.StageFrom(t, "draft.md", path)
		instance := session.Start(t, "capture", nil).Instance
		session.Refresh(t)
		proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
		session.Refresh(t)
		if err := os.WriteFile(path, []byte(unseenStagedBody), 0o644); err != nil {
			t.Fatal(err)
		}

		serve := session.Answer(t, instance, "playback", "confirm", nil, "capture it")
		proctest.RequireStep(t, serve, "playback")
		if !hasDiagnostic(serve, "not answered") || !strings.Contains(serve.Instructions, "not yet played back") {
			t.Fatalf("a confirm over an edited file should play the edit back instead, got %v\n%s", serve.Diagnostics, serve.Instructions)
		}
		session.Refresh(t)
		proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "yes, the edited one"), "verifySummary")
		session.Refresh(t)
		serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
		entryID, _ := serve.Produced["entryId"].(string)
		if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, "not yet played back") {
			t.Errorf("the entry should carry the edited file, got %q", entry.Content)
		}
	})
}

// The re-read at a confirm stages through the same write, so another
// capture's unfinished write refuses it too and the staged copy stays.
func TestCapture_ConfirmRereadDuringAnUnfinishedOperationIsRefused(t *testing.T) {
	_, session := newCaptureWorld(t, "staged-body-pending-reread", proctest.WithFinalizers(&captureCompletionFailure{}))
	path := filepath.Join(t.TempDir(), "draft.md")
	if err := os.WriteFile(path, []byte(stagedBodyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	handle := session.StageFrom(t, "draft.md", path)
	bound := session.Start(t, "capture", nil).Instance
	proctest.RequireStep(t, session.Report(t, bound, stagedBodyDraft(handle)), "playback")
	other := session.Start(t, "capture", nil).Instance
	proctest.RequireStep(t, session.Report(t, other, captureDraft()), "playback")
	failed, err := session.AnswerErr(t, other, "playback", "confirm", nil, "capture it")
	if err != nil || failed.PendingOperation == nil {
		t.Fatalf("the failing finalizer should leave the write unfinished, got %v", err)
	}

	if err := os.WriteFile(path, []byte(unseenStagedBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := session.AnswerErr(t, bound, "playback", "confirm", nil, "capture it"); err == nil || !strings.Contains(err.Error(), "unfinished") {
		t.Fatalf("a confirm re-reading its file while another write is unfinished should be refused, got %v", err)
	}
	page, _, err := session.WF.ReadStagedAttachment(t.Context(), session.World.Identity, handle, 0, 0)
	if err != nil || string(page.Content) != stagedBodyFile {
		t.Errorf("a refused re-read should leave the staged file as it was, got %q (%v)", page.Content, err)
	}
}

// A playback confirm answered while the capture sits at another step is the
// engine's to refuse; the file it was staged from is not read into it first.
func TestCapture_ConfirmAtAnotherStepLeavesTheStagedFileAlone(t *testing.T) {
	world, session := newCaptureWorld(t, "staged-body-wrong-step")
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "test-block", Observation: "Review this finding."}}
	path := filepath.Join(t.TempDir(), "draft.md")
	if err := os.WriteFile(path, []byte(stagedBodyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	handle := session.StageFrom(t, "draft.md", path)
	instance := session.Start(t, "capture", nil).Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
	proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "capture it"), "reviseOrOverride")

	if err := os.WriteFile(path, []byte(unseenStagedBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := session.AnswerErr(t, instance, "playback", "confirm", nil, "capture it"); err == nil {
		t.Fatal("a confirm at another step should be refused")
	}
	page, _, err := session.WF.ReadStagedAttachment(t.Context(), session.World.Identity, handle, 0, 0)
	if err != nil || string(page.Content) != stagedBodyFile {
		t.Errorf("a refused confirm should leave the staged file as it was, got %q (%v)", page.Content, err)
	}
}

func TestCapture_RestageInACallOfSeveralFilesStagesNone(t *testing.T) {
	_, session := newCaptureWorld(t, "staged-body-pending-batch", proctest.WithFinalizers(&captureCompletionFailure{}))
	handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
	failed, err := session.AnswerErr(t, instance, "playback", "confirm", nil, "capture it")
	if err != nil || failed.PendingOperation == nil {
		t.Fatalf("the failing finalizer should leave the write unfinished, got %v", err)
	}

	_, err = session.WF.StageAttachments(t.Context(), session.World.Identity, []sdd.StageItem{
		{Name: "notes.md", Content: []byte("staged beside the body\n")},
		{Name: handle, Content: []byte(unseenStagedBody)},
	})
	if err == nil || !strings.Contains(err.Error(), `files item 2 "draft.md"`) || !strings.Contains(err.Error(), "unfinished") {
		t.Fatalf("re-staging the body file in a call of several should refuse the call naming that file, got %v", err)
	}
	if staged := session.WF.StagedHandles(); slices.Contains(staged, "notes.md") {
		t.Errorf("a refused call should stage none of its files, got %v", staged)
	}
}

func TestCapture_RestageAfterPublicationBindsNothing(t *testing.T) {
	_, session := newCaptureWorld(t, "staged-body-published")
	handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
	proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "capture it"), "verifySummary")

	if staged := session.StageFile(t, handle, []byte(unseenStagedBody)); len(staged.Bound) > 0 {
		t.Errorf("a capture that wrote its entry should not take a later staging, got %v", staged.Bound)
	}
}

func TestCapture_RestagedBodySurvivesAResume(t *testing.T) {
	world, session := newCaptureWorld(t, "staged-body-replay")
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "test-block", Observation: "Review this finding."}}
	handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
	proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "capture it"), "reviseOrOverride")
	session.Stage(t, handle, []byte(unseenStagedBody))
	world.LLM.PreflightFindings = nil

	resumed, _ := world.Resume(t, session.ID, "staged-body-replay-resumed")
	serve = resumed.Answer(t, instance, "reviseOrOverride", "override", nil, "the finding does not apply")
	proctest.RequireStep(t, serve, "playback")
	proctest.RequireStep(t, resumed.Answer(t, instance, "playback", "confirm", nil, "capture the revision"), "verifySummary")
	serve = resumed.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
	entryID, _ := serve.Produced["entryId"].(string)
	if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, "not yet played back") {
		t.Errorf("the re-staged body should survive a resume, got %q", entry.Content)
	}
}

// A body staged from a file the user edits in place, often while answering:
// the confirm reads the file again, so it never confirms an older copy.
func TestCapture_ConfirmReadsAStagedFileAgain(t *testing.T) {
	world, session := newCaptureWorld(t, "staged-body-reread")
	path := filepath.Join(t.TempDir(), "draft.md")
	if err := os.WriteFile(path, []byte(stagedBodyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	handle := session.StageFrom(t, "draft.md", path)
	serve := session.Start(t, "capture", nil)
	instance := serve.Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
	session, _ = world.Resume(t, session.ID, "staged-body-reread-resumed")

	edited := strings.Replace(stagedBodyFile, "drafted in a reviewed file", "edited in the reviewed file", 1)
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "playback")
	if !hasDiagnostic(serve, "not answered") || !strings.Contains(serve.Instructions, "edited in the reviewed file") {
		t.Fatalf("a confirm over an edited file should play the edit back instead, got %v\n%s", serve.Diagnostics, serve.Instructions)
	}

	serve = session.Answer(t, instance, "playback", "confirm", nil, "yes, the edited one")
	proctest.RequireStep(t, serve, "verifySummary")
	serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
	entryID, _ := serve.Produced["entryId"].(string)
	if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, "edited in the reviewed file") {
		t.Errorf("the entry should carry the edited file, got %q", entry.Content)
	}
}

// A playback whose mark another writer's append displaced fails loud, so the
// client never takes a playback the log does not hold. A session's append
// catches up with another attach's writes and conflicts only where they
// changed the same instance (verification's catch-up), so the other writer
// here re-stages the capture's body.
func TestCapture_PlaybackOnAStaleSessionFails(t *testing.T) {
	_, session := newCaptureWorld(t, "staged-body-stale-playback")
	handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
	instance := session.Start(t, "capture", nil).Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
	session.Stage(t, handle, []byte(unseenStagedBody))
	other := &proctest.Session{World: session.World, WF: session.WF, ID: session.ID}
	other.Refresh(t)
	other.Stage(t, handle, []byte(stagedHeading+"A tactical gap re-staged by another client.\n"))

	position, err := session.WF.ServeAll(t.Context(), session.World.Identity)
	if err != nil {
		t.Fatal(err)
	}
	var playbacks []*sdd.WorkflowServe
	for i := range position.Open {
		playbacks = append(playbacks, &position.Open[i])
	}
	if err := session.WF.RecordPlayback(t.Context(), session.World.Identity, playbacks...); err == nil {
		t.Fatal("a playback whose mark cannot be appended should fail")
	}
	if _, err := session.WF.ServeAll(t.Context(), session.World.Identity); err == nil {
		t.Error("a serve after the failed mark should fail too")
	}
}

// A confirm meeting a re-staged body sends it back to assemble, whose checks
// judge it before any confirm binds to it: a body the checks refuse stays
// there.
func TestCapture_RestageAtPlaybackIsCheckedBeforeAConfirm(t *testing.T) {
	_, session := newCaptureWorld(t, "staged-body-redraft")
	handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
	instance := session.Start(t, "capture", nil).Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
	session.Stage(t, handle, []byte("---\nentryKind: gap\nlayer: tac\n---\n"))

	serve := session.Answer(t, instance, "playback", "confirm", nil, "capture it")
	proctest.RequireStep(t, serve, "assemble")
	if !hasDiagnostic(serve, "not answered") {
		t.Errorf("the confirm should not be taken, got diagnostics %v", serve.Diagnostics)
	}
}

// An adjust reporting a re-staged body is the change itself: it stands, and
// the draft is played back afresh.
func TestCapture_AnAdjustReportingARestagedBodyStands(t *testing.T) {
	world, session := newCaptureWorld(t, "staged-body-restaged-adjust")
	handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
	instance := session.Start(t, "capture", nil).Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")
	session.Stage(t, handle, []byte(unseenStagedBody))

	serve := session.Answer(t, instance, "playback", "adjust", map[string]any{"bodyHandle": handle}, "take the edited file")
	proctest.RequireStep(t, serve, "playback")
	if hasDiagnostic(serve, "not answered") || !strings.Contains(serve.Instructions, "not yet played back") {
		t.Fatalf("the adjust should stand and play the re-staged body back, got diagnostics %v:\n%s", serve.Diagnostics, serve.Instructions)
	}
	proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "capture it"), "verifySummary")
	serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
	entryID, _ := serve.Produced["entryId"].(string)
	if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, "not yet played back") {
		t.Errorf("the entry should carry the re-staged body, got %q", entry.Content)
	}
}
