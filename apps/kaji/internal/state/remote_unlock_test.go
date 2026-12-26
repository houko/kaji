package state

import "testing"

func TestMacUser(t *testing.T) {
	for dir, want := range map[string]string{"/Users/mia/.kaji": "mia", "/Users/mia": "mia", "/Users/Shared/kaji": "", "/Users/": "", "/home/mia/.kaji": "", `C:\Users\mia`: "", "": ""} {
		if got := macUser(dir); got != want {
			t.Errorf("macUser(%q) = %q, want %q", dir, got, want)
		}
	}
}
