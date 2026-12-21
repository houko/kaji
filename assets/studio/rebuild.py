"""Compare the pinned private Studio build with the game. Use --write to update outputs or --sources-only to validate the original artwork."""

import argparse
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

REPOSITORY = "https://github.com/yldm-ai/kaji-assets.git"
REVISION = "19996b065de3b01bc09a8211a6722c4011a3d8e7"
UI = Path(__file__).resolve().parents[2] / "apps/kaji/internal/ui"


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


def sync(output, write):
    files = {p.relative_to(output) for p in output.rglob("*") if p.is_file()}
    missing = {p.relative_to(UI) for p in (UI / "studio/models").glob("*.glb")} - files
    if missing:
        sys.exit("Missing model outputs: " + ", ".join(sorted(map(str, missing))))
    changed = [
        p
        for p in sorted(files)
        if not (UI / p).is_file() or (output / p).read_bytes() != (UI / p).read_bytes()
    ]
    print(f"Checked {len(files)} runtime files. Differences: {len(changed)}")
    for path in changed:
        print(path)
        if write:
            (UI / path).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(output / path, UI / path)
    if changed and not write:
        sys.exit("Review the differences before rebuilding with --write.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--sources-only", action="store_true")
    mode.add_argument("--write", action="store_true")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="kaji-assets-") as folder:
        repo = Path(folder) / "source"
        output = Path(folder) / "runtime"
        checkout(repo)
        flags = ["--sources-only"] if args.sources_only else ["--output", output]
        subprocess.run([sys.executable, repo / "studio/rebuild.py", *flags], check=True)
        if not args.sources_only:
            sync(output, args.write)


if __name__ == "__main__":
    main()
