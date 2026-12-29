package meta_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/networkteam/sdd/internal/meta"
	"github.com/networkteam/sdd/internal/model"
)

func TestResolveConfigHonorsLLMDebugFromAPersonsOwnConfigOnly(t *testing.T) {
	on := true
	cases := []struct {
		name      string
		global    *bool
		committed string
		local     string
		want      bool
	}{
		{name: "committed alone", committed: "llm:\n  debug: true\n"},
		{name: "local", local: "llm:\n  debug: true\n", want: true},
		{name: "global", global: &on, want: true},
		{name: "committed off leaves a global on", global: &on, committed: "llm:\n  debug: false\n", want: true},
		{name: "local off over a global on", global: &on, local: "llm:\n  debug: false\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range map[string]string{"config.yaml": tc.committed, "config.local.yaml": tc.local} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("participant: Ada\n"+content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := meta.ResolveConfig(model.BaseConfig{LLM: model.LLMConfig{Debug: tc.global}}, dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.LLM.DebugOn(); got != tc.want {
				t.Errorf("only a person's own config should switch transcripts, got %v", got)
			}
		})
	}
}
