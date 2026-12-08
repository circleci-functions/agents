# agents

A CircleCI function that runs an AI coding agent headless inside a job, with your own API key.
It installs the agent, checks the download against the checksum its publisher lists, and runs
it on one prompt in the job's working directory.

Agents: [Claude Code](https://docs.claude.com/en/docs/claude-code) (default) and
[Codex](https://github.com/openai/codex).

```yaml
functions:
  agents: github.com/circleci-functions/agents@v0.1.0

jobs:
  explain:
    docker:
      - image: cimg/base:current
    steps:
      - checkout
      - agents/prompt:
          with:
            prompt: Summarise what changed in the last 10 commits and flag anything risky.
            output-file: summary.md

workflows:
  main:
    jobs:
      - explain:
          context: [ai-agents] # holds ANTHROPIC_API_KEY
```

## Credentials

The function takes no key as a flag. Put the agent's credentials in a context:

| Agent | Variables |
|---|---|
| `claude-code` | `ANTHROPIC_API_KEY`, or any other way Claude Code authenticates (Bedrock, Vertex AI) |
| `codex` | `CODEX_API_KEY` or `OPENAI_API_KEY` |

## Access

By default the agent can only read. Claude Code runs with `--permission-mode dontAsk`, so any
tool that needs permission is refused, and Codex runs in its `read-only` sandbox. Set
`access: edit` to let it change files in the working directory, and, for Claude Code, list the
commands it may run in `allowed-tools`.

A scheduled job that updates dependencies and opens a pull request:

```yaml
functions:
  agents: github.com/circleci-functions/agents@v0.1.0
  setup-github-cli: github.com/circleci-functions/setup-github-cli@v0.3.0

jobs:
  maintain:
    docker:
      - image: cimg/go:1.27
    steps:
      - checkout
      - setup-github-cli
      - agents/prompt:
          with:
            prompt-file: .circleci/prompts/update-dependencies.md
            access: edit
            allowed-tools: |
              Bash(go test:*)
              Bash(git checkout -b:*)
              Bash(git commit:*)
              Bash(git push:*)
              Bash(gh pr create:*)
            max-turns: 60
            max-budget-usd: "3.00"
```

Treat what the agent reads as untrusted input: a prompt can be steered by the files, issues or
logs it is given. Grant the fewest tools the task needs, and keep tokens that can push or merge
out of jobs that read untrusted content.

## Flags

| Flag | Default | Description |
|---|---|---|
| `agent` | `claude-code` | `claude-code` or `codex`. |
| `version` | `stable` | `stable`, `latest` or an exact version such as `"2.1.332"`. Codex has no stable channel, so `stable` means its latest release. |
| `prompt` | | The task. Use a YAML block (`\|`) for several lines. Set this or `prompt-file`. |
| `prompt-file` | | Read the prompt from a file in the repository. |
| `model` | the agent's default | Model name or alias. |
| `access` | `read-only` | `read-only` or `edit`. |
| `allowed-tools` | | Claude Code only. Comma- or newline-separated tools the agent may use without asking. |
| `max-turns` | no limit | Claude Code only. Stop after this many turns. |
| `max-budget-usd` | no limit | Claude Code only. Stop once API spend reaches this amount. |
| `output-file` | | Also write the agent's final answer to this file, and store it as a job artifact. |
| `args` | | Extra arguments for the agent's CLI, such as `--effort high`. They can't change the access settings. |

The step fails when the agent exits non-zero.

## Platforms

Linux (glibc and musl), macOS and Windows, on amd64 and arm64.
