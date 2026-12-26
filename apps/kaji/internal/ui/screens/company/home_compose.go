package company

import (
	"path/filepath"
)

// ProjectPlace is a folder with the one it lies in, which tells projects apart where a whole path has no room.
func ProjectPlace(path string) string {
	return filepath.Base(filepath.Dir(path)) + "/" + filepath.Base(path)
}
