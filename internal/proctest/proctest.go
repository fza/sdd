// Package proctest is the integration harness for the shipped base
// procedures: a real application over temp filesystem stores — real registry,
// real template values, real embedded procedure entries — with a scripted
// LLM. Procedure behavior is tested here, at the composition layer that owns
// the wiring, so no test fakes an application contract; internal/engine tests
// stay generic over synthetic specs.
//
// Per-procedure suites live in this directory as package proctest_test, one
// file per procedure, mirroring internal/baseprocedures/entries.
package proctest

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/llm"
	"github.com/networkteam/sdd/pkg/llm/embed"
	localadapter "github.com/networkteam/sdd/pkg/local"
	"github.com/networkteam/sdd/test"
)

// PreflightFinding is a scripted pre-flight finding, marshaled in the shape
// the real pre-flight parser expects.
type PreflightFinding struct {
	Severity    string `json:"severity"`
	Category    string `json:"category"`
	Observation string `json:"observation"`
	// Quote empty answers with the prompt's first line, a quote that locates.
	Quote string `json:"quote"`
}

// GuideFinding is a scripted writing-guide finding, marshaled in the shape
// the real guide parser expects.
type GuideFinding struct {
	Reasoning string `json:"reasoning"`
	Axis      string `json:"axis"`
	Quote     string `json:"quote"`
	Repair    string `json:"repair"`
	Severity  string `json:"severity"`
}

// LLMScript scripts the runtime's LLM runner per purpose and counts calls,
// so "the guide ran once" is asserted on real runner invocations instead of
// a faked op. Fields may be changed between calls; a nil findings slice
// scripts a clean pass.
type LLMScript struct {
	mu                sync.Mutex
	calls             map[llm.Purpose]int
	prompts           map[llm.Purpose][]llm.Request
	PreflightFindings []PreflightFinding
	GuideFindings     []GuideFinding
	// DuringPreflight runs inside every pre-flight call, before it answers:
	// the point to land an entry between a capture's confirm and its write.
	DuringPreflight func()
	// PreflightErr, when set, fails every pre-flight call with it.
	PreflightErr error
	Title        string
	Summary      string
}

// Prompts returns the requests the runner ran for the purpose, in order.
func (s *LLMScript) Prompts(purpose llm.Purpose) []llm.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]llm.Request(nil), s.prompts[purpose]...)
}

// Calls returns how often the runner ran for the purpose.
func (s *LLMScript) Calls(purpose llm.Purpose) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[purpose]
}

var scriptIdentity = llm.Identity{Provider: "proctest", Model: "scripted"}

func (s *LLMScript) Run(_ context.Context, request llm.Request) (llm.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls == nil {
		s.calls = map[llm.Purpose]int{}
	}
	s.calls[request.Purpose]++
	if s.prompts == nil {
		s.prompts = map[llm.Purpose][]llm.Request{}
	}
	s.prompts[request.Purpose] = append(s.prompts[request.Purpose], request)
	switch request.Purpose {
	case llm.PurposeSummarize:
		return marshalAnswer(map[string]string{"title": s.Title, "summary": s.Summary})
	case llm.PurposeTitle:
		return marshalAnswer(map[string]string{"title": s.Title})
	case llm.PurposePreflight:
		if s.DuringPreflight != nil {
			s.DuringPreflight()
		}
		if s.PreflightErr != nil {
			return llm.Result{}, s.PreflightErr
		}
		return marshalFindings(locatedFindings(s.PreflightFindings, request.UserPrompt))
	case llm.PurposeWritingGuide:
		return marshalFindings(s.GuideFindings)
	default:
		return llm.Result{}, fmt.Errorf("proctest: unscripted LLM purpose %q", request.Purpose)
	}
}

// Embedder is a fake embedder answering each text with the same unit vector
// and recording it, or failing with Err.
type Embedder struct {
	Err   error
	mu    sync.Mutex
	texts []string
}

func (e *Embedder) Embed(_ context.Context, req embed.Request) (embed.Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.Err != nil {
		return embed.Result{}, e.Err
	}
	e.texts = append(e.texts, req.Texts...)
	vectors := make([][]float32, len(req.Texts))
	for i := range vectors {
		vectors[i] = []float32{1, 0, 0, 0}
	}
	return embed.Result{Vectors: vectors}, nil
}

func (e *Embedder) Fingerprint() string { return "fake/v1/4" }

// Texts returns the texts embedded so far, in order.
func (e *Embedder) Texts() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.texts...)
}

func marshalAnswer(answer map[string]string) (llm.Result, error) {
	data, err := json.Marshal(answer)
	if err != nil {
		return llm.Result{}, err
	}
	return llm.Result{Text: string(data), Identity: scriptIdentity}, nil
}

func locatedFindings(findings []PreflightFinding, prompt string) []PreflightFinding {
	if findings == nil {
		return nil
	}
	first, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	out := slices.Clone(findings)
	for i := range out {
		if out[i].Quote == "" {
			out[i].Quote = first
		}
	}
	return out
}

func marshalFindings[F any](findings []F) (llm.Result, error) {
	if findings == nil {
		findings = []F{}
	}
	output, err := json.Marshal(map[string]any{"findings": findings})
	return llm.Result{Text: string(output), Identity: scriptIdentity}, err
}

// MustTopics parses topic labels into the typed paths a fixture entry
// carries; fixtures are static, so a bad label is a programming error.
func MustTopics(labels ...string) []model.TopicPath {
	topics := make([]model.TopicPath, 0, len(labels))
	for _, label := range labels {
		path, err := model.ParseTopicPath(label)
		if err != nil {
			panic(err)
		}
		topics = append(topics, path)
	}
	return topics
}

// WriteEntry writes one fixture entry into the graph dir at its ID-derived
// path, rendered by the production serializer exactly as the write handler
// persists it — usable before NewWorld and mid-test (reads snapshot per
// call, so later reads see it).
func WriteEntry(t *testing.T, graphDir string, e *model.Entry) {
	t.Helper()
	WriteRawEntry(t, graphDir, e.ID, model.FormatFrontmatter(e)+"\n"+e.Content+"\n")
}

// WriteRawEntry writes entry content verbatim for shapes the Entry struct
// does not model.
func WriteRawEntry(t *testing.T, graphDir, id, content string) {
	t.Helper()
	rel, err := model.IDToRelPath(id)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(graphDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

type config struct {
	graphDir    string
	participant string
	entries     []*model.Entry
	branchDirs  map[string]string
	finalizers  []sdd.MutationFinalizer
	dialogue    sdd.Dialogue
	grounding   sdd.GroundingPolicy
	verifier    sdd.VerifierPolicy
	window      *sdd.ModelWindow
	launcher    sdd.DelegateLauncher
	clock       sdd.Clock
	checkout    fs.FS
	hooks       sdd.HookCommands
	relevance   sdd.RelevanceStore
	proofs      sdd.ProofStore
	prefilter   sdd.Prefilter
	ranking     sdd.Ranking
	events      sdd.EventStore
	embedder    embed.Embedder
	searchIndex sdd.SearchIndexStore
	noEmbedder  bool
	staged      func(sdd.StagedBlobStore) sdd.StagedBlobStore
}

// Option configures NewWorld.
type Option func(*config)

// WithGraphDir uses an existing graph dir instead of a fresh temp dir —
// e.g. to reopen the same stores as an earlier world (restart scenarios).
func WithGraphDir(dir string) Option { return func(c *config) { c.graphDir = dir } }

// WithEntries writes fixture entries before the stores open.
func WithEntries(entries ...*model.Entry) Option {
	return func(c *config) { c.entries = append(c.entries, entries...) }
}

// WithParticipant sets the resolved participant (default Christopher).
func WithParticipant(name string) Option { return func(c *config) { c.participant = name } }

// WithAutonomousDialogue opens every session of the world in the auto
// dialogue mode.
func WithAutonomousDialogue() Option {
	return func(c *config) { c.dialogue = sdd.Dialogue{Mode: "auto", Source: "config.local.yaml"} }
}

// WithAssistedDialogue opens every session of the world in the assisted
// dialogue mode.
func WithAssistedDialogue() Option {
	return func(c *config) { c.dialogue = sdd.Dialogue{Mode: "assisted", Source: "config.local.yaml"} }
}

// WithGroundingEnforced turns grounding enforcement on for the world's project.
func WithGroundingEnforced() Option {
	return func(c *config) { c.grounding.Enforce = true }
}

// WithVerifier sets the world project's draft verifier policy, with a model
// window of window tokens and an answer reserve of reserve; a zero window
// leaves the runtime without one.
func WithVerifier(policy sdd.VerifierPolicy, window, reserve int) Option {
	return func(c *config) {
		c.verifier = policy
		if window > 0 {
			c.window = &sdd.ModelWindow{Tokens: window, OutputReserve: reserve}
		}
	}
}

// WithDelegateLauncher makes the world's application launch delegates
// through launcher, as a composition with headless launches does.
func WithDelegateLauncher(launcher sdd.DelegateLauncher) Option {
	return func(c *config) { c.launcher = launcher }
}

// WithClock makes clock the world's time source.
func WithClock(clock sdd.Clock) Option {
	return func(c *config) { c.clock = clock }
}

// WithCheckout gives the world's project a checkout the deep verifier's
// weighing rule and its findings look cited paths up in.
func WithCheckout(checkout fs.FS) Option {
	return func(c *config) { c.checkout = checkout }
}

// WithGrounding sets the world project's whole grounding policy.
func WithGrounding(policy sdd.GroundingPolicy) Option {
	return func(c *config) { c.grounding = policy }
}

// WithRelevance gives the world's project a relevance verdict ledger.
func WithRelevance(store sdd.RelevanceStore) Option {
	return func(c *config) { c.relevance = store }
}

// WithProofs gives the world's project a store of proof records.
func WithProofs(store sdd.ProofStore) Option {
	return func(c *config) { c.proofs = store }
}

// WithEvents gives the world's project an event store.
func WithEvents(store sdd.EventStore) Option {
	return func(c *config) { c.events = store }
}

// WithEmbedder gives the world's project an embedding model over an
// in-memory search index in place of flatEmbedder.
func WithEmbedder(embedder embed.Embedder) Option {
	return func(c *config) { c.embedder = embedder }
}

// WithoutEmbedder leaves the world's project without an embedding model.
func WithoutEmbedder() Option {
	return func(c *config) { c.noEmbedder = true }
}

// flatEmbedder gives every text the same vector, so a search by meaning
// lists every entry and no entry is nearer the draft than another.
var flatEmbedder = embed.EmbedderFunc{Space: "test:flat", Run: func(_ context.Context, request embed.Request) (embed.Result, error) {
	result := embed.Result{Identity: llm.Identity{Provider: "test", Model: "flat"}}
	for range request.Texts {
		result.Vectors = append(result.Vectors, []float32{1, 0})
	}
	return result, nil
}}

// WithPrefilter gives the world's project a relevance scorer.
func WithPrefilter(prefilter sdd.Prefilter) Option {
	return func(c *config) { c.prefilter = prefilter }
}

// WithRanking gives the world's project the deep reading's ranking.
func WithRanking(ranking sdd.Ranking) Option {
	return func(c *config) { c.ranking = ranking }
}

// WithStagedStore has the application work on view's view of the world's
// staged store; World.Staged stays the store itself.
func WithStagedStore(view func(sdd.StagedBlobStore) sdd.StagedBlobStore) Option {
	return func(c *config) { c.staged = view }
}

// WithSearch sets up search by meaning over the embedder and index.
func WithSearch(embedder embed.Embedder, index sdd.SearchIndexStore) Option {
	return func(c *config) { c.embedder, c.searchIndex = embedder, index }
}

// WithFinalizers configures required completion after publication.
func WithFinalizers(finalizers ...sdd.MutationFinalizer) Option {
	return func(c *config) { c.finalizers = append(c.finalizers, finalizers...) }
}

// WithBranchDir registers an additional branch backed by its own graph dir —
// for procedures that route reads and writes by branch state (implementation's
// work branches). The default branch main stays on the world's GraphDir.
func WithBranchDir(branch, dir string) Option {
	return func(c *config) {
		if c.branchDirs == nil {
			c.branchDirs = map[string]string{}
		}
		c.branchDirs[branch] = dir
	}
}

// branchTargets acquires per-branch graph stores, falling back to the default
// branch's store for unknown branches. A branch dropped through
// World.DropBranch fails acquisition the way the local runtime fails a branch
// whose registered checkout is gone.
type branchTargets struct {
	fallback   sdd.GraphStore
	graphs     map[string]sdd.GraphStore
	finalizers []sdd.MutationFinalizer
	dropped    map[string]bool
}

func (b branchTargets) checkout(branch string) error {
	if b.dropped[branch] {
		return fmt.Errorf("sdd: mutation target branch %q must have exactly one registered checkout (found 0)", branch)
	}
	return nil
}

func (b branchTargets) Acquire(_ context.Context, target sdd.MutationTarget) (*sdd.AcquiredTarget, error) {
	if err := b.checkout(target.Branch); err != nil {
		return nil, err
	}
	graph, ok := b.graphs[target.Branch]
	if !ok {
		graph = b.fallback
	}
	return &sdd.AcquiredTarget{Target: target, Graph: graph, Finalizers: b.finalizers, Release: func() error { return nil }}, nil
}

func (b branchTargets) ValidateBranch(_ context.Context, target sdd.MutationTarget) error {
	return b.checkout(target.Branch)
}

type branchReadStore struct {
	sdd.GraphStore
	targets branchTargets
}

func (s branchReadStore) AcquireSnapshot(ctx context.Context, q sdd.SnapshotReadQuery) (*sdd.AcquiredSnapshot, error) {
	if q.Branch != "" {
		if err := s.targets.checkout(q.Branch); err != nil {
			return nil, err
		}
	}
	graph := s.targets.graphs[q.Branch]
	if graph == nil {
		graph = s.GraphStore
	}
	q.Branch = ""
	return graph.(sdd.SnapshotReader).AcquireSnapshot(ctx, q)
}

// World is one project: a real application over temp stores with a scripted
// LLM. GraphDir is the on-disk graph — real writes land there.
type World struct {
	App      *sdd.Application
	Identity sdd.RequestIdentity
	GraphDir string
	// StagedBlobDir holds the staged attachments, <subject>/<session>/ below.
	StagedBlobDir string
	// Staged is the staged store over StagedBlobDir.
	Staged *localadapter.FilesystemStagedBlobStore
	// Sessions is the session store the application appends to.
	Sessions sdd.SessionStore
	// SessionsDir holds the session logs Sessions writes, <session>.jsonl.
	SessionsDir string
	LLM         *LLMScript
	// GatherQuery and GatherTerms are the searches Session.Gather passes, as
	// an agent writes them for its capture's check.
	GatherQuery string
	GatherTerms []string
	// GatherTopics are the topics it lists: the fixture draft's and every
	// fixture entry's (fixtureTopics).
	GatherTopics []string
	// Rounds runs the rounds a world with a delegate launcher launches.
	Rounds *test.RoundProcesses

	options        sdd.ApplicationOptions
	runtimeOptions sdd.ProjectRuntimeOptions
	sessions       *test.ProcessSessions
	dropped        map[string]bool
}

// DropBranch removes a registered branch's checkout: from here every read,
// write and binding declaration on that branch fails as the local runtime
// fails a branch without a registered checkout — the host merged and deleted
// its work branch or worktree.
func (w *World) DropBranch(t *testing.T, branch string) {
	t.Helper()
	if w.dropped == nil {
		t.Fatalf("DropBranch(%q): the world registers no branches (use WithBranchDir)", branch)
	}
	w.dropped[branch] = true
}

// SetDialogue changes the dialogue mode the person's config sets, which a
// session follows from its next call.
func (w *World) SetDialogue(mode string) {
	w.options.Access.(*accessResolver).dialogue = sdd.Dialogue{Mode: mode, Source: "config.local.yaml"}
}

// SetVerifier restarts the world with policy as the project's verify config,
// as a server started anew after the config changed.
func (w *World) SetVerifier(t *testing.T, policy sdd.VerifierPolicy) {
	t.Helper()
	w.runtimeOptions.Verifier = policy
	w.Restart(t)
}

// SetParticipant changes the participant the person's config resolves to,
// which a session follows from its next call; "" unsets it.
func (w *World) SetParticipant(name string) {
	w.options.Access.(*accessResolver).participant = name
}

type accessResolver struct {
	// runtime is swapped by Restart while the application it replaces may
	// still read it.
	runtime     atomic.Pointer[sdd.ProjectRuntime]
	participant string
	dialogue    sdd.Dialogue
}

func (r *accessResolver) ResolveDialogue(context.Context, sdd.Principal, sdd.ProjectID) (sdd.Dialogue, error) {
	return r.dialogue, nil
}

func (r *accessResolver) ResolvePrincipal(_ context.Context, identity sdd.RequestIdentity) (sdd.Principal, error) {
	return sdd.Principal{Subject: identity.Subject}, nil
}

func (r *accessResolver) ResolveParticipant(context.Context, sdd.Principal, sdd.ProjectID) (string, error) {
	return r.participant, nil
}

func (r *accessResolver) ListProjects(context.Context, sdd.Principal) (sdd.ProjectList, error) {
	return sdd.ProjectList{Projects: []sdd.ProjectSummary{{ProjectRef: r.runtime.Load().Project(), CanRead: true, CanWrite: true, State: sdd.ProjectReady}}}, nil
}

func (r *accessResolver) ResolveProject(context.Context, sdd.Principal, sdd.ProjectID, sdd.Access) (*sdd.ProjectRuntime, error) {
	return r.runtime.Load(), nil
}

func (*accessResolver) AuthorizeSession(ctx context.Context, request sdd.SessionAccessRequest) error {
	return sdd.OwnerOnly(ctx, request)
}

func (*accessResolver) ResolveDependency(context.Context, sdd.Principal, sdd.ProjectID, sdd.RepoID) (*sdd.ProjectRuntime, error) {
	return nil, nil
}

// NewWorld builds the world: fixture entries written, filesystem stores over
// temp dirs, real project runtime, real application.
func NewWorld(t *testing.T, opts ...Option) *World {
	t.Helper()
	cfg := config{participant: "Christopher"}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.graphDir == "" {
		cfg.graphDir = t.TempDir()
	}
	for _, entry := range cfg.entries {
		WriteEntry(t, cfg.graphDir, entry)
	}

	graph, err := localadapter.NewFilesystemGraphStore(localadapter.FilesystemGraphStoreOptions{Project: "proctest", GraphDir: cfg.graphDir, Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	sessionsDir := t.TempDir()
	sessions, err := localadapter.NewFilesystemSessionStoreAt(sessionsDir)
	if err != nil {
		t.Fatal(err)
	}
	stagedBlobDir := t.TempDir()
	blobs, err := localadapter.NewFilesystemStagedBlobStoreAt(stagedBlobDir)
	if err != nil {
		t.Fatal(err)
	}
	script := &LLMScript{Title: "generated fixture title", Summary: "A generated summary."}
	options := sdd.ProjectRuntimeOptions{
		Project: sdd.ProjectRef{ID: "proctest"}, DefaultBranch: "main",
		Graph: graph, LLM: script, Finalizers: cfg.finalizers, Grounding: cfg.grounding, Verifier: cfg.verifier, Checkout: cfg.checkout,
		Hooks: cfg.hooks, Relevance: cfg.relevance, Proofs: cfg.proofs, Prefilter: cfg.prefilter, Ranking: cfg.ranking, Events: cfg.events,
	}
	if cfg.window != nil {
		window := *cfg.window
		options.Window = func(context.Context) (sdd.ModelWindow, error) { return window, nil }
	}
	if !cfg.noEmbedder {
		if cfg.embedder == nil {
			cfg.embedder = flatEmbedder
		}
		options.Embedder, options.SearchIndex = cfg.embedder, localadapter.NewMemorySearchIndexStore()
		if cfg.searchIndex != nil {
			options.SearchIndex = cfg.searchIndex
		}
		options.RuneCap = func(context.Context) (int, error) { return 512, nil }
	}
	var dropped map[string]bool
	if len(cfg.branchDirs) > 0 {
		dropped = map[string]bool{}
		targets := branchTargets{fallback: graph, graphs: map[string]sdd.GraphStore{"main": graph}, finalizers: cfg.finalizers, dropped: dropped}
		for branch, dir := range cfg.branchDirs {
			store, err := localadapter.NewFilesystemGraphStore(localadapter.FilesystemGraphStoreOptions{Project: "proctest", GraphDir: dir, Branch: branch})
			if err != nil {
				t.Fatal(err)
			}
			targets.graphs[branch] = store
		}
		options.Targets = targets
		options.Graph = branchReadStore{GraphStore: graph, targets: targets}
		options.Branches = targets
	}
	runtime, err := sdd.NewProjectRuntime(options)
	if err != nil {
		t.Fatal(err)
	}
	world := &World{Identity: sdd.RequestIdentity{Subject: "tester"}, GraphDir: cfg.graphDir, StagedBlobDir: stagedBlobDir, Staged: blobs, Sessions: sessions, SessionsDir: sessionsDir, LLM: script, GatherQuery: "the fixture graph", GatherTerms: []string{"fixture"}, GatherTopics: fixtureTopics(cfg.entries), dropped: dropped, runtimeOptions: options}
	resolver := &accessResolver{participant: cfg.participant, dialogue: cfg.dialogue}
	resolver.runtime.Store(runtime)
	var staged sdd.StagedBlobStore = blobs
	if cfg.staged != nil {
		staged = cfg.staged(blobs)
	}
	world.options = sdd.ApplicationOptions{
		Access: resolver, Sessions: sessions, StagedBlobs: staged, DelegateLauncher: cfg.launcher, Clock: cfg.clock,
	}
	if cfg.launcher != nil {
		world.Rounds = test.NewRoundProcesses(t)
		world.options.RoundProcesses = world.Rounds
		world.Rounds.Runs(world.options, world.Identity)
	}
	world.Restart(t)
	return world
}

// Restart replaces the world's application and project runtime with fresh
// ones over the same stores, as a server that started anew, holding nothing
// in memory; the application it replaces writes nothing more.
func (w *World) Restart(t *testing.T) {
	t.Helper()
	if w.sessions != nil {
		w.sessions.Kill()
		runtime, err := sdd.NewProjectRuntime(w.runtimeOptions)
		if err != nil {
			t.Fatal(err)
		}
		w.options.Access.(*accessResolver).runtime.Store(runtime)
	}
	w.sessions = &test.ProcessSessions{SessionStore: w.options.Sessions}
	options := w.options
	options.Sessions = w.sessions
	application, err := sdd.NewApplication(options)
	if err != nil {
		t.Fatal(err)
	}
	w.App = application
}

// Session wraps one workflow session on the world.
type Session struct {
	World *World
	WF    *sdd.WorkflowSession
	ID    sdd.SessionID
	// Client is the MCP client this wrapper attached as, which its starts
	// name.
	Client string
}

// Open opens a fresh workflow session; connID names the client for the
// attachment stamp.
func (w *World) Open(t *testing.T, connID string) *Session {
	t.Helper()
	workflow, serve, err := w.App.OpenWorkflow(t.Context(), w.Identity, "proctest", sdd.WorkflowOpenRequest{ClientName: connID})
	if err != nil {
		t.Fatal(err)
	}
	return &Session{World: w, WF: workflow, ID: serve.Session, Client: connID}
}

// Resume loads a session by ID from another client, as a re-attached or
// restarted client would.
func (w *World) Resume(t *testing.T, sessionID sdd.SessionID, connID string) (*Session, sdd.WorkflowResumeResult) {
	t.Helper()
	workflow, result, err := w.App.ResumeWorkflow(t.Context(), w.Identity, sdd.WorkflowResumeRequest{
		SessionID: sessionID, ClientName: connID,
	})
	if err != nil {
		t.Fatal(err)
	}
	session := &Session{World: w, WF: workflow, ID: sessionID, Client: connID}
	for i := range result.Open {
		if _, err := session.deliver(t, &result.Open[i], nil); err != nil {
			t.Fatal(err)
		}
	}
	return session, result
}

// Start starts a procedure instance; params may seed declared params and state.
func (s *Session) Start(t *testing.T, canonical string, params map[string]any) *sdd.WorkflowServe {
	t.Helper()
	serve, err := s.StartErr(t, canonical, params)
	if err != nil {
		t.Fatal(err)
	}
	return serve
}

// StartErr is Start for tests asserting the failure.
func (s *Session) StartErr(t *testing.T, canonical string, params map[string]any) (*sdd.WorkflowServe, error) {
	t.Helper()
	serve, err := s.WF.Start(t.Context(), s.World.Identity, sdd.WorkflowStartRequest{Canonical: canonical, Params: params, ClientName: s.Client})
	return s.deliver(t, serve, err)
}

// Stage places bytes in the session's staged scratch and returns the handle.
func (s *Session) Stage(t *testing.T, filename string, content []byte) string {
	t.Helper()
	return s.StageFile(t, filename, content).Handle
}

// StageFile is Stage returning the whole staging answer.
func (s *Session) StageFile(t *testing.T, filename string, content []byte) sdd.StagedFile {
	t.Helper()
	staged, err := s.StageErr(t, filename, content)
	if err != nil {
		t.Fatal(err)
	}
	return staged
}

// StageFrom stages the file at path, which the session reads again before a
// playback confirm.
func (s *Session) StageFrom(t *testing.T, filename, path string) string {
	t.Helper()
	staged, err := s.StageItem(t, sdd.StageItem{Name: filename, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	return staged.Handle
}

// StageErr is Stage for tests asserting the failure.
func (s *Session) StageErr(t *testing.T, filename string, content []byte) (sdd.StagedFile, error) {
	t.Helper()
	return s.StageItem(t, sdd.StageItem{Name: filename, Content: content})
}

// StageItem stages one file of any source.
func (s *Session) StageItem(t *testing.T, item sdd.StageItem) (sdd.StagedFile, error) {
	t.Helper()
	staged, err := s.StageItems(t, item)
	if err != nil {
		return sdd.StagedFile{}, err
	}
	return staged.Files[0], nil
}

// StageItems stages items in one call, answering the staged files and the
// dispatches the call owes.
func (s *Session) StageItems(t *testing.T, items ...sdd.StageItem) (sdd.StageResult, error) {
	t.Helper()
	return s.WF.StageAttachments(t.Context(), s.World.Identity, items)
}

// StartChild starts a procedure under a spawning parent, so a dispatch seed
// recorded on the parent's answered junction applies to the new instance.
func (s *Session) StartChild(t *testing.T, canonical string, params map[string]any, parent string) *sdd.WorkflowServe {
	t.Helper()
	serve, err := s.WF.Start(t.Context(), s.World.Identity, sdd.WorkflowStartRequest{Canonical: canonical, Params: params, Parent: parent, ClientName: s.Client})
	serve, err = s.deliver(t, serve, err)
	if err != nil {
		t.Fatal(err)
	}
	return serve
}

// StartChildErr starts a procedure under a spawning parent and returns the
// error a refused start or launch gives.
func (s *Session) StartChildErr(t *testing.T, canonical string, params map[string]any, parent string) (*sdd.WorkflowServe, error) {
	t.Helper()
	serve, err := s.WF.Start(t.Context(), s.World.Identity, sdd.WorkflowStartRequest{Canonical: canonical, Params: params, Parent: parent, ClientName: s.Client})
	return s.deliver(t, serve, err)
}

// Report sends state fields to the instance's current step.
func (s *Session) Report(t *testing.T, instance string, fields map[string]any) *sdd.WorkflowServe {
	t.Helper()
	serve, err := s.ReportErr(t, instance, fields)
	if err != nil {
		t.Fatal(err)
	}
	return serve
}

// ReportErr is Report for tests asserting the failure.
func (s *Session) ReportErr(t *testing.T, instance string, fields map[string]any) (*sdd.WorkflowServe, error) {
	t.Helper()
	serve, err := s.WF.Advance(t.Context(), s.World.Identity, sdd.WorkflowAdvanceRequest{Instance: instance, Report: fields})
	return s.deliver(t, serve, err)
}

// Answer answers the pending chooser.
func (s *Session) Answer(t *testing.T, instance, chooser, choice string, fields map[string]any, userWords string) *sdd.WorkflowServe {
	t.Helper()
	serve, err := s.AnswerErr(t, instance, chooser, choice, fields, userWords)
	if err != nil {
		t.Fatal(err)
	}
	return serve
}

// AnswerErr is Answer for tests asserting the failure.
func (s *Session) AnswerErr(t *testing.T, instance, chooser, choice string, fields map[string]any, userWords string) (*sdd.WorkflowServe, error) {
	t.Helper()
	report := map[string]any{"chooser": chooser, "choice": choice}
	if fields != nil {
		report["fields"] = fields
	}
	if userWords != "" {
		report["userWords"] = userWords
	}
	serve, err := s.WF.Advance(t.Context(), s.World.Identity, sdd.WorkflowAdvanceRequest{Instance: instance, Report: report})
	return s.deliver(t, serve, err)
}

// deliver records the playback a returned serve carries, as the MCP server
// does once its response is complete.
func (s *Session) deliver(t *testing.T, serve *sdd.WorkflowServe, err error) (*sdd.WorkflowServe, error) {
	t.Helper()
	if err != nil || serve == nil {
		return serve, err
	}
	return serve, s.WF.RecordPlayback(t.Context(), s.World.Identity, serve, serve.Base)
}

// Decide answers a delegable chooser the agent decides itself in an
// autonomous session, carrying its reason.
func (s *Session) Decide(t *testing.T, instance, chooser, choice string, fields map[string]any, reason string) *sdd.WorkflowServe {
	t.Helper()
	serve, err := s.DecideErr(t, instance, chooser, choice, fields, reason)
	if err != nil {
		t.Fatal(err)
	}
	return serve
}

// DecideErr is Decide for tests asserting the failure.
func (s *Session) DecideErr(t *testing.T, instance, chooser, choice string, fields map[string]any, reason string) (*sdd.WorkflowServe, error) {
	t.Helper()
	report := map[string]any{"chooser": chooser, "choice": choice, "reason": reason}
	if fields != nil {
		report["fields"] = fields
	}
	serve, err := s.WF.Advance(t.Context(), s.World.Identity, sdd.WorkflowAdvanceRequest{Instance: instance, Report: report})
	return s.deliver(t, serve, err)
}

// Gather runs the grounding read inside instance, opening ids in full, as the
// MCP gather tool does, with the world's searches.
func (s *Session) Gather(t *testing.T, instance string, ids ...string) sdd.GatherResult {
	t.Helper()
	return s.gather(t, sdd.WorkflowGatherRequest{Instance: instance, IDs: ids, Query: s.World.GatherQuery, Terms: s.World.GatherTerms, Topics: s.World.GatherTopics})
}

// Open opens ids inside instance as an agent does by gather with ids alone:
// once the reading began, nothing else runs.
func (s *Session) Open(t *testing.T, instance string, ids ...string) sdd.GatherResult {
	t.Helper()
	return s.gather(t, sdd.WorkflowGatherRequest{Instance: instance, IDs: ids})
}

func (s *Session) gather(t *testing.T, request sdd.WorkflowGatherRequest) sdd.GatherResult {
	t.Helper()
	request.SyncMode = sdd.SearchSyncLocal
	result, err := s.WF.Gather(t.Context(), s.World.Identity, request)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// LogRead records a read into the session ledger, as the host's read tools do.
func (s *Session) LogRead(t *testing.T, tool string, full, summary []string) {
	t.Helper()
	if err := s.WF.LogRead(t.Context(), s.World.Identity, tool, full, summary); err != nil {
		t.Fatal(err)
	}
}

// RequireStep fails unless the serve sits at the step.
func RequireStep(t *testing.T, serve *sdd.WorkflowServe, step string) {
	t.Helper()
	if serve.Step != step {
		t.Fatalf("step = %q, want %q (status %s, missing %v, diagnostics %v)", serve.Step, step, serve.Status, serve.Missing, serve.Diagnostics)
	}
}

// RequireStatus fails unless the serve carries the status.
func RequireStatus(t *testing.T, serve *sdd.WorkflowServe, status string) {
	t.Helper()
	if serve.Status != status {
		t.Fatalf("status = %q, want %q (step %s)", serve.Status, status, serve.Step)
	}
}

// LoadEntry parses a written entry back from the world's graph dir.
func LoadEntry(t *testing.T, graphDir, id string) *model.Entry {
	t.Helper()
	rel, err := model.IDToRelPath(id)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(graphDir, filepath.FromSlash(rel))
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// ParseEntry derives type/layer/time from the filename, so hand it the
	// full ID (the on-disk basename is DD-HHmmss-… under YYYY/MM).
	entry, err := model.ParseEntry(id+".md", string(content))
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

// Refresh replays the session from its store, as every MCP call does, so a
// delegate's deliveries made through another replay are in view.
func (s *Session) Refresh(t *testing.T) {
	t.Helper()
	workflow, err := s.World.App.RefreshWorkflow(t.Context(), s.World.Identity, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.WF = workflow
}

// Delegate opens a delegate child session by the handle its dispatch
// carried, as the launched delegate does.
func (w *World) Delegate(t *testing.T, dispatch *sdd.WorkflowDispatch) *Session {
	t.Helper()
	workflow, err := w.App.RefreshWorkflow(t.Context(), w.Identity, dispatch.Session)
	if err != nil {
		t.Fatal(err)
	}
	return &Session{World: w, WF: workflow, ID: dispatch.Session}
}

// fixtureTopics are the topics a world's check lists by default: the
// fixture draft's, cli/ux, and every topic of the entries the world starts
// with, so a small fixture graph is listed whole, the draft reported or not.
func fixtureTopics(entries []*model.Entry) []string {
	topics := []string{"cli/ux"}
	for _, e := range entries {
		for _, topic := range e.Topics {
			if label := topic.String(); !slices.Contains(topics, label) {
				topics = append(topics, label)
			}
		}
	}
	return topics
}
