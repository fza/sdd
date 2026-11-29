package application_test

import (
	"errors"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	sdd "github.com/networkteam/sdd/pkg/application"
)

func TestWritesRefuseAGraphSchemaUnknownToTheBinary(t *testing.T) {
	tests := []struct {
		name  string
		write func(f *writeFixture) error
	}{
		{name: "capture", write: func(f *writeFixture) error {
			draft := f.identifiedDraft(sdd.EntryDraft{Kind: "gap", Layer: "tactical", Confidence: "high", Body: "A gap."})
			_, err := f.app.CreateEntry(t.Context(), f.identity, "example", f.binding, draft)
			return err
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newWriteFixture(t, writeFixtureOptions{GraphSchema: model.CurrentGraphSchemaVersion + 1})
			err := tt.write(f)
			if !errors.Is(err, model.ErrUnknownSchemaVersion) {
				t.Fatalf("a write to a graph at an unknown schema should be refused as unknown to the binary, got %v", err)
			}
		})
	}
}
