package protocol

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// GitHub sign-in of the daemon, and projects whose folder the daemon chooses. No message carries the token.
const (
	MsgGitHubStatusReq         = "github.status.request"
	MsgGitHubStatusResp        = "github.status.response"
	MsgGitHubConnectStartReq   = "github.connect_start.request"
	MsgGitHubConnectStartResp  = "github.connect_start.response"
	MsgGitHubConnectCancelReq  = "github.connect_cancel.request"
	MsgGitHubConnectCancelResp = "github.connect_cancel.response"
	MsgGitHubDisconnectReq     = "github.disconnect.request"
	MsgGitHubDisconnectResp    = "github.disconnect.response"
	MsgGitHubRepoListReq       = "github.repo.list.request"
	MsgGitHubRepoListResp      = "github.repo.list.response"

	MsgProjectImportReq  = "project.import.request"
	MsgProjectImportResp = "project.import.response"
	MsgProjectSyncReq    = "project.sync.request"
	MsgProjectSyncResp   = "project.sync.response"
)

// GitHubStatus is the daemon's own GitHub sign-in.
type GitHubStatus struct {
	Connected bool   `json:"connected"`
	Login     string `json:"login,omitempty"`
	// ClientID is the OAuth app that signs in; without one GitHub sign-in is not set up.
	ClientID string `json:"clientId,omitempty"`
	// Pending is the sign-in that waits for the user to enter its code.
	Pending *GitHubDeviceCode `json:"pending,omitempty"`
	// Error is why the last sign-in did not finish.
	Error string `json:"error,omitempty"`
	// AccessURL is the page on GitHub where the user takes the app's access back.
	AccessURL string `json:"accessUrl,omitempty"`
}

// GitHubDeviceCode is what the user enters on GitHub, on any device, to sign the daemon in.
type GitHubDeviceCode struct {
	UserCode        string    `json:"userCode"`
	VerificationURL string    `json:"verificationUrl"`
	ExpiresAt       time.Time `json:"expiresAt"`
}

// GitHubConnectStartRequest starts a sign-in, in place of one that still waits. A ClientID is kept in the daemon's configuration.
type GitHubConnectStartRequest struct {
	ClientID string `json:"clientId,omitempty"`
}

// GitHubRepoListRequest asks for the repositories the signed-in user can reach, the last pushed first. Every word of Query has to be in the full name or the description.
type GitHubRepoListRequest struct {
	Query string `json:"query,omitempty"`
	Limit int    `json:"limit,omitempty"`
	// Refresh asks GitHub again instead of answering from the list of the last minute.
	Refresh bool `json:"refresh,omitempty"`
}

type GitHubRepoListResponse struct {
	Repos []ForgeRepoSummary `json:"repos"`
	// Total is how many repositories match, also beyond Limit.
	Total int `json:"total"`
}

// ProjectImportRequest makes a repository (owner/repo on GitHub, or any address git understands) a project. The daemon chooses its folder below ProjectsConfig.Root.
type ProjectImportRequest struct {
	Repo string `json:"repo"`
	// Protocol is "https" (the default) or "ssh", for owner/repo.
	Protocol string `json:"protocol,omitempty"`
}

type ProjectImportResponse struct {
	Project Project `json:"project"`
	// Existing is set when the host had the repository, as a project anywhere or in the folder the daemon chooses, so nothing was cloned.
	Existing bool `json:"existing,omitempty"`
}

// ProjectSyncRequest has a connected host (ID or name) import the repository of a project of this daemon. The host clones it with its own access; only what was pushed arrives.
type ProjectSyncRequest struct {
	ProjectID string `json:"projectId"`
	HostID    string `json:"hostId"`
}

type ProjectSyncResponse struct {
	ProjectImportResponse
	Host PlacedHost `json:"host"`
}

// ProjectsConfig is about projects whose folder the daemon chooses.
type ProjectsConfig struct {
	// Root is the folder imported repositories are cloned below, as <host>/<owner>/<repo>. The default is projects in the Kaji home.
	Root string `json:"root,omitempty" yaml:"root,omitempty"`
	// GitHubClientID is the OAuth app, with device flow enabled, that signs this daemon in to GitHub. It is no secret.
	GitHubClientID string `json:"githubClientId,omitempty" yaml:"github_client_id,omitempty"`
}

// Validate refuses a folder that would depend on where the daemon was started.
func (c ProjectsConfig) Validate() error {
	return validateFolder("imported projects", c.Root)
}

// WorktreesConfig is about worktrees the caller names no folder for.
type WorktreesConfig struct {
	// Root is the folder new worktrees go to, as <repository>-wt-<branch>. Without one each goes beside its repository. It is sent when it is empty too: a config that leaves it out comes from a client that does not know it and must not clear it.
	Root string `json:"root" yaml:"root,omitempty"`
}

// Validate refuses a folder that would depend on where the daemon was started.
func (c WorktreesConfig) Validate() error {
	return validateFolder("worktrees", c.Root)
}

func validateFolder(what, folder string) error {
	folder = strings.TrimSpace(folder)
	if folder == "" || folder == "~" || strings.HasPrefix(folder, "~/") || strings.HasPrefix(folder, `~\`) || filepath.IsAbs(folder) {
		return nil
	}
	return fmt.Errorf("the folder for %s must be an absolute path or start with ~/: %s", what, folder)
}
