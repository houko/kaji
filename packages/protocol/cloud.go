package protocol

import "time"

const (
	// MsgCloudStatusReq lists the cloud providers the daemon knows and the nodes it runs.
	MsgCloudStatusReq  = "cloud.status.get.request"
	MsgCloudStatusResp = "cloud.status.get.response"
	// MsgCloudLoginReq stores a provider's credentials on the daemon. No message returns them.
	MsgCloudLoginReq   = "cloud.credentials.set.request"
	MsgCloudLoginResp  = "cloud.credentials.set.response"
	MsgCloudLogoutReq  = "cloud.credentials.delete.request"
	MsgCloudLogoutResp = "cloud.credentials.delete.response"
	// MsgCloudQuoteReq prices a node without creating anything.
	MsgCloudQuoteReq  = "cloud.node.quote.request"
	MsgCloudQuoteResp = "cloud.node.quote.response"
	// MsgCloudApproveReq accepts the price of a quote, or leaves it to the budget of the cloud pool. Besides it, only the pool itself creates nodes.
	MsgCloudApproveReq  = "cloud.node.approve.request"
	MsgCloudApproveResp = "cloud.node.approve.response"
	MsgCloudDestroyReq  = "cloud.node.destroy.request"
	MsgCloudDestroyResp = "cloud.node.destroy.response"
	// MsgCloudActivityReq asks the daemon on a node whether it still works on something or holds work that exists nowhere else.
	MsgCloudActivityReq  = "cloud.activity.get.request"
	MsgCloudActivityResp = "cloud.activity.get.response"
	// MsgCloudNodesChanged tells clients to read the status again.
	MsgCloudNodesChanged = "cloud.nodes.changed"
)

// CloudNodePhase is where a node is in its life.
type CloudNodePhase string

const (
	CloudNodeCreating   CloudNodePhase = "creating"
	CloudNodeBooting    CloudNodePhase = "booting"
	CloudNodeInstalling CloudNodePhase = "installing"
	CloudNodeReady      CloudNodePhase = "ready"
	// CloudNodePaused is a node of the pool whose machine was stopped because the budget is used up. It keeps its disk and starts again when the budget allows.
	CloudNodePaused     CloudNodePhase = "paused"
	CloudNodeDestroying CloudNodePhase = "destroying"
	// CloudNodeFailed is a node that did not come up. Its machine is already destroyed; the record keeps the reason until it is dismissed with a destroy request.
	CloudNodeFailed CloudNodePhase = "failed"
)

// CloudIdleNever as IdleMinutes keeps a node until someone destroys it.
const CloudIdleNever = -1

// CloudProvider describes one cloud and whether the daemon has credentials for it.
type CloudProvider struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Configured   bool   `json:"configured"`
	Region       string `json:"region"`
	InstanceType string `json:"instanceType"`
	// Fields are the credential fields the provider needs.
	Fields []CloudCredentialField `json:"fields"`
	// Requires names the parts of CloudNodeSpec that have no default there: "subnet" and "securityGroup".
	Requires []string `json:"requires,omitempty"`
	// AllowedTypes are the machine types that may be created; empty or CloudAnyType allows all.
	AllowedTypes []string `json:"allowedTypes,omitempty"`
	// Images are the image layers a node can start from, and Image the one it gets when it names none.
	Images []string `json:"images,omitempty"`
	Image  string   `json:"image,omitempty"`
	// Budget is the provider's own; what other providers cost does not count against it.
	Budget *CloudBudget `json:"budget,omitempty"`
}

// CloudBudget is what the nodes of one provider may cost per UTC day and what they cost today, by the list price of the machines. The pool's provider also counts disks, addresses and stored images. Traffic is in none of the sums.
type CloudBudget struct {
	DailyUSD float64 `json:"dailyUsd"`
	SpentUSD float64 `json:"spentUsd"`
	// ReservedUSD is what today costs if every machine that exists runs until its end, or until the budget stops those of the pool.
	ReservedUSD float64 `json:"reservedUsd"`
	// HourlyUSD is what everything that exists now costs per hour.
	HourlyUSD float64 `json:"hourlyUsd"`
	// Images and ImagesGB are the stored node images.
	Images   int `json:"images,omitempty"`
	ImagesGB int `json:"imagesGb,omitempty"`
	// ResetsAt is when the next day begins.
	ResetsAt time.Time `json:"resetsAt"`
	// Uncounted is how many nodes have no price in USD and are in none of the sums.
	Uncounted int `json:"uncounted,omitempty"`
}

// CloudCredentialField is one part of a provider's credentials.
type CloudCredentialField struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Env   string `json:"env"`
}

// CloudNodeSpec is what a node is made of. Empty fields take the provider's defaults.
type CloudNodeSpec struct {
	Provider      string `json:"provider"`
	Name          string `json:"name,omitempty"`
	Region        string `json:"region,omitempty"`
	Zone          string `json:"zone,omitempty"`
	InstanceType  string `json:"instanceType,omitempty"`
	DiskGB        int    `json:"diskGb,omitempty"`
	Subnet        string `json:"subnet,omitempty"`
	SecurityGroup string `json:"securityGroup,omitempty"`
	// Image is an image layer of CloudProvider.Images. Empty takes the one of the project, then the provider's default.
	Image string `json:"image,omitempty"`
	// Project is the ID, name or folder of the daemon's project whose kaji.yaml and files choose the image; empty looks for the project of Repo.
	Project string `json:"project,omitempty"`
	// IdleMinutes destroys the node after that long without work; 0 takes the default, CloudIdleNever turns it off.
	IdleMinutes int `json:"idleMinutes,omitempty"`
	// Repo is cloned on the node once it is ready, so that placement can put work for it there.
	Repo string `json:"repo,omitempty"`
	// Exclusive keeps placement away from the node: only work that names it runs there.
	Exclusive bool `json:"exclusive,omitempty"`
}

// CloudPrice is what a machine costs per hour, in the currency the provider bills.
type CloudPrice struct {
	Known    bool    `json:"known"`
	Hourly   float64 `json:"hourly,omitempty"`
	Currency string  `json:"currency,omitempty"`
	// Note says what the price leaves out, or why it is unknown.
	Note string `json:"note,omitempty"`
}

// CloudQuoteRequest prices a node.
type CloudQuoteRequest struct {
	Spec CloudNodeSpec `json:"spec"`
	// Setup is a shell script that runs on the node after its tools are installed and before kaji starts there.
	Setup string `json:"setup,omitempty"`
}

// CloudQuote is an offer that the user may approve until it expires.
type CloudQuote struct {
	ID        string        `json:"id"`
	Spec      CloudNodeSpec `json:"spec"`
	Arch      string        `json:"arch"`
	Price     CloudPrice    `json:"price"`
	ExpiresAt time.Time     `json:"expiresAt"`
	// Covered reports that the pool's allowlist and budget cover the node, so that nobody has to accept its price; NotCovered is why they do not.
	Covered    bool   `json:"covered,omitempty"`
	NotCovered string `json:"notCovered,omitempty"`
	// ImageNote says why the node gets its image and what happens without one.
	ImageNote string `json:"imageNote,omitempty"`
	// EveryAPIQuotaUSD is what the node's own EveryAPI token may spend; 0 means that it gets none.
	EveryAPIQuotaUSD float64 `json:"everyapiQuotaUsd,omitempty"`
}

// CloudApproveRequest repeats the price the user saw, so that an approval cannot stand for another one.
type CloudApproveRequest struct {
	QuoteID  string  `json:"quoteId"`
	Hourly   float64 `json:"hourly,omitempty"`
	Currency string  `json:"currency,omitempty"`
	// AcceptUnknownPrice approves a quote whose price the provider did not tell.
	AcceptUnknownPrice bool `json:"acceptUnknownPrice,omitempty"`
	// WithinBudget creates the node only if the pool's budget still covers it, and accepts no price.
	WithinBudget bool `json:"withinBudget,omitempty"`
}

// CloudDestroyRequest destroys a node, or dismisses a failed one.
type CloudDestroyRequest struct {
	NodeID string `json:"nodeId"`
	// Force destroys a node that works, holds unsaved work or cannot be asked.
	Force bool `json:"force,omitempty"`
	// Forget drops a node that the provider does not let the daemon destroy. If its machine still exists, it goes on costing money.
	Forget bool `json:"forget,omitempty"`
}

// CloudLoginRequest carries a provider's credentials to the daemon.
type CloudLoginRequest struct {
	Provider    string            `json:"provider"`
	Credentials map[string]string `json:"credentials"`
}

// CloudLogoutRequest forgets a provider's credentials.
type CloudLogoutRequest struct {
	Provider string `json:"provider"`
}

// CloudNode is a machine the daemon created.
type CloudNode struct {
	ID    string         `json:"id"`
	Spec  CloudNodeSpec  `json:"spec"`
	Arch  string         `json:"arch"`
	Price CloudPrice     `json:"price"`
	Phase CloudNodePhase `json:"phase"`
	// Detail says what the node is doing or waiting for, Error why it failed or could not be destroyed.
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
	// Missing is what a ready node lacks of what it was meant to have, such as a provider that is not signed in.
	Missing string `json:"missing,omitempty"`
	// Pool marks a node that was created within the pool's budget and is stopped when that is used up.
	Pool    bool   `json:"pool,omitempty"`
	Address string `json:"address,omitempty"`
	// HostID is the connected host that placement sees.
	HostID    string     `json:"hostId,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	ReadyAt   *time.Time `json:"readyAt,omitempty"`
	// IdleSince is when the node was last seen working; nil while it works.
	IdleSince *time.Time `json:"idleSince,omitempty"`
}

// CloudStatus is everything the daemon knows about cloud nodes.
type CloudStatus struct {
	Providers []CloudProvider `json:"providers"`
	Nodes     []CloudNode     `json:"nodes"`
	Pool      CloudPoolStatus `json:"pool"`
}

// CloudActivity is a node's answer to MsgCloudActivityReq.
type CloudActivity struct {
	// Working lists what runs or is scheduled to run; empty means nothing does.
	Working []string `json:"working,omitempty"`
	// Unsaved lists work that would be lost with the machine: changed files, commits on no remote and stashes.
	Unsaved []string `json:"unsaved,omitempty"`
	// QuietSeconds is how long ago a session last changed, by the node's own clock.
	QuietSeconds int64 `json:"quietSeconds"`
}
