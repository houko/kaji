"""Rebuild the original Skyport meshes with Python 3, Blender 5.2 and Kiln. Pass --skyport to rebuild only the world and its cast."""

import json
import math
import random
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

out = Path(__file__).resolve().parent
tmp = tempfile.TemporaryDirectory()
root = Path(tmp.name)
palette = {
    "ink": "192140",
    "boot": "313350",
    "hair": "f9f2dd",
    "skin": "ffceb0",
    "blush": "f59384",
    "jade": "18c5b6",
    "teal": "077f95",
    "gold": "ffbb45",
    "snow": "fffbee",
    "steel": "506384",
    "shade": "93a7c4",
    "stone": "e8e3d9",
    "tile": "bfc9da",
    "blue": "438cbe",
    "glass": "73cbe1",
    "sea": "39bcca",
    "ice": "abedff",
    "cloud": "fffcf8",
    "far": "91bdd0",
    "hill": "6faeb6",
    "bark": "795365",
    "moss": "257d78",
    "leaf": "6fbd65",
    "lime": "bdde65",
    "plum": "cc5683",
    "rose": "fb92ac",
    "pink": "ffc4cc",
    "wine": "692f55",
    "red": "da526b",
    "purple": "8063d4",
    "bronze": "9b5f42",
    "vellum": "ffe6bb",
    "indigo": "272441",
    "pine": "1d5263",
    "garnet": "822d49",
    "brass": "d39d5a",
}
for key, value in palette.items():
    (root / (key + ".material.yaml")).write_text(
        json.dumps(
            {
                "type": "material",
                "version": 1,
                "name": key,
                "baseColor": "#" + value,
                "roughness": 0.72,
            }
        )
    )

objects = []


def part(color, x, y, z, w, h, d, shape="box", rx=0, ry=0, rz=0, parent=None):
    node = {
        "id": f"part{len(objects)}",
        "mesh": shape,
        "material": color + ".material.yaml",
        "x": x,
        "y": y,
        "posZ": z,
        "scaleX": w,
        "scaleY": h,
        "scaleZ": d,
        "rotX": rx,
        "rotY": ry,
        "rotZ": rz,
    }
    if parent is not None:
        node["id"] = parent["id"] + str(len(parent["children"]))
        parent["children"].append(node)
    else:
        objects.append(node)


def oval(*args, **kw):
    part(*args, shape="sphere", **kw)


def export(name, *, inventory=False):
    if skyport_only and (inventory or name in {"petal", "shadow"}):
        objects.clear()
        return
    scene = root / (name + ".scene.yaml")
    scene.write_text(
        json.dumps(
            {
                "version": 4,
                "name": name,
                "layers": [{"name": "main", "objects": objects}],
            }
        )
    )
    dest = root / (name + ".glb")
    subprocess.run(["kiln", "export", str(scene), "-o", str(dest)], check=True)
    if inventory:
        render(
            name,
            dest,
            "-orbit",
            "19,13",
            size="640x640" if name == "pane-browser" else "192x192",
        )
    else:
        (out / dest.name).write_bytes(dest.read_bytes())
    objects.clear()


# Blender supplies the joint meshes, UV-mapped faces, panoramic sky and terrace. Kiln assembles the district sets and renders all inventory models.
skyport_only = "--skyport" in sys.argv
blender = shutil.which("blender") or "/Applications/Blender.app/Contents/MacOS/Blender"
subprocess.run(
    [
        blender,
        "--background",
        "--factory-startup",
        "-t",
        "3",
        "--python-exit-code",
        "1",
        "--python",
        str(out / "cast.py"),
    ],
    check=True,
)
rng = random.Random(38)
oval("rose", 0, 0, 0, 0.086, 0.023, 0.056)
export("petal")


def inlay(x, y, z, w, h):
    # Recessed enamel with paired corner lozenges.
    for s in (-1, 1):
        part("brass", x + s * w / 2, y, z, 0.046, h, 0.06)
        part("brass", x, y + s * h / 2, z, w, 0.046, 0.06)
        for t in (-1, 1):
            u, v = x + s * w / 2, y + t * h / 2
            part("gold", u, v, z + 0.045, 0.15, 0.15, 0.05, rz=math.pi / 4)
            part("pine", u, v, z + 0.077, 0.096, 0.096, 0.025, rz=math.pi / 4)
            part(
                "brass",
                u - s * 0.125,
                v - t * 0.125,
                z,
                0.35,
                0.025,
                0.04,
                rz=-s * t * math.pi / 4,
            )


def finial(x, y, z, radius):
    for i in range(4):
        part(
            "brass" if i % 2 else "gold",
            x,
            y,
            z,
            radius * 0.15,
            radius * (1 if i % 2 else 1.75),
            0.053,
            rz=math.pi * i / 4,
        )
    part("gold", x, y, z + 0.036, radius * 0.69, radius * 0.69, 0.044, rz=math.pi / 4)
    part("pine", x, y, z + 0.062, radius * 0.52, radius * 0.52, 0.021, rz=math.pi / 4)
    part("ice", x, y, z + 0.085, radius * 0.31, radius * 0.31, 0.028, rz=math.pi / 4)


# Mission stations on the far edge of the terrace.
for sign in [-1, 1]:
    part("gold", sign * 1.67, 1.13, 0, 0.09, 2.26, 0.095)
    part("steel", sign * 1.67, 0.067, 0, 0.45, 0.134, 0.76)
part("ink", 0, 1.96, 0, 3.66, 2, 0.14)
part("indigo", 0, 1.96, 0.077, 3.5, 1.84, 0.04)
inlay(0, 1.96, 0.137, 3.52, 1.85)
finial(0, 2.96, 0.19, 0.33)
for i in range(6):
    part(
        ["bronze", "garnet", "pine"][i % 3],
        i % 3 * 0.95 - 0.94,
        1.6 + i // 3 * 0.71,
        0.13,
        0.66,
        0.51,
        0.02,
        rz=0.075 * (-1) ** i,
    )
    part(
        "brass",
        i % 3 * 0.95 - 0.94,
        1.793 + i // 3 * 0.71,
        0.16,
        0.08,
        0.08,
        0.031,
        rz=0.785,
    )
    for k in range(2):
        part(
            "snow",
            i % 3 * 0.95 - 0.94,
            1.61 + i // 3 * 0.71 - 0.102 * k,
            0.16,
            0.38 - 0.08 * k,
            0.031,
            0.018,
        )
export("product")
for sign in [-1, 1]:
    part("steel", sign * 1.94, 1.6, 0, 0.9, 3.2, 0.84)
    for k in range(10):
        part("ink", sign * 1.94, 0.24 + k * 0.301, 0.421, 0.78, 0.24, 0.025)
        part("jade", sign * 1.94, 0.24 + k * 0.301, 0.446, 0.56, 0.024, 0.018)
part("ink", 0, 1.86, 0, 3, 1.82, 0.18)
inlay(0, 1.86, 0.129, 2.9, 1.72)
finial(0, 2.78, 0.17, 0.24)
for k in range(8):
    part(
        ["ice", "jade", "gold"][k % 3],
        -0.7 + (k % 4) * 0.29,
        2.48 - k * 0.164,
        0.108,
        1 + (k % 3) * 0.26,
        0.065,
        0.022,
    )
export("engineering")
part("steel", 0, 0.192, 0, 3.4, 0.384, 3.4, "cylinder")
part("jade", 0, 0.413, 0, 3.1, 0.07, 3.1, "cylinder")
oval("vellum", 0, 2.23, 0, 1.61, 3.87, 1.61)
oval("pine", 0, 3.59, 0, 1.21, 1.33, 1.21)
for y, r in [(1.34, 1.46), (1.45, 1.5), (3.16, 1.44), (3.26, 1.39)]:
    part("brass", 0, y, 0, r, 0.059, r, "cylinder")
finial(0, 1.901, 0.812, 0.31)
for sign in [-1, 1]:
    oval("pine", sign * 0.766, 1.25, 0, 0.64, 1.81, 0.59, rz=sign * 0.41)
oval("ink", 0, 2.58, 0.732, 0.83, 0.83, 0.23)
oval("ice", 0, 2.58, 0.812, 0.67, 0.67, 0.17)
export("launch")


def plant(x, z, scale=1):
    part("bronze", x, 0.27 * scale, z, 0.42 * scale, 0.54 * scale, 0.42 * scale, "cylinder")
    part("brass", x, 0.55 * scale, z, 0.47 * scale, 0.05 * scale, 0.47 * scale, "cylinder")
    for k in range(5):
        a = k * math.tau / 5
        oval(
            "leaf" if k % 2 else "moss",
            x + 0.17 * scale * math.sin(a),
            (0.86 + 0.12 * (k % 3)) * scale,
            z + 0.17 * scale * math.cos(a),
            0.4 * scale,
            0.52 * scale,
            0.4 * scale,
        )


# Design studio: a swatch wall between two drafting easels.
part("ink", 0, 1.96, 0, 3.66, 2, 0.14)
inlay(0, 1.96, 0.087, 3.52, 1.85)
finial(0, 2.96, 0.14, 0.33)
for i in range(15):
    part(
        ["rose", "gold", "jade", "blue", "plum"][i % 5],
        -1.32 + (i % 5) * 0.66,
        1.42 + (i // 5) * 0.52,
        0.1,
        0.5,
        0.38,
        0.025,
    )
for sign in [-1, 1]:
    x = sign * 2.55
    for leg in [-1, 1]:
        part("bark", x + leg * 0.38, 0.95, 0.5, 0.06, 1.9, 0.06, rz=leg * 0.18)
    part("bark", x, 0.88, 0.62, 0.06, 1.76, 0.06, rx=-0.32)
    part("bark", x, 0.92, 0.36, 1.05, 0.06, 0.12)
    part("snow", x, 1.58, 0.4, 1.12, 1.24, 0.035, rx=-0.08)
    part("brass", x, 1.58, 0.37, 1.2, 1.32, 0.02, rx=-0.08)
    oval("sea" if sign < 0 else "rose", x - 0.15, 1.7, 0.44, 0.42, 0.42, 0.04)
    part("ink", x + 0.2, 1.38, 0.44, 0.5, 0.04, 0.02, rz=0.3)
export("design")

# Meeting room: a round table before a whiteboard of sticky notes.
part("steel", 0, 1.86, -0.1, 4.2, 2.1, 0.12)
part("snow", 0, 1.86, -0.02, 4, 1.92, 0.05)
finial(0, 3.05, 0.04, 0.3)
for i in range(12):
    part(
        ["gold", "rose", "ice", "lime"][i % 4],
        -1.5 + (i % 6) * 0.6,
        2.36 - (i // 6) * 0.62,
        0.02,
        0.4,
        0.4,
        0.018,
        rz=0.06 * (-1) ** i,
    )
part("ink", -0.4, 1.12, 0.02, 2.4, 0.03, 0.012)
part("steel", 0, 0.9, 0, 4.1, 0.05, 0.16)
part("bark", 0, 0.78, 1.6, 2, 0.08, 2, "cylinder")
part("brass", 0, 0.8, 1.6, 2.04, 0.03, 2.04, "cylinder")
part("steel", 0, 0.38, 1.6, 0.24, 0.76, 0.24, "cylinder")
part("steel", 0, 0.03, 1.6, 0.9, 0.06, 0.9, "cylinder")
# Chairs ring the far half of the table so the near side stays open to the cast.
for k in range(5):
    a = math.pi * (0.1 + 0.2 * k)
    for radius, y, h, d in [(1.25, 0.46, 0.07, 0.48), (1.5, 0.78, 0.6, 0.07)]:
        part("teal", radius * math.cos(a), y, 1.6 - radius * math.sin(a), 0.48, h, d, ry=a - math.pi / 2)
    part("steel", 1.25 * math.cos(a), 0.22, 1.6 - 1.25 * math.sin(a), 0.07, 0.44, 0.07)
part("brass", 0, 3.4, 1.6, 0.03, 1.6, 0.03)
part("gold", 0, 2.55, 1.6, 0.7, 0.12, 0.7, "cylinder")
oval("vellum", 0, 2.45, 1.6, 0.5, 0.18, 0.5)
export("meeting")

# Lounge: sofa, coffee bar and plants under an arched window.
part("ice", 0, 2.3, -0.1, 2.6, 2.2, 0.06)
for i in range(19):
    a = math.pi * (i / 18 - 0.5)
    part("brass", 1.3 * math.sin(a), 3.4 + 1.3 * math.cos(a), -0.06, 0.24, 0.07, 0.07, rz=-a)
part("ice", 0, 3.6, -0.1, 2.3, 0.9, 0.06)
for x in [-1.3, 0, 1.3]:
    part("brass", x, 2.3, -0.04, 0.06, 2.2, 0.05)
part("brass", 0, 2.3, -0.04, 2.6, 0.06, 0.05)
part("plum", 0, 0.32, 1.1, 2.6, 0.36, 0.95)
part("plum", 0, 0.82, 0.7, 2.6, 0.7, 0.24)
for sign in [-1, 1]:
    part("wine", sign * 1.38, 0.5, 1.1, 0.24, 0.62, 0.98)
for k in range(3):
    oval("pink", -0.8 + k * 0.8, 0.62, 1.1, 0.7, 0.22, 0.7)
    oval("rose" if k % 2 else "vellum", -0.8 + k * 0.8, 0.92, 0.88, 0.36, 0.36, 0.14)
part("bark", 2.65, 0.55, 0.6, 1.1, 1.1, 0.7)
part("brass", 2.65, 1.12, 0.6, 1.18, 0.05, 0.78)
part("steel", 2.5, 1.42, 0.45, 0.4, 0.56, 0.36)
part("ink", 2.5, 1.38, 0.64, 0.24, 0.14, 0.02)
for k in range(3):
    part("snow", 2.4 + k * 0.22, 1.21, 0.86, 0.12, 0.13, 0.12, "cylinder")
part("bark", 0, 0.36, 2.15, 1.2, 0.06, 0.6)
for leg in [-1, 1]:
    part("bark", leg * 0.5, 0.17, 2.15, 0.06, 0.34, 0.5)
part("snow", 0.2, 0.44, 2.15, 0.14, 0.12, 0.14, "cylinder")
plant(-2.6, 0.5, 1.2)
plant(-3.4, 1.4, 0.9)
export("lounge")

# Reception: a curved front desk below the company crest.
part("stone", 0, 2.2, -0.1, 4.4, 2.6, 0.12)
finial(0, 2.75, 0.02, 0.62)
for sign in [-1, 1]:
    part("teal", sign * 1.75, 2.2, -0.02, 0.32, 2.4, 0.05)
for k in range(9):
    a = math.pi * (k / 8 - 0.5) * 0.7
    part("bark", 1.7 * math.sin(a), 0.5, 1.4 - 1.7 * math.cos(a) * 0.45, 0.62, 1, 0.3, ry=-a)
    part("brass", 1.7 * math.sin(a), 1.02, 1.4 - 1.7 * math.cos(a) * 0.45, 0.66, 0.05, 0.36, ry=-a)
part("steel", -0.5, 1.22, 0.75, 0.5, 0.36, 0.04, rx=-0.2)
part("glass", -0.5, 1.22, 0.78, 0.44, 0.3, 0.02, rx=-0.2)
oval("rose", 0.6, 1.16, 0.8, 0.22, 0.2, 0.22)
plant(-2.9, 0.6, 1.1)
plant(2.9, 0.6, 1.1)
export("lobby")

# Data: a dashboard wall of bar and line charts above two analyst desks.
part("ink", 0, 2.1, -0.1, 4.6, 2.5, 0.12)
inlay(0, 2.1, -0.02, 4.45, 2.35)
for i, h in enumerate([0.5, 0.8, 0.65, 1.1, 0.9, 1.35]):
    part("jade" if i % 2 else "sea", -1.9 + i * 0.3, 1.25 + h / 2, 0.02, 0.2, h, 0.03)
pts = [(0.3, 1.5), (0.75, 1.9), (1.2, 1.7), (1.65, 2.35), (2.0, 2.6)]
for (x0, y0), (x1, y1) in zip(pts, pts[1:]):
    a = math.atan2(y1 - y0, x1 - x0)
    part("gold", (x0 + x1) / 2, (y0 + y1) / 2, 0.03, math.hypot(x1 - x0, y1 - y0), 0.05, 0.03, rz=a)
for x, y in pts:
    oval("snow", x, y, 0.05, 0.1, 0.1, 0.05)
for sign in [-1, 1]:
    part("bark", sign * 1.3, 0.72, 1.2, 1.6, 0.06, 0.7)
    part("steel", sign * 1.3, 0.36, 1.2, 0.08, 0.72, 0.5)
    part("ink", sign * 1.3, 1.05, 1.0, 0.7, 0.44, 0.04)
    part("ice", sign * 1.3, 1.05, 1.03, 0.62, 0.36, 0.01)
export("data")

# Marketing: campaign posters, a display stand and a brass megaphone.
for i, c in enumerate(["rose", "gold", "sea", "plum"]):
    x = -2.1 + i * 1.4
    part("snow", x, 2.3, -0.08, 1.1, 1.5, 0.04, rz=0.04 * (-1) ** i)
    part(c, x, 2.45, -0.05, 0.9, 0.8, 0.02, rz=0.04 * (-1) ** i)
    part("ink", x, 1.85, -0.05, 0.7, 0.08, 0.02)
    part("ink", x, 1.72, -0.05, 0.5, 0.06, 0.02)
part("steel", 0, 0.42, 1.3, 1.2, 0.84, 1.2, "cylinder")
part("gold", 0, 0.86, 1.3, 1.26, 0.05, 1.26, "cylinder")
part("vellum", -0.2, 1.1, 1.3, 0.3, 0.44, 0.3)
part("rose", 0.25, 1.02, 1.25, 0.24, 0.28, 0.24, "cylinder")
part("brass", 2.4, 0.6, 1.1, 0.08, 1.2, 0.08)
part("brass", 2.4, 1.3, 1.25, 0.36, 0.2, 0.36, "cylinder", rx=1.2)
part("gold", 2.4, 1.38, 1.5, 0.6, 0.06, 0.6, "cylinder", rx=1.2)
export("marketing")

# Support: headset stations facing a ticket board.
part("steel", 0, 2.2, -0.1, 4.4, 2, 0.1)
part("snow", 0, 2.2, -0.04, 4.2, 1.82, 0.03)
for col, c in enumerate(["red", "gold", "jade"]):
    part(c, -1.4 + col * 1.4, 3.0, -0.01, 1.2, 0.14, 0.02)
    for row in range(3 - col % 2):
        part("vellum", -1.4 + col * 1.4, 2.6 - row * 0.4, -0.01, 1.0, 0.3, 0.02)
for k in range(3):
    x = -1.8 + k * 1.8
    part("bark", x, 0.72, 1.2, 1.3, 0.06, 0.66)
    part("steel", x, 0.36, 1.2, 0.08, 0.72, 0.5)
    part("ink", x, 1.0, 1.0, 0.56, 0.36, 0.04)
    for s in [-1, 1]:
        oval("ink", x + 0.45 + s * 0.12, 0.84, 1.3, 0.08, 0.1, 0.08)
    part("ink", x + 0.45, 0.94, 1.3, 0.28, 0.03, 0.04)
export("support")

# Operations: server racks with status lights around a monitoring screen.
for sign in [-1, 1]:
    for j in range(2):
        x = sign * (1.7 + j * 0.75)
        part("ink", x, 1.1, 0.2, 0.66, 2.2, 0.7)
        for k in range(8):
            part("steel", x, 0.3 + k * 0.24, 0.56, 0.58, 0.18, 0.02)
            oval("jade" if (k + j) % 3 else "gold", x + 0.2, 0.3 + k * 0.24, 0.58, 0.04, 0.04, 0.02)
part("ink", 0, 2.0, -0.05, 2.2, 1.4, 0.1)
part("pine", 0, 2.0, 0.01, 2.05, 1.25, 0.02)
for i in range(16):
    part("jade", -0.9 + i * 0.12, 2.0 + 0.3 * math.sin(i * 0.8), 0.03, 0.1, 0.04, 0.02)
part("bark", 0, 0.72, 1.3, 1.8, 0.06, 0.7)
part("steel", 0, 0.36, 1.3, 0.08, 0.72, 0.5)
export("ops")

# Security: a round vault door flanked by locked cabinets and a shield crest.
part("steel", 0, 1.9, -0.05, 3.2, 3.6, 0.12)
part("steel", 0, 1.7, 0.05, 2.1, 0.22, 2.1, "cylinder", rx=math.pi / 2)
part("shade", 0, 1.7, 0.18, 1.8, 0.06, 1.8, "cylinder", rx=math.pi / 2)
for i in range(6):
    a = i * math.pi / 3
    part("brass", 0.42 * math.sin(a), 1.7 + 0.42 * math.cos(a), 0.24, 0.07, 0.62, 0.05, rz=-a)
oval("gold", 0, 1.7, 0.26, 0.24, 0.24, 0.1)
part("blue", 0, 3.3, 0.02, 0.6, 0.5, 0.04)
part("blue", 0, 3.0, 0.02, 0.42, 0.42, 0.04, rz=math.pi / 4)
part("gold", 0, 3.2, 0.05, 0.12, 0.4, 0.02)
for sign in [-1, 1]:
    x = sign * 2.5
    part("steel", x, 1.0, 0.3, 0.9, 2, 0.6)
    for k in range(3):
        part("shade", x, 0.4 + k * 0.6, 0.61, 0.8, 0.5, 0.02)
        part("gold", x + 0.3, 0.4 + k * 0.6, 0.63, 0.06, 0.06, 0.02)
export("security")
part("shade", 0, 0.006, 0, 0.99, 0.008, 0.634, "cylinder")
export("shadow")


# Campus destinations. The rear of each set is at local Z=0, facing the plaza.
# Keep the central aisle clear for the player and three visiting employees.
def pillar(x, z, c="snow", height=4.6):
    part(c, x, height / 2, z, 0.36, height, 0.36, "cylinder")
    for y in [0.19, height - 0.19]:
        part("brass", x, y, z, 0.51, 0.16, 0.51, "cylinder")
        for dy in [-0.127, 0.127]:
            part("gold", x, y + dy, z, 0.416, 0.048, 0.416, "cylinder")
    part("brass", x, height / 2, z + 0.18, 0.023, height - 0.54, 0.022)
    finial(x, height - 0.48, z + 0.21, 0.197)


def arc(x, y, z, radius, color, thick=0.09, steps=36):
    for i in range(steps):
        a = i * math.tau / steps
        part(
            color,
            x + radius * math.sin(a),
            y + radius * math.cos(a),
            z,
            radius * math.tau / steps * 1.04,
            thick,
            0.13,
            rz=-a,
        )


def banner(x, z, color):
    pillar(x, z, "steel", 5.45)
    part("gold", x, 5.39, z, 0.15, 0.42, 0.15, rz=0.785)
    part("gold", x, 4.96, z, 1.59, 0.07, 0.09)
    part(color, x, 3.76, z + 0.15, 1.31, 2.37, 0.043)
    part(color, x, 2.59, z + 0.15, 0.923, 0.923, 0.04, rz=0.785)
    for side in [-1, 1]:
        part("gold", x + side * 0.58, 3.76, z + 0.18, 0.034, 2.3, 0.024)
    part("gold", x, 3.71, z + 0.21, 0.68, 0.68, 0.04, rz=0.785)
    part(color, x, 3.71, z + 0.25, 0.43, 0.43, 0.036, rz=0.785)
    part("snow", x, 3.71, z + 0.29, 0.24, 0.24, 0.034, rz=0.785)


# A suspended brass astrolabe. Leave the sightline through the centre open to the sky.
for sign in (-1, 1):
    pillar(sign * 3.37, 0, "stone", 4.25)
    for j in range(4):
        height = 1.7 - j * 0.33
        part("snow", sign * (2.46 + j * 0.17), height / 2, 0, 0.16, height, 0.33)
        part("gold", sign * (2.46 + j * 0.17), height, 0, 0.17, 0.063, 0.39)
    part("gold", sign * 3.37, 4.29, 0, 0.22, 0.49, 0.22, rz=0.785)
    part("teal", sign * 3.37, 3.26, 0.26, 0.32, 1.96, 0.04)
for radius, c, thick in [
    (2.38, "steel", 0.094),
    (2.32, "gold", 0.042),
    (2.24, "snow", 0.028),
    (1.97, "gold", 0.024),
]:
    arc(0, 2.42, 0, radius, c, thick, 72)
for i in range(48):
    a = i * math.pi / 24
    part(
        "gold",
        2.139 * math.sin(a),
        2.42 + 2.139 * math.cos(a),
        0.06,
        0.027,
        0.214 if i % 4 == 0 else 0.083,
        0.06,
        rz=-a,
    )
    if i % 6 == 0:
        part(
            "gold",
            2.34 * math.sin(a),
            2.42 + 2.34 * math.cos(a),
            0.14,
            0.19,
            0.19,
            0.072,
            rz=0.785,
        )
        part(
            "teal",
            2.34 * math.sin(a),
            2.42 + 2.34 * math.cos(a),
            0.185,
            0.126,
            0.126,
            0.05,
            rz=0.785,
        )
for i in range(8):
    a = i * math.pi / 4
    part(
        "gold",
        0.28 * math.sin(a),
        3.44 + 0.28 * math.cos(a),
        0.06,
        0.056,
        0.78 if i % 2 == 0 else 0.34,
        0.064,
        rz=-a,
    )
arc(0, 3.44, 0, 0.47, "brass", 0.021, 48)
arc(0, 3.44, 0, 0.51, "gold", 0.012, 48)
for sign in [-1, 1]:
    for i in range(3):
        x = sign * (1.22 + i * 0.29)
        y = 2.42 + math.sqrt(1.97**2 - x**2)
        length = 0.65 - i * 0.18
        part("brass", x, y - length / 2, 0, 0.015, length, 0.013)
        finial(x, y - length, 0.02, 0.136 - 0.017 * i)
part("gold", 0, 3.44, 0.12, 0.383, 0.383, 0.08, rz=0.785)
part("jade", 0, 3.44, 0.17, 0.302, 0.302, 0.068, rz=0.785)
part("snow", 0, 3.44, 0.21, 0.105, 0.105, 0.033, rz=0.785)
export("plaza")

# Observatory for planning and checking work across the fleet.
for sign in [-1, 1]:
    banner(sign * 3.6, 1.5, "blue")
part("steel", 0, 1.91, -0.23, 6.5, 3.8, 0.32)
part("ink", 0, 1.91, 0, 6.15, 3.47, 0.23)
inlay(0, 1.91, 0.158, 6.13, 3.49)
finial(0, 3.78, 0.244, 0.427)
for i in range(12):
    part("blue", -2.74 + i * 0.49, 1.9, 0.122, 0.009, 3.4, 0.016)
for i in range(7):
    part("blue", 0, 0.48 + i * 0.46, 0.122, 6.05, 0.009, 0.016)
for j, c in enumerate(["jade", "ice", "teal"]):
    arc(0, 2, 0.19, 0.42 + j * 0.51, c, 0.032)
for i in range(8):
    x = math.sin(2.39 * i) * 2.65
    y = 2 + 1.17 * math.cos(1.72 * i)
    oval("gold" if i % 3 else "red", x, y, 0.32, 0.18, 0.18, 0.14)
part("brass", 0, 2, 0.26, 0.049, 2.74, 0.12, rz=0.62)
for j in range(56):
    a = j * math.tau / 56
    part(
        "gold",
        1.52 * math.sin(a),
        2 + 1.52 * math.cos(a),
        0.27,
        0.016,
        0.155 if j % 7 == 0 else 0.062,
        0.028,
        rz=-a,
    )
export("observatory")

# The archive stacks hold repository folios and a rolling ladder.
for shelf in range(-1, 2):
    x = shelf * 2.3
    part("indigo", x, 2, -0.45, 2.29, 4, 0.25)
    finial(x, 3.94, 0.51, 0.291)
    for i in range(6):
        y = 0.3 + i * 0.69
        part("ink", x, y, 0, 2.29, 0.093, 0.8)
        part("gold", x, y, 0.41, 2.18, 0.04, 0.04)
        if i == 5:
            break
        for j in range(8):
            h = rng.uniform(0.36, 0.58)
            part(
                rng.choice(
                    ["garnet", "pine", "bark", "indigo", "vellum", "steel", "wine"]
                ),
                x - 0.86 + j * 0.246,
                y + 0.05 + h / 2,
                0.09,
                0.226,
                h,
                0.49,
            )
            for dy in [0.1, h - 0.012]:
                part("brass", x - 0.86 + j * 0.246, y + dy, 0.34, 0.203, 0.025, 0.022)
for x in [-3.4, -1.15, 1.15, 3.4]:
    pillar(x, 0.45, "bark", 4)
for x in [1.69, 2.58]:
    part("gold", x, 1.85, 0.9, 0.074, 3.78, 0.074, rx=-0.24)
for j in range(8):
    part("gold", 2.14, 0.25 + j * 0.44, 1.31 - 0.107 * j, 0.92, 0.065, 0.085)
export("archive")

# Recruitment garden with a conservatory and suspended star lanterns.
for sign in (-1, 1):
    pillar(sign * 2.74, 0, "wine", 3.96)
    part("wine", sign * 1.49, 4.33, 0, 3.46, 0.31, 0.88, rz=-sign * 0.31)
    part("gold", sign * 1.49, 4.19, 0.48, 3.6, 0.06, 0.05, rz=-sign * 0.31)
    part("indigo", sign * 2.7, 1.18, 1.36, 1.45, 2.36, 0.83)
    inlay(sign * 2.7, 1.18, 1.80, 1.32, 2.26)
    finial(sign * 2.7, 1.32, 1.84, 0.6)
    for i in range(2):
        arc(sign * 2.7, 1.32, 1.802, 0.44 + i * 0.094, "brass", 0.019)
    for j in range(5):
        x = sign * (0.36 + j * 0.55)
        y = 3.3 - 0.36 * math.sin(j * 1.9)
        part("gold", x, 4, 0, 0.022, 2, 0.025)
        oval("vellum" if j % 2 else "garnet", x, y, 0.1, 0.34, 0.59, 0.34)
        for dy in (-0.207, 0.207):
            part("brass", x, y + dy, 0.1, 0.271, 0.048, 0.271, "cylinder")
        finial(x, y, 0.267, 0.14)
        part("wine", x, y - 0.31, 0.1, 0.22, 0.1, 0.22, "cylinder")
        part("gold", x, y - 0.49, 0.1, 0.055, 0.32, 0.05)
part("wine", 0, 3.84, 0, 6.65, 0.2, 0.58)
part("brass", 0, 3.91, 0.31, 6.75, 0.042, 0.03)
finial(0, 4.1, 0.48, 0.454)
export("guild")

# Clockwork mill with selectable schedules and workflows.
for x, y, r in [(-2, 2.68, 1.07), (1.9, 1.6, 1.38), (-0.19, 1.42, 0.88)]:
    part("steel", x, y, 0, 2 * r, 0.18, 2 * r, "cylinder", rx=math.pi / 2)
    arc(x, y, 0.16, r * 0.91, "brass", 0.054, 48)
    arc(x, y, 0.16, r * 0.65, "gold", 0.021, 48)
    for k in range(48):
        a = math.tau * k / 48
        part(
            "vellum",
            x + r * 0.78 * math.sin(a),
            y + r * 0.78 * math.cos(a),
            0.18,
            0.026,
            r * (0.17 if k % 4 == 0 else 0.06),
            0.05,
            rz=-a,
        )
    for k in range(12):
        a = math.tau * k / 12
        part(
            "gold", x + r * math.sin(a), y + r * math.cos(a), 0, 0.22, 0.35, 0.2, rz=-a
        )
    for a in [0, 0.97]:
        part(
            "snow",
            x - r * 0.32 * math.sin(a),
            y + r * 0.32 * math.cos(a),
            0.23,
            0.079,
            r * 0.71,
            0.06,
            rz=a,
        )
    oval("jade", x, y, 0.27, 0.25, 0.25, 0.16)
for x in [-3.53, 3.53]:
    pillar(x, 0, "teal", 4.18)
part("gold", 0, 3.95, 0, 7.6, 0.17, 0.31)
export("mill")

# Signal house, a glowing model of the connected computers.
for sign in (-1, 1):
    for i in range(3):
        x = sign * (1.92 + i * 0.59)
        h = 2.85 + math.cos(i * 2.3)
        part("steel", x, h / 2, 0, 0.47, h, 0.56)
        part("brass", x, h, 0, 0.58, 0.09, 0.63)
        finial(x, h + 0.166, 0, 0.24)
        for k in range(6):
            part("jade", x, h - 0.22 - k * 0.24, 0.29, 0.32, 0.084, 0.036)
arc(0, 2.48, 0, 1.42, "teal", 0.14)
arc(0, 2.48, 0.08, 1.17, "gold", 0.052)
oval("pine", 0, 2.48, 0, 1.83, 1.83, 1.83)
arc(0, 2.48, 0.75, 0.669, "brass", 0.031)
finial(0, 2.48, 0.96, 0.65)
for i in range(5):
    a = i * math.tau / 5
    oval("snow", 1.42 * math.cos(a), 2.48 + 1.42 * math.sin(a), 0.16, 0.27, 0.27, 0.27)
part("steel", 0, 0.48, 0, 2.76, 0.95, 1.53, "cylinder")
export("relay")

# Atelier. A screen, workbench and model on its adjustable plinth.
for i in range(2):
    x = -1.42 + i * 2.84
    part("steel", x, 1.51, 0, 0.156, 3, 0.17)
    part("ink", x, 2.59, 0.06, 2.77, 1.96, 0.22)
    part("indigo" if i else "pine", x, 2.59, 0.176, 2.55, 1.75, 0.035)
    inlay(x, 2.59, 0.202, 2.59, 1.82)
    finial(x, 3.56, 0.248, 0.267)
    for k in range(7):
        part(
            "snow" if k % 2 else "gold",
            x - 0.5 + k % 3 * 0.32,
            3.24 - k * 0.216,
            0.22,
            1.05 + 0.25 * math.sin(k),
            0.034,
            0.038,
        )
part("bark", 0, 1.23, 0.15, 6.6, 0.21, 1.4)
for sign in [-1, 1]:
    part("steel", sign * 2.6, 0.6, 0.1, 0.53, 1.2, 0.97)
    banner(sign * 3.69, 1.54, "plum")
export("atelier")

# The studio hall: a round floor whose twelve brass spokes lead to the room sets at radius 16.
part("stone", 0, -0.1, 0, 35, 0.2, 35, "cylinder")
for radius, color, y in [(17.4, "brass", 0.004), (17.1, "stone", 0.008), (12.4, "tile", 0.012), (11.9, "stone", 0.016), (4.6, "tile", 0.02), (4.2, "stone", 0.024)]:
    part(color, 0, y, 0, 2 * radius, 0.01, 2 * radius, "cylinder")
for i in range(12):
    a = math.pi + i * math.tau / 12
    part("brass", -7.6 * math.sin(a), 0.03, -7.6 * math.cos(a), 0.07, 0.012, 6.6, ry=a)
    part("gold", -12.1 * math.sin(a), 0.032, -12.1 * math.cos(a), 0.36, 0.014, 0.36, ry=a + math.pi / 4)
for i in range(8):
    a = i * math.pi / 4
    part("gold" if i % 2 == 0 else "brass", 0, 0.03 + i * 0.001, 0, 0.32, 0.012, 3.4 if i % 2 == 0 else 2.2, ry=a)
part("jade", 0, 0.04, 0, 0.9, 0.014, 0.9, ry=math.pi / 4)
part("snow", 0, 0.046, 0, 0.42, 0.014, 0.42, ry=math.pi / 4)
for i in range(36):
    a = i * math.tau / 36
    part("snow", 17.25 * math.sin(a), 0.5, 17.25 * math.cos(a), 0.16, 1, 0.16, "cylinder")
for i in range(36):
    a = (i + 0.5) * math.tau / 36
    part("brass", 17.25 * math.sin(a), 1.02, 17.25 * math.cos(a), 3.04, 0.08, 0.12, ry=a)
export("hall")

# The radio has no 3D renderer. Bake original portraits and equipment from the same material library for both the phone and the desktop inventory.
thumbnails = out.parent.parent / "motion" / "art"
thumbnails.mkdir(exist_ok=True)


def render(name, model, *camera, size="192x192"):
    subprocess.run(
        [
            "kiln",
            "render",
            "-device",
            "cpu",
            "-transparent",
            "-ss",
            "2",
            "-size",
            size,
            *camera,
            "-o",
            str(thumbnails / (name + ".png")),
            str(model),
        ],
        check=True,
    )


for person in ["pilot", "maker", "scout", "mira", "ken", "luna"]:
    render(
        "party-" + person,
        out / (person + ".glb"),
        "-cam-pos",
        "0.68,1.27,3.35",
        "-look-at",
        "0,0.94,0",
        size="320x448",
    )

for area in [
    "archive",
    "guild",
    "product",
    "plaza",
    "relay",
    "mill",
    "atelier",
    "observatory",
]:
    render(
        area,
        out / (area + ".glb"),
        "-orbit",
        "15,11",
        size="640x400" if area in {"mill", "archive", "observatory"} else "256x160",
    )

for mascot in ["star", "spirit"]:
    render(mascot, out / (mascot + ".glb"), "-orbit", "-16,8")


# Eight objects for the Atelier slots. Only the final transparent miniatures ship with the radio. The source geometric models live in the temporary build.
def book(color, x):
    part("snow", x, 0, 0, 0.86, 1.02, 0.22)
    for z in [-0.14, 0.14]:
        part(color, x, 0, z, 0.96, 1.12, 0.064)
    part("gold", x - 0.46, 0, 0, 0.09, 1.12, 0.34)
    for y in [-0.43, 0.43]:
        part("gold", x, y, 0.178, 0.92, 0.042, 0.036)
    part("gold", x, 0, 0.183, 0.35, 0.35, 0.046, rz=math.pi / 4)
    part("ice", x, 0, 0.224, 0.22, 0.22, 0.056, rz=math.pi / 4)


book("teal", 0)
export("pane-editor", inventory=True)
book("red", -0.54)
book("blue", 0.54)
export("pane-diff", inventory=True)

# The guild courier carries sealed letters.
part("snow", 0, 0, 0, 1.6, 0.96, 0.19)
for sign in [-1, 1]:
    part("gold", sign * 0.4, 0.21, 0.105, 0.93, 0.064, 0.033, rz=sign * 0.53)
    part("gold", sign * 0.4, -0.21, 0.105, 0.93, 0.064, 0.033, rz=-sign * 0.53)
oval("red", 0, 0, 0.17, 0.42, 0.42, 0.16)
part("gold", 0, 0, 0.26, 0.18, 0.18, 0.05, rz=0.785)
export("pane-chat", inventory=True)

# A glass computer terminal on brass feet.
part("gold", 0, 0, 0, 1.52, 1.04, 0.23)
part("ink", 0, 0, 0.12, 1.41, 0.93, 0.08)
for sign in [-1, 1]:
    part("jade", -0.31, sign * 0.12, 0.18, 0.36, 0.085, 0.05, rz=-sign * 0.72)
    part("steel", sign * 0.42, -0.57, 0, 0.26, 0.17, 0.15)
part("ice", 0.20, -0.19, 0.18, 0.52, 0.09, 0.05)
export("pane-terminal", inventory=True)

# A forked branch token, the world globe and a sealed script.
for x, y, c in [(-0.38, -0.5, "gold"), (-0.38, 0.5, "jade"), (0.38, 0.5, "rose")]:
    oval("gold", x, y, 0, 0.5, 0.5, 0.42)
    oval(c, x, y, 0.1, 0.34, 0.34, 0.31)
part("gold", -0.38, 0, 0, 0.081, 1, 0.16)
part("gold", 0, 0, 0, 0.095, 1.2, 0.14, rz=-0.65)
export("pane-git", inventory=True)

oval("blue", 0, 0, 0, 1.17, 1.17, 1.17)
for i in range(32):
    a = i * math.tau / 32
    part(
        "gold",
        0.64 * math.cos(a),
        0.64 * math.sin(a),
        0,
        0.14,
        0.06,
        0.08,
        rz=a + math.pi / 2,
    )
    part("ice", 0.59 * math.cos(a), 0, 0.59 * math.sin(a), 0.06, 0.04, 0.13, ry=-a)
    part("ice", 0, 0.59 * math.cos(a), 0.59 * math.sin(a), 0.04, 0.06, 0.13, rx=a)
part("gold", 0, -0.71, 0, 0.13, 0.18, 0.12)
part("steel", 0, -0.82, 0, 0.72, 0.08, 0.26)
export("pane-browser", inventory=True)

part("stone", 0, 0, 0, 0.93, 1.05, 0.23)
for sign in [-1, 1]:
    oval("gold", 0, sign * 0.5, 0, 1.32, 0.22, 0.26)
    part("red", sign * 0.24, 0, 0.14, 0.095, 0.95, 0.07)
for i in range(3):
    part("teal", 0, i * 0.16 - 0.16, 0.14, 0.26, 0.06, 0.04)
export("pane-scripts", inventory=True)

oval("snow", 0, 0, 0, 1.52, 1.18, 0.25)
for i, c in enumerate(["red", "gold", "jade", "blue", "purple"]):
    a = i * math.pi / 4
    oval(c, 0.52 * math.cos(a), 0.42 * math.sin(a), 0.16, 0.26, 0.23, 0.14)
part("teal", 0.15, -0.18, 0.24, 1.42, 0.088, 0.1, rz=0.7)
oval("plum", 0.71, 0.31, 0.24, 0.37, 0.17, 0.17, rz=0.7)
export("pane-design", inventory=True)

# The field kit uses a brass lockbox for secrets, a reagent flask for environment variables and an astrolabe for the signal house.
part("teal", 0, -0.15, 0, 1.42, 0.76, 0.83)
part("steel", 0, 0.35, 0, 1.42, 0.24, 0.83)
for x in [-0.52, 0.52]:
    part("gold", x, -0.02, 0, 0.11, 1.03, 0.88)
    oval("gold", x, -0.52, 0, 0.23, 0.18, 0.68)
for y in [-0.43, 0.20, 0.46]:
    part("gold", 0, y, 0, 1.49, 0.076, 0.9)
part("gold", 0, 0.1, 0.48, 0.35, 0.35, 0.09, rz=math.pi / 4)
oval("ink", 0, 0.15, 0.54, 0.11, 0.11, 0.05)
part("ink", 0, 0.065, 0.54, 0.05, 0.12, 0.04)
export("lockbox", inventory=True)

oval("ice", 0, -0.05, 0, 1.09, 1.1, 1.09)
oval("teal", 0, -0.17, 0, 1.13, 0.91, 1.13)
oval("jade", 0, -0.05, 0, 1.15, 0.15, 1.15)
oval("glass", 0, 0.43, 0, 0.5, 0.55, 0.5)
oval("gold", 0, 0.6, 0, 0.62, 0.18, 0.62)
part("bark", 0, 0.74, 0, 0.33, 0.25, 0.32)
oval("gold", 0, -0.56, 0, 0.8, 0.16, 0.8)
for x, y, z, r in [
    (-0.21, 0.24, 0.42, 0.16),
    (-0.32, 0.10, 0.42, 0.07),
    (0.17, -0.19, 0.53, 0.17),
]:
    oval("snow", x, y, z, r, r, 0.05)
export("flask", inventory=True)

oval("gold", 0, 0, 0, 1.52, 1.52, 0.33)
oval("ink", 0, 0, 0.08, 1.4, 1.4, 0.32)
for i in range(24):
    angle = i * math.tau / 24
    part(
        "gold" if i % 6 == 0 else "ice",
        0.62 * math.cos(angle),
        0.62 * math.sin(angle),
        0.18,
        0.16 if i % 6 == 0 else 0.065,
        0.035,
        0.06,
        rz=angle,
    )
for i in range(4):
    angle = i * math.pi / 2 + 0.39
    part(
        ["red", "gold", "snow", "gold"][i],
        0.29 * math.cos(angle),
        0.29 * math.sin(angle),
        0.26,
        0.55,
        0.12,
        0.066,
        rz=angle,
    )
oval("gold", 0, 0, 0.32, 0.36, 0.36, 0.17)
oval("jade", 0, 0, 0.4, 0.21, 0.21, 0.12)
export("astrolabe", inventory=True)
