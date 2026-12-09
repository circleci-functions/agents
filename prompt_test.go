package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/skip"

	"github.com/circleci-functions/toolkit/sdk"
	"github.com/circleci-functions/toolkit/sdk/sdktest"
)

// fakeAgent is a stand-in binary that prints its arguments and echoes the
// prompt it reads on stdin.
const fakeAgent = "#!/bin/sh\necho \"args: $*\"\necho \"prompt: $(cat)\"\n"

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// claudeServer serves a Claude Code release layout for version 1.2.3.
func claudeServer(t *testing.T, binary []byte, checksum string) *httptest.Server {
	t.Helper()
	platform, err := claudePlatform(runtime.GOOS, runtime.GOARCH, isMusl())
	assert.NilError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("/stable", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "1.2.3\n") })
	mux.HandleFunc("/1.2.3/manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"version":"1.2.3","platforms":{%q:{"binary":"claude","checksum":%q}}}`, platform, checksum)
	})
	mux.HandleFunc("/1.2.3/"+platform+"/"+exe("claude"), func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(binary) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newRun(t *testing.T, srv *httptest.Server) *promptCmd {
	t.Helper()
	return &promptCmd{
		Agent: "claude-code", Version: "stable", Access: "read-only", Prompt: "fix it",
		DownloadURL: srv.URL, InstallDir: t.TempDir(),
	}
}

func TestRunClaude(t *testing.T) {
	skip.If(t, runtime.GOOS == "windows", "the fake agent is a shell script")
	t.Setenv("ANTHROPIC_API_KEY", "test")
	srv := claudeServer(t, []byte(fakeAgent), sha([]byte(fakeAgent)))

	c := newRun(t, srv)
	c.Access = "edit"
	c.Model = "opus"
	c.AllowedTools = "Read,\nBash(go test:*)"
	c.MaxTurns = 5
	c.Args = `--append-system-prompt "be brief"`
	c.OutputFile = filepath.Join(t.TempDir(), "answer.md")
	assert.NilError(t, c.Run(context.Background(), sdk.NewWithBaseURL("http://127.0.0.1:1")))

	answer, err := os.ReadFile(c.OutputFile)
	assert.NilError(t, err)
	assert.Equal(t, string(answer), "args: --print --output-format text --permission-mode acceptEdits --model opus"+
		" --allowedTools Read Bash(go test:*) --max-turns 5 --append-system-prompt be brief\nprompt: fix it\n")
}

func TestRunHidesGitHubToken(t *testing.T) {
	skip.If(t, runtime.GOOS == "windows", "the fake agent is a shell script")
	t.Setenv("ANTHROPIC_API_KEY", "test")
	t.Setenv("GITHUB_TOKEN", "secret")
	t.Setenv("GH_TOKEN", "secret")
	script := "#!/bin/sh\necho \"github: ${GITHUB_TOKEN:-none} ${GH_TOKEN:-none} anthropic: $ANTHROPIC_API_KEY\"\n"
	srv := claudeServer(t, []byte(script), sha([]byte(script)))
	c := newRun(t, srv)
	c.OutputFile = filepath.Join(t.TempDir(), "answer.md")
	assert.NilError(t, c.Run(context.Background(), sdk.NewWithBaseURL("http://127.0.0.1:1")))
	answer, err := os.ReadFile(c.OutputFile)
	assert.NilError(t, err)
	assert.Equal(t, string(answer), "github: none none anthropic: test\n")
}

func TestRunClaudeChecksumMismatch(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test")
	srv := claudeServer(t, []byte(fakeAgent), strings.Repeat("0", 64))
	c := newRun(t, srv)
	err := c.Run(context.Background(), nil)
	assert.ErrorContains(t, err, "checksum mismatch")
	_, statErr := os.Stat(filepath.Join(c.InstallDir, "claude-code", "1.2.3", exe("claude")))
	assert.Assert(t, os.IsNotExist(statErr), "a bad download must not be left behind")
}

func TestRunNeedsCredentials(t *testing.T) {
	for _, v := range append(claudeAuthVars, "CODEX_API_KEY", "OPENAI_API_KEY") {
		t.Setenv(v, "")
	}
	c := &promptCmd{Agent: "claude-code", Version: "stable", Prompt: "x"}
	assert.ErrorContains(t, c.Run(context.Background(), nil), "ANTHROPIC_API_KEY")
	c.Agent = "codex"
	assert.ErrorContains(t, c.Run(context.Background(), nil), "CODEX_API_KEY")
}

func TestRunCodex(t *testing.T) {
	skip.If(t, runtime.GOOS == "windows", "the fake agent is a shell script")
	t.Setenv("OPENAI_API_KEY", "test")
	target, err := codexTarget(runtime.GOOS, runtime.GOARCH)
	assert.NilError(t, err)
	tarball := tarGz(t, "codex-"+target, fakeAgent)

	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/tags/rust-v0.9.0", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"tag_name":"rust-v0.9.0","assets":[{"name":"codex-%s.tar.gz","browser_download_url":"%s/dl","digest":"sha256:%s"}]}`,
			target, srv.URL, sha(tarball))
	})
	mux.HandleFunc("/dl", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(tarball) })
	srv = httptest.NewServer(mux)
	defer srv.Close()

	c := newRun(t, srv)
	c.Agent, c.Version, c.Model = "codex", "0.9.0", "gpt-5"
	c.OutputFile = filepath.Join(t.TempDir(), "answer.md")
	assert.NilError(t, c.Run(context.Background(), sdk.NewWithBaseURL("http://127.0.0.1:1")))

	answer, err := os.ReadFile(c.OutputFile)
	assert.NilError(t, err)
	assert.Equal(t, string(answer), "args: exec --sandbox read-only --skip-git-repo-check --ephemeral --model gpt-5 -\nprompt: fix it\n")
}

func tarGz(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	assert.NilError(t, tw.WriteHeader(&tar.Header{Name: "./" + name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}))
	_, err := tw.Write([]byte(content))
	assert.NilError(t, err)
	assert.NilError(t, tw.Close())
	assert.NilError(t, gz.Close())
	return buf.Bytes()
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		c    promptCmd
		want string
	}{
		{name: "no prompt", c: promptCmd{Agent: "claude-code", Version: "stable"}, want: "exactly one of --prompt"},
		{name: "both prompts", c: promptCmd{Agent: "claude-code", Version: "stable", Prompt: "a", PromptFile: "b"}, want: "exactly one of --prompt"},
		{name: "codex with claude flag", c: promptCmd{Agent: "codex", Version: "stable", Prompt: "a", MaxTurns: 3}, want: "--max-turns works only with --agent claude-code"},
		{name: "bad version", c: promptCmd{Agent: "claude-code", Version: "../x", Prompt: "a"}, want: "--version must be"},
		{name: "partial version", c: promptCmd{Agent: "claude-code", Version: "2.1", Prompt: "a"}, want: "--version must be"},
		{name: "bypass in args", c: promptCmd{Agent: "claude-code", Version: "stable", Prompt: "a", Args: "--dangerously-skip-permissions"}, want: "can't set"},
		{name: "sandbox in args", c: promptCmd{Agent: "codex", Version: "stable", Prompt: "a", Args: "--sandbox=danger-full-access"}, want: "can't set --sandbox"},
		{name: "unclosed quote", c: promptCmd{Agent: "claude-code", Version: "stable", Prompt: "a", Args: `--x "a`}, want: "unclosed quote"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.c.validate()
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestSplitArgs(t *testing.T) {
	got, err := splitArgs(` --a 1  --b "two words" --c='x y' ""`)
	assert.NilError(t, err)
	assert.DeepEqual(t, got, []string{"--a", "1", "--b", "two words", "--c=x y", ""})
}

func TestPlatforms(t *testing.T) {
	p, err := claudePlatform("linux", "arm64", true)
	assert.NilError(t, err)
	assert.Equal(t, p, "linux-arm64-musl")
	p, err = claudePlatform("windows", "amd64", false)
	assert.NilError(t, err)
	assert.Equal(t, p, "win32-x64")
	_, err = claudePlatform("linux", "s390x", false)
	assert.ErrorContains(t, err, "no build for linux/s390x")

	tr, err := codexTarget("darwin", "arm64")
	assert.NilError(t, err)
	assert.Equal(t, tr, "aarch64-apple-darwin")
	_, err = codexTarget("linux", "arm")
	assert.ErrorContains(t, err, "no build")
}

// A second install, with the agent gone from disk, restores the agent from the
// cache instead of downloading it again.
func TestInstallCached(t *testing.T) {
	skip.If(t, runtime.GOOS == "windows", "the fake agent is a shell script")
	srv := claudeServer(t, []byte(fakeAgent), sha([]byte(fakeAgent)))
	var downloads atomic.Int32
	inner := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/claude") {
			downloads.Add(1)
		}
		inner.ServeHTTP(w, r)
	})
	sb := sdktest.NewSandbox(t)

	dir := t.TempDir()
	for i, want := range []int32{1, 1} {
		assert.NilError(t, os.RemoveAll(filepath.Join(dir, "claude-code"))) // a new job starts without it
		bin, version, err := installCached(context.Background(), sb.Client, "claude-code", claude{}, "stable", srv.URL, dir, true)
		assert.NilError(t, err)
		assert.Equal(t, version, "1.2.3")
		_, err = os.Stat(bin)
		assert.NilError(t, err, "run %d", i)
		assert.Equal(t, downloads.Load(), want, "run %d", i)
	}
}
