package hub

import "hash"

// sameDisk is true for a folder and its parent, which are on one drive unless a drive is mounted as a folder.
func sameDisk(_, _ string) bool { return true }

func diskDeviceID(_ string) (uint64, bool) { return 0, false }

func hashRegularFileFast(_ string, _ hash.Hash, _ []byte, _ *stringArena) (int64, uint32, int64, string, bool, bool, error) {
	return 0, 0, 0, "", false, false, nil
}
