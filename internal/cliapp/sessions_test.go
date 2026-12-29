package cliapp_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/engine"
	sdd "github.com/networkteam/sdd/pkg/application"
	localadapter "github.com/networkteam/sdd/pkg/local"
)

// writeCaptureSession stores a session whose capture stands at step; extra
// events follow the capture's.
func writeCaptureSession(t *testing.T, f *appFixture, id, step string, extra ...engine.Event) {
	t.Helper()
	sessions, err := localadapter.NewFilesystemSessionStore(localadapter.StoreLocation{
		Name: "test", Subject: "local", Project: "example.test/cli",
		Sessions:    filepath.Join(f.root, "state", "sdd", "sessions", "example.test", "cli"),
		StagedBlobs: filepath.Join(f.root, "state", "sdd", "staged-blobs", "example.test", "cli"),
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Round(0)
	created, err := sessions.Create(t.Context(), sdd.SessionMetadata{ID: sdd.SessionID(id), Subject: "local", Project: "example.test/cli", Participant: "Local Author", UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	events := []engine.Event{
		{Event: engine.EventSessionMeta, Data: map[string]any{"participant": "Local Author"}},
		{Instance: "i1", Event: engine.EventStarted, Data: map[string]any{"procedure": "capture", "step": "assemble"}},
		{Instance: "i1", Event: engine.EventTransition, Data: map[string]any{"to": step}},
	}
	events = append(events, extra...)
	stored := make([]sdd.StoredEvent, 0, len(events))
	for i, event := range events {
		event.V, event.Session, event.Seq, event.TS = engine.LogVersion, id, i+1, now
		payload, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		stored = append(stored, sdd.StoredEvent{CodecVersion: sdd.SessionCodecVersion, Code: sdd.WorkflowEventCode, Payload: payload})
	}
	if _, err := sessions.Append(t.Context(), sdd.SessionID(id), created.Version, sdd.SessionAppend{Events: stored}); err != nil {
		t.Fatal(err)
	}
}

// A lost answer right after a short serve is a compaction caught one call
// late; the listing counts them per session (20261121-230157-d-tac-ym8).
func TestSessionsShowsCompactionsCaughtLate(t *testing.T) {
	f := newAppFixture(t)
	shortThenLost := []engine.Event{
		{Event: engine.EventQuestion, Data: map[string]any{"name": "lane x", "kind": "words-after", "phrase": "a b c", "answer": "d e"}},
		{Event: engine.EventTexts, Data: map[string]any{"answered": 0, "short": true}},
		{Event: engine.EventTexts, Data: map[string]any{"missed": true}},
	}
	writeCaptureSession(t, f, "s_caught", "playback", shortThenLost...)
	writeCaptureSession(t, f, "s_clean", "playback")

	r := f.run(t, "sessions")
	if r.err != nil {
		t.Fatalf("sessions: %v\n%s", r.err, r.stderr)
	}
	lines := map[string]string{}
	for line := range strings.SplitSeq(r.stdout, "\n") {
		for _, id := range []string{"s_caught", "s_clean"} {
			if strings.HasPrefix(line, id+" ") {
				lines[id] = line
			}
		}
	}
	if !strings.Contains(lines["s_caught"], "1 compaction caught one call late") {
		t.Errorf("the listing should count the session's compactions caught one call late, got:\n%s", r.stdout)
	}
	if lines["s_clean"] == "" || strings.Contains(lines["s_clean"], "caught") {
		t.Errorf("a session with no late catch should show none, got:\n%s", r.stdout)
	}
}
