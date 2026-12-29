package finders_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/internal/repos"
)

func TestUnknownConfigKeysReportsIgnoredDialogueMode(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "global.yaml")
	sddDir := filepath.Join(dir, ".sdd")
	files := map[string]string{
		globalPath:                                 "dialogue:\n  mode: sometimes\n",
		filepath.Join(sddDir, "config.yaml"):       "repo_id: example.com/r\ndialogue:\n  mode: auto\n",
		filepath.Join(sddDir, "config.local.yaml"): "dialogue:\n  mode: auto\n",
	}
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f := finders.New(finders.Options{Repos: repos.NewRegistry(repos.Locations{ConfigPath: globalPath, CacheRoot: filepath.Join(dir, "cache")})})

	result, err := f.UnknownConfigKeys(query.UnknownConfigKeysQuery{SDDDir: sddDir})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range result.Ignored {
		if s.Key != "dialogue.mode" || s.Reason == "" {
			t.Errorf("an ignored setting should name its key and why, got %+v", s)
		}
		got[s.File] = s.Reason
	}
	if _, ok := got[globalPath]; !ok {
		t.Error("an unknown global value should be reported")
	}
	if _, ok := got[filepath.Join(sddDir, "config.yaml")]; !ok {
		t.Error("a committed mode should be reported")
	}
	if _, ok := got[filepath.Join(sddDir, "config.local.yaml")]; ok {
		t.Error("a local auto should be honored, not reported")
	}
}

func TestUnknownConfigKeysReportsAnUnknownLocalDialogueMode(t *testing.T) {
	dir := t.TempDir()
	sddDir := filepath.Join(dir, ".sdd")
	localPath := filepath.Join(sddDir, "config.local.yaml")
	if err := os.MkdirAll(sddDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localPath, []byte("dialogue:\n  mode: autonomous\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := finders.New(finders.Options{Repos: repos.NewRegistry(repos.Locations{ConfigPath: filepath.Join(dir, "global.yaml"), CacheRoot: filepath.Join(dir, "cache")})})

	result, err := f.UnknownConfigKeys(query.UnknownConfigKeysQuery{SDDDir: sddDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Ignored) != 1 {
		t.Fatalf("an unknown local value should be reported once as ignored, got %+v", result.Ignored)
	}
	if got := result.Ignored[0]; got.File != localPath || got.Key != "dialogue.mode" || !strings.Contains(got.Reason, "guided, auto or assisted") {
		t.Errorf("the ignored setting should name its file, its key and the allowed values, got %+v", got)
	}
}

// A read resolves past a verify value misplaced for its layer; the warning
// names it, its file and why.
func TestUnknownConfigKeysReportsAMisplacedVerifyValue(t *testing.T) {
	dir := t.TempDir()
	sddDir := filepath.Join(dir, ".sdd")
	localPath := filepath.Join(sddDir, "config.local.yaml")
	if err := os.MkdirAll(sddDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sddDir, "config.yaml"), []byte("verify:\n  mode: deep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localPath, []byte("verify:\n  mode: prose\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := finders.New(finders.Options{Repos: repos.NewRegistry(repos.Locations{ConfigPath: filepath.Join(dir, "global.yaml"), CacheRoot: filepath.Join(dir, "cache")})})

	result, err := f.UnknownConfigKeys(query.UnknownConfigKeysQuery{SDDDir: sddDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Ignored) != 1 {
		t.Fatalf("the loosening local mode should be reported once as ignored, got %+v", result.Ignored)
	}
	if got := result.Ignored[0]; got.File != localPath || got.Key != "verify.mode" || !strings.Contains(got.Reason, "may only raise") || strings.HasPrefix(got.Reason, localPath) {
		t.Errorf("the ignored setting should name its file, its key and why, the file once, got %+v", got)
	}
}

func TestUnknownConfigKeysReportsGitLimitsOutsideTheGlobalConfig(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "global.yaml")
	sddDir := filepath.Join(dir, ".sdd")
	limits := "sync:\n  cooldown: 15m\n  default:\n    fetch_cooldown: 10m\n    ssh:\n      per_hour: 100\n  hosts:\n    gitlab.com:\n      https:\n        per_hour_unauthenticated: 30\n"
	committedPath := filepath.Join(sddDir, "config.yaml")
	localPath := filepath.Join(sddDir, "config.local.yaml")
	files := map[string]string{
		globalPath:    limits,
		committedPath: "repo_id: example.com/r\n" + limits,
		localPath:     limits,
	}
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f := finders.New(finders.Options{Repos: repos.NewRegistry(repos.Locations{ConfigPath: globalPath, CacheRoot: filepath.Join(dir, "cache")})})

	result, err := f.UnknownConfigKeys(query.UnknownConfigKeysQuery{SDDDir: sddDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Keys) != 0 {
		t.Errorf("the git limits and the retired sync.cooldown are known keys, got %+v", result.Keys)
	}
	got := map[string][]string{}
	for _, s := range result.Ignored {
		if s.Reason == "" {
			t.Errorf("an ignored setting should say why, got %+v", s)
		}
		got[s.File] = append(got[s.File], s.Key)
	}
	if len(got[globalPath]) != 0 {
		t.Errorf("the global config may set the git limits, got %q", got[globalPath])
	}
	for _, path := range []string{committedPath, localPath} {
		if strings.Join(got[path], ",") != "sync.default,sync.hosts" {
			t.Errorf("git limits in %s should be reported as misplaced, got %q", path, got[path])
		}
	}
}
