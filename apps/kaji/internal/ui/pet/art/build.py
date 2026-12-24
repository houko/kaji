"""Renders the desktop pet's sprite sheets from the runtime models of Kaji's own 3D cast: a pack for nsgo-pet's engine per character, art/<character>, whose sheets/<state>.webp are rows of equal frames.

usage: build.py [-c character,...] [-s state,...] [--keep directory]

Needs the kiln, magick and cwebp commands and a GPU. The models come from the kaji-assets runtime module go.mod pins, so the pet always is the person the Studio shows. Run it again after a model changes, and look at the frames on a light and a dark background.
"""

import argparse
import json
import math
import struct
import subprocess
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
# A frame, in pixels: twice the pet's size in points.
WIDTH, HEIGHT = 340, 400
TAU = 2 * math.pi

# Each character's place in the frame: metres the camera moves right, for one whose props reach out to a side, and how far it stands back, for one that is wider than the rest.
CAST = {
    "mira": (0.02, 1.0),
    "ken": (0.02, 1.0),
    "luna": (0.0, 1.0),
    "scout": (0.0, 1.0),
    "maker": (0.0, 1.06),
    "pilot": (-0.08, 1.06),
    "ceo": (0.02, 1.0),
}

JOINTS = ["cuffL", "cuffR", "armL", "armR", "head", "mantle", "sashL", "sashR", "coat", "rig"]


def quaternion(x, y, z):
    """The rotation math3d.QuatFromEuler gives the same angles, which the Studio's poses (pose.go) use too."""
    cx, sx, cy, sy, cz, sz = math.cos(x / 2), math.sin(x / 2), math.cos(y / 2), math.sin(y / 2), math.cos(z / 2), math.sin(z / 2)
    return [sx * cy * cz + cx * sy * sz, cx * sy * cz - sx * cy * sz, cx * cy * sz + sx * sy * cz, cx * cy * cz - sx * sy * sz]


def smooth(k):
    k = min(max(k, 0), 1)
    return k * k * (3 - 2 * k)


# The poses. The models are figures whose hands are part of the costume, so the arms only sway: the acting is in the head, the lean, the hop and the turn. A pose has a rotation (pitch, yaw, roll) per joint; "rig" is the whole body about its feet, "hop" lifts it and "stretch" is its height, the width keeping the volume.


def idle(k):
    """Breathes and shifts the weight from one foot to the other."""
    s, c = math.sin(TAU * k), math.cos(TAU * k)
    return {
        "rig": (0, 0.05 * s, 0.018 * s),
        "head": (0.02 * (1 - c), 0.05 * s, 0.055 * s),
        "armL": (0, 0, -0.03 * (1 - c)),
        "armR": (0, 0, 0.03 * (1 - c)),
        "mantle": (0.02 * (1 - c), 0, 0),
        "stretch": 1 + 0.006 * (1 - c),
    }


def working(k):
    """Reads along the screen and nods at the keys, twice a loop."""
    s, s2 = math.sin(TAU * k), math.sin(2 * TAU * k)
    return {
        "rig": (0.05, 0.03 * s, 0),
        "head": (0.13 + 0.05 * s2, 0.13 * s, 0.03 * s),
        "armL": (-0.28 + 0.05 * s2, 0, 0.05),
        "armR": (-0.28 - 0.05 * s2, 0, -0.05),
        "stretch": 1 + 0.005 * s2,
    }


def waiting(k):
    """Hops twice toward the user, then looks up with a tilted head."""
    if k < 0.5:
        u = (k * 4) % 1
        air = math.sin(math.pi * u)
        side = 1 if k < 0.25 else -1
        return {
            "rig": (0.04, 0, 0.05 * side * air),
            "head": (-0.08 * air, 0, 0.09 * side * air),
            "armL": (-0.1 * air, 0, -0.22 * air),
            "armR": (-0.1 * air, 0, 0.22 * air),
            "mantle": (0.12 * air, 0, 0),
            "hop": 0.11 * air,
            "stretch": 0.95 + 0.09 * air,
        }
    tilt = math.sin(math.pi * (k - 0.5) * 2)
    return {
        "rig": (0.05 * tilt, 0.12 * tilt, 0),
        "head": (-0.05 * tilt, 0.05 * tilt, 0.17 * tilt),
        "stretch": 0.95 + 0.05 * smooth((k - 0.5) * 8),
    }


def done(k):
    """Jumps with a full turn, lands and gives a small bounce."""
    if k < 0.15:
        u = math.sin(math.pi / 2 * k / 0.15)
        return {"rig": (0.05 * u, 0, 0), "head": (0.06 * u, 0, 0), "stretch": 1 - 0.09 * u}
    if k < 0.7:
        u = (k - 0.15) / 0.55
        air = math.sin(math.pi * u)
        return {
            "rig": (0, TAU * smooth(u), 0),
            "head": (-0.1 * air, 0, 0),
            "armL": (-0.12 * air, 0, -0.3 * air),
            "armR": (-0.12 * air, 0, 0.3 * air),
            "mantle": (0.18 * air, 0, 0),
            "hop": 0.15 * air,
            "stretch": 0.96 + 0.07 * air,
        }
    u = (k - 0.7) / 0.3
    b = math.sin(TAU * u) * (1 - u)
    return {"rig": (0, 0, 0.03 * b), "head": (0, 0, 0.12 * math.sin(math.pi * u)), "stretch": 1 - 0.06 * math.cos(math.pi / 2 * u) * (1 - u) + 0.02 * b}


def failed(k):
    """Droops and slowly shakes the head."""
    s = math.sin(TAU * k)
    return {
        "rig": (0.07, 0, -0.015),
        "head": (0.36 + 0.015 * math.cos(TAU * k), 0.2 * s, -0.05),
        "armL": (0.06, 0, 0.03),
        "armR": (0.06, 0, -0.03),
        "mantle": (-0.02, 0, 0),
        "stretch": 0.975 + 0.004 * math.cos(TAU * k),
    }


# How many frames each state has. RULES gives them their pace.
STATES = {"idle": (idle, 10), "working": (working, 12), "waiting": (waiting, 14), "done": (done, 14), "failed": (failed, 10)}


def animate(source, poses, fps, out):
    """Writes the model source with poses as its clip "pet", a held key per frame. Its materials show unlit, as the art has its light painted in; what the scene adds is lit."""
    data = source.read_bytes()
    size = struct.unpack_from("<I", data, 12)[0]
    gltf = json.loads(data[20 : 20 + size])
    binary = bytearray(data[28 + size :])
    nodes = {node.get("name"): i for i, node in enumerate(gltf["nodes"])}

    def accessor(values, kind):
        binary.extend(b"\0" * (-len(binary) % 4))
        flat = [v for value in values for v in (value if isinstance(value, list) else [value])]
        gltf["bufferViews"].append({"buffer": 0, "byteOffset": len(binary), "byteLength": 4 * len(flat)})
        binary.extend(struct.pack(f"<{len(flat)}f", *flat))
        entry = {"bufferView": len(gltf["bufferViews"]) - 1, "componentType": 5126, "count": len(values), "type": kind}
        if kind == "SCALAR":
            entry["min"], entry["max"] = [min(values)], [max(values)]
        gltf["accessors"].append(entry)
        return len(gltf["accessors"]) - 1

    # The clip ends one frame after its last key, which has to be a key of its own.
    held = poses + [poses[-1]]
    times = accessor([i / fps for i in range(len(held))], "SCALAR")
    samplers, channels = [], []

    def channel(node, path, values, kind):
        samplers.append({"input": times, "output": accessor(values, kind), "interpolation": "STEP"})
        channels.append({"sampler": len(samplers) - 1, "target": {"node": nodes[node], "path": path}})

    for joint in JOINTS:
        channel(joint, "rotation", [quaternion(*p.get(joint, (0, 0, 0))) for p in held], "VEC4")
    channel("rig", "translation", [[0, p.get("hop", 0), 0] for p in held], "VEC3")
    stretch = [p.get("stretch", 1) for p in held]
    channel("rig", "scale", [[s**-0.5, s, s**-0.5] for s in stretch], "VEC3")
    gltf["animations"] = [{"name": "pet", "samplers": samplers, "channels": channels}]
    for material in gltf["materials"]:
        material.setdefault("extensions", {})["KHR_materials_unlit"] = {}
    gltf["extensionsUsed"] = sorted({*gltf.get("extensionsUsed", []), "KHR_materials_unlit"})
    binary.extend(b"\0" * (-len(binary) % 4))
    gltf["buffers"][0]["byteLength"] = len(binary)
    text = json.dumps(gltf, separators=(",", ":")).encode()
    text += b" " * (-len(text) % 4)
    out.write_bytes(struct.pack("<III", 0x46546C67, 2, 28 + len(text) + len(binary)) + struct.pack("<II", len(text), 0x4E4F534A) + text + struct.pack("<II", len(binary), 0x004E4942) + binary)


SCENE = """version: 4
name: pet
environment: {{tonemapping: none, ambientColor: '#ffffff', ambientIntensity: 0.62}}
layers:
  - name: main
    objects:
      - {{id: sun, rotX: -0.75, rotY: 0.5, light: {{kind: directional, color: '#fff4e2', intensity: 1.5}}}}
      - {{id: who, model: who.glb}}
"""

# The desk a working pet stands at, clear of the models' widest skirts, with an open laptop whose lid faces the camera.
DESK = """      - {{id: top, x: 0.06, y: 0.545, posZ: 0.74, material: wood.material.yaml, csg: {{shape: box, size: [1.0, 0.05, 0.42], bevel: 0.02, bevelSegments: 3}}}}
      - {{id: front, x: 0.06, y: 0.33, posZ: 0.86, material: panel.material.yaml, csg: {{shape: box, size: [0.86, 0.36, 0.04], bevel: 0.015, bevelSegments: 2}}}}
      - {{id: left, x: -0.39, y: 0.29, posZ: 0.74, material: wood.material.yaml, csg: {{shape: box, size: [0.05, 0.46, 0.36], bevel: 0.015, bevelSegments: 2}}}}
      - {{id: right, x: 0.51, y: 0.29, posZ: 0.74, material: wood.material.yaml, csg: {{shape: box, size: [0.05, 0.46, 0.36], bevel: 0.015, bevelSegments: 2}}}}
      - {{id: keys, x: 0.06, y: 0.58, posZ: 0.7, material: metal.material.yaml, csg: {{shape: box, size: [0.44, 0.02, 0.26], bevel: 0.008, bevelSegments: 2}}}}
      - {{id: lid, x: 0.06, y: 0.705, posZ: 0.862, rotX: 0.24, material: metal.material.yaml, csg: {{shape: box, size: [0.44, 0.28, 0.016], bevel: 0.007, bevelSegments: 2}}}}
      - {{id: mark, x: 0.06, y: 0.708, posZ: 0.873, rotX: 1.811, material: mark.material.yaml, csg: {{shape: cylinder, radius: 0.026, height: 0.006, segments: 40}}}}
"""

MATERIALS = {
    "wood": "baseColor: '#f0d9b2'\nroughness: 0.6",
    "panel": "baseColor: '#fbf6ec'\nroughness: 0.7",
    "metal": "baseColor: '#aeb9cc'\nroughness: 0.45",
    "mark": "baseColor: '#ffffff'\nunlit: true",
}


def models():
    app = HERE.parents[3]
    found = subprocess.run(["go", "list", "-m", "-f", "{{.Dir}}", "github.com/yldm-ai/kaji-assets/runtime"], cwd=app, check=True, capture_output=True, text=True)
    return Path(found.stdout.strip()) / "studio/models"


def sheet(character, state, source, work):
    pose, count = STATES[state]
    offset, back = CAST[character]
    work.mkdir(parents=True, exist_ok=True)
    fps = 10
    animate(source / f"{character}.glb", [pose(i / count) for i in range(count)], fps, work / "who.glb")
    scene = SCENE + (DESK if state == "working" else "")
    (work / "pet.scene.yaml").write_text(scene.format())
    for name, look in MATERIALS.items():
        (work / f"{name}.material.yaml").write_text(f"type: material\nversion: 1\nname: {name}\n{look}\n")
    length = f"{count / fps}s"
    clip = f"{{start: 0s, duration: {length}, gltfClip: pet}}"
    (work / "pet.cutscene.yaml").write_text(f"version: 2\nkind: timeline\nscene: pet.scene.yaml\nlength: {length}\ntracks:\n  - {{id: act, kind: animation, target: who, clips: [{clip}]}}\n")
    distance = 8.4 * back
    command = ["kiln", "frames", "-anim", work / "pet.cutscene.yaml", "-fps", str(fps), "-device", "gpu", "-transparent", "-ss", "3", "-size", f"{WIDTH}x{HEIGHT}"]
    command += ["-cam-pos", f"{offset + 0.55},1.35,{distance}", "-look-at", f"{offset},{1.045 * back},0", "-focal-length", "88", "-o", work, work / "pet.scene.yaml"]
    # kiln's Metal renderer now and then crashes as it starts; the next run is fine.
    for attempt in range(4):
        run = subprocess.run(command, capture_output=True, text=True)
        if run.returncode == 0:
            break
    else:
        raise SystemExit(run.stdout[-2000:] + run.stderr[:2000])
    frames = sorted(work.glob("frame-*.png"))
    subprocess.run(["magick", *frames, "+append", "-define", "png:color-type=6", work / "sheet.png"], check=True)
    out = HERE / character / "sheets" / f"{state}.webp"
    out.parent.mkdir(parents=True, exist_ok=True)
    subprocess.run(["cwebp", "-quiet", "-m", "6", "-q", "76", "-alpha_q", "80", "-sharp_yuv", work / "sheet.png", "-o", out], check=True)
    print(f"{out.name}: {len(frames)} frames, {out.stat().st_size // 1024} KB", flush=True)


# How the engine plays the states: milliseconds a frame shows and the first is held after them, so that a pet nobody looks at asks for almost no drawing. "Still" is the frame that says the state by itself where motion is reduced. The pet always stands for a state, so chance picks nothing.
RULES = {
    "idle": {"Pool": "Idle", "Weight": 100, "FrameMs": 125, "RestMs": 9000},
    "working": {"FrameMs": 125, "RestMs": 2000},
    "waiting": {"FrameMs": 85, "RestMs": 4000, "Still": 11},
    "done": {"FrameMs": 85, "Repeat": 2, "Once": True},
    "failed": {"FrameMs": 170, "RestMs": 6000},
}


def pack(character):
    """Writes the character's manifest and rules. The pet opens with one breath, "hello", and goes on to its state."""
    rules = [{"Id": state, "File": f"{state}.webp", "Frames": STATES[state][1], **rule} for state, rule in RULES.items()]
    rules.append({"Id": "hello", "File": "idle.webp", "Frames": STATES["idle"][1], "FrameMs": 125})
    folder = HERE / character
    folder.mkdir(parents=True, exist_ok=True)
    (folder / "animations.json").write_text("[\n" + ",\n".join("  " + json.dumps(rule) for rule in rules) + "\n]\n")
    manifest = {"name": character, "width": WIDTH // 2, "height": HEIGHT // 2, "clips": {"greeting": "hello", "exit": "idle", "drag": "idle", "idle": "idle"}}
    (folder / "pet.json").write_text(json.dumps(manifest, indent=2) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("-c", default=",".join(CAST))
    parser.add_argument("-s", default=",".join(STATES))
    parser.add_argument("--keep", type=Path, help="keep the frames here")
    args = parser.parse_args()
    source = models()
    with tempfile.TemporaryDirectory(prefix="kaji-pet-") as folder:
        for character in args.c.split(","):
            pack(character)
            for state in args.s.split(","):
                sheet(character, state, source, (args.keep or Path(folder)) / f"{character}-{state}")


if __name__ == "__main__":
    main()
