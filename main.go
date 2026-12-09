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
	Prompt    promptCmd    `cmd:"" default:"withargs" help:"Install an AI coding agent and run it on one prompt. Runs when no command is given."`
	Install   installCmd   `cmd:"" help:"Install an AI coding agent and put it on PATH, to call from your own steps."`
	OpenPR    openPRCmd    `cmd:"" name:"open-pr" help:"Commit the working tree, push a branch and open a pull request. Does nothing when nothing changed."`
	PRComment prCommentCmd `cmd:"" name:"pr-comment" help:"Comment on the pull request that started this build, such as with an agent's answer."`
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
