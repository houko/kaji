//go:build !js

package speech

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// localModelSpec is one downloadable whisper.cpp (ggml) speech-to-text model used by the whisper-cli local provider.
type localModelSpec struct {
	ID          string
	Label       string
	Description string
	Languages   []string
	Size        int64
	SHA256      string
	URL         string
	File        string
	Default     bool
}

func whisperCppModel(id, name, label, desc string, langs []string, size int64, sha string, def bool) localModelSpec {
	return localModelSpec{
		ID:          id,
		Label:       label,
		Description: desc,
		Languages:   langs,
		Size:        size,
		SHA256:      sha,
		URL:         "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-" + name + ".bin",
		File:        "ggml-" + name + ".bin",
		Default:     def,
	}
}

var (
	englishOnly  = []string{"en"}
	multilingual = []string{"multi"}
)

// defaultLocalModelCatalog lists whisper.cpp models with exact release sizes and SHA-256 digests; downloads with any other size or digest are rejected.
var defaultLocalModelCatalog = []localModelSpec{
	whisperCppModel("whisper-tiny-en", "tiny.en", "Whisper Tiny (English)", "Fastest English model; lowest accuracy.", englishOnly, 77704715, "921e4cf8686fdd993dcd081a5da5b6c365bfde1162e72b08d75ac75289920b1f", false),
	whisperCppModel("whisper-tiny", "tiny", "Whisper Tiny", "Fastest multilingual model; lowest accuracy.", multilingual, 77691713, "be07e048e1e599ad46341c8d2a135645097a538221678b7acdd1b1919c6e1b21", false),
	whisperCppModel("whisper-base-en", "base.en", "Whisper Base (English)", "Balanced speed and accuracy for English dictation.", englishOnly, 147964211, "a03779c86df3323075f5e796cb2ce5029f00ec8869eee3fdfb897afe36c6d002", true),
	whisperCppModel("whisper-base", "base", "Whisper Base", "Balanced multilingual model.", multilingual, 147951465, "60ed5bc3dd14eea856493d334349b405782ddcaf0028d4b5df4088345fba2efe", false),
	whisperCppModel("whisper-small-en", "small.en", "Whisper Small (English)", "Higher English accuracy; slower on CPU.", englishOnly, 487614201, "c6138d6d58ecc8322097e0f987c32f1be8bb0a18532a3f88f734d1bbf9c41e5d", false),
	whisperCppModel("whisper-small", "small", "Whisper Small", "Higher multilingual accuracy; slower on CPU.", multilingual, 487601967, "1be3a9b2063867b937e64e2ec7483364a79917e157fa98c5d94b5c1fffea987b", false),
	whisperCppModel("whisper-large-v3-turbo-q5", "large-v3-turbo-q5_0", "Whisper Large v3 Turbo (Q5)", "Best multilingual accuracy; needs a fast CPU or GPU.", multilingual, 574041195, "394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2", false),
}

type modelDownload struct {
	received int64
	total    int64
	done     chan struct{}
}

// ModelLibrary owns the local speech model directory: which catalog models are installed, which are downloading, and the last failure per model. Concurrent downloads of one model share a single transfer.
type ModelLibrary struct {
	dir     string
	catalog []localModelSpec
	httpCli *http.Client

	mu       sync.Mutex
	inFlight map[string]*modelDownload
	failures map[string]string
	ctx      context.Context
	stop     context.CancelFunc
}

// NewModelLibrary creates a library rooted at dir using the built-in whisper.cpp catalog.
func NewModelLibrary(dir string) *ModelLibrary {
	return newModelLibrary(dir, defaultLocalModelCatalog, &http.Client{})
}

func newModelLibrary(dir string, catalog []localModelSpec, cli *http.Client) *ModelLibrary {
	ctx, stop := context.WithCancel(context.Background())
	return &ModelLibrary{
		dir:      dir,
		catalog:  catalog,
		httpCli:  cli,
		inFlight: make(map[string]*modelDownload),
		failures: make(map[string]string),
		ctx:      ctx,
		stop:     stop,
	}
}

// Dir returns the models directory.
func (l *ModelLibrary) Dir() string { return l.dir }

// Close aborts in-flight downloads.
func (l *ModelLibrary) Close() { l.stop() }

func (l *ModelLibrary) spec(id string) (localModelSpec, bool) {
	for _, s := range l.catalog {
		if s.ID == id {
			return s, true
		}
	}
	return localModelSpec{}, false
}

func (l *ModelLibrary) path(spec localModelSpec) string {
	return filepath.Join(l.dir, spec.File)
}

func (l *ModelLibrary) installed(spec localModelSpec) bool {
	fi, err := os.Stat(l.path(spec))
	return err == nil && fi.Mode().IsRegular() && fi.Size() == spec.Size
}

// resolveInstalled picks the requested model when installed, else the installed default, else the first installed model.
func (l *ModelLibrary) resolveInstalled(requested string) (string, string) {
	if spec, ok := l.spec(strings.TrimSpace(requested)); ok && l.installed(spec) {
		return spec.ID, l.path(spec)
	}
	var first *localModelSpec
	for i := range l.catalog {
		spec := l.catalog[i]
		if !l.installed(spec) {
			continue
		}
		if spec.Default {
			return spec.ID, l.path(spec)
		}
		if first == nil {
			first = &l.catalog[i]
		}
	}
	if first != nil {
		return first.ID, l.path(*first)
	}
	return "", ""
}

// List reports every catalog model with its install state. inUse names models a speech site currently resolves to.
func (l *ModelLibrary) List(inUse map[string]bool) []protocol.LocalSpeechModel {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]protocol.LocalSpeechModel, 0, len(l.catalog))
	for _, spec := range l.catalog {
		st := protocol.LocalSpeechModel{
			ID:                spec.ID,
			Kind:              "stt",
			Label:             spec.Label,
			Description:       spec.Description,
			Languages:         append([]string(nil), spec.Languages...),
			DownloadSizeBytes: spec.Size,
			IsDefault:         spec.Default,
			InUse:             inUse[spec.ID],
		}
		switch dl := l.inFlight[spec.ID]; {
		case dl != nil:
			st.Status, st.ReceivedBytes, st.TotalBytes = "downloading", dl.received, dl.total
		case l.installed(spec):
			st.Status = "installed"
		case l.failures[spec.ID] != "":
			st.Status, st.Error = "failed", l.failures[spec.ID]
		default:
			st.Status = "not_installed"
		}
		out = append(out, st)
	}
	return out
}

// Download starts (or joins) a background download and returns a channel closed when it ends.
func (l *ModelLibrary) Download(id string) (<-chan struct{}, error) {
	spec, ok := l.spec(id)
	if !ok {
		return nil, fmt.Errorf("unknown local speech model: %s", id)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if dl := l.inFlight[id]; dl != nil {
		return dl.done, nil
	}
	delete(l.failures, id)
	dl := &modelDownload{total: spec.Size, done: make(chan struct{})}
	l.inFlight[id] = dl
	go func() {
		err := l.fetch(spec, dl)
		l.mu.Lock()
		delete(l.inFlight, id)
		if err != nil {
			l.failures[id] = err.Error()
		}
		l.mu.Unlock()
		close(dl.done)
	}()
	return dl.done, nil
}

// Delete removes an installed model; it refuses while the model is downloading.
func (l *ModelLibrary) Delete(id string) error {
	spec, ok := l.spec(id)
	if !ok {
		return fmt.Errorf("unknown local speech model: %s", id)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.inFlight[id] != nil {
		return fmt.Errorf("%s is downloading. Wait for the download to finish before deleting it", id)
	}
	delete(l.failures, id)
	if err := os.Remove(l.path(spec)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

type progressWriter struct {
	l  *ModelLibrary
	dl *modelDownload
}

func (w progressWriter) Write(p []byte) (int, error) {
	w.l.mu.Lock()
	w.dl.received += int64(len(p))
	w.l.mu.Unlock()
	return len(p), nil
}

func (l *ModelLibrary) fetch(spec localModelSpec, dl *modelDownload) error {
	downloads := filepath.Join(l.dir, ".downloads")
	if err := os.MkdirAll(downloads, 0o755); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(l.ctx, http.MethodGet, spec.URL, nil)
	if err != nil {
		return err
	}
	resp, err := l.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", spec.ID, resp.StatusCode)
	}
	if resp.ContentLength > 0 && resp.ContentLength != spec.Size {
		return fmt.Errorf("download %s: expected %d bytes, server reports %d", spec.ID, spec.Size, resp.ContentLength)
	}
	tmp, err := os.CreateTemp(downloads, spec.File+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, hash, progressWriter{l: l, dl: dl}), io.LimitReader(resp.Body, spec.Size+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != spec.Size {
		return fmt.Errorf("download %s: expected %d bytes, got %d", spec.ID, spec.Size, n)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != spec.SHA256 {
		return fmt.Errorf("download %s: checksum mismatch", spec.ID)
	}
	return os.Rename(tmpPath, l.path(spec))
}
