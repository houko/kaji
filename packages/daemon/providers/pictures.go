//go:build !js

package providers

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/kovidgoyal/imaging"
	"github.com/kovidgoyal/imaging/exif"
	"github.com/kovidgoyal/imaging/prism/meta/autometa"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// pictureMaxSide is the longest side, in pixels, of a picture sent to a model. Models scale larger ones down themselves, and Anthropic refuses a request of many pictures when one is larger.
	pictureMaxSide = 2000
	// pictureMaxBytes is the most a picture sent to a model weighs: Anthropic takes 5 MB of base64 for one.
	pictureMaxBytes = 5 << 20 / 4 * 3
	// pictureMaxPixels bounds the memory a picture is decoded into. The cameras of phones stay below it.
	pictureMaxPixels = 120_000_000
	// pictureQuality is the JPEG quality of a picture written again.
	pictureQuality = 88
)

// picture is an attached picture as a model takes it.
type picture struct {
	MimeType string
	Data     []byte
	// Path is the attached file when it already is what the model takes, else empty.
	Path string
}

func (p picture) base64() string { return base64.StdEncoding.EncodeToString(p.Data) }

// openPicture reads an attached picture for a model, from its file below cwd or else from the bytes it carries. A model is shown the pixels as they are stored, so a photo that only its EXIF data turns upright is turned here, and one too large for a request is scaled down. ok is false for an attachment that is no picture a model takes, such as an SVG, or a HEIC photo on a computer that cannot read one, which an agent can still open by its path.
func openPicture(cwd string, a protocol.SessionAttachment) (p picture, ok bool) {
	if !isPicture(a) {
		return picture{}, false
	}
	if a.Path != "" {
		file := attachedFile(cwd, a.Path)
		if data, err := store.ReadFile(file); err == nil {
			p, err := readyPicture(data)
			if err == nil && p.Data == nil {
				p.Data, p.Path = data, file
			}
			return p, err == nil
		}
	}
	data, err := base64.StdEncoding.DecodeString(a.Data)
	if err != nil {
		return picture{}, false
	}
	if p, err = readyPicture(data); err == nil && p.Data == nil {
		p.Data = data
	}
	return p, err == nil
}

func isPicture(a protocol.SessionAttachment) bool {
	// Not every system knows the type of a HEIC file.
	return (strings.HasPrefix(strings.ToLower(a.MimeType), "image/") || namesHEIF(a.Path)) && !protocol.IsContextAttachment(a)
}

// attachedFile is where the file of an attachment is. An uploaded one is named relative to the session's working directory.
func attachedFile(cwd, path string) string {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(cwd, path)
}

// fileURI is the file: address of an absolute path.
func fileURI(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// readyPicture gives the type of a picture, and its bytes only when it has to be written again.
func readyPicture(data []byte) (picture, error) {
	if isHEIF(data) {
		photo, err := heifJPEG(data)
		if err != nil {
			return picture{}, err
		}
		p, err := readyPicture(photo)
		if err == nil && p.Data == nil {
			p.Data = photo
		}
		return p, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return picture{}, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > pictureMaxPixels/cfg.Height {
		return picture{}, errors.New("the picture is too large to open")
	}
	known := format == "png" || format == "jpeg" || format == "gif" || format == "webp"
	if known && len(data) <= pictureMaxBytes && max(cfg.Width, cfg.Height) <= pictureMaxSide && !turned(data) {
		return picture{MimeType: "image/" + format}, nil
	}
	// Only the library's own decoders: it can also hand a file to ImageMagick.
	img, err := imaging.Decode(bytes.NewReader(data), imaging.Backends(imaging.GO_IMAGE))
	if err != nil {
		return picture{}, err
	}
	img = imaging.Fit(img, pictureMaxSide, pictureMaxSide, imaging.Lanczos)
	var out bytes.Buffer
	if format != "jpeg" {
		// Screenshots and drawings keep their sharp edges and see-through parts.
		if err := imaging.Encode(&out, img, imaging.PNG); err != nil {
			return picture{}, err
		}
		if out.Len() <= pictureMaxBytes {
			return picture{MimeType: "image/png", Data: out.Bytes()}, nil
		}
		out.Reset()
	}
	if err := imaging.Encode(&out, img, imaging.JPEG, imaging.JPEGQuality(pictureQuality)); err != nil {
		return picture{}, err
	}
	return picture{MimeType: "image/jpeg", Data: out.Bytes()}, nil
}

// turned reports whether a picture's EXIF data says to show it turned or mirrored.
func turned(data []byte) bool {
	md, _, err := autometa.Load(bytes.NewReader(data))
	if err != nil || md == nil {
		return false
	}
	ex, err := md.Exif()
	if err != nil || ex == nil {
		return false
	}
	tag, err := ex.Get(exif.Orientation)
	if err != nil {
		return false
	}
	o, err := tag.Int(0)
	return err == nil && o > 1 && o <= 8
}

// pictureFiles splits attachments into the files of pictures, for an agent that takes them by path, and the rest. A picture that had to be changed, or that has no file, is in a temporary one until remove is called.
func pictureFiles(cwd string, attachments []protocol.SessionAttachment) (files []string, rest []protocol.SessionAttachment, remove func()) {
	var temp []string
	for _, a := range attachments {
		p, ok := openPicture(cwd, a)
		if ok && p.Path == "" {
			var err error
			if p.Path, err = tempPicture(p); err == nil {
				temp = append(temp, p.Path)
			} else {
				ok = false
			}
		}
		if ok {
			files = append(files, p.Path)
		} else {
			rest = append(rest, a)
		}
	}
	return files, rest, func() {
		for _, f := range temp {
			_ = os.Remove(f)
		}
	}
}

// claudeContent is the content of a prompt to Claude, which opens the files the prompt names by itself, pictures included. A picture that only comes with its bytes goes into the content, and so does a photo that Claude cannot open.
func claudeContent(req TurnRequest) any {
	var blocks []map[string]any
	var rest []protocol.SessionAttachment
	for _, a := range req.Attachments {
		onDisk := fileExists(req.Cwd, a.Path)
		if isPicture(a) && (a.Data != "" && !onDisk || namesHEIF(a.Path)) {
			if p, ok := openPicture(req.Cwd, a); ok {
				blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": p.MimeType, "data": p.base64()}})
				if !onDisk {
					continue
				}
			}
		}
		rest = append(rest, a)
	}
	text := appendAttachmentsToPrompt(req.Prompt, rest)
	if len(blocks) == 0 {
		return text
	}
	if text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	return blocks
}

func fileExists(cwd, path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(attachedFile(cwd, path))
	return err == nil
}

func tempPicture(p picture) (string, error) {
	f, err := os.CreateTemp("", "kaji-picture-*."+strings.TrimPrefix(p.MimeType, "image/"))
	if err != nil {
		return "", err
	}
	_, err = f.Write(p.Data)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
