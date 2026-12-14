// Package gollm implements llm.Runner on top of github.com/teilomillet/gollm,
// providing a unified adapter for Anthropic API, OpenAI, Ollama, and other
// providers supported by gollm. This is the opt-in alternative to the
// claude-cli bridge; selected via the llm.provider config setting.
package gollm

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	upstream "github.com/teilomillet/gollm"
	upstreamllm "github.com/teilomillet/gollm/llm"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/llm"
)

// ErrAnswerCut marks a call the model ended at the output token cap. A
// reasoning model spends its thinking against that cap, so the answer comes
// back cut short or missing; llm.max_tokens raises or lifts the cap.
var ErrAnswerCut = errors.New("answer cut at the token cap")

// ErrNoAnswer marks a response the provider delivered whole, ended for a
// reason other than the cap, that carries no answer.
var ErrNoAnswer = errors.New("no answer")

// anthropicUncappedMaxTokens stands in for "no cap" on Anthropic, whose API
// requires max_tokens. It is the highest output limit every current Claude
// model accepts.
const anthropicUncappedMaxTokens = 32000

// Runner wraps a gollm client and adapts it to llm.Runner. When the provider
// is Anthropic, the SystemPrompt is passed with ephemeral cache control so
// the stable prefix is server-cached across calls in the same 5-minute
// window — a significant speedup for batch operations like
// sdd summarize --all.
type Runner struct {
	client   upstream.LLM
	provider string
	model    string
	variant  string
	useCache bool

	structured *structuredOutput

	// ollama sizes num_ctx per call: Ollama cuts a prompt longer than its
	// context without an error. gollm reads options from the client on every
	// attempt, so each num_ctx of each base client gets a client of its own
	// and calls of one size run side by side.
	ollama        bool
	ollamaMu      sync.Mutex
	ollamaClients map[ollamaKey]upstream.LLM
	formats       map[upstream.LLM]clientFormat
	build         clientFactory
}

// NewRunner constructs a gollm-backed Runner from an LLMConfig. Provider
// must be one of the gollm-supported providers (e.g. "anthropic", "openai",
// "ollama"). Returns a typed error when required config is missing (API
// key for remote providers).
func NewRunner(cfg model.LLMConfig) (*Runner, error) {
	if cfg.Provider == "" {
		return nil, fmt.Errorf("gollm: provider not configured")
	}
	if cfg.Model == "" {
		return nil, fmt.Errorf("gollm: model not configured for provider %q", cfg.Provider)
	}

	// Resolve the retry policy (provider-aware backoff lives in the gollm
	// fork). We previously forced SetMaxRetries(0) because gollm's stock
	// retry logged every attempt at WARN and flooded batch summarize; the
	// fork classifies transient vs permanent errors, honors server-provided
	// Retry-After, and logs attempts at Debug — so retries are now safe to
	// enable. gollm counts retries *after* the first attempt, hence -1.
	maxAttempts, baseDelay, maxDelay, err := cfg.Retry.Resolved()
	if err != nil {
		return nil, fmt.Errorf("gollm: %w", err)
	}

	maxTokens, err := outputCap(cfg)
	if err != nil {
		return nil, fmt.Errorf("gollm: %w", err)
	}

	cfgOpts := []upstream.ConfigOption{
		upstream.SetProvider(string(cfg.Provider)),
		upstream.SetModel(cfg.Model),
		upstream.SetMaxRetries(maxAttempts - 1),
		upstream.SetRetryDelay(baseDelay),
		upstream.SetMaxRetryDelay(maxDelay),
	}
	if maxTokens == 0 {
		cfgOpts = append(cfgOpts, upstream.SetNoMaxTokens())
	} else {
		cfgOpts = append(cfgOpts, upstream.SetMaxTokens(maxTokens))
	}

	// API key is required for remote providers.
	if needsAPIKey(string(cfg.Provider)) {
		key := cfg.APIKeys[string(cfg.Provider)]
		if key == "" {
			return nil, fmt.Errorf("gollm: api key missing for provider %q — run `sdd config set llm.api_keys.%s <key>`", cfg.Provider, cfg.Provider)
		}
		cfgOpts = append(cfgOpts, upstream.SetAPIKey(key))
	}

	// Ollama endpoint override. A key is optional: local deployments run
	// without one, Ollama Cloud (ollama.com) authenticates with it as a
	// Bearer token.
	if cfg.Provider == "ollama" {
		if cfg.OllamaEndpoint != "" {
			cfgOpts = append(cfgOpts, upstream.SetOllamaEndpoint(cfg.OllamaEndpoint))
		}
		if key := cfg.APIKeys["ollama"]; key != "" {
			cfgOpts = append(cfgOpts, upstream.SetAPIKey(key))
		}
	}

	if cfg.Endpoint != "" {
		switch cfg.Provider {
		case "openai":
			cfgOpts = append(cfgOpts, upstream.SetOpenAIEndpoint(cfg.Endpoint))
		case "anthropic":
			cfgOpts = append(cfgOpts, upstream.SetAnthropicEndpoint(cfg.Endpoint))
		}
	}

	// Enable Anthropic prompt caching — sends the anthropic-beta header so
	// cache_control blocks on system prompts are honored server-side.
	useCache := cfg.Provider == "anthropic"
	if useCache {
		cfgOpts = append(cfgOpts, upstream.SetEnableCaching(true))
	}

	// Timeout flows into gollm's HTTP client.
	if cfg.Timeout != "" {
		d, err := time.ParseDuration(cfg.Timeout)
		if err != nil {
			return nil, fmt.Errorf("gollm: parsing timeout %q: %w", cfg.Timeout, err)
		}
		cfgOpts = append(cfgOpts, upstream.SetTimeout(d))
	}

	params := requestParams(cfg)
	build := func(formatKey string, formatValue any) (upstream.LLM, error) {
		client, err := upstream.NewLLM(cfgOpts...)
		if err != nil {
			// gollm validates ollama by probing the endpoint; on failure it
			// reports a generic apikey validation error. Rewrap as a targeted
			// "unreachable" message so users see the actionable hint.
			if cfg.Provider == "ollama" && strings.Contains(err.Error(), "apikey") {
				endpoint := cfg.OllamaEndpoint
				if endpoint == "" {
					endpoint = "http://localhost:11434"
				}
				return nil, fmt.Errorf("gollm ollama: provider unreachable at %s (is Ollama running?)", endpoint)
			}
			return nil, fmt.Errorf("gollm: creating client: %w", err)
		}
		// Behaviour-affecting params go to the provider verbatim; gollm forwards
		// unknown option keys straight into the request body.
		for _, k := range sortedKeys(params) {
			client.SetOption(k, params[k])
		}
		if formatKey != "" {
			client.SetOption(formatKey, formatValue)
		}
		return client, nil
	}

	mode, err := model.ParseStructuredOutputMode(string(cfg.StructuredOutput))
	if err != nil {
		return nil, fmt.Errorf("gollm: %w", err)
	}
	runner := &Runner{
		provider:      cfg.Provider,
		model:         cfg.Model,
		variant:       canonicalVariant(params),
		useCache:      useCache,
		ollama:        cfg.Provider == "ollama",
		ollamaClients: map[ollamaKey]upstream.LLM{},
		formats:       map[upstream.LLM]clientFormat{},
		build:         build,
	}
	runner.client, err = runner.newClient("", nil)
	if err != nil {
		return nil, err
	}
	runner.structured, err = newStructuredOutput(cfg, mode, runner.newClient)
	if err != nil {
		return nil, err
	}
	return runner, nil
}

// clientFormat is the request-body option a client was built with.
type clientFormat struct {
	key   string
	value any
}

// ollamaKey names the Ollama client for calls of one num_ctx through one
// base client.
type ollamaKey struct {
	base upstream.LLM
	size int
}

// newClient builds a client carrying the format option; for Ollama it records
// the format, so the clients per num_ctx are built alike.
func (r *Runner) newClient(formatKey string, formatValue any) (upstream.LLM, error) {
	client, err := r.build(formatKey, formatValue)
	if err != nil || !r.ollama {
		return client, err
	}
	r.ollamaMu.Lock()
	defer r.ollamaMu.Unlock()
	r.formats[client] = clientFormat{key: formatKey, value: formatValue}
	return client, nil
}

// clientFor returns the client a call of req through base goes through: for
// Ollama one built like base and carrying the call's num_ctx, created on
// first use.
func (r *Runner) clientFor(base upstream.LLM, req llm.Request) (upstream.LLM, error) {
	if !r.ollama {
		return base, nil
	}
	key := ollamaKey{base: base, size: ollamaContextSize(req)}
	r.ollamaMu.Lock()
	defer r.ollamaMu.Unlock()
	if client, ok := r.ollamaClients[key]; ok {
		return client, nil
	}
	format := r.formats[base]
	client, err := r.build(format.key, format.value)
	if err != nil {
		return nil, err
	}
	client.SetOption("options", map[string]any{"num_ctx": key.size})
	r.ollamaClients[key] = client
	return client, nil
}

// outputCap is the max_tokens a call carries, 0 sending none.
func outputCap(cfg model.LLMConfig) (int, error) {
	maxTokens, err := cfg.ResolvedMaxTokens()
	if err != nil {
		return 0, err
	}
	if maxTokens == 0 && cfg.Provider == "anthropic" {
		return anthropicUncappedMaxTokens, nil
	}
	return maxTokens, nil
}

// canonicalVariant renders the behaviour-affecting params as a stable label —
// sorted key=value pairs — so the same configuration always groups to the same
// row across runs and machines.
func canonicalVariant(params map[string]string) string {
	if len(params) == 0 {
		return ""
	}
	parts := make([]string, 0, len(params))
	for _, k := range sortedKeys(params) {
		parts = append(parts, k+"="+params[k])
	}
	return strings.Join(parts, ",")
}

func sortedKeys(params map[string]string) []string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// identity names the configured provider and model. Both are known at
// construction, so they attribute a call whatever the response turns out to be.
func (r *Runner) identity() llm.Identity {
	return llm.Identity{Provider: r.provider, Model: r.model, Variant: r.variant}
}

// Run sends the request to the underlying gollm client. When caching is
// enabled (Anthropic), the SystemPrompt is tagged ephemeral so the server
// caches the prefix. Other providers ignore the cache hint but still see
// the split system/user message pair. A ResponseSchema goes to the provider's
// native structured output, or to json_object mode as llm.structured_output
// selects. Failures carry the identity through the typed llm.Error so they
// measure like successes.
func (r *Runner) Run(ctx context.Context, req llm.Request) (llm.Result, error) {
	if len(req.ResponseSchema) == 0 {
		return r.generate(ctx, r.client, req)
	}
	return r.structured.run(ctx, r, req)
}

func (r *Runner) generate(ctx context.Context, client upstream.LLM, req llm.Request, genOpts ...upstreamllm.GenerateOption) (llm.Result, error) {
	var opts []upstream.PromptOption
	if req.SystemPrompt != "" {
		cacheType := upstream.CacheType("")
		if r.useCache {
			cacheType = upstream.CacheTypeEphemeral
		}
		opts = append(opts, upstream.WithSystemPrompt(req.SystemPrompt, cacheType))
	}

	prompt := upstream.NewPrompt(req.UserPrompt, opts...)

	client, err := r.clientFor(client, req)
	if err != nil {
		return llm.Result{}, &llm.Error{Identity: r.identity(), Err: err}
	}
	resp, err := client.GenerateWithUsage(ctx, prompt, genOpts...)
	if err != nil {
		var noAnswer *upstreamllm.NoAnswerError
		if errors.As(err, &noAnswer) {
			err = incompleteAnswer(noAnswer.Truncated(), noAnswer.FinishReason, noAnswer.Usage, "")
		}
		return llm.Result{}, r.fault(ctx, err)
	}
	if resp.Truncated() {
		return llm.Result{}, r.fault(ctx, incompleteAnswer(true, resp.FinishReason, resp.Usage, resp.Content))
	}

	return llm.Result{Text: resp.Content, Identity: r.identity(), Usage: usageFromResponse(resp.Usage)}, nil
}

// incompleteAnswer reports an answer the model cut or never gave, with what it
// spent reasoning, so a cap reads apart from a provider fault.
func incompleteAnswer(cut bool, finishReason string, usage *upstream.Usage, content string) error {
	reasoning := 0
	if usage != nil {
		reasoning = usage.ReasoningTokens
	}
	sentinel := ErrNoAnswer
	if cut {
		sentinel = ErrAnswerCut
	}
	return fmt.Errorf("%w: finish_reason=%s, reasoning %d tokens, content %d chars", sentinel, finishReason, reasoning, utf8.RuneCountInString(content))
}

// fault wraps a failed call in the typed llm.Error carrying the identity.
func (r *Runner) fault(ctx context.Context, err error) error {
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("gollm %s: timed out: %w", r.provider, ctx.Err())
	} else {
		err = fmt.Errorf("gollm %s: %w", r.provider, err)
	}
	return &llm.Error{Identity: r.identity(), Err: err}
}

// usageFromResponse maps a gollm Response.Usage into the common llm.Usage.
// It prefers the Anthropic-style input/output counts and falls back to the
// OpenAI-style prompt/completion counts. Zero when the provider reported no
// usage — Ollama reports its counts as prompt_eval_count and eval_count,
// outside the usage object the fork's parser reads — which costs only the
// token figures now that identity travels on the Result.
func usageFromResponse(u *upstream.Usage) llm.Usage {
	if u == nil {
		return llm.Usage{}
	}
	in := u.InputTokens
	if in == 0 {
		in = u.PromptTokens
	}
	out := u.OutputTokens
	if out == 0 {
		out = u.CompletionTokens
	}
	return llm.Usage{
		InputTokens:       in,
		OutputTokens:      out,
		CacheReadTokens:   u.CacheReadInputTokens,
		CacheCreateTokens: u.CacheCreationInputTokens,
		CostUSD:           u.CostUSD,
	}
}

// jsonObjectOption is the request-body key asking the provider for any JSON
// object, for json_object mode. An empty key means the provider has no such
// mode and the instruction in the system prompt carries the request alone.
func jsonObjectOption(provider string) (string, any) {
	switch provider {
	case "openai":
		return "response_format", map[string]any{"type": "json_object"}
	case "ollama":
		return "format", "json"
	default:
		return "", nil
	}
}

// needsAPIKey reports whether the provider requires an API key configured
// in APIKeys. Local providers (ollama) do not.
func needsAPIKey(provider string) bool {
	switch provider {
	case "ollama":
		return false
	default:
		return true
	}
}

// ollamaOutputReserve is the answer room an Ollama call's num_ctx keeps
// beside its prompt, in tokens.
const ollamaOutputReserve = 8192

// ollamaMinContext is the smallest num_ctx an Ollama call carries.
const ollamaMinContext = 16384

// ollamaContextSize is the num_ctx an Ollama call carries: the prompt at 3
// characters a token plus the answer reserve, rounded up to a power of two.
// Ollama reloads the model when num_ctx changes, so calls of similar size
// share one value.
func ollamaContextSize(req llm.Request) int {
	need := (len(req.SystemPrompt)+len(req.UserPrompt))/3 + 1 + ollamaOutputReserve
	size := ollamaMinContext
	for size < need {
		size *= 2
	}
	return size
}
