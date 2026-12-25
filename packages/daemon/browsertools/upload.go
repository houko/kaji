package browsertools

import (
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ErrOutsideWorkspace rejects browser_upload paths that leave the session's workspace.
var ErrOutsideWorkspace = errors.New("browser_upload only accepts files inside the session workspace.")

// ResolveUploadFiles resolves filePaths against the session's workspace root, rejects anything outside it (symlinks included), and reads the files so a browser host on another machine can attach them.
func ResolveUploadFiles(cwd string, filePaths []string) ([]protocol.BrowserUploadFile, error) {
	if strings.TrimSpace(cwd) == "" {
		return nil, errors.New("browser_upload requires the calling session's workspace")
	}
	root, err := filepath.Abs(cwd)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	var total int64
	out := make([]protocol.BrowserUploadFile, 0, len(filePaths))
	for _, p := range filePaths {
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, abs)
		}
		abs = filepath.Clean(abs)
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return nil, fmt.Errorf("browser_upload cannot read %s: %w", p, err)
		}
		if !isInside(real, root) {
			return nil, ErrOutsideWorkspace
		}
		info, err := os.Stat(real)
		if err != nil {
			return nil, fmt.Errorf("browser_upload cannot read %s: %w", p, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("browser_upload only uploads regular files, and %s is not one", p)
		}
		total += info.Size()
		if total > protocol.BrowserUploadMaxBytes {
			return nil, fmt.Errorf("browser_upload files exceed the %d MB limit", protocol.BrowserUploadMaxBytes>>20)
		}
		data, err := store.ReadFile(real)
		if err != nil {
			return nil, fmt.Errorf("browser_upload cannot read %s: %w", p, err)
		}
		mt := mime.TypeByExtension(filepath.Ext(real))
		if mt == "" {
			mt = http.DetectContentType(data)
		}
		out = append(out, protocol.BrowserUploadFile{
			Path:       abs,
			Name:       filepath.Base(abs),
			MimeType:   mt,
			DataBase64: base64.StdEncoding.EncodeToString(data),
		})
	}
	return out, nil
}

const dotDotSep = ".." + string(filepath.Separator)

func isInside(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, dotDotSep) && !filepath.IsAbs(rel))
}
