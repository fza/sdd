package local_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/networkteam/sdd/internal/model"
	sdd "github.com/networkteam/sdd/pkg/application"
	pkgllm "github.com/networkteam/sdd/pkg/llm"
	"github.com/networkteam/sdd/pkg/local"
)

// TestRepositoryTargetPublishesCaptureThroughOneCommit drives CreateEntry over
// the production local wiring: worktree files without a commit are a failure,
// the retry after a failed commit keeps the first rendered document, and a
// retry of a finished publication returns it without another commit.
func TestRepositoryTargetPublishesCaptureThroughOneCommit(t *testing.T) {
	repo := newGitRepository(t)
	repo.write(".sdd/config.yaml", "repo_id: example\ngraph_dir: .sdd/graph\ndefault_branch: main\n")
	repo.write("global-config.yaml", "")
	summaries := 0
	application, identity, binding := repo.captureApplication(t, pkgllm.RunnerFunc(func(context.Context, pkgllm.Request) (pkgllm.Result, error) {
		summaries++
		return pkgllm.Result{Text: fmt.Sprintf(`{"title": "Rendered title %d", "summary": "Rendered summary %d."}`, summaries, summaries)}, nil
	}))
	const entryID = "20260914-020000-s-tac-cap"
	draft := sdd.EntryDraft{
		Kind: "gap", Layer: "tactical", Confidence: "high", Body: "# Local capture commit\n\nLocal capture is committed once.",
		EntryID: entryID, Publication: sdd.PublicationKey{Session: binding.SessionID, Sequence: 1, Discriminator: "new-entry"},
	}

	allowCommits := repo.failCommits()
	if _, err := application.CreateEntry(t.Context(), identity, "example", binding, draft); err == nil {
		t.Fatal("worktree files without a commit reported success")
	}
	if count := repo.git("rev-list", "--count", "HEAD"); count != "1" {
		t.Fatalf("failed commit left %s commits", count)
	}
	allowCommits()
	created, err := application.CreateEntry(t.Context(), identity, "example", binding, draft)
	if err != nil || created.EntryID != entryID || created.Summary != "Rendered summary 1." {
		t.Fatalf("capture after failed commit = %+v, %v", created, err)
	}
	published := repo.git("rev-parse", "HEAD")
	message := repo.git("log", "-1", "--format=%B")
	if !strings.Contains(message, "SDD-Mutation: "+draft.Publication.String()) || strings.Contains(message, string(binding.SessionID)) {
		t.Fatalf("publication commit = %q; want the opaque publication ID without the session handle", message)
	}
	if subject := repo.git("log", "-1", "--format=%s"); subject != "sdd: signal tactical Local capture commit" {
		t.Errorf("a capture committed on retry should name the published title, got %q", subject)
	}
	if !strings.Contains(message, "\nEntry: "+entryID+"\n") {
		t.Errorf("a capture committed on retry should name its entry ID, got %q", message)
	}
	relPath, err := model.IDToRelPath(entryID)
	if err != nil {
		t.Fatal(err)
	}
	if committed := repo.git("show", published+":.sdd/graph/"+relPath); !strings.Contains(committed, "Rendered summary 1.") {
		t.Fatalf("committed entry = %q", committed)
	}

	retried, err := application.CreateEntry(t.Context(), identity, "example", binding, draft)
	if err != nil || retried.EntryID != entryID || retried.Summary != created.Summary {
		t.Fatalf("retry of a finished publication = %+v, %v", retried, err)
	}
	if repo.git("rev-parse", "HEAD") != published || repo.git("rev-list", "--count", "HEAD") != "2" {
		t.Fatal("retry did not reuse the publication commit")
	}
	if summaries != 2 {
		t.Fatalf("summaries = %d; want one per attempt without a publication, none once it exists", summaries)
	}
}

func TestRepositoryTargetCommitNamesTheCapture(t *testing.T) {
	repo := newGitRepository(t)
	repo.write(".sdd/config.yaml", "repo_id: example\ngraph_dir: .sdd/graph\ndefault_branch: main\n")
	repo.write("global-config.yaml", "")
	application, identity, binding := repo.captureApplication(t, pkgllm.RunnerFunc(func(context.Context, pkgllm.Request) (pkgllm.Result, error) {
		return pkgllm.Result{Text: `{"summary": "A rendered summary text."}`}, nil
	}))
	draft := sdd.EntryDraft{
		Kind: "directive", Layer: "process", Confidence: "high", Intent: "pending",
		Body:    "# Capture commit subjects\n\nEvery capture commit names its entry.",
		EntryID: "20260914-020001-d-prc-cap", Publication: sdd.PublicationKey{Session: binding.SessionID, Sequence: 1, Discriminator: "new-entry"},
	}
	if _, err := application.CreateEntry(t.Context(), identity, "example", binding, draft); err != nil {
		t.Fatal(err)
	}
	want := "sdd: decision process Capture commit subjects\n\nEntry: " + draft.EntryID + "\nSDD-Mutation: " + draft.Publication.String()
	if message := repo.git("log", "-1", "--format=%B"); message != want {
		t.Errorf("the capture commit should name type, layer and title in its subject and the entry ID before the mutation trailer, got %q", message)
	}
}

func TestRepositoryTargetsReloadConfiguration(t *testing.T) {
	repo := newGitRepository(t)
	repo.write(".sdd/config.yaml", "repo_id: committed\ndefault_branch: main\n")
	targets := repo.targets()
	for _, tt := range []struct {
		name         string
		localID      string
		globalConfig string
		wantErr      bool
	}{
		{name: "local overlay", localID: "example"},
		{name: "changed local identity", localID: "other", wantErr: true},
		{name: "changed global config", localID: "example", globalConfig: "participant: [", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo.write(".sdd/config.local.yaml", "repo_id: "+tt.localID+"\n")
			repo.write("global-config.yaml", tt.globalConfig)
			read, err := targets.AcquireSnapshot(t.Context(), sdd.SnapshotReadQuery{Branch: "main"})
			if (err != nil) != tt.wantErr {
				t.Fatalf("read acquisition error = %v, want error = %v", err, tt.wantErr)
			}
			if read != nil {
				if err := read.Release(); err != nil {
					t.Fatal(err)
				}
			}
			write, err := targets.Acquire(t.Context(), sdd.MutationTarget{Project: "example", Branch: "main"})
			if (err != nil) != tt.wantErr {
				t.Fatalf("write acquisition error = %v, want error = %v", err, tt.wantErr)
			}
			if write != nil {
				if err := write.Release(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// A publication keeps the graph lock until its commit, so no other process's
// clone upkeep removes the entry file in between.
func TestRepositoryTargetsHoldTheGraphLockFromPublicationToCommit(t *testing.T) {
	repo := newGitRepository(t)
	repo.write(".sdd/config.yaml", "repo_id: example\ngraph_dir: .sdd/graph\ndefault_branch: main\n")
	repo.write("global-config.yaml", "")
	acquired, err := repo.targets().Acquire(t.Context(), sdd.MutationTarget{Project: "example", Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = acquired.Release() }()
	key := sdd.PublicationKey{Session: "session", Sequence: 1, Discriminator: "new-entry"}
	batch := captureBatch(t, key, "20260914-020000-s-tac-cap", "Summary.")
	publication, err := acquired.Graph.(sdd.PublicationStore).PublishEntry(t.Context(), key, batch, nil)
	if err != nil {
		t.Fatal(err)
	}
	lock := flock.New(filepath.Join(repo.root, ".sdd", "graph", ".sdd-runtime", "graph.lock"))
	taken, err := lock.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	if taken {
		_ = lock.Unlock()
		t.Fatal("the graph lock should stay held between the publication and its commit")
	}

	err = acquired.Finalizers[0].Finalize(t.Context(), sdd.AppliedMutation{Project: "example", BatchID: key.String(), Revision: publication.Revision, Batch: batch})
	if err != nil {
		t.Fatal(err)
	}
	taken, err = lock.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	if !taken {
		t.Fatal("the commit should release the graph lock")
	}
	_ = lock.Unlock()
}

// A publication whose commit never runs leaves the graph lock with the
// release of its target.
func TestRepositoryTargetsReleaseAPublicationsGraphLock(t *testing.T) {
	repo := newGitRepository(t)
	repo.write(".sdd/config.yaml", "repo_id: example\ngraph_dir: .sdd/graph\ndefault_branch: main\n")
	repo.write("global-config.yaml", "")
	acquired, err := repo.targets().Acquire(t.Context(), sdd.MutationTarget{Project: "example", Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	key := sdd.PublicationKey{Session: "session", Sequence: 1, Discriminator: "new-entry"}
	_, err = acquired.Graph.(sdd.PublicationStore).PublishEntry(t.Context(), key, captureBatch(t, key, "20260914-020000-s-tac-cap", "Summary."), nil)
	if err != nil {
		t.Fatal(err)
	}

	err = acquired.Release()
	if err != nil {
		t.Fatal(err)
	}
	lock := flock.New(filepath.Join(repo.root, ".sdd", "graph", ".sdd-runtime", "graph.lock"))
	taken, err := lock.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	if !taken {
		t.Fatal("releasing the target should release the publication's graph lock")
	}
	_ = lock.Unlock()
}

// A graph_repo project's machine-local layer lives in the code repository,
// outside the checkout the targets open.
func TestRepositoryTargetsReadTheGivenLocalLayer(t *testing.T) {
	repo := newGitRepository(t)
	repo.write(".sdd/config.yaml", "repo_id: committed\ndefault_branch: main\n")
	repo.write("global-config.yaml", "")
	localLayer := filepath.Join(t.TempDir(), "config.local.yaml")
	if err := os.WriteFile(localLayer, []byte("repo_id: example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	targets, err := local.NewRepositoryTargetsAt(t.Context(), "example", repo.root, filepath.Join(repo.root, "global-config.yaml"), localLayer, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	read, err := targets.AcquireSnapshot(t.Context(), sdd.SnapshotReadQuery{Branch: "main"})
	if err != nil {
		t.Fatalf("the targets should resolve the project through the given local layer: %v", err)
	}
	if err := read.Release(); err != nil {
		t.Fatal(err)
	}
}

// The upstream signature keeps working and places the gate's state under the
// XDG locations.
func TestRepositoryTargetsUpstreamSignature(t *testing.T) {
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(name, t.TempDir())
	}
	repo := newGitRepository(t)
	repo.write(".sdd/config.yaml", "repo_id: example\ndefault_branch: main\n")
	repo.write("global-config.yaml", "")

	targets, err := local.NewRepositoryTargets("example", repo.root, filepath.Join(repo.root, "global-config.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	read, err := targets.AcquireSnapshot(t.Context(), sdd.SnapshotReadQuery{Branch: "main"})
	if err != nil {
		t.Fatalf("the targets should resolve the project: %v", err)
	}
	if err := read.Release(); err != nil {
		t.Fatal(err)
	}
}

func (r *gitRepository) targets() *local.GitWorktreeAcquirer {
	r.t.Helper()
	if r.state == "" {
		r.state = r.t.TempDir()
	}
	targets, err := local.NewRepositoryTargetsAt(r.t.Context(), "example", r.root, filepath.Join(r.root, "global-config.yaml"), "", r.state, r.t.TempDir())
	if err != nil {
		r.t.Fatal(err)
	}
	return targets
}

// captureApplication composes the application the way the CLI does for a
// local checkout: filesystem reads, Git-backed mutation targets, one session.
func (r *gitRepository) captureApplication(t *testing.T, runner pkgllm.Runner) (*sdd.Application, sdd.RequestIdentity, sdd.SessionBinding) {
	t.Helper()
	graph, err := local.NewFilesystemGraphStore(local.FilesystemGraphStoreOptions{Project: "example", GraphDir: filepath.Join(r.root, ".sdd", "graph")})
	if err != nil {
		t.Fatal(err)
	}
	targets := r.targets()
	runtime, err := sdd.NewProjectRuntime(sdd.ProjectRuntimeOptions{
		Project: sdd.ProjectRef{ID: "example"}, DefaultBranch: "main",
		Graph: local.BranchReadStore{GraphStore: graph, Branches: targets, DefaultBranch: "main"}, Targets: targets, Branches: targets, LLM: runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := local.NewFilesystemSessionStoreAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := local.NewFilesystemStagedBlobStoreAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	application, err := sdd.NewApplication(sdd.ApplicationOptions{Access: runtimeAccess{runtime: runtime}, Sessions: sessions, StagedBlobs: blobs})
	if err != nil {
		t.Fatal(err)
	}
	identity := sdd.RequestIdentity{Subject: "christopher"}
	const session sdd.SessionID = "s_local-handle"
	created, err := sessions.Create(t.Context(), sdd.SessionMetadata{
		ID: session, Subject: identity.Subject, Project: "example", Participant: "Christopher",
		Attachment: &sdd.Attachment{Subject: identity.Subject, ClientName: "test", LastActivity: time.Now().UTC().Round(0)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return application, identity, sdd.SessionBinding{SessionID: session, Subject: identity.Subject, Project: "example", Version: created.Version}
}

type runtimeAccess struct{ runtime *sdd.ProjectRuntime }

func (runtimeAccess) ResolvePrincipal(_ context.Context, identity sdd.RequestIdentity) (sdd.Principal, error) {
	return sdd.Principal{Subject: identity.Subject}, nil
}
func (runtimeAccess) ResolveParticipant(context.Context, sdd.Principal, sdd.ProjectID) (string, error) {
	return "Christopher", nil
}
func (runtimeAccess) ListProjects(context.Context, sdd.Principal) (sdd.ProjectList, error) {
	return sdd.ProjectList{Projects: []sdd.ProjectSummary{{ProjectRef: sdd.ProjectRef{ID: "example"}, CanRead: true, CanWrite: true, State: sdd.ProjectReady}}}, nil
}
func (a runtimeAccess) ResolveProject(context.Context, sdd.Principal, sdd.ProjectID, sdd.Access) (*sdd.ProjectRuntime, error) {
	return a.runtime, nil
}
func (runtimeAccess) ResolveDependency(_ context.Context, _ sdd.Principal, _ sdd.ProjectID, dependency sdd.RepoID) (*sdd.ProjectRuntime, error) {
	return nil, fmt.Errorf("no dependency %s", dependency)
}
func (runtimeAccess) AuthorizeSession(ctx context.Context, request sdd.SessionAccessRequest) error {
	return sdd.OwnerOnly(ctx, request)
}
