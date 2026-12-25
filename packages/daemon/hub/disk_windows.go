package hub

// sameDisk is true for a folder and its parent, which are on one drive unless a drive is mounted as a folder.
func sameDisk(_, _ string) bool { return true }
