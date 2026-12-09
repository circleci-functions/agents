package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/circleci-functions/toolkit/bashenv"
	"github.com/circleci-functions/toolkit/pathlink"
	"github.com/circleci-functions/toolkit/sdk"
)

type installCmd struct {
	Agent   string `help:"The agent to install: claude-code (the claude command) or codex (the codex command)." default:"claude-code" enum:"claude-code,codex" example:"codex"`
	Version string `help:"The agent's version: stable, latest, or an exact version such as \"2.1.332\". Codex has no stable channel, so stable means latest." default:"stable" example:"2.1.332"`
	Cache   bool   `help:"Restore the agent from the job cache and save it after a fresh download. Set to false to always download." default:"true"`

	DownloadURL string `name:"download-url" hidden:"" help:"Download the agent from this base URL instead of its usual one."`
	InstallDir  string `name:"install-dir" hidden:"" help:"Install the agent under this directory."`
	LinkDir     string `name:"link-dir" hidden:"" help:"Link the agent into this directory instead of one on PATH."`
}

func (c *installCmd) Run(ctx context.Context, client *sdk.Client) error {
	if err := checkVersion(c.Version); err != nil {
		return err
	}
	bin, version, err := installCached(ctx, client, c.Agent, newAgent(c.Agent), c.Version, c.DownloadURL, defaultInstallDir(c.InstallDir), c.Cache)
	if err != nil {
		return err
	}
	name := strings.TrimSuffix(filepath.Base(bin), ".exe")
	_, err = pathlink.Ensure(pathlink.Options{
		Names:     []string{name},
		FromDir:   filepath.Dir(bin),
		Preferred: pathlink.UserBinDirs(),
		Dir:       c.LinkDir,
		AddToPath: bashenv.AddToPath,
		Verify:    func(bin string) error { return pathlink.Command(bin, "--version").Run() },
	})
	if err != nil {
		return fmt.Errorf("agents: put %s on PATH: %w", name, err)
	}
	fmt.Fprintf(os.Stderr, "agents: installed %s %s\n", c.Agent, version)
	return nil
}
