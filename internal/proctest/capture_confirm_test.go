package proctest_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/proctest"
)

// Playback confirms only on the user's own answer to the draft shown in full
// and relays the user's words, never the agent's. When and how the agent asks
// follows the question rules it already has; without any, it asks right after
// the draft, so the ask never waits for a turn of its own.
func TestCapture_PlaybackConfirmsOnlyOnTheUsersOwnAnswer(t *testing.T) {
	_, session := newCaptureWorld(t, "capture-confirm-own-answer")
	serve := session.Start(t, "capture", nil)
	serve = session.Report(t, serve.Instance, captureDraft())
	proctest.RequireStep(t, serve, "playback")
	for _, want := range []string{
		"Your own rules for asking decide how and when; without any, ask right after the draft.",
		"Confirm only on the user's own answer to the draft seen in full.",
		"`userWords` is the user's message verbatim, never words of yours.",
	} {
		if text := serve.Instructions; !strings.Contains(text, want) {
			t.Fatalf("playback should carry %q:\n%s", want, text)
		}
	}
	if strings.Contains(serve.Instructions, "end your turn and wait") {
		t.Fatalf("playback must not hold the ask to a later turn:\n%s", serve.Instructions)
	}
	if want := "as your own question rules say, else through"; !strings.Contains(serve.Goal, want) {
		t.Fatalf("playback goal should carry %q: %s", want, serve.Goal)
	}
}
