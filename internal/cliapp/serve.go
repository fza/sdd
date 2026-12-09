package cliapp

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/urfave/cli/v3"

	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/slogutils"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/git"
	"github.com/networkteam/sdd/internal/gitgate"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/hooks"
	"github.com/networkteam/sdd/internal/index"
	"github.com/networkteam/sdd/internal/llm/claude"
	"github.com/networkteam/sdd/internal/meta"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/internal/repos"
	pkgllm "github.com/networkteam/sdd/pkg/llm"
	"github.com/networkteam/sdd/pkg/llm/embed"
	localadapter "github.com/networkteam/sdd/pkg/local"
	mcpserver "github.com/networkteam/sdd/pkg/mcpapp"
)

func serveCmd(launchCachePrune func(dir, logPath string) error, updates updateSource) *cli.Command {
	return &cli.Command{
		Name:  "serve",
		Usage: "Run the workflow MCP server: dialogue-loop tools over stdio or HTTP",
		Flags: append(embeddingFlags(),
			&cli.StringFlag{
				Name:  "transport",
				Value: "stdio",
				Usage: "transport: stdio or http",
			},
			&cli.StringFlag{
				Name:  "addr",
				Value: "127.0.0.1:8765",
				Usage: "HTTP listen address (transport=http only)",
			},
			&cli.StringFlag{
				Name:    "auth-token",
				Usage:   "bearer token required on every HTTP request (transport=http only)",
				Sources: cli.EnvVars("SDD_SERVE_TOKEN"),
			},
			&cli.BoolFlag{
				Name:  "output-schema",
				Usage: "For debugging and for programs that read the replies as data, not through a model: lists each tool's reply schema. Agents don't need it.",
			},
			&cli.IntFlag{
				Name:    "mcp-output-tokens",
				Usage:   "Claude Code's MCP output limit in tokens: lowers the size of a result served to Claude Code to 2 characters per token",
				Sources: cli.EnvVars("MAX_MCP_OUTPUT_TOKENS"),
				Validator: func(tokens int) error {
					if tokens < 0 {
						return fmt.Errorf("MCP output limit %d is negative", tokens)
					}
					return nil
				},
			},
		),
		Action: withShutdownWindow(shutdownWindow, withPendingGraphClone(withWriteGate(func(ctx context.Context, cmd *cli.Command) error {
			ctx = handlers.WithoutSyncReport(ctx)
			children := servedChildren(ctx)
			kill := func(context.Context) { killServedChildren(ctx, children) }
			defer func() {
				enterServeStage(ctx, "killing the claude CLI calls still running")
				kill(ctx)
			}()
			watch, err := newServedWatch(ctx, cmd)
			if err != nil {
				return err
			}
			watch.guards = append(watch.guards, (&strayGuard{}).check)
			application, identity, err := buildServedApplication(ctx, cmd, watch, kill)
			if err != nil {
				return err
			}
			checker, err := updates.checker()
			if err != nil {
				return err
			}
			waitBackfill, err := startServeBackfill(ctx, cmd)
			if err != nil {
				return err
			}
			defer waitBackfill()
			timerCtx, stopTimer := context.WithCancel(ctx)
			timerDone := make(chan struct{})
			go func() {
				defer close(timerDone)
				err := sdd.RunSyncTimerOf(timerCtx, watch.runtime)
				if err != nil {
					slogutils.FromContext(ctx).Warn(fmt.Sprintf("sync: timer: %v", err))
				}
			}()
			activity := newCallActivity()
			calibrationDone := make(chan struct{})
			go func() {
				defer close(calibrationDone)
				runServedCalibration(timerCtx, application, identity, watch.served().access.project, activity)
			}()
			warmDone := make(chan struct{})
			go func() {
				defer close(warmDone)
				err := application.WarmEmbedder(timerCtx, identity, watch.served().access.project)
				if err != nil && timerCtx.Err() == nil {
					slogutils.FromContext(ctx).Warn("the embedding model did not answer at serve start; gather fails until it does", "err", err)
				}
			}()
			// A round in flight finishes before serve returns, so no merge
			// outlives the process that held the sync lock, and no scoring
			// call outlives the server.
			defer func() {
				stopTimer()
				enterServeStage(ctx, "waiting for the sync round in flight")
				<-timerDone
				enterServeStage(ctx, "waiting for the background calibration")
				<-calibrationDone
				enterServeStage(ctx, "waiting for the embedding model's warm-up")
				<-warmDone
			}()
			go checker.Run(timerCtx)
			var cacheNotice func(context.Context) string
			if launchCachePrune != nil {
				go runCachePruneTimer(timerCtx, launchCachePrune)
				cacheNotice = serveCacheNotice
			}
			enterServeStage(ctx, "closing the MCP connection and the work its calls started")
			return runMCPServerWith(ctx, cmd, mcpserver.Options{
				Application:     application,
				LocalIdentity:   identity,
				CacheNotice:     cacheNotice,
				Updates:         checker,
				MCPOutputTokens: cmd.Int("mcp-output-tokens"),
				OnClient:        prefilterWarnings(ctx, application, identity, watch.served().access.project),
				BeforeCall: func(ctx context.Context) (context.Context, string, error) {
					activity.touch()
					return watch.admit(ctx)
				},
			})
		}))),
	}
}

// childrenKillWait bounds how long serve waits for the claude CLI calls it
// killed to return.
const childrenKillWait = 3 * time.Second

// killServedChildren kills the claude CLI calls still running under serve,
// as its application shuts down and once more as serve returns. Their
// process groups outlive serve otherwise.
func killServedChildren(ctx context.Context, children *claude.Children) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), childrenKillWait)
	defer cancel()
	err := children.Kill(ctx)
	if err != nil {
		// Logged, not returned: a cancelled serve reports only that it was cancelled.
		slogutils.FromContext(ctx).Error(fmt.Sprintf("killing the claude CLI calls still running: %v", err))
	}
}

func runMCPServer(ctx context.Context, cmd *cli.Command, application *sdd.Application, identity sdd.RequestIdentity) error {
	return runMCPServerWith(ctx, cmd, mcpserver.Options{Application: application, LocalIdentity: identity})
}

// runMCPServerWith serves options over the command's transport.
func runMCPServerWith(ctx context.Context, cmd *cli.Command, options mcpserver.Options) error {
	transport := cmd.String("transport")
	options.SearchSyncMode = sdd.SearchSyncAll
	options.LocalClient = transport == "stdio"
	options.Version = cmd.Root().Version
	options.OutputSchema = cmd.Bool("output-schema")
	srv, err := mcpserver.New(options)
	if err != nil {
		return err
	}

	switch transport {
	case "stdio":
		return srv.Run(ctx, commandTransport(cmd.Reader, cmd.Writer))
	case "http":
		token := cmd.String("auth-token")
		if token == "" {
			return fmt.Errorf("transport=http requires --auth-token (or SDD_SERVE_TOKEN) — the write path must not be open to anyone who can reach the address")
		}
		addr := cmd.String("addr")
		fmt.Fprintf(cmd.ErrWriter, "sdd serve: listening on http://%s (bearer token required)\n", addr)
		return runLocalHTTP(ctx, addr, token, srv)
	default:
		return fmt.Errorf("invalid transport %q: use stdio or http", cmd.String("transport"))
	}
}

func commandTransport(reader io.Reader, writer io.Writer) *mcp.IOTransport {
	input, ok := reader.(io.ReadCloser)
	if !ok {
		input = io.NopCloser(reader)
	}
	output, ok := writer.(io.WriteCloser)
	if !ok {
		output = writerWithoutClose{writer}
	}
	return &mcp.IOTransport{Reader: input, Writer: output}
}

type writerWithoutClose struct{ io.Writer }

func (writerWithoutClose) Close() error { return nil }

func runLocalHTTP(ctx context.Context, addr, token string, app *mcpserver.Server) error {
	httpServer := &http.Server{
		Addr:    addr,
		Handler: localBearerAuth(token, app.Handler()),
		BaseContext: func(net.Listener) context.Context {
			return context.WithoutCancel(ctx)
		},
	}
	errCh := make(chan error, 1)
	go func() { errCh <- httpServer.ListenAndServe() }()

	select {
	case <-ctx.Done():
		return shutdownLocalHTTP(httpServer, app)
	case err := <-errCh:
		shutdownErr := shutdownMCPApp(app)
		if errors.Is(err, http.ErrServerClosed) {
			return shutdownErr
		}
		return errors.Join(err, shutdownErr)
	}
}

func shutdownLocalHTTP(httpServer *http.Server, app *mcpserver.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	results := make(chan error, 2)
	go func() { results <- httpServer.Shutdown(ctx) }()
	go func() { results <- app.Shutdown(ctx) }()

	var errs []error
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				errs = append(errs, err)
			}
		case <-ctx.Done():
			errs = append(errs, context.Cause(ctx))
			if err := httpServer.Close(); err != nil {
				errs = append(errs, fmt.Errorf("force-closing HTTP transport: %w", err))
			}
			return errors.Join(errs...)
		}
	}
	return errors.Join(errs...)
}

func shutdownMCPApp(app *mcpserver.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return app.Shutdown(ctx)
}

func localBearerAuth(token string, next http.Handler) http.Handler {
	expect := "Bearer " + token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(expect)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// localRuntimeAccess serves one repository and every connected repo its
// dependency closure reaches. A dependency resolves to one runtime over its
// sdd-owned clone, both as a member of a horizon and as a project a move may
// work in, reads and captures alike: its own declared dependencies, its own
// index namespace, write authority only where both connected-write gates
// allow it. ListProjects names the home alone, so
// a session still opens there without choosing.
type localRuntimeAccess struct {
	project      sdd.ProjectID
	participant  string
	dialogue     sdd.Dialogue
	runtime      *sdd.ProjectRuntime
	dependencies *connectedDependencies
}

// connectedDependencies builds a connected repo's runtime from its
// sdd-owned clone on first use, making the clone when this machine holds
// none, and keeps it; a repo that is not connected, or whose first clone the
// git gate defers, is unavailable until it is. closure walks the served
// project's declarations over the same clones.
type connectedDependencies struct {
	registry *repos.Registry
	manager  *repos.Manager
	closure  *finders.Finder
	rounds   connectedRounds
	build    func(repoID sdd.RepoID, dir string, cfg *model.PerRepoConfig) (*sdd.ProjectRuntime, error)
	// writer and connected decide a capture into a dependency with the
	// dependency's committed inbound.accept.
	writer    sdd.RepoID
	connected model.ConnectedConfig

	mu       sync.Mutex
	runtimes map[sdd.RepoID]*sdd.ProjectRuntime
}

func (d *connectedDependencies) resolve(ctx context.Context, repoID sdd.RepoID) (*sdd.ProjectRuntime, error) {
	if d == nil {
		return nil, dependencyUnavailable()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if runtime := d.runtimes[repoID]; runtime != nil {
		dir, err := d.registry.CloneDir(repoID)
		if err != nil {
			return nil, err
		}
		if repos.IsCloned(dir) {
			return runtime, nil
		}
		delete(d.runtimes, repoID)
	}
	global, err := d.registry.Load()
	if err != nil {
		return nil, err
	}
	repo, connected := global.Connected(repoID)
	if !connected {
		return nil, dependencyUnavailable()
	}
	dir, _, err := d.manager.Ensure(ctx, repo)
	var deferred *gitgate.DeferredError
	if errors.As(err, &deferred) {
		message := fmt.Sprintf("dependency %s has no clone on this machine yet; run `sdd repo sync %s`", repoID, repoID)
		return nil, &sdd.ApplicationError{Code: sdd.ErrorProjectUnavailable, Message: message, Cause: err}
	}
	if err != nil {
		return nil, err
	}
	cfg, err := repos.Clone{RepoID: repoID, Dir: dir}.Config()
	if errors.Is(err, meta.ErrNotAnSDDProject) {
		cfg, err = &model.PerRepoConfig{}, nil
	}
	if err != nil {
		return nil, err
	}
	runtime, err := d.build(repoID, dir, cfg)
	if err != nil {
		return nil, err
	}
	if d.runtimes == nil {
		d.runtimes = map[sdd.RepoID]*sdd.ProjectRuntime{}
	}
	d.runtimes[repoID] = runtime
	return runtime, nil
}

// resolveMember resolves a project this process serves beyond its home: a
// member of the served project's closure, never a repo merely connected on
// this machine.
func (d *connectedDependencies) resolveMember(ctx context.Context, repoID sdd.RepoID) (*sdd.ProjectRuntime, error) {
	if d == nil {
		return nil, dependencyUnavailable()
	}
	closure, err := d.closure.DependencyClosure(ctx, query.DependencyClosureQuery{})
	if err != nil {
		return nil, err
	}
	if !slices.Contains(closure, repoID) {
		err = fmt.Errorf("project %s: %w", repoID, model.ErrNotInClosure)
		return nil, &sdd.ApplicationError{Code: sdd.ErrorProjectUnavailable, Message: err.Error(), Cause: err}
	}
	return d.resolve(ctx, repoID)
}

// resolveWritable resolves a closure member a capture writes into: refused
// unless the writer's connected.write and the member's committed
// inbound.accept both allow the pair. The member's round runs first while
// due, so the gate reads inbound.accept as fresh as the git gate admits; a
// failed round leaves the clone as it stands (20261027-150208-d-tac-bg4).
func (d *connectedDependencies) resolveWritable(ctx context.Context, repoID sdd.RepoID) (*sdd.ProjectRuntime, error) {
	runtime, err := d.resolveMember(ctx, repoID)
	if err != nil {
		return nil, err
	}
	err = d.rounds.refresh(ctx, repoID)
	if err != nil {
		slogutils.FromContext(ctx).Warn(fmt.Sprintf("sync: refreshing %s before a capture: %v", repoID, err))
	}
	dir, err := d.registry.CloneDir(repoID)
	if err != nil {
		return nil, err
	}
	cfg, err := repos.Clone{RepoID: repoID, Dir: dir}.Config()
	if err != nil {
		return nil, err
	}
	err = model.ConnectedWriteRefusal(d.writer, d.connected, repoID, cfg.Inbound)
	if err != nil {
		return nil, &sdd.ApplicationError{Code: sdd.ErrorWriteDenied, Message: err.Error(), Cause: err}
	}
	return runtime, nil
}

// connectedRounds runs the sync rounds of the connected repos the served
// project reaches.
type connectedRounds struct {
	handler *handlers.Handler
}

func (c connectedRounds) SyncRepos(ctx context.Context, request sdd.SyncReposRequest) ([]sdd.RepoSyncOutcome, error) {
	var outcomes []sdd.RepoSyncOutcome
	cmd := &command.RepoSyncCmd{Due: request.Due, OnOutcome: func(outcome model.RepoSyncOutcome) {
		outcomes = append(outcomes, sdd.RepoSyncOutcome{Repo: sdd.RepoID(outcome.RepoID), State: sdd.RepoSyncState(outcome.State), Next: outcome.Next, Reason: outcome.Reason})
	}}
	for _, repo := range request.Repos {
		cmd.RepoIDs = append(cmd.RepoIDs, model.RepoID(repo))
	}
	err := c.handler.RepoSync(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return outcomes, nil
}

func (c connectedRounds) refresh(ctx context.Context, repoID sdd.RepoID) error {
	_, err := c.handler.EnsureReposFresh(ctx, command.EnsureReposFreshCmd{
		RepoIDs: []model.RepoID{model.RepoID(repoID)},
		OnPending: func(repoID model.RepoID, fetched time.Time) {
			slogutils.FromContext(ctx).Warn("sync: refresh still running; reading the clone as it stands", "repo", repoID, "fetched", fetched)
		},
	})
	return err
}

func dependencyUnavailable() error {
	return &sdd.ApplicationError{Code: sdd.ErrorProjectUnavailable, Message: "dependency unavailable"}
}

func (a *localRuntimeAccess) ResolvePrincipal(_ context.Context, identity sdd.RequestIdentity) (sdd.Principal, error) {
	if identity.Subject == "" {
		return sdd.Principal{}, &sdd.ApplicationError{Code: sdd.ErrorAuthenticationRequired, Message: "request identity is required"}
	}
	return sdd.Principal{Subject: identity.Subject}, nil
}

// ResolveParticipant returns the configured participant: one local process
// serves one project, so the name is the same for it.
func (a *localRuntimeAccess) ResolveParticipant(context.Context, sdd.Principal, sdd.ProjectID) (string, error) {
	return a.participant, nil
}

// ResolveDialogue returns the dialogue mode read from the person's config
// when this resolution of it was built.
func (a *localRuntimeAccess) ResolveDialogue(context.Context, sdd.Principal, sdd.ProjectID) (sdd.Dialogue, error) {
	return a.dialogue, nil
}

func (a *localRuntimeAccess) ListProjects(context.Context, sdd.Principal) (sdd.ProjectList, error) {
	return sdd.ProjectList{Projects: []sdd.ProjectSummary{{ProjectRef: a.runtime.Project(), CanRead: true, CanWrite: true, State: sdd.ProjectReady}}}, nil
}

func (a *localRuntimeAccess) ResolveProject(ctx context.Context, _ sdd.Principal, project sdd.ProjectID, access sdd.Access) (*sdd.ProjectRuntime, error) {
	if project == a.project {
		return a.runtime, nil
	}
	// Locally a dependency's project ID is its repo ID.
	if access == sdd.AccessWrite {
		return a.dependencies.resolveWritable(ctx, sdd.RepoID(project))
	}
	return a.dependencies.resolveMember(ctx, sdd.RepoID(project))
}

func (a *localRuntimeAccess) AuthorizeSession(ctx context.Context, request sdd.SessionAccessRequest) error {
	return sdd.OwnerOnly(ctx, request)
}

func (a *localRuntimeAccess) ResolveDependency(ctx context.Context, _ sdd.Principal, _ sdd.ProjectID, dependency sdd.RepoID) (*sdd.ProjectRuntime, error) {
	return a.dependencies.resolve(ctx, dependency)
}

// servedConfig is what one read of the config files resolves serve's project
// to.
type servedConfig struct {
	project    meta.Project
	sddDir     string
	localLayer string
	graphDir   string
	globalPath string
	global     *repos.GlobalConfig
	layers     model.ConfigLayers
	// cfg is the effective config the layers resolve to.
	cfg *model.PerRepoConfig
	// watched names every file that sets the layers, existing or not: the
	// user-global config, the project's committed and machine-local layer,
	// and those of the repository pointing at it.
	watched []string
}

// servedGraphDir resolves the project and its graph folder from files.
func servedGraphDir(cmd *cli.Command, files *configFiles) (meta.Project, string, error) {
	project, err := resolveProjectWith(files.read)
	if err != nil {
		return meta.Project{}, "", err
	}
	if dir, ok := graphDirFlag(cmd); ok {
		return project, dir, nil
	}
	committed, local, err := meta.ReadConfigLayersWith(files.read, project.SDDDir(), project.LocalConfigPath(localConfigOverride))
	if err != nil {
		return meta.Project{}, "", fmt.Errorf("reading .sdd/config.yaml: %w", err)
	}
	var cfg *model.PerRepoConfig
	if committed != nil || local != nil {
		cfg = model.MergeConfig(committed, local)
	}
	return project, meta.ResolveGraphDir(project.Root, cfg), nil
}

// resolveServedConfig resolves serve's config from files.
func resolveServedConfig(cmd *cli.Command, files *configFiles) (servedConfig, error) {
	project, graphDir, err := servedGraphDir(cmd, files)
	if err != nil {
		return servedConfig{}, err
	}
	loc, err := repos.DefaultLocations()
	if err != nil {
		return servedConfig{}, err
	}
	global, err := repos.LoadConfigWith(files.read, loc.ConfigPath)
	if err != nil {
		return servedConfig{}, err
	}
	sddDir := project.SDDDir()
	localLayer := project.LocalConfigPath(localConfigOverride)
	committed, local, err := meta.ReadConfigLayersWith(files.read, sddDir, localLayer)
	if err != nil {
		return servedConfig{}, err
	}
	cfg, err := meta.ResolveConfigWith(files.read, global.BaseConfig, sddDir, localLayer)
	if err != nil {
		return servedConfig{}, err
	}
	served := servedConfig{
		project: project, sddDir: sddDir, localLayer: localLayer, graphDir: graphDir,
		globalPath: loc.ConfigPath, global: global, cfg: cfg,
		layers:  model.ConfigLayers{Global: global.BaseConfig, Project: committed, Local: local},
		watched: []string{loc.ConfigPath, filepath.Join(sddDir, "config.yaml"), meta.LocalConfigPath(sddDir, localLayer), meta.LocalConfigPath(sddDir, "")},
	}
	cwd, err := os.Getwd()
	if err != nil {
		return servedConfig{}, fmt.Errorf("getting working directory: %w", err)
	}
	workRoot := meta.DiscoverRoot(cwd)
	if workRoot == "" {
		return served, nil
	}
	workSDDDir := meta.SDDDir(workRoot)
	served.watched = append(served.watched, filepath.Join(workSDDDir, "config.yaml"), meta.LocalConfigPath(workSDDDir, ""))
	if filepath.Clean(workSDDDir) != filepath.Clean(sddDir) {
		pointerCommitted, pointerLocal, err := meta.ReadConfigLayersWith(files.read, workSDDDir, "")
		if err != nil {
			return servedConfig{}, err
		}
		served.layers.Pointer = model.MergeConfig(pointerCommitted, pointerLocal)
	}
	return served, nil
}

// dialogue is dialogue.mode and the file of the layer that sets it; the
// committed layer arrives without it.
func (c servedConfig) dialogue() sdd.Dialogue {
	sources := map[model.ConfigValueSource]string{
		model.ConfigSourceGlobal: c.globalPath,
		model.ConfigSourceLocal:  meta.LocalConfigPath(c.sddDir, c.localLayer),
	}
	for _, value := range model.EffectiveConfigValues(c.layers.Global, c.layers.Project, c.layers.Local) {
		if value.Key == "dialogue.mode" {
			return sdd.Dialogue{Mode: value.Value, Source: sources[value.Source]}
		}
	}
	return sdd.Dialogue{Mode: string(model.DialogueGuided)}
}

// newServedWatch watches the config the project serve answers cmd with
// resolves from.
func newServedWatch(ctx context.Context, cmd *cli.Command) (*configWatch, error) {
	return newConfigWatch(func(files *configFiles) (string, error) {
		_, dir, err := servedGraphDir(cmd, files)
		return dir, err
	}, func(files *configFiles, previous *servedProject) (*servedProject, error) {
		return buildServedProject(ctx, cmd, "", files, previous)
	})
}

// buildServedApplication composes the application whose every call resolves
// against the project watch serves at that moment.
func buildServedApplication(ctx context.Context, cmd *cli.Command, watch *configWatch, onShutdown func(context.Context)) (*sdd.Application, sdd.RequestIdentity, error) {
	processes, err := newRoundProcesses(cmd)
	if err != nil {
		return nil, sdd.RequestIdentity{}, err
	}
	application, err := sdd.NewApplication(sdd.ApplicationOptions{Access: servedAccess{watch}, Sessions: servedSessions{watch}, StagedBlobs: servedBlobs{watch}, DelegateLauncher: headlessLauncher{watch: watch}, RoundProcesses: processes, OnShutdown: onShutdown})
	if err != nil {
		return nil, sdd.RequestIdentity{}, err
	}
	identity := sdd.RequestIdentity{Subject: "local"}
	_, err = application.Info(ctx, identity, watch.served().access.project, sdd.InfoRequest{})
	if err != nil {
		return nil, sdd.RequestIdentity{}, err
	}
	return application, identity, nil
}

// prefilterWarnings logs, once per MCP client name, what limits the ranking
// judge that client's readings rank with: no recall stage yet, or a recall
// below model.RankingRecallBar. The judge depends on the client
// (sdd.Application.PrefilterState), so serve names it once the client
// reports its name, to the logger serveCtx carries.
func prefilterWarnings(serveCtx context.Context, application *sdd.Application, identity sdd.RequestIdentity, project sdd.ProjectID) func(context.Context, string) error {
	var (
		mu     sync.Mutex
		warned = map[string]bool{}
	)
	return func(ctx context.Context, client string) error {
		mu.Lock()
		defer mu.Unlock()
		if warned[client] {
			return nil
		}
		state, err := application.PrefilterState(ctx, identity, project, client)
		if err != nil {
			return err
		}
		warned[client] = true
		logger := slogutils.FromContext(serveCtx)
		switch {
		case state.Judge == "" || state.Calibrated:
		case state.AutoCalibrate:
			logger.Warn("the grounding prefilter holds no recall stage yet, so it hides nothing: this server scores the labelled pairs in the background, which spends model calls (verify.auto_calibrate)", "judge", state.Judge, "client", client)
		default:
			logger.Warn("the grounding prefilter holds no recall stage yet, so it hides nothing: run `sdd grounding update` to label the graph's own references and score them", "judge", state.Judge, "client", client)
		}
		if weak := state.Weak; weak != nil {
			logger.Warn(fmt.Sprintf("the ranking judge's recall is below the bar %.2f, so the deep reading doubles the entries it serves in full and lists with their summary; see `sdd grounding status`", model.RankingRecallBar), "judge", weak.Judge, "client", client, "recall", weak.Recall, "referenced labels", weak.Positives)
		}
		return nil
	}
}

// buildServedProject resolves the project serve answers calls with from one
// read of its config files. Its LLM client and the window sizing that
// client's calls come from one resolved llm setting, timeoutFlag as in
// newRunner. ctx is the server's, which the connected dependencies the
// project builds later keep. previous, nil on the first build, lends the
// clients buildServedClients keeps.
func buildServedProject(ctx context.Context, cmd *cli.Command, timeoutFlag string, files *configFiles, previous *servedProject) (*servedProject, error) {
	served, err := resolveServedConfig(cmd, files)
	if err != nil {
		return nil, err
	}
	graphDir, sddDir, cfg, layout, layers, localLayer := served.graphDir, served.sddDir, served.cfg, served.project, served.layers, served.localLayer
	registry, _, err := defaultRepos()
	if err != nil {
		return nil, err
	}
	locations, err := repos.DefaultLocations()
	if err != nil {
		return nil, err
	}
	useSecretRulesOf(ctx, locations, served.global)
	displayName := filepath.Base(filepath.Dir(sddDir))
	participant := ""
	language := ""
	var dependencies []sdd.RepoID
	if cfg != nil {
		participant = cfg.Participant
		language = cfg.Language
		dependencies = append(dependencies, cfg.Dependencies...)
	}
	stableRepoRoot, err := git.StableRepoRoot(filepath.Dir(sddDir))
	if err != nil {
		return nil, err
	}
	storeLocations, err := resolveSessionLocations(sddDir, cfg, locations)
	if err != nil {
		return nil, err
	}
	project := sessionStoreProject(cfg)
	graph, err := localadapter.NewFilesystemGraphStore(localadapter.FilesystemGraphStoreOptions{Project: project, GraphDir: graphDir, MetaPath: filepath.Join(sddDir, model.SchemaMetaFileName)})
	if err != nil {
		return nil, err
	}
	sessions, err := localadapter.NewFilesystemSessionStore(storeLocations...)
	if err != nil {
		return nil, err
	}
	blobs, err := localadapter.NewFilesystemStagedBlobStore(storeLocations...)
	if err != nil {
		return nil, err
	}
	llmConfig := runnerConfigFrom(cmd, timeoutFlag, cfg)
	clients, err := buildServedClients(cmd, previous, served, llmConfig)
	if err != nil {
		return nil, err
	}
	runner, localEmbedder, crossEmbedder := clients.llm.Runner, clients.embedders.local, clients.embedders.cross
	// The machine-global persistent store the CLI also builds and reads: one
	// store per (repo-key, embedding fingerprint) under the cache root. The
	// base repo key matches the CLI exactly (see cmd search resolveIndexStore);
	// the fingerprint selects the final StoreDir inside the adapter at request
	// time, so a lazy embedder that reveals its dimensionality only on first
	// use still routes correctly. No process-local memory store in production.
	cacheRoot := registry.CacheRoot()
	baseRepoKey, err := persistentIndexRepoKey(cfg, stableRepoRoot)
	if err != nil {
		return nil, err
	}
	baseIndex := localadapter.NewPersistentSearchIndexStore(project, cacheRoot, baseRepoKey).WithCheckout(graphDir)
	var embeddings embed.Embedder
	var runeCap func(context.Context) (int, error)
	if localEmbedder.Embedder != nil {
		embeddings = localEmbedder
		runeCap = localEmbedder.MaxRunes
	}
	serverCheckout := filepath.Dir(sddDir)
	targets, err := localadapter.NewRepositoryTargetsAt(ctx, project, serverCheckout, locations.ConfigPath, localLayer, locations.StateRoot, locations.DataRoot)
	if err != nil {
		return nil, err
	}
	if cfg == nil || cfg.DefaultBranch == "" {
		return nil, fmt.Errorf("default_branch is required in .sdd/config.yaml before serving mutation tools")
	}
	_, manager, err := defaultRepos()
	if err != nil {
		return nil, err
	}
	round, err := cloneRound()
	if err != nil {
		return nil, err
	}
	closure := finders.New(finders.Options{Config: cfg, Repos: registry})
	rounds := connectedRounds{handler: handlers.New(handlers.Options{Reader: closure, Repos: manager, CloneRound: round})}
	var memberEmbedder embed.Embedder
	var memberRuneCap func(context.Context) (int, error)
	if crossEmbedder.Embedder != nil {
		memberEmbedder = crossEmbedder
		memberRuneCap = crossEmbedder.MaxRunes
	}
	connectedDeps := &connectedDependencies{registry: registry, manager: manager, closure: closure, rounds: rounds,
		writer: sdd.RepoID(cfg.RepoID), connected: cfg.Connected,
		build: func(repoID sdd.RepoID, dir string, dependencyCfg *model.PerRepoConfig) (*sdd.ProjectRuntime, error) {
			return cloneRuntime(ctx, repoID, dir, dependencyCfg, locations, runner, modelWindow(llmConfig), memberEmbedder, memberRuneCap, cacheRoot)
		}}
	sizes, err := chatBatchSizes(locations.StateRoot)
	if err != nil {
		return nil, err
	}
	prefilter, err := projectPrefilter(cfg, statsSinkIn(served.sddDirOf), sizes)
	if err != nil {
		return nil, err
	}
	ranking, err := projectRanking(cfg, statsSinkIn(served.sddDirOf), sizes)
	if err != nil {
		return nil, err
	}
	verdicts, err := projectRelevanceStore(locations.StateRoot, baseRepoKey)
	if err != nil {
		return nil, err
	}
	proofs, err := proofStore(locations.StateRoot, baseRepoKey)
	if err != nil {
		return nil, err
	}
	calibrationRuns, err := localadapter.NewFilesystemCalibrationRuns(relevanceLedgerDir(locations.StateRoot, baseRepoKey))
	if err != nil {
		return nil, err
	}
	events, err := projectEventStore(sddDir, graphDir, cfg)
	if err != nil {
		return nil, err
	}
	runtime, err := sdd.NewProjectRuntime(sdd.ProjectRuntimeOptions{
		Project: sdd.ProjectRef{ID: project, DisplayName: displayName}, DefaultBranch: cfg.DefaultBranch, Language: language,
		Dependencies: dependencies, Graph: localadapter.BranchReadStore{GraphStore: graph, Branches: targets, DefaultBranch: cfg.DefaultBranch}, Targets: targets, Sync: targets, Branches: targets, Base: targets,
		Connected: rounds,
		Embedder:  embeddings, SearchIndex: optionalSearchIndex(embeddings, baseIndex), RuneCap: runeCap,
		LLM:       runner,
		Grounding: groundingPolicy(cfg),
		Verifier:  verifierPolicy(cfg), Window: modelWindow(llmConfig), Checkout: os.DirFS(layout.WorkRoot),
		Commits: git.CLI{Dir: layout.WorkRoot}, Git: localadapter.GitHistory{Dir: layout.WorkRoot},
		Hooks:     hooks.New(hooks.Sources{GlobalConfig: locations.ConfigPath, Project: layout, LocalConfig: localConfigOverride, Tracker: git.TrackedFiles{}}, hooks.NewAllows(locations.StateRoot)),
		Events:    events,
		HandEdits: localadapter.GitHandEdits{GraphDir: graphDir},
		Relevance: verdicts, Proofs: proofs, CalibrationRuns: calibrationRuns,
		Prefilter: prefilter,
		Ranking:   ranking,
		Notices: func(context.Context) ([]string, error) {
			return meta.TitleBackfillNotices(sddDir, cfg.Titles.Backfills())
		},
	})
	if err != nil {
		return nil, err
	}
	access := &localRuntimeAccess{project: project, participant: participant, dialogue: served.dialogue(), runtime: runtime, dependencies: connectedDeps}
	return &servedProject{
		access: access, cfg: cfg, layout: layout, sessions: sessions, blobs: blobs,
		graphDir: graphDir, entries: len(graphFolderEntries(graphDir).Entries), layers: layers, watched: served.watched, clients: clients,
	}, nil
}

// servedClients are the LLM runner and the embedders a served project calls.
// A rebuild keeps each group whose keys did not change, and with it the rate
// limit its calls are counted against.
type servedClients struct {
	llm       *servedRunner
	embedders *servedEmbedders
}

type servedRunner struct{ pkgllm.Runner }

type servedEmbedders struct{ local, cross handlers.IndexEmbedder }

// buildServedClients composes the clients of a build, keeping previous's
// while the project stays: its stats and llm.debug transcripts go into that
// project's .sdd/.
func buildServedClients(cmd *cli.Command, previous *servedProject, served servedConfig, llmConfig model.LLMConfig) (*servedClients, error) {
	clients := &servedClients{}
	layers := served.layers
	if previous != nil && previous.clients != nil && previous.layout.Root == served.project.Root {
		changes := model.ConfigChanges(previous.layers, layers)
		if !changedUnder(changes, "llm.") {
			clients.llm = previous.clients.llm
		}
		// The cross-repo embedder follows the user-global embedding alone,
		// which a project layer can hide from the effective keys.
		if !changedUnder(changes, "embedding.") && reflect.DeepEqual(previous.layers.Global.Embedding, layers.Global.Embedding) {
			clients.embedders = previous.clients.embedders
		}
	}
	if clients.llm == nil {
		runner, err := composedRunnerIn(llmConfig, served.sddDirOf)
		if err != nil {
			return nil, err
		}
		clients.llm = &servedRunner{runner}
	}
	if clients.embedders == nil {
		embedding := embeddingConfigWithFlags(cmd, served.cfg)
		local, err := configuredEmbedder(embedding, served.sddDirOf)
		if err != nil {
			return nil, err
		}
		// As crossRepoEmbedder: the user-global embedding wins when set.
		if layers.Global.Embedding.Provider != "" {
			embedding = layers.Global.Embedding
		}
		cross, err := configuredEmbedder(embedding, served.sddDirOf)
		if err != nil {
			return nil, err
		}
		clients.embedders = &servedEmbedders{local: local, cross: cross}
	}
	return clients, nil
}

// sddDirOf hands composedRunnerIn and the stats sinks the project's .sdd/
// directory this read resolved, so they resolve no project of their own.
func (c servedConfig) sddDirOf() (string, error) {
	if c.sddDir == "" {
		return "", errNoProject
	}
	return c.sddDir, nil
}

func changedUnder(changes []model.ConfigChange, prefix string) bool {
	return slices.ContainsFunc(changes, func(change model.ConfigChange) bool { return strings.HasPrefix(change.Key, prefix) })
}

// cloneRuntime serves a dependency from its sdd-owned clone at dir: its own
// config, default branch, graph and write targets. Connected stores are keyed
// by the dependency's repo ID and exclude embedded entries, so binary-shipped
// base facts embed once per machine in the base store.
func cloneRuntime(ctx context.Context, repoID sdd.RepoID, dir string, cfg *model.PerRepoConfig, locations repos.Locations, runner pkgllm.Runner, window func(context.Context) (sdd.ModelWindow, error), embeddings embed.Embedder, runeCap func(context.Context) (int, error), cacheRoot string) (*sdd.ProjectRuntime, error) {
	options, err := cloneRuntimeOptions(ctx, repoID, dir, cfg, locations, runner, window, embeddings, runeCap, cacheRoot)
	if err != nil {
		return nil, err
	}
	return sdd.NewProjectRuntime(options)
}

func cloneRuntimeOptions(ctx context.Context, repoID sdd.RepoID, dir string, cfg *model.PerRepoConfig, locations repos.Locations, runner pkgllm.Runner, window func(context.Context) (sdd.ModelWindow, error), embeddings embed.Embedder, runeCap func(context.Context) (int, error), cacheRoot string) (sdd.ProjectRuntimeOptions, error) {
	project := sdd.ProjectID(repoID)
	defaultBranch := cfg.DefaultBranch
	if defaultBranch == "" {
		branch, err := git.CurrentBranch(dir)
		if err != nil {
			return sdd.ProjectRuntimeOptions{}, err
		}
		defaultBranch = branch
	}
	targets, err := localadapter.NewRepositoryTargetsAt(ctx, project, dir, locations.ConfigPath, "", locations.StateRoot, locations.DataRoot)
	if err != nil {
		return sdd.ProjectRuntimeOptions{}, err
	}
	cloneGraphDir := meta.ResolveGraphDir(dir, cfg)
	graph, err := localadapter.NewFilesystemGraphStore(localadapter.FilesystemGraphStoreOptions{Project: project, GraphDir: cloneGraphDir, MetaPath: filepath.Join(dir, model.SDDDirName, model.SchemaMetaFileName)})
	if err != nil {
		return sdd.ProjectRuntimeOptions{}, err
	}
	searchIndex := localadapter.NewPersistentSearchIndexStore(project, cacheRoot, index.RepoKey(repoID, dir)).WithCheckout(meta.ResolveGraphDir(dir, cfg))
	verdicts, err := projectRelevanceStore(locations.StateRoot, index.RepoKey(repoID, dir))
	if err != nil {
		return sdd.ProjectRuntimeOptions{}, err
	}
	events, err := projectEventStore(filepath.Join(dir, model.SDDDirName), cloneGraphDir, cfg)
	if err != nil {
		return sdd.ProjectRuntimeOptions{}, err
	}
	return sdd.ProjectRuntimeOptions{
		Project: sdd.ProjectRef{ID: project, DisplayName: string(repoID)}, DefaultBranch: defaultBranch, Language: cfg.Language,
		Dependencies: cfg.Dependencies, Graph: localadapter.BranchReadStore{GraphStore: graph, Branches: targets, DefaultBranch: defaultBranch},
		Targets: targets, Sync: targets, Branches: targets, Base: targets,
		Embedder: embeddings, SearchIndex: optionalSearchIndex(embeddings, searchIndex), RuneCap: runeCap, LLM: runner,
		ExcludeEmbeddedFromIndex: true,
		Grounding:                groundingPolicy(cfg),
		Verifier:                 verifierPolicy(cfg),
		Window:                   window,
		Relevance:                verdicts,
		Events:                   events,
		HandEdits:                localadapter.GitHandEdits{GraphDir: cloneGraphDir},
		Checkout:                 os.DirFS(dir),
		Commits:                  git.CLI{Dir: dir},
		Git:                      localadapter.GitHistory{Dir: dir},
	}, nil
}

func optionalSearchIndex(embeddings embed.Embedder, index sdd.SearchIndexStore) sdd.SearchIndexStore {
	if embeddings == nil {
		return nil
	}
	return index
}

// repoIDOf returns the committed repo_id, or "" when unconfigured — the input
// to index.RepoKey, which hashes the repo root under the "local" namespace
// when there is no declared ID.
func repoIDOf(cfg *model.PerRepoConfig) model.RepoID {
	if cfg == nil {
		return ""
	}
	return cfg.RepoID
}
