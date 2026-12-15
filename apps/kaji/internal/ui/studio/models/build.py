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


def export(name, *, inventory=False):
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


# Campus destinations. The rear of each set is at local Z=0, facing the plaza.
# Keep the central aisle clear for the player and three visiting employees.
def pillar(x, z, c="snow", height=4.6):
    part(c, x, height / 2, z, 0.36, height, 0.36, "cylinder")
    for y in [0.19, height - 0.19]:
        part("gold", x, y, z, 0.51, 0.16, 0.51, "cylinder")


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


# The transit hub's star gate and compass.
for sign in (-1, 1):
    banner(sign * 3.29, 0.41, "teal")
    for j in range(3):
        part(
            "snow",
            sign * (2.3 + j * 0.23),
            1.3 - j * 0.29,
            0,
            0.22,
            2.6 - j * 0.58,
            0.83,
        )
for k, c in enumerate(["steel", "gold", "snow"]):
    arc(0, 2.44, 0, 2.37 - k * 0.18, c, 0.17)
for i in range(8):
    a = i * math.pi / 4
    part(
        "gold",
        1.84 * math.sin(a),
        2.44 + 1.84 * math.cos(a),
        0.1,
        0.18,
        0.18,
        0.27,
        rz=0.785,
    )
for angle in [0, math.pi / 2]:
    part("gold", 0, 2.65, 0.04, 0.26, 2.3, 0.26, rz=angle)
part("gold", 0, 2.65, 0.21, 0.94, 0.94, 0.14, rz=0.785)
part("jade", 0, 2.65, 0.3, 0.63, 0.63, 0.13, rz=0.785)
export("plaza")

# Observatory for planning and checking work across the fleet.
for sign in [-1, 1]:
    banner(sign * 3.6, 1.5, "blue")
part("steel", 0, 1.91, -0.23, 6.5, 3.8, 0.32)
part("ink", 0, 1.91, 0, 6.15, 3.47, 0.23)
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
part("jade", 0, 2, 0.26, 0.14, 2.74, 0.12, rz=0.62)
export("observatory")

# The archive stacks hold repository folios and a rolling ladder.
for shelf in range(-1, 2):
    x = shelf * 2.3
    part("bark", x, 2, -0.45, 2.29, 4, 0.25)
    for i in range(6):
        y = 0.3 + i * 0.69
        part("ink", x, y, 0, 2.29, 0.093, 0.8)
        part("gold", x, y, 0.41, 2.18, 0.04, 0.04)
        if i == 5:
            break
        for j in range(8):
            h = rng.uniform(0.36, 0.58)
            part(
                rng.choice(["rose", "teal", "gold", "blue", "snow", "jade", "purple"]),
                x - 0.86 + j * 0.246,
                y + 0.05 + h / 2,
                0.09,
                0.218,
                h,
                0.49,
            )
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
    part("wine", sign * 2.7, 1.18, 1.36, 1.45, 2.36, 0.83)
    for i in range(3):
        part("gold", sign * 2.7, 0.35 + i * 0.76, 1.82, 1.23, 0.1, 0.04)
    for j in range(5):
        x = sign * (0.36 + j * 0.55)
        y = 3.3 - 0.36 * math.sin(j * 1.9)
        part("gold", x, 4, 0, 0.022, 2, 0.025)
        oval("gold" if j % 2 else "rose", x, y, 0.1, 0.42, 0.64, 0.42)
        part("wine", x, y - 0.31, 0.1, 0.22, 0.1, 0.22, "cylinder")
        part("gold", x, y - 0.49, 0.1, 0.055, 0.32, 0.05)
part("plum", 0, 3.84, 0, 6.65, 0.2, 0.58)
export("guild")

# Clockwork mill with selectable schedules and workflows.
for x, y, r in [(-2, 2.68, 1.07), (1.9, 1.6, 1.38), (-0.19, 1.42, 0.88)]:
    part("steel", x, y, 0, 2 * r, 0.18, 2 * r, "cylinder", rx=math.pi / 2)
    arc(x, y, 0.16, r * 0.85, "gold")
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
        for k in range(6):
            part("jade", x, h - 0.22 - k * 0.24, 0.29, 0.32, 0.084, 0.036)
arc(0, 2.48, 0, 1.42, "teal", 0.14)
arc(0, 2.48, 0.08, 1.17, "gold", 0.052)
oval("glass", 0, 2.48, 0, 1.83, 1.83, 1.83)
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
    part("blue" if i else "teal", x, 2.59, 0.176, 2.55, 1.75, 0.035)
    for k in range(7):
        part(
            "snow" if k % 2 else "gold",
            x - 0.5 + k % 3 * 0.32,
            3.24 - k * 0.216,
            0.22,
            1.05 + 0.25 * math.sin(k),
            0.064,
            0.038,
        )
part("bark", 0, 1.23, 0.15, 6.6, 0.21, 1.4)
for sign in [-1, 1]:
    part("steel", sign * 2.6, 0.6, 0.1, 0.53, 1.2, 0.97)
    banner(sign * 3.69, 1.54, "plum")
export("atelier")

# A compass star suspended between two brass crowns, collected by walking.
for i in range(8):
    a = i * math.tau / 8
    for y in [-0.38, 0.38]:
        part(
            "gold", 0.23 * math.cos(a), y, 0.23 * math.sin(a), 0.068, 0.043, 0.18, ry=-a
        )
    oval(
        "snow",
        0.36 * math.cos(a),
        0.14 * math.sin(a * 2),
        0.36 * math.sin(a),
        0.043,
        0.043,
        0.043,
    )
for a in [0, math.pi / 2]:
    part("gold", 0, 0, 0, 0.422, 0.422, 0.095, ry=a, rz=math.pi / 4)
    part("jade", 0, 0, 0, 0.305, 0.305, 0.13, ry=a, rz=math.pi / 4)
    part("snow", 0, 0, 0, 0.144, 0.144, 0.172, ry=a, rz=math.pi / 4)
export("star")

# The last star hatches into a winged sky spirit.
oval("snow", 0, 0, 0, 0.5, 0.45, 0.44)
for sign in [-1, 1]:
    oval("jade", 0.26 * sign, 0.035, 0, 0.17, 0.38, 0.1, rz=-0.88 * sign)
    oval("ink", 0.083 * sign, 0, 0.2, 0.048, 0.086, 0.034)
    oval("blush", 0.128 * sign, -0.047, 0.182, 0.052, 0.024, 0.029)
    part("gold", 0.09 * sign, 0.23, 0, 0.072, 0.154, 0.086, rz=-0.4 * sign)
part("gold", 0, 0.22, 0, 0.26, 0.075, 0.2)
part("teal", 0, 0.28, 0, 0.096, 0.096, 0.096, rz=0.785)
export("spirit")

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


for person in ["ceo", "mira", "ken", "luna", "pilot", "maker", "scout"]:
    render(
        person,
        out / (person + ".glb"),
        "-cam-pos",
        "0.28,1.55,1.94",
        "-look-at",
        "0,1.49,0",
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
