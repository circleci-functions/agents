package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// codexURL is the GitHub API for Codex's releases.
const codexURL = "https://api.github.com/repos/openai/codex/releases"

type codex struct{}

func (codex) checkEnv(getenv func(string) string) error {
	if getenv("CODEX_API_KEY") != "" || getenv("OPENAI_API_KEY") != "" {
		return nil
	}
	return errors.New("agents: Codex has no credentials; set CODEX_API_KEY or OPENAI_API_KEY in a context")
}

type codexRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

// resolve turns a channel name into the exact version it points at.
func (codex) resolve(ctx context.Context, version, downloadURL string) (string, error) {
	if version != "stable" && version != "latest" {
		return version, nil
	}
	rel, err := codexFetchRelease(ctx, cmp.Or(downloadURL, codexURL), version)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(rel.TagName, "rust-v"), nil
}

func (codex) install(ctx context.Context, version, downloadURL, dir string) (string, string, error) {
	base := cmp.Or(downloadURL, codexURL)
	target, err := codexTarget(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", "", err
	}

	rel, err := codexFetchRelease(ctx, base, version)
	if err != nil {
		return "", "", err
	}
	version = strings.TrimPrefix(rel.TagName, "rust-v")

	// Windows gets the bare .exe; the others a tarball holding codex-<target>.
	name := "codex-" + target + ".tar.gz"
	if runtime.GOOS == "windows" {
		name = "codex-" + target + ".exe"
	}
	assetURL, sum := rel.find(name)
	if assetURL == "" || sum == "" {
		return "", "", fmt.Errorf("agents: Codex %s has no checksummed %s", version, name)
	}

	installDir := filepath.Join(dir, "codex", version)
	bin := filepath.Join(installDir, exe("codex"))
	if _, err := os.Stat(bin); err == nil {
		return bin, version, nil
	}
	if runtime.GOOS == "windows" {
		return bin, version, downloadFile(ctx, assetURL, bin, sum)
	}
	archive := filepath.Join(installDir, name)
	if err := downloadFile(ctx, assetURL, archive, sum); err != nil {
		return "", "", err
	}
	defer func() { _ = os.Remove(archive) }()
	if err := extractTarGz(archive, "codex-"+target, bin); err != nil {
		_ = os.Remove(bin)
		return "", "", err
	}
	return bin, version, nil
}

// codexFetchRelease reads the release for version from the GitHub API.
func codexFetchRelease(ctx context.Context, base, version string) (*codexRelease, error) {
	url := base + "/latest"
	if version != "stable" && version != "latest" {
		url = base + "/tags/rust-v" + version
	}
	header := http.Header{"Accept": {"application/vnd.github+json"}}
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		header.Set("Authorization", "Bearer "+token)
	}
	var rel codexRelease
	if err := getJSON(ctx, url, header, &rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// find returns the download URL and SHA-256 of the asset called name.
func (r *codexRelease) find(name string) (string, string) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a.URL, strings.TrimPrefix(a.Digest, "sha256:")
		}
	}
	return "", ""
}

func (codex) args(c *promptCmd) []string {
	sandbox := "read-only"
	if c.Access == "edit" {
		sandbox = "workspace-write"
	}
	args := []string{"exec", "--sandbox", sandbox, "--skip-git-repo-check", "--ephemeral"}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	// The prompt is read from stdin.
	return append(args, "-")
}

// codexTarget is the Rust target triple Codex publishes for goos/goarch.
func codexTarget(goos, goarch string) (string, error) {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[goarch]
	rest := map[string]string{
		"linux":   "unknown-linux-musl",
		"darwin":  "apple-darwin",
		"windows": "pc-windows-msvc",
	}[goos]
	if arch == "" || rest == "" {
		return "", fmt.Errorf("agents: Codex has no build for %s/%s", goos, goarch)
	}
	return arch + "-" + rest, nil
}
