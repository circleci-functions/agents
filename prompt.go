package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/circleci-functions/toolkit/sdk"
)

type promptCmd struct {
	Agent        string `help:"The agent to run: claude-code or codex." default:"claude-code" enum:"claude-code,codex" example:"codex"`
	Version      string `help:"The agent's version: stable, latest, or an exact version such as \"2.1.332\". Codex has no stable channel, so stable means latest." default:"stable" example:"2.1.332"`
	Prompt       string `help:"The task for the agent. Use a YAML block (|) for several lines. Set this or --prompt-file." example:"Summarise what changed in the last 10 commits and flag anything risky."`
	PromptFile   string `name:"prompt-file" help:"Read the prompt from this file instead." example:".circleci/prompts/bump-versions.md"`
	Model        string `help:"Model to use. Defaults to the agent's own default." example:"claude-sonnet-5-5"`
	Access       string `help:"What the agent may do: read-only (read files and run nothing that needs permission) or edit (change files in the working directory)." default:"read-only" enum:"read-only,edit" example:"edit"`
	AllowedTools string `name:"allowed-tools" help:"Claude Code only. Comma- or newline-separated tools the agent may use without asking, such as Bash(go test:*)." example:"Read,Edit,Bash(go test:*)"`
	MaxTurns     int    `name:"max-turns" help:"Claude Code only. Stop after this many turns. 0 means no limit."`
	MaxBudgetUSD string `name:"max-budget-usd" help:"Claude Code only. Stop once API spend reaches this many US dollars." example:"2.00"`
	Cache        bool   `help:"Restore the agent from the job cache and save it after a fresh download. Set to false to always download." default:"true"`
	OutputFile   string `name:"output-file" help:"Also write the agent's final answer to this file, and store it as a job artifact." example:"agent-answer.md"`
	Args         string `help:"Extra arguments for the agent's CLI, split like a shell would." example:"--effort high"`

	DownloadURL string `name:"download-url" hidden:"" help:"Download the agent from this base URL instead of its usual one."`
	InstallDir  string `name:"install-dir" hidden:"" help:"Install the agent under this directory."`
}

// agent is one CLI the prompt command can drive.
type agent interface {
	// resolve turns a channel such as stable into the exact version it points at.
	resolve(ctx context.Context, version, downloadURL string) (string, error)
	// install downloads and verifies the binary, and returns its path and version.
	install(ctx context.Context, version, downloadURL, dir string) (bin, resolved string, err error)
	// args builds the command line for a run whose prompt arrives on stdin.
	args(c *promptCmd) []string
	// checkEnv fails when the job gives the agent no credentials.
	checkEnv(getenv func(string) string) error
}

func (c *promptCmd) Run(ctx context.Context, client *sdk.Client) error {
	a, err := c.validate()
	if err != nil {
		return err
	}
	if err := a.checkEnv(os.Getenv); err != nil {
		return err
	}
	prompt, err := c.prompt()
	if err != nil {
		return err
	}
	bin, version, err := installCached(ctx, client, c.Agent, a, c.Version, c.DownloadURL, defaultInstallDir(c.InstallDir), c.Cache)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "agents: running %s %s\n", c.Agent, version)

	extra, err := splitArgs(c.Args)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, append(a.args(c), extra...)...)
	cmd.Stdin = strings.NewReader(prompt)
	cmd.Stderr = os.Stderr
	cmd.Stdout = os.Stdout
	cmd.Env = append(withoutGitHubToken(os.Environ()), "DISABLE_AUTOUPDATER=1")
	if c.Agent == "codex" && os.Getenv("CODEX_API_KEY") == "" {
		// codex exec authenticates with CODEX_API_KEY.
		cmd.Env = append(cmd.Env, "CODEX_API_KEY="+os.Getenv("OPENAI_API_KEY"))
	}

	var answer strings.Builder
	if c.OutputFile != "" {
		cmd.Stdout = io.MultiWriter(os.Stdout, &answer)
	}
	runErr := cmd.Run()
	if c.OutputFile != "" {
		if err := c.writeAnswer(ctx, client, answer.String()); err != nil {
			return err
		}
	}
	if runErr != nil {
		return fmt.Errorf("agents: %s failed: %w", c.Agent, runErr)
	}
	return nil
}

// withoutGitHubToken drops the GitHub token from env. The agent can run code
// and read its own environment, and what it writes may end up in a public
// comment, so it never gets the token that open-pr and pr-comment need.
func withoutGitHubToken(env []string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, "GITHUB_TOKEN=") && !strings.HasPrefix(kv, "GH_TOKEN=") {
			out = append(out, kv)
		}
	}
	return out
}

// validate checks the flags without touching the network, and picks the agent.
func (c *promptCmd) validate() (agent, error) {
	if (c.Prompt == "") == (c.PromptFile == "") {
		return nil, errors.New("agents: set exactly one of --prompt and --prompt-file")
	}
	if c.Agent == "codex" {
		for flag, set := range map[string]bool{
			"--allowed-tools":  c.AllowedTools != "",
			"--max-turns":      c.MaxTurns != 0,
			"--max-budget-usd": c.MaxBudgetUSD != "",
		} {
			if set {
				return nil, fmt.Errorf("agents: %s works only with --agent claude-code", flag)
			}
		}
	}
	if err := checkVersion(c.Version); err != nil {
		return nil, err
	}
	if err := checkArgs(c.Args); err != nil {
		return nil, err
	}
	return newAgent(c.Agent), nil
}

func newAgent(name string) agent {
	if name == "codex" {
		return codex{}
	}
	return claude{}
}

func (c *promptCmd) prompt() (string, error) {
	if c.PromptFile == "" {
		return c.Prompt, nil
	}
	data, err := os.ReadFile(c.PromptFile)
	if err != nil {
		return "", fmt.Errorf("agents: read prompt file: %w", err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", fmt.Errorf("agents: prompt file %s is empty", c.PromptFile)
	}
	return string(data), nil
}

func (c *promptCmd) writeAnswer(ctx context.Context, client *sdk.Client, answer string) error {
	if err := os.WriteFile(c.OutputFile, []byte(answer), 0o600); err != nil {
		return fmt.Errorf("agents: write output file: %w", err)
	}
	err := client.StoreArtifacts(ctx, c.OutputFile, "agents/"+filepath.Base(c.OutputFile))
	if err != nil && !errors.Is(err, sdk.ErrNoServer) {
		fmt.Fprintf(os.Stderr, "agents: store %s as an artifact: %v\n", c.OutputFile, err)
	}
	return nil
}

func defaultInstallDir(override string) string {
	if override != "" {
		return override
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".cache", "agents")
	}
	return filepath.Join(os.TempDir(), "agents")
}

// checkVersion accepts stable, latest or a plain x.y.z version, so a version
// can never change the download URL's path.
func checkVersion(v string) error {
	if v == "stable" || v == "latest" {
		return nil
	}
	parts := strings.Split(v, ".")
	ok := len(parts) == 3
	for _, p := range parts {
		ok = ok && p != "" && strings.Trim(p, "0123456789") == ""
	}
	if !ok {
		return fmt.Errorf("agents: --version must be stable, latest or x.y.z, not %q", v)
	}
	return nil
}

// bypassFlags turn off the permission checks --access stands for.
var bypassFlags = []string{
	"--dangerously-skip-permissions",
	"--permission-mode",
	"--dangerously-bypass-approvals-and-sandbox",
	"--sandbox",
	"-s",
}

func checkArgs(s string) error {
	args, err := splitArgs(s)
	if err != nil {
		return err
	}
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		for _, b := range bypassFlags {
			if name == b {
				return fmt.Errorf("agents: --args can't set %s; use --access", b)
			}
		}
	}
	return nil
}

// splitArgs splits s into words like a shell would, minus expansion:
// whitespace separates, and single or double quotes group.
func splitArgs(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	var quote rune
	inWord := false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if inWord {
				args, inWord = append(args, cur.String()), false
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, errors.New("agents: --args has an unclosed quote")
	}
	if inWord {
		args = append(args, cur.String())
	}
	return args, nil
}

// splitList splits a comma- or newline-separated flag value.
func splitList(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
