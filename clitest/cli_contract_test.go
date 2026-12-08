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
	assert.Assert(t, strings.Contains(out, "run"), out)
}

func TestUnknownFlag(t *testing.T) {
	code, out := run(t, "--nope")
	assert.Assert(t, code != 0, out)
	assert.Assert(t, strings.Contains(out, "unknown flag"), out)
}
