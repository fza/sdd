package proctest_test

import (
	"slices"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
)

func annotationDraft(topics ...any) map[string]any {
	draft := captureDraft()
	draft["entryKind"] = "annotation"
	draft["body"] = "Groups the fixture entries under their topics."
	draft["refs"] = []any{
		map[string]any{"id": captureRefID, "kind": "related"},
		map[string]any{"id": captureRef2ID, "kind": "related"},
	}
	draft["topics"] = topics
	return draft
}

func TestCapture_AnnotationTopicsBecomeAssignments(t *testing.T) {
	tests := []struct {
		name   string
		topics []any
		want   []model.AnnotationTopic
	}{
		{
			name:   "plain labels cover every ref",
			topics: []any{"cli/ux", "graph/topics"},
			want:   []model.AnnotationTopic{{Label: "cli/ux"}, {Label: "graph/topics"}},
		},
		{
			name:   "members select refs",
			topics: []any{"cli/ux", map[string]any{"label": "graph/topics", "members": []any{captureRef2ID}}},
			want:   []model.AnnotationTopic{{Label: "cli/ux"}, {Label: "graph/topics", Members: []string{captureRef2ID}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			world, session := newCaptureWorld(t, "annotation-"+tt.name)
			session.LogRead(t, "show", []string{captureRef2ID}, nil)

			serve := session.Start(t, "capture", nil)
			instance := serve.Instance
			serve = session.Report(t, instance, annotationDraft(tt.topics...))
			proctest.RequireStep(t, serve, "playback")
			serve = session.Answer(t, instance, "playback", "confirm", nil, "capture it")
			proctest.RequireStep(t, serve, "verifySummary")
			serve = session.Answer(t, instance, "verifySummary", "faithful",
				map[string]any{"fidelityNote": "matches the body"}, "")
			proctest.RequireStatus(t, serve, "completed")

			entryID, _ := serve.Produced["entryId"].(string)
			entry := proctest.LoadEntry(t, world.GraphDir, entryID)
			if len(entry.Topics) != 0 {
				t.Errorf("annotation should carry no inline topics, got %v", entry.Topics)
			}
			if !slices.EqualFunc(entry.AnnotationTopics, tt.want, func(a, b model.AnnotationTopic) bool {
				return a.Label == b.Label && slices.Equal(a.Members, b.Members)
			}) {
				t.Errorf("annotation assignments should match the reported topics, got %+v", entry.AnnotationTopics)
			}
		})
	}
}

func TestCapture_TopicAssignmentRefusedAtAssemble(t *testing.T) {
	tests := []struct {
		name  string
		draft map[string]any
		want  string
	}{
		{
			name:  "member outside the refs",
			draft: annotationDraft(map[string]any{"label": "cli/ux", "members": []any{"20260601-140000-s-tac-out"}}),
			want:  "is not in refs",
		},
		{
			name:  "annotation without topics",
			draft: annotationDraft(),
			want:  "must declare at least one topic",
		},
		{
			name: "assignment off an annotation",
			draft: func() map[string]any {
				draft := captureDraft()
				draft["topics"] = []any{map[string]any{"label": "cli/ux"}}
				return draft
			}(),
			want: "only meaningful on kind: annotation",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, session := newCaptureWorld(t, "annotation-refused-"+tt.name)
			session.LogRead(t, "show", []string{captureRef2ID}, nil)

			serve := session.Start(t, "capture", nil)
			serve = session.Report(t, serve.Instance, tt.draft)
			proctest.RequireStep(t, serve, "assemble")
			if !hasDiagnostic(serve, tt.want) {
				t.Errorf("assemble should name the refused topic shape, got %v", serve.Diagnostics)
			}
		})
	}
}
