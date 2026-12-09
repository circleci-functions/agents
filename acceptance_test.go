//go:build acceptance

package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
)

// TestAcceptance_Install downloads each agent's real release, checks it
// against the published checksum, and runs it. It needs the network but no
// API key.
func TestAcceptance_Install(t *testing.T) {
	for _, tc := range []struct {
		agent string
		a     agent
	}{
		{"claude-code", claude{}},
		{"codex", codex{}},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			c := &promptCmd{Agent: tc.agent, Version: "stable"}
			bin, version, err := tc.a.install(context.Background(), c, t.TempDir())
			assert.NilError(t, err)
			out, err := exec.Command(bin, "--version").CombinedOutput()
			assert.NilError(t, err, string(out))
			assert.Assert(t, strings.Contains(string(out), version), "%s --version: %s", tc.agent, out)
			t.Logf("%s %s: %s", tc.agent, version, strings.TrimSpace(string(out)))
		})
	}
}
