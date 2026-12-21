.PHONY: dev dev-web test test-app check build cli site-dev site-build site-check site-test site-deploy

# A shell may still point Go at a temporary directory on an unmounted volume.
ifeq ($(origin GOTMPDIR),environment)
ifneq ($(strip $(GOTMPDIR)),)
ifeq ($(shell test -d "$$GOTMPDIR" && test -w "$$GOTMPDIR" && echo ok),)
$(warning GOTMPDIR is unavailable, using Go's default temporary directory)
unexport GOTMPDIR
endif
endif
endif

# The NSGo target of this machine, such as macos_arm64 or linux_x64; override with TARGET=windows_x64 or a comma-separated list.
TARGET ?= $(subst darwin,macos,$(shell go env GOOS))_$(subst amd64,x64,$(shell go env GOARCH))

dev: cli
	KAJI_CLI_PATH="$${KAJI_CLI_PATH:-$(CURDIR)/bin/kaji}" go tool nsgo dev apps/kaji

dev-web:
	go tool nsgo dev -target web apps/kaji

test:
	go test ./packages/protocol/...
	go test ./packages/sshtunnel/...
	go test ./packages/relay/...
	go test ./packages/client/...
	go test ./packages/daemon/...
	go test ./apps/cli/...
	go test ./apps/kaji/...

test-app:
	go tool nsgo test -timeout 30m apps/kaji

check:
	go tool nsgo check apps/kaji

build:
	go tool nsgo build -target $(TARGET) apps/kaji

cli:
	go build -o bin/kaji ./apps/cli

site-dev:
	pnpm --dir apps/site dev

site-build:
	pnpm --dir apps/site build

site-check:
	pnpm --dir apps/site check

site-test:
	pnpm --dir apps/site test

site-deploy:
	pnpm --dir apps/site build
	wrangler deploy --config apps/site/wrangler.jsonc
