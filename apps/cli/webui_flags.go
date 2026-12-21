package main

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/webui"
)

// resolveWebUI returns the handler `kaji daemon run` serves its web UI with: assets from dir when set, else the build compiled in with -tags webui. It returns nil when the web UI is off. KAJI_WEB_UI_ENABLED and KAJI_WEB_UI_DIR stand in for the flags, as container deployments set them.
func resolveWebUI(enabled bool, dir string) (http.Handler, error) {
	if !enabled {
		if v := strings.TrimSpace(os.Getenv("KAJI_WEB_UI_ENABLED")); v != "" {
			on, err := strconv.ParseBool(v)
			if err != nil {
				return nil, errors.New("KAJI_WEB_UI_ENABLED must be true or false")
			}
			enabled = on
		}
	}
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv("KAJI_WEB_UI_DIR"))
	}
	if !enabled && dir == "" {
		return nil, nil
	}
	if dir != "" {
		assets, err := webui.Dir(dir)
		if err != nil {
			return nil, err
		}
		return webui.Handler(assets), nil
	}
	assets, ok := embeddedWebUI()
	if !ok {
		return nil, errors.New("this kaji binary has no web UI: build it with -tags webui or pass --web-ui-dir")
	}
	if err := webui.Validate(assets); err != nil {
		return nil, err
	}
	return webui.Handler(assets), nil
}
