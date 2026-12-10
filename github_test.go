package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/skip"

	"github.com/circleci-functions/toolkit/sdk"
)

// fakeGitHub records the requests it gets, and answers from routes keyed by
// "METHOD /path?query".
type fakeGitHub struct {
	*httptest.Server
	mu     sync.Mutex
	routes map[string]string
	posts  []string // "METHOD path body"
}

func newFakeGitHub(t *testing.T, routes map[string]string) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{routes: routes}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method != http.MethodGet {
			f.posts = append(f.posts, r.Method+" "+r.URL.Path+" "+strings.TrimSpace(string(body)))
		}
		key := r.Method + " " + r.URL.Path
		if q := r.URL.Query().Encode(); q != "" {
			key += "?" + q // sorted, so routes don't depend on parameter order
		}
		resp, ok := f.routes[key]
		if !ok {
			http.Error(w, "unexpected "+key, http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(f.Close)
	return f
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	out, err := cmd.CombinedOutput()
	assert.NilError(t, err, string(out))
	return strings.TrimSpace(string(out))
}

// checkout returns a clone of a bare repo called owner/repo, with one commit
// on main.
func checkout(t *testing.T) (work, bare string) {
	t.Helper()
	skip.If(t, runtime.GOOS == "windows", "paths in these git fixtures are posix")
	root := t.TempDir()
	bare = filepath.Join(root, "owner", "repo.git")
	assert.NilError(t, os.MkdirAll(bare, 0o750))
	git(t, bare, "init", "-q", "--bare", "-b", "main")
	work = filepath.Join(root, "work")
	assert.NilError(t, exec.Command("git", "clone", "-q", bare, work).Run())
	assert.NilError(t, os.WriteFile(filepath.Join(work, "a.txt"), []byte("one\n"), 0o600))
	git(t, work, "checkout", "-q", "-b", "main")
	git(t, work, "add", "-A")
	git(t, work, "commit", "-q", "-m", "first")
	git(t, work, "push", "-q", "origin", "main")
	return work, bare
}

func TestOpenPR(t *testing.T) {
	work, bare := checkout(t)
	t.Setenv("GITHUB_TOKEN", "tok")
	t.Setenv("CIRCLE_BUILD_NUM", "7")
	gh := newFakeGitHub(t, map[string]string{
		"GET /repos/owner/repo": `{"default_branch":"main"}`,
		"GET /user":             `{"login":"octo","id":42}`,
		"GET /repos/owner/repo/pulls?head=owner%3Aagents%2F7&state=open": `[]`,
		"POST /repos/owner/repo/pulls":                                   `{"html_url":"https://github.com/owner/repo/pull/1"}`,
	})

	assert.NilError(t, os.WriteFile(filepath.Join(work, "a.txt"), []byte("two\n"), 0o600))
	msg := filepath.Join(work, ".pr", "answer.md")
	assert.NilError(t, os.MkdirAll(filepath.Dir(msg), 0o750))
	assert.NilError(t, os.WriteFile(msg, []byte("Bump a\n\nChanges one to two.\n"), 0o600))

	c := &openPRCmd{Path: work, MessageFile: msg, Draft: true, APIURL: gh.URL}
	assert.NilError(t, c.Run(context.Background(), sdk.NewWithBaseURL("http://127.0.0.1:1")))

	assert.Equal(t, git(t, bare, "log", "-1", "--format=%an <%ae>|%s", "agents/7"), "octo <42+octo@users.noreply.github.com>|Bump a")
	assert.Equal(t, git(t, bare, "ls-tree", "-r", "--name-only", "agents/7"), "a.txt") // the message file stays out
	assert.Equal(t, len(gh.posts), 1)
	var sent map[string]any
	assert.NilError(t, json.Unmarshal([]byte(strings.SplitN(gh.posts[0], " ", 3)[2]), &sent))
	assert.DeepEqual(t, sent, map[string]any{"title": "Bump a", "body": "Changes one to two.", "head": "agents/7", "base": "main", "draft": true})
}

// CircleCI's git config sends https remotes over ssh; the push must not follow it.
func TestOpenPRIgnoresUrlRewrites(t *testing.T) {
	work, bare := checkout(t)
	t.Setenv("GITHUB_TOKEN", "tok")
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	assert.NilError(t, os.WriteFile(cfg, []byte("[url \"ssh://invalid.example/\"]\n\tinsteadOf = "+filepath.Dir(bare)+"/\n"), 0o600))
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	gh := newFakeGitHub(t, map[string]string{
		"GET /repos/owner/repo/pulls?head=owner%3Afix&state=open": `[{"html_url":"https://github.com/owner/repo/pull/3"}]`,
	})
	assert.NilError(t, os.WriteFile(filepath.Join(work, "a.txt"), []byte("two\n"), 0o600))

	c := &openPRCmd{Path: work, Title: "Fix", Branch: "fix", Base: "main", Author: "Bot <1+bot@users.noreply.github.com>", APIURL: gh.URL}
	assert.NilError(t, c.Run(context.Background(), sdk.NewWithBaseURL("http://127.0.0.1:1")))
	assert.Equal(t, git(t, bare, "log", "-1", "--format=%s", "fix"), "Fix")
}

func TestOpenPRExisting(t *testing.T) {
	work, _ := checkout(t)
	t.Setenv("GITHUB_TOKEN", "tok")
	gh := newFakeGitHub(t, map[string]string{
		"GET /repos/owner/repo/pulls?head=owner%3Afix&state=open": `[{"html_url":"https://github.com/owner/repo/pull/3"}]`,
	})
	assert.NilError(t, os.WriteFile(filepath.Join(work, "a.txt"), []byte("two\n"), 0o600))

	c := &openPRCmd{Path: work, Title: "Fix", Branch: "fix", Base: "main", Author: "Bot <1+bot@users.noreply.github.com>", APIURL: gh.URL}
	assert.NilError(t, c.Run(context.Background(), sdk.NewWithBaseURL("http://127.0.0.1:1")))
	assert.Equal(t, len(gh.posts), 0) // updated the branch, opened nothing
}

func TestOpenPRNoChanges(t *testing.T) {
	work, bare := checkout(t)
	t.Setenv("GITHUB_TOKEN", "tok")
	gh := newFakeGitHub(t, nil) // any request fails the test
	c := &openPRCmd{Path: work, Title: "Nothing", Branch: "none", APIURL: gh.URL}
	assert.NilError(t, c.Run(context.Background(), sdk.NewWithBaseURL("http://127.0.0.1:1")))
	assert.Equal(t, git(t, bare, "branch", "--list", "none"), "")
}

func TestOpenPRFlags(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "tok")
	ctx := context.Background()
	c := sdk.NewWithBaseURL("http://127.0.0.1:1")
	assert.ErrorContains(t, (&openPRCmd{}).Run(ctx, c), "exactly one of --title and --message-file")
	assert.ErrorContains(t, (&openPRCmd{Title: "t", MessageFile: "f"}).Run(ctx, c), "exactly one of")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	assert.ErrorContains(t, (&openPRCmd{Title: "t"}).Run(ctx, c), "GITHUB_TOKEN")
}

func TestAuthorFlag(t *testing.T) {
	c := &openPRCmd{Author: "my-app[bot] <1+my-app[bot]@users.noreply.github.com>"}
	name, email, err := c.author(context.Background(), nil)
	assert.NilError(t, err)
	assert.Equal(t, name, "my-app[bot]")
	assert.Equal(t, email, "1+my-app[bot]@users.noreply.github.com")
	_, _, err = (&openPRCmd{Author: "nobody"}).author(context.Background(), nil)
	assert.ErrorContains(t, err, "Name <email>")
}

func TestSplitRepoAndPushURL(t *testing.T) {
	for _, remote := range []string{"https://github.com/o/r.git", "git@github.com:o/r.git", "ssh://git@github.com/o/r", "https://github.com/o/r\n"} {
		o, r, err := splitRepo(remote)
		assert.NilError(t, err)
		assert.Equal(t, o+"/"+r, "o/r", remote)
	}
	assert.Equal(t, pushURL("git@github.com:o/r.git"), "https://github.com/o/r.git")
	assert.Equal(t, pushURL("ssh://git@ghe.example.com/o/r"), "https://ghe.example.com/o/r.git")
	assert.Equal(t, pushURL("https://github.com/o/r.git"), "https://github.com/o/r.git")
}

func prEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GITHUB_TOKEN", "tok")
	t.Setenv("CIRCLE_PROJECT_USERNAME", "owner")
	t.Setenv("CIRCLE_PROJECT_REPONAME", "repo")
	t.Setenv("CIRCLE_JOB", "review")
	t.Setenv("CIRCLE_PULL_REQUEST", "https://github.com/owner/repo/pull/5")
}

func TestPRCommentNew(t *testing.T) {
	prEnv(t)
	gh := newFakeGitHub(t, map[string]string{
		"GET /repos/owner/repo/issues/5/comments?page=1&per_page=100": `[{"id":1,"body":"someone else"}]`,
		"POST /repos/owner/repo/issues/5/comments":                    `{}`,
	})
	c := &prCommentCmd{Body: "Looks good", Sticky: true, APIURL: gh.URL}
	assert.NilError(t, c.Run(context.Background(), nil))
	assert.Equal(t, gh.posts[0], `POST /repos/owner/repo/issues/5/comments {"body":"<!-- agents/pr-comment:review -->\nLooks good"}`)
}

func TestPRCommentSticky(t *testing.T) {
	prEnv(t)
	gh := newFakeGitHub(t, map[string]string{
		"GET /repos/owner/repo/issues/5/comments?page=1&per_page=100": `[{"id":9,"body":"<!-- agents/pr-comment:review -->\nold"}]`,
		"PATCH /repos/owner/repo/issues/comments/9":                   `{}`,
	})
	c := &prCommentCmd{Body: "new", Sticky: true, APIURL: gh.URL}
	assert.NilError(t, c.Run(context.Background(), nil))
	assert.Equal(t, len(gh.posts), 1)
	assert.Assert(t, strings.HasPrefix(gh.posts[0], "PATCH /repos/owner/repo/issues/comments/9 "))
}

func TestPRCommentFindsPRByBranch(t *testing.T) {
	prEnv(t)
	t.Setenv("CIRCLE_PULL_REQUEST", "")
	t.Setenv("CIRCLE_BRANCH", "feature")
	gh := newFakeGitHub(t, map[string]string{
		"GET /repos/owner/repo/pulls?head=owner%3Afeature&state=open": `[{"number":8}]`,
		"POST /repos/owner/repo/issues/8/comments":                    `{}`,
	})
	c := &prCommentCmd{Body: "hi", APIURL: gh.URL}
	assert.NilError(t, c.Run(context.Background(), nil))
	assert.Equal(t, len(gh.posts), 1)
}

func TestPRCommentNoPR(t *testing.T) {
	prEnv(t)
	t.Setenv("CIRCLE_PULL_REQUEST", "")
	t.Setenv("CIRCLE_BRANCH", "main")
	gh := newFakeGitHub(t, map[string]string{"GET /repos/owner/repo/pulls?head=owner%3Amain&state=open": `[]`})
	assert.NilError(t, (&prCommentCmd{Body: "hi", APIURL: gh.URL}).Run(context.Background(), nil))
	assert.Equal(t, len(gh.posts), 0)
}

func TestPRCommentFlags(t *testing.T) {
	prEnv(t)
	ctx := context.Background()
	assert.ErrorContains(t, (&prCommentCmd{}).Run(ctx, nil), "exactly one of --body and --body-file")
	assert.ErrorContains(t, (&prCommentCmd{Body: "x", PR: "abc", APIURL: "http://127.0.0.1:1"}).Run(ctx, nil), "--pr must be")
}

func TestInstall(t *testing.T) {
	skip.If(t, runtime.GOOS == "windows", "the fake agent is a shell script")
	srv := claudeServer(t, []byte(fakeAgent), sha([]byte(fakeAgent)))
	links := t.TempDir()
	c := &installCmd{Agent: "claude-code", Version: "stable", DownloadURL: srv.URL, InstallDir: t.TempDir(), LinkDir: links}
	assert.NilError(t, c.Run(context.Background(), sdk.NewWithBaseURL("http://127.0.0.1:1")))

	out, err := exec.Command(filepath.Join(links, "claude"), "--version").CombinedOutput()
	assert.NilError(t, err, string(out))
	assert.Assert(t, strings.HasPrefix(string(out), "args: --version"), string(out))
}
