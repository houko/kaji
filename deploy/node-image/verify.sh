#!/usr/bin/env bash
# Builds a small program with each toolchain of an image, since a tool that prints its version may still lack what a build needs.
set -euo pipefail
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
export HOME=$dir GOFLAGS=-mod=mod
cd "$dir"
for layer in "$@"; do
	mkdir "$layer-app" && cd "$layer-app"
	case "$layer" in
	base)
		printf '#include <stdio.h>\nint main(void) { puts("ok"); }\n' >main.c
		cc main.c -o app && ./app
		;;
	go)
		printf 'package main\n\n// int one(void) { return 1; }\nimport "C"\nimport "fmt"\n\nfunc main() { fmt.Println("ok", C.one()) }\n' >main.go
		go mod init app 2>/dev/null && go build -o app . && ./app
		;;
	node) node -e 'console.log("ok")' && npm --version >/dev/null && pnpm --version >/dev/null ;;
	rust)
		cargo init --quiet --name app --vcs none && cargo build --quiet && ./target/debug/app
		;;
	python)
		python3 -m venv env && env/bin/python -c 'print("ok")' && uv venv --quiet other
		;;
	*) echo "nothing verifies the layer $layer" >&2 && exit 1 ;;
	esac
	cd ..
	echo "$layer builds"
done
