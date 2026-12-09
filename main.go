// Command agents runs an AI coding agent headless inside a CircleCI job, with
// the job's own API key.
//
// Supported platforms: linux, darwin and windows, on amd64 and arm64.
package main

import (
	"context"

	"github.com/alecthomas/kong"

	"github.com/circleci-functions/toolkit/functionyaml"
	"github.com/circleci-functions/toolkit/sdk"
)

type cli struct {
	// Not "run": the config schema reads the part of a step key after the "/" as
	// the step name, so agents/run would be checked as the built-in run step.
	Prompt promptCmd `cmd:"" default:"withargs" help:"Install an AI coding agent and run it on one prompt. Runs when no command is given."`
}

func main() {
	sdk.Run(run)
}

func run(ctx context.Context, client *sdk.Client) error {
	var flags cli
	kCtx := kong.Parse(&flags,
		kong.Name("agents"),
		kong.Description("Run an AI coding agent (Claude Code or Codex) headless in a CircleCI job, with your own API key."),
		kong.UsageOnError(),
		functionyaml.Embed(),
	)
	kCtx.BindTo(ctx, (*context.Context)(nil))
	kCtx.Bind(client)
	return kCtx.Run(ctx)
}
