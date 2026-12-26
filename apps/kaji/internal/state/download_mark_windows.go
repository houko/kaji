package state

import "os"

// markDownloaded has Windows check the file at path before it first runs, as browsers do. A mark the web view set stays. File systems without streams take none.
func markDownloaded(path string) {
	f, err := os.OpenFile(path+":Zone.Identifier", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	// 3 is the internet zone.
	_, _ = f.WriteString("[ZoneTransfer]\r\nZoneId=3\r\n")
}
