//go:build !js

package canvas

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
)

//go:embed view.html
var viewPage []byte

var replaySlot = []byte("/*REPLAY*/null")

// Handler serves the live view: the page at /, its frames as server-sent events at /events and the picture at /canvas.png.
func (b *Board) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(viewPage)
	})
	mux.HandleFunc("GET /canvas.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, b.Image())
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		rc := http.NewResponseController(w)
		frames, stop := b.Watch()
		defer stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case f, ok := <-frames:
				if !ok {
					return // the page reconnects
				}
				data, err := json.Marshal(f)
				if err != nil {
					return
				}
				if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil || rc.Flush() != nil {
					return
				}
			}
		}
	})
	return mux
}

// ReplayPage is the view as one self-contained file that plays recorded frames, the first of which holds the whole picture.
func ReplayPage(frames []Frame) ([]byte, error) {
	// json.Marshal escapes <, so a worker's name cannot end the script.
	data, err := json.Marshal(frames)
	if err != nil {
		return nil, err
	}
	return bytes.Replace(viewPage, replaySlot, data, 1), nil
}
