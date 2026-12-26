package protocol

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
	"time"
)

// The deploy RPCs plan and make deploys of a workspace with github.com/nsgo-dev/nsgo-deployer, whose types those below mirror. A request names a workspace and one of the targets in the DeployFile at its root, never a path, a credential or a setting of a platform. The daemon's machine holds the credentials, and no answer contains one. All of them need workspace.write, as also a status signs in with them at a server the file names. Daemons that answer them advertise ServerFeatures.Deploy.
const (
	MsgDeployProjectReq   = "deploy.project.request"
	MsgDeployProjectResp  = "deploy.project.response"
	MsgDeployStatusReq    = "deploy.status.request"
	MsgDeployStatusResp   = "deploy.status.response"
	MsgDeployReleasesReq  = "deploy.releases.request"
	MsgDeployReleasesResp = "deploy.releases.response"
	// MsgDeployPlanReq changes nothing. The daemon keeps the plan for DeployPlanTTL, for one MsgDeployApplyReq on any connection.
	MsgDeployPlanReq  = "deploy.plan.request"
	MsgDeployPlanResp = "deploy.plan.response"
	// MsgDeployApplyReq starts to make a plan's changes (DeployApplyRequest) and MsgDeployLogsReq to read an app's output (DeployLogsRequest). Both answer with the first DeployPart; while a part is not Done, MsgDeployReadReq answers with the next one, which is empty if nothing happens for a while.
	//
	// An apply does not end with the connection that started it, only on MsgDeployCancelReq or with the daemon. A client that lost its connection asks the same daemon again for the answer it misses, on the next one: the same request does not start a second run. Logs end some time after the last read.
	MsgDeployApplyReq   = "deploy.apply.request"
	MsgDeployApplyResp  = "deploy.apply.response"
	MsgDeployLogsReq    = "deploy.logs.request"
	MsgDeployLogsResp   = "deploy.logs.response"
	MsgDeployReadReq    = "deploy.read.request"
	MsgDeployReadResp   = "deploy.read.response"
	MsgDeployCancelReq  = "deploy.cancel.request"
	MsgDeployCancelResp = "deploy.cancel.response"
	// MsgDeployAppliesReq lists the applies under way in a workspace, whoever started them (DeployProjectRequest), and MsgDeployFollowReq reads one from its beginning (DeployFollowRequest) in a run of its own, with the same answers as MsgDeployLogsReq. Cancelling that run only ends the reading; the apply ends when its own RunID is cancelled.
	MsgDeployAppliesReq  = "deploy.applies.request"
	MsgDeployAppliesResp = "deploy.applies.response"
	MsgDeployFollowReq   = "deploy.follow.request"
	MsgDeployFollowResp  = "deploy.follow.response"
)

const (
	// DeployFile is the project file in the root of a workspace.
	DeployFile = "nsgo-deployer.yaml"
	// DeployPlanTTL is how long a plan can be applied.
	DeployPlanTTL = 30 * time.Minute
)

// DeployProjectRequest asks for the targets of a workspace.
type DeployProjectRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// DeployProject is what a workspace's DeployFile says.
type DeployProject struct {
	// Found is false for a workspace without the file, which is no error.
	Found   bool           `json:"found"`
	App     string         `json:"app,omitempty"`
	Image   string         `json:"image,omitempty"`
	Targets []DeployTarget `json:"targets,omitempty"`
}

// DeployTarget is one place to deploy to.
type DeployTarget struct {
	Name     string `json:"name"`
	Platform string `json:"platform"` // k8s | fly | railway | dockerhost | argocd
	// App is what the app is called there, which can differ from DeployProject.App. Older daemons leave it empty, and know no such difference; see AppName.
	App string `json:"app,omitempty"`
	// Destination says in words where the target deploys to, for a person to check.
	Destination string `json:"destination"`
}

// AppName is what the app of p is called on the target t.
func (p DeployProject) AppName(t DeployTarget) string { return cmp.Or(t.App, p.App) }

// DeployTargetRequest asks for the status or the releases of the app on a target.
type DeployTargetRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Target      string `json:"target"`
	// App, unless empty, is the name of the app the client shows for the target. The request is refused if the file names another one by now.
	App string `json:"app,omitempty"`
}

// DeployState is the overall condition of an app.
type DeployState string

const (
	DeployAbsent   DeployState = "absent"
	DeployUpdating DeployState = "updating"
	DeployRunning  DeployState = "running"
	DeployIdle     DeployState = "idle" // stopped or sleeping, and nothing is wrong
	DeployFailing  DeployState = "failing"
)

// DeployStatus is what is running now.
type DeployStatus struct {
	State    DeployState `json:"state"`
	Release  string      `json:"release,omitempty"`
	Image    string      `json:"image,omitempty"`
	Ready    int         `json:"ready"`
	Wanted   int         `json:"wanted"`
	URLs     []string    `json:"urls,omitempty"`
	Problems []string    `json:"problems,omitempty"`
	// NewerFailed says that a release newer than Release failed and Release still serves. State and Problems are then about the newer one.
	NewerFailed bool `json:"newerFailed,omitempty"`
}

// DeployRelease is one configuration that ran.
type DeployRelease struct {
	ID         string    `json:"id"`
	Image      string    `json:"image,omitempty"`
	Time       time.Time `json:"time"`
	Current    bool      `json:"current,omitempty"`
	Healthy    bool      `json:"healthy,omitempty"`    // it became healthy at least once; false also means unknown
	NoRollback string    `json:"noRollback,omitempty"` // why this release cannot be restored; empty if it can
}

// DeployReleases lists the releases the platform still knows, newest first.
type DeployReleases struct {
	Releases []DeployRelease `json:"releases"`
}

// DeployPlanKind is what a plan is for.
type DeployPlanKind string

const (
	DeployPlanDeploy   DeployPlanKind = "deploy"
	DeployPlanRollback DeployPlanKind = "rollback"
	DeployPlanDestroy  DeployPlanKind = "destroy"
)

// DeployPlanRequest asks for the changes that a deploy, a rollback or a destroy would make.
type DeployPlanRequest struct {
	DeployTargetRequest
	Kind DeployPlanKind `json:"kind"`
	// Image is deployed instead of the one in the file. Only for DeployPlanDeploy.
	Image string `json:"image,omitempty"`
	// Release is the one a DeployPlanRollback brings back.
	Release string `json:"release,omitempty"`
	// Adopt names the app that a DeployPlanDeploy may take over although something else created it, after DeployErrAdoptable. It has to be the app of the target. Older daemons ignore it and refuse again.
	Adopt string `json:"adopt,omitempty"`
}

// DeployPlan is a set of changes nobody has made yet.
type DeployPlan struct {
	ID          string         `json:"id"`
	Kind        DeployPlanKind `json:"kind"`
	App         string         `json:"app"`
	Destination string         `json:"destination"` // where this plan makes its changes
	Changes     []DeployChange `json:"changes,omitempty"`
	Warnings    []string       `json:"warnings,omitempty"`
	// NotRunning says that nothing is left to change and yet the release does not run, as another program has to pick it up, such as Argo CD.
	NotRunning bool      `json:"notRunning,omitempty"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

// DeployChange is one resource a plan touches.
type DeployChange struct {
	Action   string              `json:"action"` // create | update | delete
	Resource string              `json:"resource"`
	Fields   []DeployFieldChange `json:"fields,omitempty"`
	Native   json.RawMessage     `json:"native,omitempty"` // the object sent to the platform, with secrets masked
}

// DeployFieldChange is one field that differs. An empty Old or New means that the field is not there.
type DeployFieldChange struct {
	Path  string `json:"path"`
	Old   string `json:"old,omitempty"`
	New   string `json:"new,omitempty"`
	Drift bool   `json:"drift,omitempty"` // the live value was changed by someone else
}

// DeployApplyRequest makes the changes of a plan that was made for the same workspace and target. The client picks RunID, so it can ask again after losing its connection and cancel a run whose first answer has not come.
type DeployApplyRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Target      string `json:"target"`
	PlanID      string `json:"planId"`
	RunID       string `json:"runId"`
}

// DeployApplies are the applies under way in a workspace.
type DeployApplies struct {
	Applies []DeployApply `json:"applies"`
}

// DeployApply is an apply under way.
type DeployApply struct {
	RunID string `json:"runId"`
	// Target is the target as it was when the plan was made.
	Target DeployTarget `json:"target"`
	// Release is the one a DeployPlanRollback brings back.
	Release string     `json:"release,omitempty"`
	Plan    DeployPlan `json:"plan"`
}

// DeployFollowRequest reads the apply that runs as ApplyID in a run of its own.
type DeployFollowRequest struct {
	WorkspaceID string `json:"workspaceId"`
	ApplyID     string `json:"applyId"`
	RunID       string `json:"runId"`
}

// DeployLogsRequest reads the app's output on a target.
type DeployLogsRequest struct {
	DeployTargetRequest
	RunID  string `json:"runId"`
	Follow bool   `json:"follow,omitempty"`
	// Since leaves out older lines; zero means everything the platform still has.
	Since time.Time `json:"since,omitzero"`
}

// DeployRunID names an apply or logs to read from or cancel.
type DeployRunID struct {
	RunID string `json:"runId"`
	// Part is how many parts the reader has. The daemon keeps the last one it sent until the next is asked for, as its answer may have been lost with the connection.
	Part int `json:"part,omitempty"`
}

// DeployPart is what happened since the part before it, and how the run ended when Done. Applies have Events and logs have Lines.
type DeployPart struct {
	Events []DeployEvent   `json:"events,omitempty"`
	Lines  []DeployLogLine `json:"lines,omitempty"`
	Done   bool            `json:"done,omitempty"`
	Error  *DeployError    `json:"error,omitempty"`
}

// DeployEvent is progress of an apply.
type DeployEvent struct {
	Time    time.Time `json:"time"`
	Change  int       `json:"change"` // index into DeployPlan.Changes, or -1 while waiting for health
	Done    bool      `json:"done,omitempty"`
	Undone  bool      `json:"undone,omitempty"` // the change was done and has been taken back, because the deploy failed
	Message string    `json:"message,omitempty"`
}

// DeployLogLine is one line of an app's output.
type DeployLogLine struct {
	Time     time.Time `json:"time"`
	Instance string    `json:"instance,omitempty"` // pod, Machine or container
	Text     string    `json:"text"`
}

// Codes of a DeployError.
const (
	DeployErrFailed      = "deploy_failed" // none of the others
	DeployErrStale       = "deploy_stale"
	DeployErrNotOwned    = "deploy_not_owned"
	DeployErrAdoptable   = "deploy_adoptable" // like DeployErrNotOwned, but a plan with DeployPlanRequest.Adopt takes the app over
	DeployErrUnhealthy   = "deploy_unhealthy"
	DeployErrCommand     = "deploy_release_command" // the release command failed, and what ran before still runs
	DeployErrPending     = "deploy_pending"         // no failure: the changes are made and wait for something else, such as a pull request to be merged
	DeployErrPlanUsed    = "deploy_plan_used"
	DeployErrPlanExpired = "deploy_plan_expired" // the daemon does not have the plan, or not any more
	DeployErrNoRelease   = "deploy_no_release"
	DeployErrCanceled    = "deploy_canceled"
)

// IsDeployErrorCode reports whether code belongs to a DeployError.
func IsDeployErrorCode(code string) bool { return strings.HasPrefix(code, "deploy_") }

// DeployError says why a deploy request or run failed. An error the client returns for one is also the error of github.com/nsgo-dev/nsgo-deployer that the code stands for.
type DeployError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *DeployError) Error() string { return e.Message }

func (e *DeployError) Is(target error) bool {
	return target == context.Canceled && e.Code == DeployErrCanceled
}
