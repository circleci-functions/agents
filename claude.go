package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
)

// claudeURL serves Claude Code's native builds and their manifests.
const claudeURL = "https://downloads.claude.ai/claude-code-releases"

type claude struct{}

// claudeAuthVars are the ways Claude Code can be given credentials.
var claudeAuthVars = []string{
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_AUTH_TOKEN",
	"CLAUDE_CODE_OAUTH_TOKEN",
	"CLAUDE_CODE_USE_BEDROCK",
	"CLAUDE_CODE_USE_VERTEX",
	"CLAUDE_CODE_USE_FOUNDRY",
}

func (claude) checkEnv(getenv func(string) string) error {
	for _, v := range claudeAuthVars {
		if getenv(v) != "" {
			return nil
		}
	}
	return errors.New("agents: Claude Code has no credentials; set ANTHROPIC_API_KEY in a context, or another variable Claude Code reads")
}

// resolve turns a channel name into the exact version it points at.
func (claude) resolve(ctx context.Context, version, downloadURL string) (string, error) {
	if version != "stable" && version != "latest" {
		return version, nil
	}
	base := cmp.Or(downloadURL, claudeURL)
	exact, err := getText(ctx, base+"/"+version)
	if err != nil {
		return "", err
	}
	if checkVersion(exact) != nil {
		return "", fmt.Errorf("agents: %s/%s returned %q, not a version", base, version, exact)
	}
	return exact, nil
}

func (c claude) install(ctx context.Context, version, downloadURL, dir string) (string, string, error) {
	base := cmp.Or(downloadURL, claudeURL)
	platform, err := claudePlatform(runtime.GOOS, runtime.GOARCH, isMusl())
	if err != nil {
		return "", "", err
	}
	if version, err = c.resolve(ctx, version, downloadURL); err != nil {
		return "", "", err
	}

	var manifest struct {
		Platforms map[string]struct {
			Binary   string `json:"binary"`
			Checksum string `json:"checksum"`
		} `json:"platforms"`
	}
	if err := getJSON(ctx, base+"/"+version+"/manifest.json", nil, &manifest); err != nil {
		return "", "", err
	}
	p, ok := manifest.Platforms[platform]
	if !ok || p.Checksum == "" {
		return "", "", fmt.Errorf("agents: Claude Code %s has no build for %s", version, platform)
	}

	bin := filepath.Join(dir, "claude-code", version, exe("claude"))
	if _, err := os.Stat(bin); err == nil {
		return bin, version, nil
	}
	url := base + "/" + version + "/" + platform + "/" + exe("claude")
	if err := downloadFile(ctx, url, bin, p.Checksum); err != nil {
		return "", "", err
	}
	return bin, version, nil
}

func (claude) args(c *promptCmd) []string {
	args := []string{"--print", "--output-format", "text", "--permission-mode", "dontAsk"}
	if c.Access == "edit" {
		args[4] = "acceptEdits"
	}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	if tools := splitList(c.AllowedTools); len(tools) > 0 {
		args = append(args, "--allowedTools")
		args = append(args, tools...)
	}
	if c.MaxTurns > 0 {
		args = append(args, "--max-turns", strconv.Itoa(c.MaxTurns))
	}
	if c.MaxBudgetUSD != "" {
		args = append(args, "--max-budget-usd", c.MaxBudgetUSD)
	}
	return args
}

// claudePlatform names the build for goos/goarch in Claude Code's manifest.
func claudePlatform(goos, goarch string, musl bool) (string, error) {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[goarch]
	osName := map[string]string{"linux": "linux", "darwin": "darwin", "windows": "win32"}[goos]
	if arch == "" || osName == "" {
		return "", fmt.Errorf("agents: Claude Code has no build for %s/%s", goos, goarch)
	}
	p := osName + "-" + arch
	if musl && goos == "linux" {
		p += "-musl"
	}
	return p, nil
}

// isMusl reports a musl libc, as on Alpine, which needs Claude Code's musl build.
func isMusl() bool {
	matches, _ := filepath.Glob("/lib/ld-musl-*.so.1")
	return len(matches) > 0
}
