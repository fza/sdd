package model_test

import (
	"slices"
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

func TestHasAgentDefinitions(t *testing.T) {
	cases := map[model.AgentTarget]bool{
		model.AgentClaude:      true,
		model.AgentCodex:       true,
		model.AgentAntigravity: false,
	}
	for target, want := range cases {
		if got := model.HasAgentDefinitions(target); got != want {
			t.Errorf("HasAgentDefinitions(%q) should report whether the harness reads subagent definitions", target)
		}
	}
	if _, err := model.AgentDefinitionDir(model.AgentAntigravity, model.ScopeProject, "/repo", "/home"); err == nil {
		t.Error("a target without agent definitions should have no agent definition dir")
	}
}

func TestSkillInstallTargets_KeepsEveryTargetWithAgentDefinitions(t *testing.T) {
	cases := []struct {
		name    string
		targets []model.AgentTarget
		want    []model.AgentTarget
	}{
		{"antigravity first", []model.AgentTarget{model.AgentAntigravity, model.AgentCodex}, []model.AgentTarget{model.AgentCodex}},
		{"codex first", []model.AgentTarget{model.AgentCodex, model.AgentAntigravity}, []model.AgentTarget{model.AgentCodex}},
		{"all three", []model.AgentTarget{model.AgentClaude, model.AgentAntigravity, model.AgentCodex}, []model.AgentTarget{model.AgentClaude, model.AgentCodex}},
		{"antigravity alone", []model.AgentTarget{model.AgentAntigravity}, []model.AgentTarget{model.AgentAntigravity}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := model.SkillInstallTargets(tc.targets, model.ScopeProject, "/repo", "/home")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("install targets should keep every target with agent definitions and one per skill dir, got %v", got)
			}
		})
	}
}

func TestDroppedInstallTargets(t *testing.T) {
	cases := []struct {
		name            string
		recorded        []model.AgentTarget
		effective       []model.AgentTarget
		wantSkills      []model.AgentTarget
		wantDefinitions []model.AgentTarget
	}{
		{
			name:            "codex dropped, antigravity keeps the shared skill dir",
			recorded:        []model.AgentTarget{model.AgentAntigravity, model.AgentCodex},
			effective:       []model.AgentTarget{model.AgentAntigravity},
			wantDefinitions: []model.AgentTarget{model.AgentCodex},
		},
		{
			name:       "both dropped, codex prunes the shared skill dir and its definitions",
			recorded:   []model.AgentTarget{model.AgentClaude, model.AgentAntigravity, model.AgentCodex},
			effective:  []model.AgentTarget{model.AgentClaude},
			wantSkills: []model.AgentTarget{model.AgentCodex},
		},
		{
			name:      "antigravity dropped, codex keeps the shared skill dir",
			recorded:  []model.AgentTarget{model.AgentCodex, model.AgentAntigravity},
			effective: []model.AgentTarget{model.AgentCodex},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			skills, definitions, err := model.DroppedInstallTargets(tc.recorded, tc.effective, model.ScopeProject, "/repo", "/home")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(skills, tc.wantSkills) {
				t.Errorf("skill prune should cover only dirs no target still uses, got %v", skills)
			}
			if !slices.Equal(definitions, tc.wantDefinitions) {
				t.Errorf("definition prune should cover dropped targets the skill prune misses, got %v", definitions)
			}
		})
	}
}
