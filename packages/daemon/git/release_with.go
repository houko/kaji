//go:build !js

package git

import (
	"context"
	"strings"
)

// releaseTags is where FetchReleases keeps the release tags of origin, apart from the user's own tags.
const releaseTags = "refs/kaji/releases/"

// FetchReleases brings the version tags of origin, with the commits they name, into a namespace of Kaji's own.
func (s *Service) FetchReleases(ctx context.Context, cwd string) error {
	return s.fetchRef(ctx, cwd, s.repoKey(ctx, cwd), "origin", "refs/tags/v*", releaseTags+"v*")
}

// ReleaseWith reports whether build contains commit, and names the first release of FetchReleases that brought it there, or "" when no release that build contains has it. It is false for a commit the repository does not have.
func (s *Service) ReleaseWith(ctx context.Context, cwd, commit, build string) (tag string, ok bool) {
	if !s.IsAncestor(ctx, cwd, commit, build) {
		return "", false
	}
	out, err := runGit(ctx, cwd, "for-each-ref", "--contains="+commit, "--merged="+build, "--sort=version:refname", "--count=1", "--format=%(refname)", releaseTags)
	if err != nil {
		return "", true
	}
	return strings.TrimPrefix(strings.TrimSpace(out), releaseTags), true
}
