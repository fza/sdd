package cliapp_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/cliapp"
)

// The graph inside the project's own repository stays the default: one repo,
// one history, capture commits beside the work.
func TestGraphInsideTheProjectCommitsThere(t *testing.T) {
	project := canonicalTemp(t)
	initRepo(t, project)
	if err := os.MkdirAll(filepath.Join(project, ".sdd", "graph"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(project, ".sdd", "config.yaml"), "graph_dir: .sdd/graph\nverify:\n  mode: off\n")
	writeFile(t, filepath.Join(project, ".sdd", "config.local.yaml"), "participant: Ada\n")

	runApp(t, project,
		"new", "signal", "tactical",
		"# Graph inside the project repository\n\nThe graph living inside the project's repository keeps one history for work and captures alike.",
		"--confidence", "high", "--skip-preflight",
		"--summary", "An in-repo graph keeps captures beside the work.",
	)

	if entries := graphEntries(t, filepath.Join(project, ".sdd", "graph")); len(entries) != 1 {
		t.Fatalf("expected one entry in the project's graph, got %v", entries)
	}
	if subject := headSubject(t, project); !strings.HasPrefix(subject, "sdd: ") {
		t.Errorf("the capture commit is missing from the project's history: %q", subject)
	}
}

func twoRepos(t *testing.T) (project, sidecar string) {
	t.Helper()
	root := canonicalTemp(t)
	project = filepath.Join(root, "project")
	sidecar = filepath.Join(root, "sidecar")
	for _, dir := range []string{project, filepath.Join(sidecar, "graph")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	initRepo(t, project)
	initRepo(t, sidecar)
	return project, sidecar
}

func canonicalTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func runApp(t *testing.T, dir string, args ...string) {
	t.Helper()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg-config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "xdg-cache"))
	t.Setenv("XDG_DATA_HOME", dataHome(dir))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "xdg-state"))
	var stdout, stderr bytes.Buffer
	command := cliapp.New(cliapp.Options{Version: "test", Reader: strings.NewReader(""), Writer: &stdout, ErrWriter: &stderr})
	if err := command.Run(t.Context(), append([]string{"sdd"}, args...)); err != nil {
		t.Fatalf("sdd %s: %v\n%s%s", strings.Join(args, " "), err, stdout.String(), stderr.String())
	}
}

func runAppErr(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	return runAppAs(t, dir, "test", args...)
}

func runAppAs(t *testing.T, dir, version string, args ...string) (string, error) {
	t.Helper()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg-config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "xdg-cache"))
	t.Setenv("XDG_DATA_HOME", dataHome(dir))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "xdg-state"))
	var output bytes.Buffer
	command := cliapp.New(cliapp.Options{Version: version, Reader: strings.NewReader(""), Writer: &output, ErrWriter: &output})
	err := command.Run(t.Context(), append([]string{"sdd"}, args...))
	return output.String(), err
}

func captureSignal(t *testing.T, dir string) {
	t.Helper()
	runApp(t, dir,
		"new", "signal", "tactical",
		"# Graph beside the code repository\n\nThe code repository carries only the code, while signals and decisions live in a graph repository.",
		"--confidence", "high", "--skip-preflight",
		"--summary", "A graph repository keeps the code history free of capture commits.",
	)
}

func sddDirContents(t *testing.T, repo string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(repo, ".sdd"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func initRepo(t *testing.T, dir string) {
	t.Helper()
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "config", "user.email", "test@example.com")
	gitIn(t, dir, "config", "user.name", "Test")
	writeFile(t, filepath.Join(dir, "seed.txt"), "seed\n")
	gitIn(t, dir, "add", "seed.txt")
	gitIn(t, dir, "commit", "-q", "-m", "seed")
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return string(out)
}

func headSubject(t *testing.T, repo string) string {
	t.Helper()
	return strings.TrimSpace(gitIn(t, repo, "log", "-1", "--format=%s"))
}

func graphEntries(t *testing.T, graphDir string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(graphDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".md") {
			rel, _ := filepath.Rel(graphDir, path)
			found = append(found, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", graphDir, err)
	}
	return found
}

// The in-repo default keeps deriving from the one repository it has.
func TestInitDerivesIdentityFromTheProjectWhenTheGraphIsInside(t *testing.T) {
	project := canonicalTemp(t)
	initRepo(t, project)
	gitIn(t, project, "remote", "add", "origin", "git@gitlab.com:acme/project.git")

	runApp(t, project, "init",
		"--language", "en", "--scope", "project", "--participant", "Ada", "--agents", "claude",
	)

	if written := readFile(t, filepath.Join(project, ".sdd", "config.yaml")); !strings.Contains(written, "repo_id: gitlab.com/acme/project") {
		t.Errorf("repo_id must name the project's own repository:\n%s", written)
	}
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
