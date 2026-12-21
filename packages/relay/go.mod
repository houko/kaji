module github.com/yldm-ai/kaji/packages/relay

go 1.27.4

require (
	github.com/coder/websocket v1.8.15
	github.com/flynn/noise v1.1.0
	github.com/yldm-ai/kaji/packages/protocol v0.0.0
	golang.org/x/crypto v0.59.0
)

require (
	github.com/bmatcuk/doublestar/v4 v4.10.7 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/xhit/go-str2duration/v2 v2.2.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	mvdan.cc/sh/v3 v3.15.0 // indirect
)

replace github.com/yldm-ai/kaji/packages/protocol => ../protocol
