package proctest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
)

const confirmedEdit = "A tactical gap: the fixture observes something the person approved in their editor."

// A confirm carries the edits the person saw with the draft: sdd applies and
// checks them, and the confirmation binds to the edited draft, so the entry
// is written without a second playback of identical text.
func TestCapture_ConfirmCarryingEditsWritesWithoutASecondPlayback(t *testing.T) {
	edited := strings.Replace(stagedBodyFile, "A tactical gap drafted in a reviewed file.", confirmedEdit, 1)
	tests := []struct {
		name string
		// confirm edits the draft at its playback and answers confirm with
		// the fields the person saw.
		confirm func(t *testing.T, session *proctest.Session, instance, handle string) *sdd.WorkflowServe
		staged  bool
	}{
		{
			name: "an inline body patch",
			confirm: func(t *testing.T, session *proctest.Session, instance, handle string) *sdd.WorkflowServe {
				return session.Answer(t, instance, "playback", "confirm", map[string]any{
					"bodyPatch": []any{map[string]any{"old": "A tactical gap: the fixture observes something.", "new": confirmedEdit}},
				}, "yes, with that wording")
			},
		},
		{
			name:   "a body file staged again before the confirm",
			staged: true,
			confirm: func(t *testing.T, session *proctest.Session, instance, handle string) *sdd.WorkflowServe {
				session.Stage(t, handle, []byte(edited))
				return session.Answer(t, instance, "playback", "confirm", map[string]any{"bodyHandle": handle}, "yes, as in my editor")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			world, session := newCaptureWorld(t, "capture-confirm-edits")
			draft, handle := captureDraft(), ""
			if tt.staged {
				handle = session.Stage(t, "draft.md", []byte(stagedBodyFile))
				draft = stagedBodyDraft(handle)
			}
			instance := session.Start(t, "capture", nil).Instance
			proctest.RequireStep(t, session.Report(t, instance, draft), "playback")

			serve := tt.confirm(t, session, instance, handle)
			proctest.RequireStep(t, serve, "verifySummary")
			serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
			entryID, _ := serve.Produced["entryId"].(string)
			if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, confirmedEdit) {
				t.Errorf("the entry should carry the edit the confirm carried, got %q", entry.Content)
			}
		})
	}
}

// The file a body was staged from, edited after the playback: a confirm naming
// its handle carries the edit, read again from the file.
func TestCapture_ConfirmNamingTheEditedBodyFileCarriesIt(t *testing.T) {
	world, session := newCaptureWorld(t, "capture-confirm-edited-file")
	path := filepath.Join(t.TempDir(), "draft.md")
	if err := os.WriteFile(path, []byte(stagedBodyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	handle := session.StageFrom(t, "draft.md", path)
	instance := session.Start(t, "capture", nil).Instance
	proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")

	edited := strings.Replace(stagedBodyFile, "A tactical gap drafted in a reviewed file.", confirmedEdit, 1)
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	serve := session.Answer(t, instance, "playback", "confirm", map[string]any{"bodyHandle": handle}, "yes, the edited one")
	proctest.RequireStep(t, serve, "verifySummary")
	serve = session.Answer(t, instance, "verifySummary", "faithful", map[string]any{"fidelityNote": "matches"}, "")
	entryID, _ := serve.Produced["entryId"].(string)
	if entry := proctest.LoadEntry(t, world.GraphDir, entryID); !strings.Contains(entry.Content, confirmedEdit) {
		t.Errorf("the entry should carry the edited file, got %q", entry.Content)
	}
}

// A check after a confirm carrying edits that changes the draft brings it
// back to the playback, as after any confirm.
func TestCapture_CheckChangingAConfirmedEditReopensPlayback(t *testing.T) {
	world, session := newCaptureWorld(t, "capture-confirm-edits-reopen")
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "test-block", Observation: "Review this finding."}}
	instance := session.Start(t, "capture", nil).Instance
	proctest.RequireStep(t, session.Report(t, instance, captureDraft()), "playback")

	serve := session.Answer(t, instance, "playback", "confirm", map[string]any{
		"bodyPatch": []any{map[string]any{"old": "A tactical gap: the fixture observes something.", "new": confirmedEdit}},
	}, "yes, with that wording")
	proctest.RequireStep(t, serve, "preflightRoute")

	world.LLM.PreflightFindings = nil
	serve = session.Answer(t, instance, "preflightRoute", "revise", map[string]any{
		"bodyPatch": []any{map[string]any{"old": "in their editor.", "new": "in their editor, with its evidence."}},
	}, "")
	proctest.RequireStep(t, serve, "playback")
	if !strings.Contains(serve.Instructions, "with its evidence") {
		t.Fatalf("the reopened playback should show the check's change:\n%s", serve.Instructions)
	}
	proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "yes, write it"), "verifySummary")
}

// A field a confirm carries meets the same checks as on an adjust: a value
// its type refuses is refused, and a draft assemble does not pass goes back
// to assemble.
func TestCapture_ConfirmFieldsAreCheckedAsAnAdjusts(t *testing.T) {
	t.Run("a body patch that does not apply", func(t *testing.T) {
		for _, choice := range []string{"adjust", "confirm"} {
			t.Run(choice, func(t *testing.T) {
				_, session := newCaptureWorld(t, "capture-confirm-edits-refused")
				instance := session.Start(t, "capture", nil).Instance
				proctest.RequireStep(t, session.Report(t, instance, captureDraft()), "playback")
				_, err := session.AnswerErr(t, instance, "playback", choice, map[string]any{
					"bodyPatch": []any{map[string]any{"old": "text the body does not hold", "new": "x"}},
				}, "change it")
				if err == nil || !strings.Contains(err.Error(), "bodyPatch") {
					t.Fatalf("the answer should be refused naming the patch, got %v", err)
				}
				proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "capture it"), "verifySummary")
			})
		}
	})
	t.Run("a ref the graph does not hold", func(t *testing.T) {
		for _, choice := range []string{"adjust", "confirm"} {
			t.Run(choice, func(t *testing.T) {
				_, session := newCaptureWorld(t, "capture-confirm-edits-unresolved")
				instance := session.Start(t, "capture", nil).Instance
				proctest.RequireStep(t, session.Report(t, instance, captureDraft()), "playback")
				serve := session.Answer(t, instance, "playback", choice, map[string]any{
					"refs": []any{map[string]any{"id": "20260601-120000-d-tac-zzz", "kind": "addresses"}},
				}, "point it there")
				proctest.RequireStep(t, serve, "assemble")
				if !hasDiagnostic(serve, "does not resolve") {
					t.Fatalf("assemble should name the unresolved ref, got %v", serve.Diagnostics)
				}
			})
		}
	})
}

// A confirm carrying only the user's quoted words edits nothing: it moves on
// as a confirm without fields does, so an entry landing since the assemble
// check reaches lateEntries instead of a fresh assemble.
func TestCapture_ConfirmCarryingOnlyTheUsersWordsIsNoEdit(t *testing.T) {
	world, session := newGroundingWorld(t, "capture-confirm-words-only")
	world.LLM.PreflightFindings = []proctest.PreflightFinding{{Severity: "high", Category: "grounding", Observation: "the draft names no evidence"}}
	instance := session.Start(t, "capture", nil).Instance
	session.Gather(t, instance)
	proctest.RequireStep(t, session.Report(t, instance, captureDraft()), "playback")
	proctest.RequireStep(t, session.Answer(t, instance, "playback", "confirm", nil, "capture it"), "preflightRoute")

	proctest.WriteEntry(t, world.GraphDir, &model.Entry{ID: "20260603-090000-s-tac-wrd", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical,
		Summary: "A gap that landed after the confirm.", Content: "A gap that landed after the confirm."})
	proctest.RequireStep(t, session.Answer(t, instance, "preflightRoute", "hold", nil, ""), "playback")
	world.LLM.PreflightFindings = nil
	serve := session.Answer(t, instance, "playback", "confirm", map[string]any{"reasonWords": "the fixture keeps failing"}, "write it, the fixture keeps failing")
	proctest.RequireStep(t, serve, "lateEntries")
}

// The header of a staged body file is held against the fields a confirm
// carries, not the ones the draft held before it, and a confirm naming
// another staged file is held against that file's header.
func TestCapture_ConfirmFieldsMeetTheStagedHeader(t *testing.T) {
	tests := []struct {
		name   string
		fields func(t *testing.T, session *proctest.Session) map[string]any
	}{
		{
			name:   "a field the header states otherwise",
			fields: func(*testing.T, *proctest.Session) map[string]any { return map[string]any{"layer": "operational"} },
		},
		{
			name: "another staged file whose header disagrees",
			fields: func(t *testing.T, session *proctest.Session) map[string]any {
				other := strings.Replace(stagedBodyFile, "layer: tac", "layer: ops", 1)
				return map[string]any{"bodyHandle": session.Stage(t, "other.md", []byte(other))}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, session := newCaptureWorld(t, "capture-confirm-edits-header")
			handle := session.Stage(t, "draft.md", []byte(stagedBodyFile))
			instance := session.Start(t, "capture", nil).Instance
			proctest.RequireStep(t, session.Report(t, instance, stagedBodyDraft(handle)), "playback")

			_, err := session.AnswerErr(t, instance, "playback", "confirm", tt.fields(t, session), "confirm it so")
			if err == nil || !strings.Contains(err.Error(), "header") {
				t.Fatalf("a confirm whose staged header disagrees with the draft it leaves should be refused, got %v", err)
			}
		})
	}
}
