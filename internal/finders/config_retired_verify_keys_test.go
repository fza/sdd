package finders_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/meta"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/internal/repos"
)

// A config that still sets a retired verify key loads, and sdd shows the key
// as ignored in every layer.
func TestUnknownConfigKeysReportsRetiredVerifyKeysAsIgnored(t *testing.T) {
	for key, block := range map[string]string{
		"verify.brief_all_below": "verify:\n  brief_all_below: 200\n",
		"verify.depth.down":      "verify:\n  depth:\n    down: 2\n",
		"verify.depth.up":        "verify:\n  depth:\n    up: 1\n",
	} {
		t.Run(key, func(t *testing.T) {
			dir := t.TempDir()
			globalPath := filepath.Join(dir, "global.yaml")
			sddDir := filepath.Join(dir, ".sdd")
			files := map[string]string{
				globalPath:                                 block,
				filepath.Join(sddDir, "config.yaml"):       "repo_id: example.com/r\n" + block,
				filepath.Join(sddDir, "config.local.yaml"): block,
			}
			writeFiles(t, files)
			_, err := meta.ReadConfig(sddDir, "")
			if err != nil {
				t.Fatalf("a config holding the retired key should load, got %v", err)
			}
			f := finders.New(finders.Options{Repos: repos.NewRegistry(repos.Locations{ConfigPath: globalPath, CacheRoot: filepath.Join(dir, "cache")})})

			result, err := f.UnknownConfigKeys(query.UnknownConfigKeysQuery{SDDDir: sddDir})
			if err != nil {
				t.Fatal(err)
			}
			reported := map[string]bool{}
			for _, s := range result.Ignored {
				if s.Key == key && strings.Contains(s.Reason, "no longer used") {
					reported[s.File] = true
				}
			}
			for path := range files {
				if !reported[path] {
					t.Errorf("every layer naming the retired key should report it as ignored: %s", path)
				}
			}
			for _, k := range result.Keys {
				t.Errorf("the retired key should read as an ignored setting, not an unknown key: %s in %s", k.Key, k.File)
			}
		})
	}
}
