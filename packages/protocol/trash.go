package protocol

// FileDeleteRequest removes a file, or a folder with everything in it.
type FileDeleteRequest struct {
	Cwd  string `json:"cwd"`
	Path string `json:"path"`
	// Trash moves the entry to the trash of the daemon's computer instead of deleting it for good. Hosts that know it advertise ServerFeatures.Trash; others delete.
	Trash bool `json:"trash,omitempty"`
}

// FileDeleteResult says what became of the entry of a FileDeleteRequest.
type FileDeleteResult struct {
	Deleted bool `json:"deleted"`
	// UndoID names the entry in the trash for a FileRestoreRequest, until the daemon ends.
	UndoID string `json:"undoId,omitempty"`
	// NoTrash is why the entry could not go to the trash. It is still there then, and Deleted is false.
	NoTrash string `json:"noTrash,omitempty"`
}

// FileRestoreRequest puts an entry back from the trash where it was.
type FileRestoreRequest struct {
	Cwd    string `json:"cwd"`
	UndoID string `json:"undoId"`
}
