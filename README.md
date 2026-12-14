# agents

A CircleCI function that runs an AI coding agent headless inside a job, with your own API key.
It installs the agent, checks the download against the checksum its publisher lists, and runs
it on one prompt in the job's working directory.

Agents: [Claude Code](https://docs.claude.com/en/docs/claude-code) (default) and
[Codex](https://github.com/openai/codex).

```yaml
functions:
  agents: github.com/circleci-functions/agents@v0.2.0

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

## Other commands

Run an agent, then publish what it did. `GITHUB_TOKEN` (or `GH_TOKEN`) must be set to a token
that can write to the repository; the commands read it from the environment and never take it
as a flag.

```yaml
steps:
  - checkout
  - agents/prompt:
      with:
        access: edit
        prompt: Bump the Go version in CI to 1.27, then write a pull request title and description to pr-message.md.
  - agents/open-pr:
      with:
        message-file: pr-message.md # first line is the title, the rest the description
```

`agents/open-pr` commits everything in the checkout, force-pushes the branch, and opens a draft
pull request, or updates the one a rerun already opened. It does nothing when nothing changed.
It commits as the token's user; for a GitHub App token, which has none, set `author`. Other
flags: `path`, `branch` (default `agents/<build number>`), `base`, `title`, `body`, `draft`,
`api-url`.

```yaml
steps:
  - agents/prompt:
      with:
        prompt: Review this pull request's diff and list any risks.
        output-file: review.md
  - agents/pr-comment:
      with:
        body-file: review.md
```

`agents/pr-comment` comments on the pull request that started the build, or the open one for
the branch, and does nothing when there is none. By default it edits this job's earlier
comment instead of adding another (`sticky: false` turns that off). Other flags: `body`, `pr`,
`api-url`.

`agents/install` installs the agent and puts it on `PATH`, to call from your own `run` steps.
It takes `agent`, `version` and `cache`.

## Recipe: review every pull request

An agent reads the pull request's diff and comments with what it finds. `agents/pr-comment`
edits the same comment on each push, so the pull request keeps one review rather than many.
Put `ANTHROPIC_API_KEY` and a `GITHUB_TOKEN` that can comment on pull requests in the context.

```yaml
functions:
  agents: github.com/circleci-functions/agents@v0.2.0

jobs:
  review:
    docker:
      - image: cimg/base:current
    steps:
      - checkout
      - run: git fetch --quiet origin main # the diff needs the base branch
      - agents/prompt:
          with:
            allowed-tools: Bash(git diff:*),Bash(git log:*),Read,Grep,Glob
            max-turns: 20
            max-budget-usd: "1.00"
            output-file: review.md
            prompt: |
              Review this pull request: run `git diff origin/main...HEAD` and read the
              changed files. Report bugs, missing tests and risky changes, most serious
              first, each with a file and line. Skip style. If you find nothing, say so
              in one line. Write Markdown, under 400 words.
      - agents/pr-comment:
          with:
            body-file: review.md

workflows:
  main:
    jobs:
      - review:
          context: [ai-agents]
```

The comment is posted only when the build belongs to a pull request. Pull requests from forks
don't get the context's secrets, so they are not reviewed.

## Credentials

The function takes no key as a flag. Put the agent's credentials in a context:

| Agent | Variables |
|---|---|
| `claude-code` | `ANTHROPIC_API_KEY`, or any other way Claude Code authenticates (Bedrock, Vertex AI) |
| `codex` | `CODEX_API_KEY` or `OPENAI_API_KEY` |

## What the agent can see

The agent gets the job's environment, including `ANTHROPIC_API_KEY`, except `GITHUB_TOKEN` and
`GH_TOKEN`. It can run code and its output may end up in a public comment, so the token that
`open-pr` and `pr-comment` use stays out of its reach. Put the token in the context as usual:
those commands read it themselves.

## Access

By default the agent can only read. Claude Code runs with `--permission-mode dontAsk`, so any
tool that needs permission is refused, and Codex runs in its `read-only` sandbox. Set
`access: edit` to let it change files in the working directory, and, for Claude Code, list the
commands it may run in `allowed-tools`.

A scheduled job that updates dependencies and opens a pull request:

```yaml
functions:
  agents: github.com/circleci-functions/agents@v0.2.0
  setup-github-cli: github.com/circleci-functions/setup-github-cli@v0.4.0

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
| `cache` | `true` | Restore the agent from the job cache and save it after a fresh download, so reruns skip the download. `false` always downloads. |
| `output-file` | | Also write the agent's final answer to this file, and store it as a job artifact. |
| `args` | | Extra arguments for the agent's CLI, such as `--effort high`. They can't change the access settings. |

The step fails when the agent exits non-zero.

## Platforms

Linux (glibc and musl), macOS and Windows, on amd64 and arm64.
