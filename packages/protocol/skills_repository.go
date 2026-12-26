package protocol

import "time"

// Skills from a repository: the daemon shows what is in them at one commit and installs exactly that commit.
const (
	MsgRepositorySkillListReq    = "agent.skills.repository.list.request"
	MsgRepositorySkillListResp   = "agent.skills.repository.list.response"
	MsgRepositorySkillReviewReq  = "agent.skills.repository.review.request"
	MsgRepositorySkillReviewResp = "agent.skills.repository.review.response"
	MsgRepositorySkillAddReq     = "agent.skills.repository.add.request"
	MsgRepositorySkillAddResp    = "agent.skills.repository.add.response"
	MsgRepositorySkillRemoveReq  = "agent.skills.repository.remove.request"
	MsgRepositorySkillRemoveResp = "agent.skills.repository.remove.response"
)

// RepositorySkillTimeout is how long the daemon may take to fetch a repository.
const RepositorySkillTimeout = 3 * time.Minute

// Why a skill of a repository cannot be installed.
const (
	// SkillProblemName means that its name cannot be a folder's.
	SkillProblemName = "name"
	// SkillProblemBundled means that a skill Kaji comes with has that name.
	SkillProblemBundled = "bundled"
	// SkillProblemTaken means that a skill of that name from elsewhere is installed.
	SkillProblemTaken = "taken"
	// SkillProblemEdited means that the installed one was changed on the host, which an update would undo.
	SkillProblemEdited = "edited"
	// SkillProblemTwice means that another skill of the repository has the same name.
	SkillProblemTwice = "twice"
	// SkillProblemTooLarge means that it has too many or too large files.
	SkillProblemTooLarge = "too-large"
)

// RepositorySkillReviewRequest names a repository: owner/repo on GitHub, with a folder in it or not, any address git understands, or the page of a folder on GitHub.
type RepositorySkillReviewRequest struct {
	Source string `json:"source"`
	// Ref is a branch, a tag or a whole commit ID; empty is the default branch, or what the page in Source names.
	Ref string `json:"ref,omitempty"`
}

// RepositorySkillReview is what the skills of a repository consist of at one commit.
type RepositorySkillReview struct {
	// Repository, Folder and Ref are Source taken apart.
	Repository  string             `json:"repository"`
	Folder      string             `json:"folder,omitempty"`
	Ref         string             `json:"ref,omitempty"`
	Commit      string             `json:"commit"`
	CommittedAt time.Time          `json:"committedAt"`
	Skills      []SkillUnderReview `json:"skills"`
}

type SkillUnderReview struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Path is its folder in the repository, "." for the repository itself.
	Path  string      `json:"path"`
	Files []SkillFile `json:"files"`
	// InstalledCommit is set when this skill is installed from this repository already.
	InstalledCommit string `json:"installedCommit,omitempty"`
	// Changes are the files that differ from the installed ones: "+name" is new, "-name" goes and "~name" has other content.
	Changes []string `json:"changes,omitempty"`
	Problem string   `json:"problem,omitempty"`
}

type SkillFile struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	Executable bool   `json:"executable,omitempty"`
	// Text is the content, with characters a reader would not see written out as <U+200B>. Omitted says that the file has one but that it is not text or too long to send.
	Text    string `json:"text,omitempty"`
	Omitted bool   `json:"omitted,omitempty"`
}

// RepositorySkillAddRequest installs what a review showed.
type RepositorySkillAddRequest struct {
	Repository string `json:"repository"`
	Folder     string `json:"folder,omitempty"`
	Ref        string `json:"ref,omitempty"`
	// Commit is the reviewed one.
	Commit string `json:"commit"`
	// Paths are the folders of the skills to install.
	Paths []string `json:"paths"`
}

type RepositorySkillRemoveRequest struct {
	Name string `json:"name"`
}

// RepositorySkill is an installed one.
type RepositorySkill struct {
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Repository  string    `json:"repository"`
	Path        string    `json:"path"`
	Ref         string    `json:"ref,omitempty"`
	Commit      string    `json:"commit"`
	CommittedAt time.Time `json:"committedAt"`
	InstalledAt time.Time `json:"installedAt"`
	// Edited means that files of it were changed or deleted on the host.
	Edited bool `json:"edited,omitempty"`
}

type RepositorySkillsResponse struct {
	Skills []RepositorySkill `json:"skills"`
}
