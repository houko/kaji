"""Run python3 assets/studio/rebuild.py to compare a clean build with the shipped assets. Use --write to refresh outputs or --sources-only to verify inputs without Blender and Kiln."""

import argparse
import hashlib
import json
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

LIBRARY = Path(__file__).resolve().parent
UI = Path("apps/kaji/internal/ui")
LIVE = LIBRARY.parents[1] / UI
MANIFEST = LIBRARY / "sources.json"


def verify_sources():
    manifest = json.loads(MANIFEST.read_text())
    if manifest["version"] != 1:
        sys.exit("Unsupported Studio source manifest version")
    files = {}
    for category in ("cast", "props"):
        for spec in manifest[category].values():
            path = LIBRARY / category / spec["file"]
            if not path.is_file() or path.stat().st_size != spec["bytes"]:
                sys.exit(f"Missing or incomplete Studio source: {path}")
            files[path] = spec["sha256"]
    unknown = set(LIBRARY.glob("*/*.glb")) - files.keys()
    if unknown:
        sys.exit("Unregistered Studio sources: " + ", ".join(sorted(str(p) for p in unknown)))
    artwork = manifest["artwork"]
    for relative, digest in artwork.items():
        files[LIVE / relative] = digest
    for path, digest in files.items():
        if not path.is_file() or hashlib.sha256(path.read_bytes()).hexdigest() != digest:
            sys.exit(f"Missing or modified Studio source: {path}")
    print(f"Verified {len(files)} Studio sources", flush=True)
    return artwork


def stage(root, artwork):
    # Start without any shipped GLBs, layouts or rendered thumbnails.
    ui = root / UI
    models = ui / "studio/models"
    for relative in artwork:
        target = ui / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(LIVE / relative, target)
    (root / "assets/studio").mkdir(parents=True)
    shutil.copyfile(MANIFEST, root / "assets/studio/sources.json")
    shutil.copyfile(LIVE / "studio/office.scene.yaml", ui / "studio/office.scene.yaml")
    for pattern in ("*.py", "rig/*.py", "props/*.py", "props/*.cad.yaml", "props/build_props.sh"):
        for src in (LIVE / "studio/models").glob(pattern):
            target = models / src.relative_to(LIVE / "studio/models")
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(src, target)
    return models


def generate(models):
    blender = shutil.which("blender") or "/Applications/Blender.app/Contents/MacOS/Blender"
    if not Path(blender).is_file() or not shutil.which("kiln"):
        sys.exit("Blender and Kiln are required. See the tested versions in assets/studio/sources.json.")
    batch = [blender, "--background", "--factory-startup", "-t", "4", "--python-exit-code", "1", "--python"]
    steps = [
        ("cast", [*batch, "chibi.py", "--", LIBRARY / "cast", models]),
        ("uniforms", [*batch, "cast.py", "--", "--uniforms"]),
        ("floor plans", [sys.executable, "build.py", "--layout"]),
        ("world, illustrations and furniture", [sys.executable, "build.py", "--furniture", LIBRARY / "props"]),
    ]
    for label, command in steps:
        print(f"Building {label}...", flush=True)
        result = subprocess.run(command, cwd=models, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, check=False)
        if result.returncode:
            sys.exit("\n".join(result.stdout.splitlines()[-30:]) or f"Failed to build {label} ({result.returncode})")


def compare(ui, artwork, write):
    produced = {
        p.relative_to(ui) for p in ui.rglob("*")
        if p.suffix in (".glb", ".png", ".json") or p.name == "office.scene.yaml"
    }
    produced.difference_update(map(Path, artwork))
    missing = {p.relative_to(LIVE) for p in (LIVE / "studio/models").glob("*.glb")} - produced
    if missing:
        sys.exit("No source produced: " + ", ".join(sorted(str(p) for p in missing)))
    changed = [p for p in sorted(produced) if not (LIVE / p).is_file() or (ui / p).read_bytes() != (LIVE / p).read_bytes()]
    count = sum(p.suffix == ".glb" for p in produced)
    print(f"Rebuilt {count} models and {len(produced) - count} related assets. Differences: {len(changed)}")
    for relative in changed:
        print(relative)
        if write:
            shutil.copyfile(ui / relative, LIVE / relative)
    if changed and not write:
        sys.exit("Studio assets differ. Review the inputs before running with --write.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--sources-only", action="store_true")
    mode.add_argument("--write", action="store_true")
    args = parser.parse_args()
    artwork = verify_sources()
    if args.sources_only:
        return
    with tempfile.TemporaryDirectory(prefix="kaji-studio-") as folder:
        models = stage(Path(folder), artwork)
        generate(models)
        compare(models.parents[1], artwork, args.write)


if __name__ == "__main__":
    main()
