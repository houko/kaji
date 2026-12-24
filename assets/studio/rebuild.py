"""Compare a clean Studio build with the pinned runtime. Use --write to refresh a local kaji-assets checkout."""

import argparse
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

REPOSITORY = "https://github.com/yldm-ai/kaji-assets.git"
REVISION = "9683668ae7312b1dfdbf0ac4f921f33dfd076bc2"
MODULE = "github.com/yldm-ai/kaji-assets/runtime"


def editable_runtime():
    # Only write into an explicit checkout. The Go module cache must stay immutable.
    mirror = os.environ.get("KAJI_ASSETS")
    if not mirror:
        sys.exit("Set KAJI_ASSETS to a local kaji-assets checkout before writing runtime files.")
    repo = Path(mirror).expanduser().resolve()
    runtime = repo / "runtime"
    manifest = runtime / "go.mod"
    if not (repo / ".git").exists() or not manifest.is_file() or runtime.is_symlink():
        sys.exit(f"Expected a kaji-assets checkout with a runtime module at {repo}")
    if f"module {MODULE}" not in manifest.read_text().splitlines():
        sys.exit(f"Unexpected module in {manifest}")
    return runtime


def checkout(directory):
    # Use an isolated checkout even with a local mirror. Never run uncommitted scripts or a moving branch.
    mirror = os.environ.get("KAJI_ASSETS")
    source = Path(mirror).expanduser().resolve() if mirror else REPOSITORY
    subprocess.run(["git", "init", "--quiet", directory], check=True)
    subprocess.run(
        ["git", "fetch", "--quiet", "--no-tags", "--depth=1", source, REVISION],
        cwd=directory,
        check=True,
    )
    subprocess.run(
        ["git", "checkout", "--quiet", "--detach", REVISION], cwd=directory, check=True
    )


def sync(output, runtime, write):
    files = {p.relative_to(output) for p in output.rglob("*") if p.is_file()}
    missing = {p.relative_to(runtime) for p in (runtime / "studio/models").glob("*.glb")} - files
    if missing:
        sys.exit("Missing model outputs: " + ", ".join(sorted(map(str, missing))))
    changed = [
        p
        for p in sorted(files)
        if not (runtime / p).is_file() or (output / p).read_bytes() != (runtime / p).read_bytes()
    ]
    print(f"Checked {len(files)} runtime files. Differences: {len(changed)}")
    for path in changed:
        print(path)
        if write:
            (runtime / path).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(output / path, runtime / path)
    if changed and not write:
        sys.exit("Review the differences before rebuilding with --write.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--sources-only", action="store_true")
    mode.add_argument("--write", action="store_true")
    args = parser.parse_args()
    target = editable_runtime() if args.write else None
    with tempfile.TemporaryDirectory(prefix="kaji-assets-") as folder:
        repo = Path(folder) / "source"
        output = Path(folder) / "runtime"
        checkout(repo)
        flags = ["--sources-only"] if args.sources_only else ["--output", output]
        subprocess.run([sys.executable, repo / "studio/rebuild.py", *flags], check=True)
        if not args.sources_only:
            sync(output, target or repo / "runtime", args.write)


if __name__ == "__main__":
    main()
