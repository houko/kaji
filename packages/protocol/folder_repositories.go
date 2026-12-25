package protocol

// The git repositories below a folder that is none itself, such as a project whose parts are separate clones.
const (
	MsgFolderRepositoriesReq  = "checkout.folder_repositories.request"
	MsgFolderRepositoriesResp = "checkout.folder_repositories.response"
)

// FolderRepositoriesRequest asks for the repositories below Cwd.
type FolderRepositoriesRequest struct {
	Cwd string `json:"cwd"`
}

// FolderRepository is one repository below a folder.
type FolderRepository struct {
	// Path is where the repository lies below the folder, with forward slashes.
	Path string `json:"path"`
	// Status is what git alone knows of it: a list does not ask the forge for each pull request.
	Status CheckoutStatus `json:"status"`
}

// FolderRepositories lists the repositories below Cwd by path, and none for a folder inside a repository.
type FolderRepositories struct {
	Cwd          string             `json:"cwd"`
	Repositories []FolderRepository `json:"repositories"`
	// Incomplete says that the search stopped at one of its limits, so the folder may hold more.
	Incomplete bool `json:"incomplete,omitempty"`
}
