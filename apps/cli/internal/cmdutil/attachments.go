//go:build !js

package cmdutil

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AttachFlags are the files of this computer a command sends along with a prompt.
type AttachFlags struct {
	images, files []string
}

func (a *AttachFlags) Bind(f *pflag.FlagSet) {
	f.StringArrayVar(&a.images, "image", nil, "Attach an image (repeatable)")
	f.StringArrayVar(&a.files, "file", nil, "Attach a file of any kind, of up to 16 MiB (repeatable)")
}

// LocalFile is a file of this computer that has been read, ready to be attached.
type LocalFile struct {
	name, mimeType string
	data           []byte
}

// Read reads the files the flags name, and refuses what cannot be attached before a command changes anything.
func (a AttachFlags) Read() ([]LocalFile, error) {
	var out []LocalFile
	for _, p := range a.images {
		f, err := readLocalFile("--image", p)
		if err != nil {
			return nil, err
		}
		if !f.image() {
			return nil, fmt.Errorf("file is not an image: %s (detected type: %s)", p, f.mimeType)
		}
		out = append(out, f)
	}
	for _, p := range a.files {
		f, err := readLocalFile("--file", p)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

func readLocalFile(flag, p string) (LocalFile, error) {
	st, err := os.Stat(p)
	if err != nil {
		return LocalFile{}, fmt.Errorf("%s: %w", flag, err)
	}
	if !st.Mode().IsRegular() {
		return LocalFile{}, fmt.Errorf("%s: %s is not a file", flag, p)
	}
	// The daemon takes uploads as large as the files it hands out.
	if st.Size() > protocol.MaxFileDownloadBytes {
		return LocalFile{}, fmt.Errorf("%s: %s is larger than the %s an attachment may have", flag, p, protocol.FormatBytes(protocol.MaxFileDownloadBytes))
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return LocalFile{}, fmt.Errorf("%s: %w", flag, err)
	}
	mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(p)))
	if mt == "" {
		mt = http.DetectContentType(data)
	}
	mt, _, _ = strings.Cut(mt, ";")
	return LocalFile{name: filepath.Base(p), mimeType: strings.TrimSpace(mt), data: data}, nil
}

func (f LocalFile) image() bool { return strings.HasPrefix(f.mimeType, "image/") }

// UploadTimeout is the time to add to a request that uploads files first.
func UploadTimeout(files []LocalFile) time.Duration { return time.Duration(len(files)) * time.Minute }

// inlineImageBytes bounds the images that also travel inside the prompt, for the preview in the chat. It is what the app uses.
const inlineImageBytes = 512 * 1024

// Upload puts the files into cwd, a directory on the daemon's computer, and describes them as attachments. Sessions read an attachment from its path, which is absolute because a session may work in another directory. The name holds a digest of the content, so files of one name do not replace each other and a repeated command sends the same request.
func Upload(ctx context.Context, cl *client.Client, cwd string, files []LocalFile) ([]protocol.SessionAttachment, error) {
	var out []protocol.SessionAttachment
	for _, f := range files {
		sum := sha256.Sum256(f.data)
		rel := protocol.AttachmentUploadPath(fmt.Sprintf("%x-%s", sum[:6], f.name))
		if err := cl.UploadFile(ctx, cwd, rel, f.mimeType, f.data); err != nil {
			return nil, fmt.Errorf("attach %s: %w", f.name, err)
		}
		att := protocol.SessionAttachment{Type: "uploaded_file", Name: f.name, MimeType: f.mimeType, Path: strings.TrimRight(cwd, `/\`) + "/" + rel}
		if f.image() {
			att.Type = "image"
			if len(f.data) <= inlineImageBytes {
				att.Data = base64.StdEncoding.EncodeToString(f.data)
			}
		}
		out = append(out, att)
	}
	return out, nil
}
