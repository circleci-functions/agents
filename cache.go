package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/circleci-functions/toolkit/sdk"
)

// installCached is install, but restores the agent from the job cache before
// downloading it and saves it after a fresh download. A cache failure never
// fails the install.
func installCached(ctx context.Context, client *sdk.Client, name string, a agent, version, downloadURL, dir string, useCache bool) (bin, resolved string, err error) {
	if !useCache {
		return a.install(ctx, version, downloadURL, dir)
	}
	exact, err := a.resolve(ctx, version, downloadURL)
	if err != nil {
		return "", "", err
	}
	// install keeps each version in its own directory, so that is what to cache.
	agentDir := filepath.Join(dir, name, exact)
	fresh := false
	if _, statErr := os.Stat(agentDir); statErr != nil {
		key := fmt.Sprintf("agents-v1-%s-%s-%s", sdk.OSArch(), name, exact)
		_, rerr := client.RestoreCache(ctx, []string{key}, sdk.WithStepName("Restoring "+name+" cache"))
		sdk.LogCacheErr("restore", rerr)
		_, statErr = os.Stat(agentDir)
		fresh = statErr != nil
		defer func() {
			if fresh && err == nil {
				sdk.LogCacheErr("save", client.SaveCache(ctx, key, []string{agentDir}, sdk.WithStepName("Saving "+name+" cache")))
			}
		}()
	}
	return a.install(ctx, exact, downloadURL, dir)
}
