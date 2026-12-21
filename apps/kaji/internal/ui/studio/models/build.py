"""Preserve the Studio builder's existing command-line modes using the pinned asset repository."""

import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[6] / "assets/studio"))
from rebuild import checkout, editable_runtime


def main():
    runtime = editable_runtime()
    with tempfile.TemporaryDirectory(prefix="kaji-studio-") as folder:
        source = Path(folder)
        checkout(source)
        models = source / "studio/models"
        art = source / "motion/art"
        originals = set(art.glob("*.png"))
        # Partial builds reuse the current skinned cast, shared furniture and gallery portraits.
        if "--layout" not in sys.argv:
            shutil.copyfile(runtime / "studio/office.scene.yaml", source / "studio/office.scene.yaml")
            for model in (runtime / "studio/models").glob("*.glb"):
                shutil.copyfile(model, models / model.name)
            for portrait in (runtime / "motion/art").glob("party-*.png"):
                shutil.copyfile(portrait, art / portrait.name)
        subprocess.run([sys.executable, models / "build.py", *sys.argv[1:]], check=True)
        outputs = [*models.glob("*.glb"), *models.glob("*.layout.json")]
        if "--layout" not in sys.argv:
            outputs.extend(set(art.glob("*.png")) - originals)
            if "--skyport" not in sys.argv:
                outputs.append(source / "studio/office.scene.yaml")
        for path in outputs:
            target = runtime / path.relative_to(source)
            if not target.exists() or target.read_bytes() != path.read_bytes():
                shutil.copyfile(path, target)


if __name__ == "__main__":
    main()
