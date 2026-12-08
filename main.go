// Command agents runs an AI coding agent headless inside a CircleCI job, with
// the job's own API key.
package main

import (
	"context"
	"errors"

	"github.com/alecthomas/kong"

	"github.com/circleci-functions/toolkit/functionyaml"
	"github.com/circleci-functions/toolkit/sdk"
)

type cli struct {
	Run runCmd `cmd:"" default:"withargs" help:"Run an AI coding agent on one prompt. Runs when no command is given."`
}

type runCmd struct {
	Prompt string `help:"The task for the agent." example:"Summarise what changed in the last 10 commits."`
}

func (c *runCmd) Run(_ context.Context, _ *sdk.Client) error {
	return errors.New("agents: run is not implemented yet")
}

func main() {
	sdk.Run(run)
}

func run(ctx context.Context, client *sdk.Client) error {
	var flags cli
	kCtx := kong.Parse(&flags,
		kong.Name("agents"),
		kong.Description("Run an AI coding agent headless in a CircleCI job, with your own API key."),
		kong.UsageOnError(),
		functionyaml.Embed(),
	)
	kCtx.BindTo(ctx, (*context.Context)(nil))
	kCtx.Bind(client)
	return kCtx.Run(ctx)
}
