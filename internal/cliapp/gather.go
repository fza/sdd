package cliapp

import (
	"context"
	"fmt"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/model"
	sdd "github.com/networkteam/sdd/pkg/application"
)

// gatherCmd prints the grounding serve of a draft. It never cuts or points,
// and its reading credits no capture: only an engine capture's own gather
// grounds it.
func gatherCmd() *cli.Command {
	return &cli.Command{
		Name:      "gather",
		Usage:     "Print the grounding reading of a draft: a search with its own text, your searches and its topic listings",
		ArgsUsage: "[entry-id...]",
		Flags: append(embeddingFlags(),
			&cli.StringFlag{Name: "draft", Usage: "Draft text, searched by meaning as it stands"},
			&cli.StringFlag{Name: "draft-file", Usage: "File holding the draft text"},
			&cli.StringSliceFlag{Name: "topic", Usage: "A draft topic label, listed in full (repeatable)"},
			&cli.StringFlag{Name: "query", Aliases: []string{"q"}, Usage: "Search phrase, searched by meaning beside the draft's text"},
			&cli.StringSliceFlag{Name: "term", Aliases: []string{"t"}, Usage: "Keyword term, matched as whole words; one search each (repeatable)"},
			&cli.StringFlag{Name: "subject", Usage: "An existing entry the reading grounds: its text and topics stand in for the draft's"},
		),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			draft := cmd.String("draft")
			if path := cmd.String("draft-file"); path != "" {
				if draft != "" {
					return fmt.Errorf("pass --draft or --draft-file, not both")
				}
				content, err := os.ReadFile(path)
				if err != nil {
					return fmt.Errorf("reading %s: %w", path, err)
				}
				draft = string(content)
			}
			application, project, identity, err := localApplication(ctx, cmd)
			if err != nil {
				return err
			}
			result, err := application.Gather(ctx, identity, project, sdd.GatherRequest{
				SyncMode: sdd.SearchSyncAll, Draft: draft, Topics: cmd.StringSlice("topic"),
				IDs: cmd.Args().Slice(), Query: cmd.String("query"), Terms: cmd.StringSlice("term"), Subject: cmd.String("subject"),
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.Writer, result.Text)
			return err
		},
	}
}

// refuseUngroundedNew refuses a direct `sdd new` under grounding enforcement: the
// CLI holds no capture whose reading the gate could judge, so the write goes
// through the engine capture, or records its bypass. A dry run writes nothing
// and actor and role drafts are exempt.
func refuseUngroundedNew(cfg *model.PerRepoConfig, ncmd *command.NewEntryCmd) error {
	kind := ncmd.Kind
	if kind == "" {
		kind = model.DefaultKindForType(ncmd.Type)
	}
	var block model.VerifyConfig
	if cfg != nil {
		block = cfg.Verify
	}
	mode := block.ModeFor(kind)
	enforce, _ := mode.Settings()
	if !enforce || ncmd.SkipGrounding || ncmd.DryRun || model.GroundingExemptKind(kind) {
		return nil
	}
	return fmt.Errorf("verify.mode %s enforces grounding, so sdd new does not write a %s directly: capture it through the engine (start_procedure capture over the MCP server), whose gather reading the gate judges, or pass --skip-grounding to write it with grounding: skipped and confidence low", mode, kind)
}

// groundingPolicy is the resolved grounding part of cfg's verify block.
func groundingPolicy(cfg *model.PerRepoConfig) sdd.GroundingPolicy {
	var block model.VerifyConfig
	if cfg != nil {
		block = cfg.Verify
	}
	enforce, _ := block.ResolvedMode().Settings()
	return sdd.GroundingPolicy{Enforce: enforce}
}

func verifierPolicy(cfg *model.PerRepoConfig) sdd.VerifierPolicy {
	var block model.VerifyConfig
	if cfg != nil {
		block = cfg.Verify
	}
	policy := block.VerifierPolicy()
	kinds, stricter := map[string]string{}, map[string][]string{}
	for _, kind := range append(model.SignalKindValues(), model.DecisionKindValues()...) {
		kinds[string(kind)] = string(block.ModeFor(kind))
		for _, other := range block.StricterKinds(kind) {
			stricter[string(kind)] = append(stricter[string(kind)], string(other))
		}
	}
	return sdd.VerifierPolicy{
		Mode: string(policy.Mode), Skip: string(policy.Skip), Kinds: kinds, StricterKinds: stricter,
	}
}
