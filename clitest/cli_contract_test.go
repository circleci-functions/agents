package agents_clitest

import (
	"strings"
	"testing"

	"github.com/circleci-functions/toolkit/sdk/sdktest"
	"github.com/circleci-functions/toolkit/testing/runner"
	"gotest.tools/v3/assert"
)

func run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	s := sdktest.NewSandbox(t)
	r := runner.New(t, binaryPath, runner.WithSandboxEnv(s.Env()))
	code, _ := r.Run(args...)
	return code, r.StdoutString() + r.StderrString()
}

func TestHelp(t *testing.T) {
	code, out := run(t, "--help")
	assert.Equal(t, code, 0, out)
	for _, cmd := range []string{"prompt", "install", "open-pr", "pr-comment"} {
		assert.Assert(t, strings.Contains(out, cmd), "help missing %q:\n%s", cmd, out)
	}

	code, out = run(t, "prompt", "--help")
	assert.Equal(t, code, 0, out)
	for _, want := range []string{
		"--agent", "--version", "--prompt", "--prompt-file", "--model", "--access",
		"--allowed-tools", "--max-turns", "--max-budget-usd", "--output-file", "--args",
	} {
		assert.Assert(t, strings.Contains(out, want), "prompt help missing %q:\n%s", want, out)
	}
}

// Every case fails before a download, so none needs the network.
func TestFlagErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "unknown agent", args: []string{"--agent", "gemini", "--prompt", "x"}, want: "--agent"},
		{name: "bad access", args: []string{"--access", "all", "--prompt", "x"}, want: "--access"},
		{name: "no prompt", args: []string{"prompt"}, want: "exactly one of --prompt"},
		{name: "open-pr needs a title", args: []string{"open-pr"}, want: "exactly one of --title"},
		{name: "pr-comment needs a body", args: []string{"pr-comment"}, want: "exactly one of --body"},
		{name: "bad version", args: []string{"--version", "2.1", "--prompt", "x"}, want: "--version must be"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, out := run(t, tc.args...)
			assert.Assert(t, code != 0, "expected failure, got 0:\n%s", out)
			assert.Assert(t, strings.Contains(out, tc.want), "want %q in:\n%s", tc.want, out)
		})
	}
}

func TestUnknownFlag(t *testing.T) {
	code, out := run(t, "--nope")
	assert.Assert(t, code != 0, out)
	assert.Assert(t, strings.Contains(out, "unknown flag"), out)
}
