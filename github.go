package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// github is a minimal GitHub REST client.
type github struct {
	api, token string
}

// newGitHub reads the token from GITHUB_TOKEN or GH_TOKEN. It is never a flag,
// so it cannot end up in a config file.
func newGitHub(api string) (*github, error) {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		token = os.Getenv("GH_TOKEN")
	}
	if token == "" {
		return nil, errors.New("agents: set GITHUB_TOKEN (or GH_TOKEN) to a token that can write to the repository")
	}
	return &github{api: strings.TrimSuffix(api, "/"), token: token}, nil
}

// do sends a JSON request to path and decodes the response into out, if given.
func (g *github) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(in); err != nil {
			return err
		}
		body = &buf
	}
	req, err := http.NewRequestWithContext(ctx, method, g.api+path, body) //nolint:gosec // the API URL is the caller's own setting
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // the API URL is the caller's own setting
	if err != nil {
		return fmt.Errorf("agents: github %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("agents: github %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(data)))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// splitRepo returns the owner and name from the last two parts of a remote
// URL, such as https://github.com/o/r.git or git@github.com:o/r.git.
func splitRepo(remote string) (owner, repo string, err error) {
	parts := strings.FieldsFunc(strings.TrimSuffix(strings.TrimSpace(remote), ".git"), func(r rune) bool { return r == '/' || r == ':' })
	if len(parts) < 2 {
		return "", "", fmt.Errorf("agents: can't tell the repository from remote %q", remote)
	}
	return parts[len(parts)-2], parts[len(parts)-1], nil
}
