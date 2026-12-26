package protocol

// Storage RPCs: what the daemon's home takes on the disk, and giving back what its database no longer uses.
const (
	MsgStorageUsageReq  = "daemon.storage.usage.request"
	MsgStorageUsageResp = "daemon.storage.usage.response"
	MsgStorageTidyReq   = "daemon.storage.tidy.request"
	MsgStorageTidyResp  = "daemon.storage.tidy.response"
)

// StorageKind is one part of what the daemon keeps on the disk.
type StorageKind string

const (
	// StorageConversations is the sessions in the database with their messages, and StorageSearch the index that finds them.
	StorageConversations StorageKind = "conversations"
	StorageSearch        StorageKind = "search"
	// StorageDatabase is the rest of the database, or all of it when the daemon could not tell its parts apart.
	StorageDatabase StorageKind = "database"
	// StorageCopies is the backups folder.
	StorageCopies StorageKind = "copies"
	// StorageVersions is the installed versions of the daemon, and those it downloaded for other computers.
	StorageVersions StorageKind = "versions"
	// StorageProjects is the repositories that Kaji cloned into its own folder.
	StorageProjects StorageKind = "projects"
	StorageBots     StorageKind = "bots"
	// StorageModels is downloaded models, such as those for speech.
	StorageModels StorageKind = "models"
	StorageLogs   StorageKind = "logs"
	StorageOther  StorageKind = "other"
)

// StorageItem is the size of one part.
type StorageItem struct {
	Kind  StorageKind `json:"kind"`
	Bytes int64       `json:"bytes"`
}

// StorageUsage is what the daemon's home takes. Worktrees lie elsewhere and are measured by workspace.space.scan.
type StorageUsage struct {
	// Items has the parts that take any room, the largest first.
	Items []StorageItem `json:"items"`
	Total int64         `json:"total"`
	// Unused is the part of the database that holds nothing any more, which tidying gives back.
	Unused int64 `json:"unused"`
	// Free is the room left on the disk.
	Free uint64 `json:"free"`
	// Partial means a folder was too large or too slow to measure in full, so its size is a lower bound.
	Partial bool `json:"partial,omitempty"`
}

// StorageTidied is how much smaller the database became, and what the home takes now.
type StorageTidied struct {
	Freed int64        `json:"freed"`
	Usage StorageUsage `json:"usage"`
}
