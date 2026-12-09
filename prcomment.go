package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/circleci-functions/toolkit/sdk"
)

// maxComment is under GitHub's 65536-character limit on a comment.
const maxComment = 65000

type prCommentCmd struct {
	Body     string `help:"The comment text. Set this or --body-file." example:"Build looks good."`
	BodyFile string `name:"body-file" help:"Read the comment from this file, such as the output file of agents/prompt." example:"review.md"`
	PR       string `name:"pr" help:"Pull request number or URL. Defaults to the pull request that started the pipeline, or else the open one for the branch." example:"42"`
	Sticky   bool   `help:"Edit this job's earlier comment instead of adding a new one. Set to false to always add one." default:"true"`
	APIURL   string `name:"api-url" help:"GitHub API URL, for GitHub Enterprise Server." default:"https://api.github.com" example:"https://ghe.example.com/api/v3"`
}

func (c *prCommentCmd) Run(ctx context.Context, _ *sdk.Client) error {
	body, err := c.text()
	if err != nil {
		return err
	}
	gh, err := newGitHub(c.APIURL)
	if err != nil {
		return err
	}
	owner, repo := os.Getenv("CIRCLE_PROJECT_USERNAME"), os.Getenv("CIRCLE_PROJECT_REPONAME")
	if owner == "" || repo == "" {
		return errors.New("agents: CIRCLE_PROJECT_USERNAME and CIRCLE_PROJECT_REPONAME are not set; is this running in a job?")
	}
	repoPath := "/repos/" + owner + "/" + repo

	n, err := c.number(ctx, gh, owner, repoPath)
	if err != nil {
		return err
	}
	if n == 0 {
		fmt.Fprintln(os.Stderr, "agents: no pull request for this build, so no comment")
		return nil
	}

	marker := ""
	if c.Sticky {
		marker = "<!-- agents/pr-comment:" + os.Getenv("CIRCLE_JOB") + " -->\n"
	}
	body = marker + body
	comments := repoPath + "/issues/" + strconv.Itoa(n) + "/comments"
	if c.Sticky {
		id, err := findComment(ctx, gh, comments, marker)
		if err != nil {
			return err
		}
		if id != 0 {
			return gh.do(ctx, "PATCH", repoPath+"/issues/comments/"+strconv.Itoa(id), map[string]string{"body": body}, nil)
		}
	}
	return gh.do(ctx, "POST", comments, map[string]string{"body": body}, nil)
}

func (c *prCommentCmd) text() (string, error) {
	if (c.Body == "") == (c.BodyFile == "") {
		return "", errors.New("agents: set exactly one of --body and --body-file")
	}
	body := c.Body
	if c.BodyFile != "" {
		data, err := os.ReadFile(c.BodyFile)
		if err != nil {
			return "", fmt.Errorf("agents: read body file: %w", err)
		}
		body = string(data)
	}
	if body = strings.TrimSpace(body); body == "" {
		return "", errors.New("agents: the comment is empty")
	}
	if len(body) > maxComment {
		body = body[:maxComment] + "\n\n(truncated)"
	}
	return body, nil
}

// number returns the pull request to comment on, or 0 when there is none.
func (c *prCommentCmd) number(ctx context.Context, gh *github, owner, repoPath string) (int, error) {
	ref := c.PR
	if ref == "" {
		ref = os.Getenv("CIRCLE_PULL_REQUEST")
	}
	if ref != "" {
		n, err := strconv.Atoi(path.Base(strings.TrimSuffix(ref, "/")))
		if err != nil {
			return 0, fmt.Errorf("agents: --pr must be a number or a pull request URL, not %q", ref)
		}
		return n, nil
	}
	branch := os.Getenv("CIRCLE_BRANCH")
	if branch == "" {
		return 0, nil
	}
	var open []struct {
		Number int `json:"number"`
	}
	err := gh.do(ctx, "GET", repoPath+"/pulls?state=open&head="+url.QueryEscape(owner+":"+branch), nil, &open)
	if err != nil || len(open) == 0 {
		return 0, err
	}
	return open[0].Number, nil
}

// findComment returns the ID of the comment starting with marker, or 0.
func findComment(ctx context.Context, gh *github, comments, marker string) (int, error) {
	for page := 1; ; page++ {
		var batch []struct {
			ID   int    `json:"id"`
			Body string `json:"body"`
		}
		if err := gh.do(ctx, "GET", comments+"?per_page=100&page="+strconv.Itoa(page), nil, &batch); err != nil {
			return 0, err
		}
		for _, cm := range batch {
			if strings.HasPrefix(cm.Body, marker) {
				return cm.ID, nil
			}
		}
		if len(batch) < 100 {
			return 0, nil
		}
	}
}
