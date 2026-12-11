package handlers_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/model"
)

func initAgents(t *testing.T, h *handlers.Handler, repo, home string, agents []model.AgentTarget, onPruned func(command.AgentPruneResult)) {
	t.Helper()
	err := h.Init(context.Background(), &command.InitCmd{
		RepoRoot:            repo,
		UserHome:            home,
		BinaryVersion:       "v0.2.0",
		Targets:             agents,
		Scope:               model.ScopeProject,
		OnAgentSkillsPruned: onPruned,
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Codex shares .agents/skills with Antigravity but reads its delegate from a
// directory of its own, so the shared skill dir must not cost it the delegate.
func TestInit_CodexGetsItsDelegateBesideAntigravityInEitherOrder(t *testing.T) {
	orders := map[string][]model.AgentTarget{
		"antigravity first": {model.AgentAntigravity, model.AgentCodex},
		"codex first":       {model.AgentCodex, model.AgentAntigravity},
	}
	for name, agents := range orders {
		t.Run(name, func(t *testing.T) {
			repo := t.TempDir()
			h := handlers.New(handlers.Options{Reader: finders.New(finders.Options{})})

			initAgents(t, h, repo, t.TempDir(), agents, nil)

			for _, rel := range []string{".codex/agents/sdd_delegate.toml", ".agents/skills/sdd/SKILL.md"} {
				if _, err := os.Stat(filepath.Join(repo, rel)); err != nil {
					t.Errorf("init should install %s: %v", rel, err)
				}
			}
		})
	}
}

func TestInit_DroppingCodexBesideAntigravityPrunesOnlyItsDelegate(t *testing.T) {
	repo := t.TempDir()
	home := t.TempDir()
	h := handlers.New(handlers.Options{Reader: finders.New(finders.Options{})})
	initAgents(t, h, repo, home, []model.AgentTarget{model.AgentAntigravity, model.AgentCodex}, nil)

	var pruned []command.AgentPruneResult
	initAgents(t, h, repo, home, []model.AgentTarget{model.AgentAntigravity}, func(r command.AgentPruneResult) { pruned = append(pruned, r) })

	if _, err := os.Stat(filepath.Join(repo, ".codex/agents/sdd_delegate.toml")); !os.IsNotExist(err) {
		t.Errorf("the dropped codex delegate should go (stat err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".agents/skills/sdd/SKILL.md")); err != nil {
		t.Errorf("the skill dir antigravity still uses should stay: %v", err)
	}
	if len(pruned) != 1 || pruned[0].InstallDir != filepath.Join(repo, ".codex", "agents") {
		t.Errorf("the prune should report the codex agent definition dir alone, got %+v", pruned)
	}
}
