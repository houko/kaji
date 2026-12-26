.PHONY: dev dev-web dev-phone build-phone test test-app check build cli verify-notes test-status-page archive-note notes-board note-anchors site-dev site-build site-check site-test site-deploy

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

# Local builds carry a version after the newest release, the same in the app and its CLI: the app replaces a running daemon of another version.
DEV_VERSION := $(shell .github/scripts/dev-version.sh)
SERVER := github.com/yldm-ai/kaji/packages/daemon/server

dev: cli
	KAJI_CLI_PATH="$${KAJI_CLI_PATH:-$(CURDIR)/bin/kaji}" go tool nsgo dev -version "$(DEV_VERSION)" apps/kaji

dev-web:
	go tool nsgo dev -target web apps/kaji

# The phone's app in a browser, or with TARGET=ios or TARGET=android_arm64 on a simulator or device.
dev-phone:
	go tool nsgo dev -target $(if $(filter command line environment,$(origin TARGET)),$(TARGET),web) apps/kaji/mobile

test:
	go test ./packages/protocol/...
	go test ./packages/sshtunnel/...
	go test ./packages/relay/...
	go test ./packages/client/...
	go test ./packages/daemon/...
	go test ./apps/cli/...
	go test -timeout 30m ./apps/kaji/...

test-app:
	go tool nsgo test -timeout 30m apps/kaji

check:
	go tool nsgo check apps/kaji
	go tool nsgo check apps/kaji/mobile

# "-sign -" signs a Mac build ad hoc: without it NSGo leaves the app unsigned and only writes its entitlements beside it.
build:
	go tool nsgo build -target $(TARGET) -sign - -version "$(DEV_VERSION)" -ldflags "-X $(SERVER).Version=$(DEV_VERSION) -X $(SERVER).Commit=$$(git rev-parse HEAD)" apps/kaji

# The phone's app: TARGET=ios needs Xcode, android_arm64 the Android SDK.
build-phone:
	go tool nsgo build -target $(if $(filter command line environment,$(origin TARGET)),$(TARGET),ios) -version "$(DEV_VERSION)" -ldflags "-X $(SERVER).Version=$(DEV_VERSION)" apps/kaji/mobile

cli:
	go build -ldflags "-X $(SERVER).Version=$(DEV_VERSION)" -o bin/kaji ./apps/cli

# The decision notes in .agents/notes. The scripts need Node 22.18 or later, which runs TypeScript as it is.
NOTES_RUNNER ?= node
NOTES_SCRIPTS := .agents/skills/write-notes-like-deepseek/scripts

# The seals of archived notes are compared with those at the commit where this branch left main, since a seal rewritten in a commit always equals the one at HEAD.
verify-notes:
	$(NOTES_RUNNER) $(NOTES_SCRIPTS)/verify-agent-note-tree.ts
	$(NOTES_RUNNER) $(NOTES_SCRIPTS)/verify-agent-note-format.ts
	AGENT_NOTE_ARCHIVE_BASE_REF="$$(git merge-base origin/main HEAD 2>/dev/null || echo HEAD)" $(NOTES_RUNNER) $(NOTES_SCRIPTS)/verify-archived-agent-notes.ts

# The page a daemon serves at /status.
test-status-page:
	$(NOTES_RUNNER) --test packages/daemon/server/fleetui/test/*.test.js

archive-note:
	$(NOTES_RUNNER) $(NOTES_SCRIPTS)/archive-agent-note.ts "$(NOTE)" $(if $(SUPERSEDED_BY),--superseded-by "$(SUPERSEDED_BY)")

notes-board:
	@mkdir -p .dev
	$(NOTES_RUNNER) $(NOTES_SCRIPTS)/build-board.ts --bundle .agents/notes .dev/notes.html "Kaji decisions"

note-anchors:
	$(NOTES_RUNNER) $(NOTES_SCRIPTS)/check-note-anchors.ts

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
