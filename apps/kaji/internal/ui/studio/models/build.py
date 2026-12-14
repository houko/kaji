"""Rebuild the original Skyport meshes with Python 3 and Kiln. No downloads."""

import json
import math
import random
import subprocess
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


def joint(name, x, y, z):
    node = {"id": name, "x": x, "y": y, "posZ": z, "children": []}
    objects.append(node)
    return node


def export(name):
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
    (out / dest.name).write_bytes(dest.read_bytes())
    objects.clear()


# Joint origins are at the hips and shoulders. Local forward is +Z.
def actor(name, hair, fabric, trim):
    for side, sign in [("L", -1), ("R", 1)]:
        leg = joint("leg" + side, 0.111 * sign, 0.72, 0)
        oval("boot", 0, -0.27, 0, 0.185, 0.67, 0.2, parent=leg)
        part("ink", 0, -0.52, 0, 0.176, 0.195, 0.2, parent=leg)
        oval("ink", 0, -0.63, 0.036, 0.202, 0.18, 0.3, parent=leg)
        part(trim, 0, -0.455, 0, 0.182, 0.029, 0.206, parent=leg)
        arm = joint("arm" + side, 0.242 * sign, 1.15, 0)
        oval(
            fabric,
            sign * 0.045,
            -0.19,
            0,
            0.185,
            0.52,
            0.213,
            rz=0.18 * sign,
            parent=arm,
        )
        oval("skin", sign * 0.087, -0.45, 0.02, 0.126, 0.18, 0.14, parent=arm)
        part(
            trim, sign * 0.075, -0.36, 0, 0.16, 0.053, 0.177, rz=0.18 * sign, parent=arm
        )
    oval(fabric, 0, 0.948, 0, 0.556, 0.74, 0.365)
    part(fabric, 0, 0.742, 0, 0.49, 0.224, 0.342)
    part("ink", 0, 0.827, 0, 0.52, 0.064, 0.375)
    part("gold", 0, 0.827, 0.199, 0.114, 0.074, 0.029)
    part(trim, 0, 1, 0.18, 0.035, 0.38, 0.022)
    for sign in [-1, 1]:
        part("snow", 0.068 * sign, 1.135, 0.16, 0.094, 0.235, 0.046, rz=-0.44 * sign)
        part(
            fabric,
            0.138 * sign,
            0.716,
            -0.18,
            0.296,
            0.55,
            0.068,
            rx=0.3,
            rz=0.18 * sign,
        )
        part(
            "gold",
            0.156 * sign,
            0.506,
            -0.247,
            0.262,
            0.024,
            0.07,
            rx=0.3,
            rz=0.18 * sign,
        )
    oval(trim, 0, 1.246, 0, 0.526, 0.163, 0.43)
    part(trim, -0.135, 1.055, -0.233, 0.151, 0.49, 0.055, rx=0.31, rz=-0.45)
    part(trim, 0.064, 1.014, -0.232, 0.137, 0.531, 0.047, rx=0.32, rz=0.13)
    part("gold", 0, 1.213, -0.239, 0.138, 0.138, 0.037, rz=0.785)
    part("jade", 0, 1.213, -0.265, 0.081, 0.081, 0.022, rz=0.785)
    head = joint("head", 0, 1.55, 0)

    def ball(c, x, y, z, w, h, d, **kw):
        oval(c, x, y, z, w, h, d, parent=head, **kw)

    ball("skin", 0, 0, 0.036, 0.67, 0.623, 0.617)
    ball(hair, 0, 0.085, -0.072, 0.765, 0.746, 0.681)
    for sign in [-1, 1]:
        ball("skin", 0.318 * sign, -0.043, 0.026, 0.102, 0.164, 0.11)
        ball("ink", 0.133 * sign, -0.012, 0.319, 0.092, 0.154, 0.04)
        ball(trim, 0.133 * sign, -0.037, 0.336, 0.065, 0.085, 0.022)
        ball("snow", 0.133 * sign - 0.013, 0.023, 0.343, 0.027, 0.038, 0.016)
        ball("blush", 0.198 * sign, -0.096, 0.273, 0.078, 0.026, 0.024)
        ball(hair, 0.306 * sign, 0.087, 0.153, 0.151, 0.48, 0.201, rz=0.16 * sign)
        part(
            "gold",
            0.338 * sign,
            -0.146,
            0.138,
            0.051,
            0.081,
            0.051,
            rz=0.785,
            parent=head,
        )
    ball("wine", 0, -0.126, 0.321, 0.073, 0.013, 0.013)
    for i in range(-2, 3):
        ball(
            hair,
            i * 0.108,
            0.236 + 0.03 * abs(i),
            0.247 - 0.016 * i * i,
            0.217,
            0.339,
            0.19,
            rz=-0.53 + i * 0.08,
        )
    for i in range(-2, 3):
        ball(
            hair,
            i * 0.134,
            0.048,
            -0.3 + 0.03 * i * i,
            0.225,
            0.57 - 0.037 * abs(i),
            0.235,
            rz=-0.25,
        )
    ball(hair, 0.062, 0.428, -0.037, 0.078, 0.274, 0.072, rz=-0.92)
    if name == "ceo":
        for i in [-1, 0, 1]:
            part(
                "gold",
                i * 0.09,
                0.312,
                -0.32,
                0.064,
                0.105 if i else 0.155,
                0.036,
                rz=-i * 0.32,
                parent=head,
            )
        part("gold", 0, 0.255, -0.318, 0.25, 0.048, 0.036, parent=head)
    else:
        ball(hair, -0.238, 0.29, -0.258, 0.317, 0.34, 0.316)
        ball(trim, -0.293, 0.24, -0.258, 0.306, 0.094, 0.317)
    export(name)


actor("ceo", "hair", "ink", "jade")
actor("mira", "wine", "snow", "red")
actor("ken", "ink", "blue", "gold")
actor("luna", "purple", "snow", "teal")
actor("scout", "bark", "jade", "gold")
actor("pilot", "teal", "ink", "rose")
actor("maker", "gold", "wine", "jade")

# A waterfront company campus, with a floating glass tramway across the bay.
colors = ["rose", "pink", "plum"]
rng = random.Random(38)
part("sea", 0, -1.3, -21, 110, 1, 90)
for i in range(24):
    x = rng.uniform(-42, 42)
    oval("far", x, -2, -42, rng.uniform(10, 23), rng.uniform(8, 24), 12)
    oval("hill", x, -2, -33, rng.uniform(7, 15), rng.uniform(5, 13), 9)
    oval("cloud", x, rng.uniform(6, 11), -33, rng.uniform(5, 13), rng.uniform(1, 3), 6)
for i in range(-6, 7):
    x = i * 3.6
    if abs(i) <= 1:
        continue
    h = rng.uniform(3, 11)
    part("blue", x, h / 2 - 1, -22, 3, h, 3)
    part("glass", x, h / 2 - 1, -20.45, 2.5, h, 0.14)
    for k in range(int(h)):
        part("snow", x, k - 0.4, -20.33, 2.98, 0.086, 0.24)
    part("stone", x, h - 1, -22, 3.2, 0.36, 3.2)
part("snow", 0, 1, -14, 53, 0.32, 0.58)
part("teal", 0, 1.02, -13.67, 53, 0.084, 0.08)
for i in range(-4, 5):
    part("shade", i * 6, 0.1, -14, 0.37, 2, 0.38)
part("stone", 0, -0.23, 0, 21, 0.39, 18)
for i in range(-4, 5):
    for j in range(-3, 5):
        part(
            "tile" if abs(i) < 3 else "stone", i * 2, -0.046, j * 2, 1.986, 0.09, 1.986
        )
for sign in [-1, 1]:
    part("teal", sign * 4.46, 0.002, 0, 0.084, 0.012, 14)
    part("snow", sign * 4.59, 0.003, 0, 0.14, 0.012, 14)
    for i in range(-2, 3):
        part("steel", sign * 6.87, 3, i * 3, 0.26, 6, 0.32)
        part("snow", sign * 6.66, 3, i * 3, 0.34, 6, 0.24)
        part("glass", sign * 7, 2.8, i * 3, 0.1, 5.6, 2.97)
    part("snow", sign * 6.7, 5.68, 0, 3, 0.32, 15)
    part("gold", sign * 5.18, 5.61, 0, 0.06, 0.123, 15)
for i in range(-6, 7):
    part("steel", i * 1.1, 0.49, -6.6, 0.045, 1, 0.045)
part("snow", 0, 1, -6.6, 14, 0.09, 0.1)
part("steel", 0, 0.29, -6.6, 14, 0.044, 0.05)
# Inlaid navigation rose at the arrival point.
for radius, color, y in [
    (2.14, "snow", 0.002),
    (2.09, "gold", 0.005),
    (2.055, "blue", 0.009),
    (1.91, "ice", 0.012),
    (1.87, "tile", 0.015),
]:
    part(color, 0, y, 2.1, radius * 2, 0.004, radius * 2, "cylinder")
for i in range(32):
    a = i * math.pi / 16
    part(
        "snow",
        1.985 * math.sin(a),
        0.017,
        2.1 + 1.985 * math.cos(a),
        0.033,
        0.004,
        0.115 if i % 4 else 0.25,
        ry=a,
    )
for i in range(8):
    a = i * math.pi / 4
    part(
        "snow",
        0.76 * math.sin(a),
        0.019,
        2.1 + 0.76 * math.cos(a),
        0.13,
        0.006,
        1.22 if i % 2 == 0 else 0.75,
        ry=a,
    )
export("bay")

for sign in [-1, 1]:
    x = 4.94 * sign
    part("snow", x, 0.24, -3.27, 2.41, 0.48, 3.8)
    part("teal", x, 0.35, -3.27, 2.44, 0.061, 3.824)
    part("moss", x, 0.51, -3.27, 2.32, 0.078, 3.72)
    part("bark", x, 1.87, -3.6, 0.27, 3, 0.31, "cylinder", rz=0.14 * sign)
    for i in [-1, 1]:
        part(
            "bark",
            x + i * 0.46,
            2.36,
            -3.6,
            0.21,
            1.83,
            0.237,
            "cylinder",
            rz=-i * 0.79,
        )
    for i in range(16):
        a = i * 2.4
        u = math.sqrt(i / 16)
        oval(
            rng.choice(colors),
            x + 1.95 * math.sin(a) * u,
            4.36 - 1.34 * u + rng.random() * 0.45,
            -3.6 + math.cos(a) * u * 1.58,
            2.27,
            1.59,
            2.02,
        )
    for i in range(17):
        oval(
            rng.choice(["leaf", "lime", "moss"]),
            x + rng.uniform(-0.93, 0.93),
            0.72,
            rng.uniform(-4.83, -1.66),
            0.52,
            0.95,
            0.57,
            rz=rng.uniform(-1, 1),
        )
    for j in range(3):
        z = -0.12 + j * 2.52
        part("steel", 5.74 * sign, 0.426, z, 1.72, 0.85, 1.81)
        part("snow", 5.74 * sign, 0.869, z, 1.93, 0.11, 1.98)
        part("ink", 5.89 * sign, 1.427, z, 0.127, 0.83, 1.4)
        part("ice", 5.815 * sign, 1.427, z, 0.035, 0.74, 1.31)
        part("steel", 5.89 * sign, 1, z, 0.137, 0.36, 0.2)
    for i in range(24):
        a = i * 2.4
        x0 = x + 1.69 * math.sin(a)
        y0 = 3.28 + 0.5 * math.sin(i * 2.28)
        oval(
            "pink" if i % 2 else "rose",
            x0,
            y0,
            -2.26 + 0.77 * math.cos(a),
            0.87,
            0.64,
            0.78,
        )
    for i in range(17):
        oval(
            "snow" if i % 2 else "gold",
            x + rng.uniform(-1, 1),
            1 + rng.random() * 0.19,
            rng.uniform(-4.83, -1.66),
            0.16,
            0.168,
            0.158,
        )
export("garden")
oval("rose", 0, 0, 0, 0.086, 0.023, 0.056)
export("petal")

# Mission stations on the far edge of the terrace.
for sign in [-1, 1]:
    part("gold", sign * 1.67, 1.13, 0, 0.09, 2.26, 0.095)
    part("steel", sign * 1.67, 0.067, 0, 0.45, 0.134, 0.76)
part("ink", 0, 1.96, 0, 3.66, 2, 0.14)
part("snow", 0, 1.96, 0.077, 3.5, 1.84, 0.04)
for i in range(6):
    part(
        ["gold", "rose", "jade"][i % 3],
        i % 3 * 0.95 - 0.94,
        1.6 + i // 3 * 0.71,
        0.13,
        0.66,
        0.51,
        0.02,
        rz=0.075 * (-1) ** i,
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
oval("snow", 0, 2.23, 0, 1.61, 3.87, 1.61)
oval("red", 0, 3.59, 0, 1.21, 1.33, 1.21)
for sign in [-1, 1]:
    oval("red", sign * 0.766, 1.25, 0, 0.64, 1.81, 0.59, rz=sign * 0.41)
oval("ink", 0, 2.58, 0.732, 0.83, 0.83, 0.23)
oval("ice", 0, 2.58, 0.812, 0.67, 0.67, 0.17)
export("launch")
part("shade", 0, 0.006, 0, 0.99, 0.008, 0.634, "cylinder")
export("shadow")
