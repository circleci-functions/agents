package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/circleci-functions/toolkit/sdk"
)

type openPRCmd struct {
	Path        string `help:"The repository checkout to publish." default:"." example:"setup-helm"`
	Branch      string `help:"Branch to push. It is force-pushed, so a rerun updates the same pull request. Defaults to agents/<build number>." example:"agents/bump-go"`
	Base        string `help:"Branch the pull request targets. Defaults to the repository's default branch." example:"main"`
	Title       string `help:"Pull request title, also the commit subject. Set this or --message-file." example:"Bump Go to 1.27"`
	Body        string `help:"Pull request description." example:"Bumps the Go version in CI."`
	MessageFile string `name:"message-file" help:"Read the title and description from this file: the first line is the title, the rest is the description. The file is left out of the commit." example:".pr/answer.md"`
	Draft       bool   `help:"Open the pull request as a draft. Set to false to open it ready for review." default:"true"`
	Author      string `help:"Commit author as \"Name <email>\". Defaults to the token's own user; set it for a GitHub App token, which has none." example:"my-app[bot] <1+my-app[bot]@users.noreply.github.com>"`
	APIURL      string `name:"api-url" help:"GitHub API URL, for GitHub Enterprise Server." default:"https://api.github.com" example:"https://ghe.example.com/api/v3"`
}

func (c *openPRCmd) Run(ctx context.Context, _ *sdk.Client) error {
	title, body, err := c.message()
	if err != nil {
		return err
	}
	gh, err := newGitHub(c.APIURL)
	if err != nil {
		return err
	}
	g := gitRepo{dir: c.Path, token: gh.token}

	status, err := g.run(ctx, nil, "status", "--porcelain")
	if err != nil {
		return err
	}
	if strings.TrimSpace(status) == "" {
		fmt.Fprintln(os.Stderr, "agents: no changes, so no pull request")
		return nil
	}
	origin, err := g.run(ctx, nil, "config", "--get", "remote.origin.url")
	if err != nil {
		return err
	}
	owner, repo, err := splitRepo(origin)
	if err != nil {
		return err
	}
	base := c.Base
	if base == "" {
		if base, err = defaultBranch(ctx, gh, owner+"/"+repo); err != nil {
			return err
		}
	}
	branch := c.Branch
	if branch == "" {
		branch = "agents/" + cmp.Or(os.Getenv("CIRCLE_BUILD_NUM"), "run")
	}
	name, email, err := c.author(ctx, gh)
	if err != nil {
		return err
	}
	g.env = []string{"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email, "GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email}

	if err := c.excludeMessageFile(ctx, g); err != nil {
		return err
	}
	if err := g.commitAndPush(ctx, title, body, branch, origin); err != nil {
		return err
	}
	return c.pullRequest(ctx, gh, owner+"/"+repo, base, branch, title, body)
}

// commitAndPush commits everything in the checkout to branch and pushes it.
func (g gitRepo) commitAndPush(ctx context.Context, title, body, branch, origin string) error {
	msg := title
	if body != "" {
		msg += "\n\n" + body
	}
	target := pushURL(origin)
	// CircleCI's git config rewrites https URLs to ssh, where the token does
	// nothing. A rewrite of this exact URL to itself is longer than that one,
	// so it wins.
	g.rewrites = []string{"url." + target + ".insteadOf=" + target}
	for _, args := range [][]string{
		{"checkout", "-q", "-B", branch},
		{"add", "-A"},
		{"commit", "-q", "-F", "-"},
		{"push", "-q", "--force", target, "HEAD:refs/heads/" + branch},
	} {
		if _, err := g.run(ctx, strings.NewReader(msg), args...); err != nil {
			return err
		}
	}
	return nil
}

// pullRequest opens a pull request for branch, unless a rerun already has.
func (c *openPRCmd) pullRequest(ctx context.Context, gh *github, repo, base, branch, title, body string) error {
	var open []struct {
		URL string `json:"html_url"`
	}
	owner, _, _ := strings.Cut(repo, "/")
	list := "/repos/" + repo + "/pulls?state=open&head=" + url.QueryEscape(owner+":"+branch)
	if err := gh.do(ctx, "GET", list, nil, &open); err != nil {
		return err
	}
	if len(open) > 0 {
		fmt.Printf("agents: updated %s\n", open[0].URL)
		return nil
	}
	var pr struct {
		URL string `json:"html_url"`
	}
	err := gh.do(ctx, "POST", "/repos/"+repo+"/pulls", map[string]any{
		"title": title, "body": body, "head": branch, "base": base, "draft": c.Draft,
	}, &pr)
	if err != nil {
		return err
	}
	fmt.Printf("agents: opened %s\n", pr.URL)
	return nil
}

func defaultBranch(ctx context.Context, gh *github, repo string) (string, error) {
	var r struct {
		DefaultBranch string `json:"default_branch"`
	}
	err := gh.do(ctx, "GET", "/repos/"+repo, nil, &r)
	return r.DefaultBranch, err
}

// message returns the pull request title and description.
func (c *openPRCmd) message() (title, body string, err error) {
	if (c.Title == "") == (c.MessageFile == "") {
		return "", "", errors.New("agents: set exactly one of --title and --message-file")
	}
	if c.MessageFile == "" {
		return c.Title, c.Body, nil
	}
	data, err := os.ReadFile(c.MessageFile)
	if err != nil {
		return "", "", fmt.Errorf("agents: read message file: %w", err)
	}
	title, body, _ = strings.Cut(strings.TrimSpace(string(data)), "\n")
	if title = strings.TrimSpace(title); title == "" {
		return "", "", fmt.Errorf("agents: message file %s has no title on its first line", c.MessageFile)
	}
	return title, strings.TrimSpace(body), nil
}

// author returns the commit author's name and email.
func (c *openPRCmd) author(ctx context.Context, gh *github) (name, email string, err error) {
	if c.Author != "" {
		name, rest, ok := strings.Cut(c.Author, "<")
		email, _, ok2 := strings.Cut(rest, ">")
		if !ok || !ok2 || strings.TrimSpace(name) == "" || email == "" {
			return "", "", fmt.Errorf("agents: --author must look like \"Name <email>\", not %q", c.Author)
		}
		return strings.TrimSpace(name), email, nil
	}
	var u struct {
		Login string `json:"login"`
		ID    int    `json:"id"`
	}
	if err := gh.do(ctx, "GET", "/user", nil, &u); err != nil {
		return "", "", fmt.Errorf("%w\nagents: this token has no user, so set --author", err)
	}
	return u.Login, fmt.Sprintf("%d+%s@users.noreply.github.com", u.ID, u.Login), nil
}

// excludeMessageFile keeps the message file out of "git add -A" when it sits
// inside the checkout, without touching any committed file.
func (c *openPRCmd) excludeMessageFile(ctx context.Context, g gitRepo) error {
	if c.MessageFile == "" {
		return nil
	}
	root, err := g.run(ctx, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(c.MessageFile)
	if err != nil {
		return err
	}
	// Resolve symlinks on both sides, or a temp directory behind one (macOS)
	// would never look like it is inside the checkout.
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	if real, err := filepath.EvalSymlinks(strings.TrimSpace(root)); err == nil {
		root = real
	}
	rel, err := filepath.Rel(strings.TrimSpace(root), abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil
	}
	exclude, err := g.run(ctx, nil, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	path := strings.TrimSpace(exclude)
	if !filepath.IsAbs(path) {
		path = filepath.Join(g.dir, path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // git's own exclude file
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "\n/%s\n", filepath.ToSlash(rel))
	return errors.Join(err, f.Close())
}

// pushURL is where to push: the origin itself, or its https form when the
// checkout used ssh, since the token only works over https.
func pushURL(origin string) string {
	origin = strings.TrimSpace(origin)
	if !strings.HasPrefix(origin, "git@") && !strings.HasPrefix(origin, "ssh://") {
		return origin
	}
	host := strings.TrimPrefix(strings.TrimPrefix(origin, "ssh://"), "git@")
	host = strings.FieldsFunc(host, func(r rune) bool { return r == ':' || r == '/' })[0]
	owner, repo, _ := splitRepo(origin)
	return "https://" + host + "/" + owner + "/" + repo + ".git"
}

// gitRepo runs git in dir, sending the token as an http header through the
// environment so it never appears in a command line or in the log.
type gitRepo struct {
	dir, token string
	env        []string
	rewrites   []string // git config key=value pairs to set for every command
}

func (g gitRepo) run(ctx context.Context, stdin *strings.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", g.dir}, args...)...) //nolint:gosec // the caller names the checkout
	if stdin != nil {
		cmd.Stdin = stdin
	}
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + g.token))
	cmd.Env = append(append(os.Environ(), g.env...), "GIT_TERMINAL_PROMPT=0")
	cfg := append([]string{"http.extraHeader=Authorization: Basic " + basic}, g.rewrites...)
	cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(cfg)))
	for i, kv := range cfg {
		k, v, _ := strings.Cut(kv, "=")
		cmd.Env = append(cmd.Env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, k), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, v))
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("agents: git %s: %w\n%s", args[0], err, strings.ReplaceAll(stderr.String(), basic, "***"))
	}
	return stdout.String(), nil
}
