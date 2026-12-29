package cliapp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/networkteam/sdd/internal/llm/claude"
)

// childrenKillWait bounds how long serve waits for the claude CLI calls it
// killed to return.
const childrenKillWait = 3 * time.Second

// withServedChildren runs a serve action and kills the claude CLI calls it
// left running, each with its process group, which would outlive serve.
func withServedChildren(action cli.ActionFunc) cli.ActionFunc {
	return func(ctx context.Context, cmd *cli.Command) error {
		children := claude.NewChildren()
		actionErr := action(claude.WithChildren(ctx, children), cmd)

		killCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), childrenKillWait)
		defer cancel()
		err := children.Kill(killCtx)
		if err != nil {
			return errors.Join(actionErr, fmt.Errorf("killing the claude CLI calls still running: %w", err))
		}
		return actionErr
	}
}
