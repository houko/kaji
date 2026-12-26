//go:build !js

package fixture

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

// FakeEveryAPI is an EveryAPI gateway for voice calls: it hears the phrases it was given, one for each recognition, and speaks a tone.
type FakeEveryAPI struct {
	mu     sync.Mutex
	hears  []string
	spoken []string
}

// Spoken returns the texts it was asked to say.
func (f *FakeEveryAPI) Spoken() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.spoken)
}

// InstallFakeEveryAPI starts a gateway that hears the phrases and puts an everyapi stand-in first on PATH that is signed in to it.
func InstallFakeEveryAPI(t *testing.T, hears ...string) *FakeEveryAPI {
	t.Helper()
	f := &FakeEveryAPI{hears: hears}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/audio/stream", f.recognize)
	mux.HandleFunc("/v1/audio/speech", f.speak)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	installEveryAPICLI(t, fmt.Sprintf("echo '{\"base_url\":\"%s/v1\",\"api_key\":\"key\"}'", srv.URL))
	return f
}

// InstallSignedOutEveryAPI puts an everyapi stand-in first on PATH that nobody is signed in to.
func InstallSignedOutEveryAPI(t *testing.T) {
	t.Helper()
	installEveryAPICLI(t, "echo 'not signed in, run everyapi auth login' >&2; exit 1")
}

func installEveryAPICLI(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "everyapi"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func (f *FakeEveryAPI) recognize(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	phrase := ""
	for {
		_, frame, err := conn.Read(r.Context())
		if err != nil || len(frame) < 8 {
			return
		}
		if frame[1]>>4 == 1 {
			continue
		}
		if phrase == "" {
			f.mu.Lock()
			if len(f.hears) > 0 {
				phrase, f.hears = f.hears[0], f.hears[1:]
			}
			f.mu.Unlock()
		}
		last := frame[1] & 2
		payload, _ := json.Marshal(map[string]any{"result": map[string]string{"text": phrase}})
		answer := []byte{0x11, 0x90 | last | 1, 0x10, 0, 0, 0, 0, 1}
		answer = binary.BigEndian.AppendUint32(answer, uint32(len(payload)))
		if conn.Write(r.Context(), websocket.MessageBinary, append(answer, payload...)) != nil {
			return
		}
	}
}

func (f *FakeEveryAPI) speak(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct{ Input string }
	if json.Unmarshal(body, &req) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.spoken = append(f.spoken, req.Input)
	f.mu.Unlock()
	const rate = 24000
	data := make([]byte, 2*2*rate)
	for i, v := range Tone(2 * rate) {
		binary.LittleEndian.PutUint16(data[2*i:], uint16(int16(v*32767)))
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, struct {
		Size             uint32
		Format, Channels uint16
		Rate, ByteRate   uint32
		Align, Bits      uint16
	}{16, 1, 1, rate, 2 * rate, 2, 16})
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	_, _ = w.Write(b.Bytes())
}

// Tone returns samples of sound as loud as speech.
func Tone(samples int) []float32 {
	out := make([]float32, samples)
	for i := range out {
		out[i] = float32(.25 * math.Sin(float64(i)*.06))
	}
	return out
}
