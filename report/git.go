package report

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

// DetectGit gathers git metadata on a best-effort basis. Common CI environment
// variables win over shelling out to git; failures yield empty fields.
func DetectGit(ctx context.Context) GitInfo {
	g := GitInfo{
		SHA:    firstEnv("GITHUB_SHA", "CI_COMMIT_SHA", "GIT_COMMIT"),
		Branch: firstEnv("GITHUB_REF_NAME", "CI_COMMIT_REF_NAME", "GIT_BRANCH"),
	}
	if g.SHA == "" {
		g.SHA = gitOut(ctx, "rev-parse", "HEAD")
	}
	if g.Branch == "" {
		g.Branch = gitOut(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	}
	g.Dirty = gitOut(ctx, "status", "--porcelain") != ""
	return g
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

func gitOut(ctx context.Context, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
