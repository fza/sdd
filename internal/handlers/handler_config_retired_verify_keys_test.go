package handlers_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/repos"
)

func TestConfigSetRefusesRetiredVerifyKeys(t *testing.T) {
	for _, key := range []string{"verify.brief_all_below", "verify.depth.down", "verify.depth.up"} {
		for _, target := range []string{"global", "local"} {
			t.Run(key+" "+target, func(t *testing.T) {
				dir := t.TempDir()
				sddDir := filepath.Join(dir, ".sdd")
				if err := os.MkdirAll(sddDir, 0o755); err != nil {
					t.Fatal(err)
				}
				reg := repos.NewRegistry(repos.Locations{ConfigPath: filepath.Join(dir, "global.yaml"), CacheRoot: filepath.Join(dir, "cache")})
				h := handlers.New(handlers.Options{SDDDir: sddDir, Repos: repos.NewManager(reg, nil)})

				err := h.ConfigSet(context.Background(), &command.ConfigSetCmd{Target: target, Key: key, Value: "2"})
				if err == nil || !strings.Contains(err.Error(), "no longer used") {
					t.Errorf("the retired key should be refused as no longer used, got %v", err)
				}
			})
		}
	}
}
