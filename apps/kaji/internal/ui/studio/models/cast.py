"""Blender 5.2 mesh authoring for Kiln's Skyport scene. Run through build.py."""

import itertools
import math
import random
import sys
from pathlib import Path

import bpy
from mathutils import Vector

out = Path(__file__).resolve().parent
art = out.parent.parent / "motion" / "art"
gold, gleam, ink, linen, leather, skin = (
    "efbc6a",
    "ffedb0",
    "14172e",
    "fff2dd",
    "352636",
    "ffc6a4",
)

# Hair shadow, light, tunic, mantle, jewel, eye centre and chin in the original square artwork, including its four-pixel gutter.
cast = {
    "ceo": ("978a92", "eee6df", "23294c", "17707b", "57ffe4", 324, 310, 520),
    "mira": ("692034", "a6394b", "fff1de", "9d293d", "ff5550", 319, 316, 513),
    "ken": ("27233e", "453d68", "203879", "c68a3b", "45bcff", 321, 310, 527),
    "luna": ("624171", "b397cb", "e9dff3", "49306b", "24e4ef", 324, 321, 517),
    "pilot": ("1b3044", "34606c", "222846", "a72e52", "72daff", 366, 360, 575),
    "scout": ("4d2927", "844738", "12473e", "498060", "eaff81", 405, 366, 580),
    "maker": ("996950", "e2bf8f", "6a273e", "401931", "4aefc0", 376, 321, 570),
}


def material(key):
    if m := bpy.data.materials.get(key):
        return m
    m = bpy.data.materials.new(key)
    m.use_nodes = True
    shader = m.node_tree.nodes.get("Principled BSDF")
    m.use_backface_culling = True
    shader.inputs["Roughness"].default_value = 0.82
    if "." in key:
        texture = m.node_tree.nodes.new("ShaderNodeTexImage")
        texture.image = bpy.data.images.load(
            str((out if key in ("blossom.png", "silk.jpg") else art) / key)
        )
        if key == "blossom.png":
            m.node_tree.links.new(texture.outputs["Alpha"], shader.inputs["Alpha"])
            m.use_backface_culling = False
        m.node_tree.links.new(texture.outputs["Color"], shader.inputs["Base Color"])
    else:
        rgb = [pow(int(key[i : i + 2], 16) / 255, 2.2) for i in (0, 2, 4)]
        shader.inputs["Base Color"].default_value = (*rgb, 1)
    return m


# Coordinates in this file match the game (+Y up, +Z forward). Group surfaces by joint to keep the runtime draw list small.
def silk_uv(tile, u, v):
    return ((tile % 3 + 0.022 + 0.956 * u) / 3, (1 - tile // 3 + 0.022 + 0.956 * v) / 2)


class Piece:
    def __init__(self, name, pivot=(0, 0, 0), parent=None):
        self.pivot = Vector(pivot)
        self.mesh = bpy.data.meshes.new(name)
        self.obj = bpy.data.objects.new(name, self.mesh)
        bpy.context.collection.objects.link(self.obj)
        if parent:
            self.obj.parent = parent.obj
        x, y, z = self.pivot - (parent.pivot if parent else Vector())
        self.obj.location = (x, -z, y)
        self.points, self.faces, self.slots, self.uv = [], [], [], []
        self.flat = set()
        pieces.append(self)

    def grid(self, color, rows, wrap=False, flip=False, uv=None):
        at, width = len(self.points), len(rows[0])
        slot = self.mesh.materials.find(color)
        if slot < 0:
            slot = len(self.mesh.materials)
            self.mesh.materials.append(material(color))
        for i, row in enumerate(rows):
            for j, p in enumerate(row):
                x, y, z = Vector(p) - self.pivot
                self.points.append((x, -z, y))
                self.uv.append(uv[i][j] if uv else (0, 0))
                if i == 0 or (not wrap and j == width - 1):
                    continue
                a, b = at + (i - 1) * width + j, at + (i - 1) * width + (j + 1) % width
                face = (a, b, b + width, a + width)
                self.faces.append(face[::-1] if flip else face)
                self.slots.append(slot)

    def finish(self):
        self.mesh.from_pydata(self.points, [], self.faces)
        self.mesh.polygons.foreach_set("material_index", self.slots)
        layer = self.mesh.uv_layers.new()
        for loop in self.mesh.loops:
            layer.data[loop.index].uv = self.uv[loop.vertex_index]
        # Smooth every surface but keep creases above 80 degrees, so the five- to eight-sided hair tubes round off while collars and hems stay crisp. Gems keep their flat facets.
        self.mesh.shade_smooth()
        self.mesh.set_sharp_from_angle(angle=math.radians(80))
        self.mesh.polygons.foreach_set(
            "use_smooth", [i not in self.flat for i in range(len(self.faces))]
        )
        self.mesh.update()
        if hasattr(self, "shapes"):
            self.obj.shape_key_add(name="Basis")
            for label, points in self.shapes.items():
                assert len(points) == len(self.points)
                key = self.obj.shape_key_add(name=label, from_mix=False)
                key.value = 0
                for vert, pos in zip(key.data, points):
                    x, y, z = Vector(pos) - self.pivot
                    vert.co = (x, -z, y)

    def rings(self, color, levels, n=16, phase=0):
        rows = []
        for x, y, z, w, d in levels:
            rows.append(
                [
                    (
                        x + w * math.sin(i * math.tau / n + phase),
                        y,
                        z + d * math.cos(i * math.tau / n + phase),
                    )
                    for i in range(n)
                ]
            )
        reverse = levels[0][1] > levels[-1][1]
        self.grid(color, rows, True, reverse)

    def gem(self, color, x, y, z, w, h, d, n=6):
        start = len(self.faces)
        self.rings(
            color,
            [
                (x, y - h, z, 0.0001, 0.0001),
                (x, y, z, w, d),
                (x, y + h, z, 0.0001, 0.0001),
            ],
            n,
        )
        self.flat.update(range(start, len(self.faces)))

    def braid(self, color, points, n=5):
        # Parallel-transport the cross section along each tapered lock, piping or branch.
        if self.obj.name == "head" or color == "513147":
            # Round the hair locks and branch joints while keeping their roots and tips fixed.
            smooth = [(*p[:4], p[-1]) for p in points]
            for _ in range(2 if self.obj.name == "head" else 1):
                smooth = (
                    [smooth[0]]
                    + [
                        tuple(a + (b - a) * t for a, b in zip(left, right))
                        for left, right in itertools.pairwise(smooth)
                        for t in (0.25, 0.75)
                    ]
                    + [smooth[-1]]
                )
            points = smooth
        pts = [Vector(p[:3]) for p in points]
        side = Vector((1, 0, 0))
        rows = []
        for i, (p, sample) in enumerate(zip(pts, points)):
            axis = (pts[min(i + 1, len(pts) - 1)] - pts[max(i - 1, 0)]).normalized()
            if abs(side.dot(axis)) > 0.995:
                side = axis.orthogonal()
            normal = side.cross(axis).normalized()
            side = axis.cross(normal).normalized()
            width, depth = sample[3], sample[-1]
            rows.append(
                [
                    p
                    + side * width * math.sin(j * math.tau / n)
                    + normal * depth * math.cos(j * math.tau / n)
                    for j in range(n)
                ]
            )
        self.grid(color, rows, True)

    def seam(self, color, points, r=0.004):
        self.braid(color, [(*p, r) for p in points], 4)


def save(name):
    for p in pieces:
        p.finish()
    bpy.ops.export_scene.gltf(
        filepath=str(out / (name + ".glb")),
        export_format="GLB",
        export_animations=False,
        export_yup=True,
        export_cameras=False,
        export_lights=False,
    )
    bpy.ops.wm.read_factory_settings(use_empty=True)
    pieces.clear()


# Artwork landmarks in the 300-unit portrait frame: eye corners (outer, inner, lash crest, lower lid), lip endpoints and lip centre.
portraits = {
    "mira": (
        ((86, 146, 134, 149, 135, 164), (217, 146, 170, 149, 135, 164)),
        (136, 202, 171, 202, 199),
    ),
    "luna": (
        ((87, 144, 137, 151, 140, 164), (219, 143, 174, 151, 139, 163)),
        (141, 208, 173, 207, 210),
    ),
    "scout": (
        ((103, 142, 152, 150, 138, 163), (229, 142, 184, 149, 137, 162)),
        (151, 200, 190, 198, 203),
    ),
    "pilot": (
        ((87, 140, 136, 148, 134, 160), (217, 140, 168, 148, 134, 160)),
        (135, 198, 171, 198, 202),
    ),
    "maker": (
        ((94, 125, 138, 131, 122, 140), (214, 125, 170, 131, 122, 140)),
        (133, 194, 182, 190, 193),
    ),
    "ken": (
        ((94, 138, 137, 145, 136, 156), (212, 138, 165, 145, 136, 156)),
        (137, 212, 174, 212, 211),
    ),
}


def portrait(h, name, rows, uv):
    # Evaluate the cheek and jaw in portrait coordinates, including the original wrap at the temples.
    face = Piece("expressionFace", h.pivot, h)
    eyes, lips = portraits[name]
    left, ly, right, ry, mid = lips
    center = (left + right) / 2
    radius = (right - left) / 2
    bands = [300 * (1 - line[8][1]) for line in uv]

    def point(x, y, depth=0):
        i = next((j for j in range(1, len(bands)) if bands[j] <= y), len(bands) - 1)
        mix = (y - bands[i - 1]) / (bands[i] - bands[i - 1])

        def lerp(a, b):
            return a + (b - a) * mix

        width = lerp(rows[i - 1][-1][0], rows[i][-1][0])
        middle = lerp(rows[i - 1][8][2], rows[i][8][2])
        edge = lerp(rows[i - 1][0][2], rows[i][0][2])
        r = lerp(uv[i - 1][-1][0], uv[i][-1][0])
        c = uv[0][8][0]
        t = (x / 300 - c) / (r - c)
        return (
            width * t,
            lerp(rows[i - 1][8][1], rows[i][8][1]),
            middle + (edge - middle) * abs(t) ** 2.8 + depth,
        )

    def curve(t):
        return mid + (ry - ly) * t / 2 + ((ry + ly) / 2 - mid) * t * t

    # Track each target on the same vertex indices. The jaw rotates down and back, the cheeks lift the lip corners, and the eyelids glide over the eyes.
    def surface(x, y, lid=None, lip=0):
        depth = lid[0] if lid else 0
        pos = point(x, y, depth)
        t = (x - center) / radius
        fall = max(0, 1 - abs(t) ** 2)
        distance = y - curve(max(-1, min(1, t)))
        local = max(0, 1 - abs(distance) / 19)
        jaw = max(0, min(1, distance / 25))
        rim = lip * fall * local
        down = 0.009 * jaw + 0.015 * rim - 0.002 * fall * local
        smile = math.sin(min(abs(t), 2) * math.pi * 0.5) ** 2 * max(
            0, 1 - abs(distance) / 22
        )
        eye = eyes[0 if x < center else 1]
        brow = max(0, 1 - abs(y - (eye[4] - 8)) / 12) * max(
            0, 1 - abs(abs(x - center) - 22) / 29
        )
        eye_dist = y - (eye[4] + eye[5]) / 2
        pupil = max(0, 1 - abs(eye_dist) / 11) * max(
            0, min(1, (22 - abs(x - (eye[0] + eye[2]) / 2)) / 10)
        )
        if lid:
            brow = pupil = 0
        face.shapes["Blink"].append(point(x, lid[1], lid[2]) if lid else pos)
        face.shapes["Speak"].append((pos[0], pos[1] - down, pos[2] - down * 0.33))
        face.shapes["Smile"].append(
            (
                pos[0] + 0.004 * t * smile,
                pos[1] + 0.007 * smile + 0.004 * brow,
                pos[2] + 0.001 * smile,
            )
        )
        face.shapes["Concern"].append(
            (pos[0], pos[1] + 0.010 * brow - 0.006 * smile, pos[2])
        )
        face.shapes["Glance"].append(
            (pos[0] + 0.003 * pupil, pos[1] + 0.0016 * pupil, pos[2])
        )
        return pos

    face.shapes = {key: [] for key in ("Blink", "Speak", "Smile", "Concern", "Glance")}

    # Use a common lip edge on the upper and lower halves, with an inset oral cavity between them.
    def patch(levels, lip):
        coords, verts = [], []
        for level in levels:
            line, tex = [], []
            for u in range(41):
                t = (u - 20) / 20
                if abs(level - mid) <= 3:
                    level_y = level - mid + curve(max(-1, min(1, t * 2)))
                else:
                    level_y = level
                i = next(
                    (j for j in range(1, len(bands)) if bands[j] <= level_y),
                    len(bands) - 1,
                )
                k = (level_y - bands[i - 1]) / (bands[i] - bands[i - 1])
                half = 300 * (
                    (1 - k) * uv[i - 1][-1][0] + k * uv[i][-1][0] - uv[0][8][0]
                )
                x = 300 * uv[0][8][0] + t * half
                # Keep the common lip boundary aligned to the artwork, rather than the tapered jaw.
                if abs(level - mid) < 10:
                    if abs(t) <= 0.5:
                        x = center + t * 2 * radius
                    else:
                        x = (
                            center
                            + math.copysign(radius, t)
                            + (abs(t) * 2 - 1)
                            * (
                                300 * uv[0][8][0]
                                + math.copysign(half, t)
                                - center
                                - math.copysign(radius, t)
                            )
                        )
                line.append(surface(x, level_y, lip=lip))
                # Mira's portrait is painted with an open smile. Collapse that opening in the resting UVs, so the moving jaw reveals only one mouth.
                sample_y = level_y
                if name == "mira" and lip:
                    open_height = (
                        22 * max(0, 1 - ((x - center) / (radius + 1)) ** 2) ** 0.7
                    )
                    sample_y += open_height * max(0, 1 - (level - mid) / 40)
                tex.append((x / 300, 1 - sample_y / 300))
            verts.append(line)
            coords.append(tex)
        face.grid(name + ".png", verts, uv=coords)

    below = [b for b in bands if b > mid + 8]
    above = [b for b in bands if b < mid - 8]
    for _, _, _, _, crest, base in eyes:
        above.extend([crest - 17, crest - 8, crest, (crest + base) / 2, base])
    patch(below + [mid + 8, mid + 3, mid], 1)
    patch([mid, mid - 3, mid - 8] + sorted(set(above), reverse=True), 0)
    for a, b, color in (
        (1, 0.55, "a64b51"),
        (0.55, 0.08, "612738"),
        (0.08, 0, "fff4d9"),
    ):
        cavity = []
        for f in (a, b):
            line = []
            for j in range(-10, 11):
                t = j / 10
                x = center + t * radius
                y = curve(t)
                pos = surface(x, y, lip=f)
                line.append((pos[0], pos[1] - 0.0001 * f, pos[2] - 0.0004))
            cavity.append(line)
        face.grid(color, cavity)

    if name == "mira":
        # Preserve a tapered lip line along the moving edge of the original open smile.
        contour = []
        for offset in (0.65, -0.65):
            line = []
            for j in range(-10, 11):
                t = j / 10
                x = center + t * radius
                y = curve(t) + offset * (1 - t * t)
                pos = surface(x, y)
                line.append((pos[0], pos[1], pos[2] + 0.0006))
            contour.append(line)
        face.grid("612738", contour)

    for outer, oy, inner, iy, crest, base in eyes:
        # Folded upper lids rest just beneath the painted lash line. Their curved leading edge carries the lash down.
        for rim in (False, True):
            verts, coords = [], []
            for f in (1, 0) if rim else (1, 0.72, 0.36, 0):
                line, tex = [], []
                for j in range(21):
                    t = j / 20
                    x = min(inner, outer) + t * abs(inner - outer)
                    q = t if outer < inner else 1 - t
                    arc = math.sin(math.pi * t) ** 0.66
                    top = oy + (iy - oy) * q + (crest - (oy + iy) / 2) * arc - 1.1
                    stop = base - 4 + 6 * arc
                    closed = (
                        stop + (f - 0.5) * 2.25 * arc if rim else top + (stop - top) * f
                    )
                    depth = 0.0027 if rim else 0.0018 + 0.0012 * math.sin(math.pi * f)
                    line.append(surface(x, top + f * 0.09, (-0.0015, closed, depth)))
                    tex.append((x / 300, 1 - (base + 5) / 300))
                verts.append(line)
                coords.append(tex)
            if rim:
                face.grid("412331", verts)
            else:
                face.grid(name + ".png", verts, uv=coords)


def head(name):
    shadow, light, _, _, jewel, u, v, chin = cast[name]
    h = Piece("head", (0, 1.62, 0))
    extent = 619 if name in ("ceo", "mira", "ken", "luna") else 716
    face_width = {
        "ceo": 132,
        "mira": 138,
        "ken": 131,
        "luna": 144,
        "pilot": 155,
        "scout": 152,
        "maker": 156,
    }[name]
    # A sculpted jaw, cheeks and brow; UVs follow the same eye line as the journal portrait.
    rows, uv = [], []
    for height, w, d, dy, ratio in [
        (1.575, 0.011, 0.084, 1, 0.07),
        (1.594, 0.044, 0.101, 0.84, 0.35),
        (1.632, 0.081, 0.113, 0.51, 0.75),
        (1.67, 0.097, 0.121, 0.2, 0.96),
        (1.693, 0.101, 0.12, 0, 1),
        (1.733, 0.104, 0.123, -0.32, 1.04),
        (1.768, 0.10, 0.117, -0.62, 1.05),
        (1.8, 0.084, 0.084, -0.89, 0.85),
        (1.825, 0.034, 0.047, -1.05, 0.4),
    ]:
        row, tex = [], []
        for i in range(17):
            t = (i - 8) / 8
            row.append(
                (w * t, height, d - (0.016 if height < 1.61 else 0.052) * abs(t) ** 2.8)
            )
            tex.append(
                (
                    (u - 4 + t * ratio * face_width) / extent,
                    1 - (v - 4 + dy * (chin - v)) / extent,
                )
            )
        rows.append(row)
        uv.append(tex)
    if name in portraits:
        portrait(h, name, rows, uv)
    else:
        h.grid(name + ".png", rows, uv=uv)
    h.rings(
        shadow,
        [
            (0, 1.605, -0.028, 0.056, 0.042),
            (0, 1.66, -0.015, 0.113, 0.101),
            (0, 1.726, -0.009, 0.124, 0.122),
            (0, 1.79, 0, 0.12, 0.113),
            (0, 1.846, 0, 0.076, 0.078),
            (0, 1.856, 0, 0.002, 0.002),
        ],
        24,
    )
    long = name in ("mira", "luna", "pilot", "scout")
    rng = random.Random(name)
    for s in (-1, 1):
        h.gem(skin, 0.101 * s, 1.665, 0.039, 0.018, 0.034, 0.019)
        h.gem(gold, 0.112 * s, 1.615, 0.06, 0.009, 0.034, 0.009)
        h.gem(jewel, 0.112 * s, 1.596, 0.06, 0.006, 0.013, 0.008)
        # Swept fringe. Short, asymmetric tips stop above the eye line.
        for j in range(5):
            t = (j + 0.3) / 5
            x = s * (0.013 + 0.108 * t)
            end = 1.751 - 0.078 * t**4 + rng.uniform(-0.008, 0.016)
            if name in ("mira", "luna", "pilot"):
                x += s * 0.026
                end += 0.009
            if j == 0 and s == -1:
                end = max(1.727, end - 0.023)
            h.braid(
                light if j % 3 else shadow,
                [
                    (0.027, 1.841, 0.006, 0.032, 0.026),
                    (0.027 + x * 0.22, 1.85, 0.037, 0.043, 0.021),
                    (x * 0.6, 1.824, 0.078, 0.034, 0.016),
                    (x, 1.783, 0.136 - 0.058 * t * t, 0.022, 0.013),
                    (x + s * 0.026, end, 0.141 - 0.064 * t * t, 0.0004),
                ],
                8,
            )
        for j in range(3):
            x = s * (0.116 + j * 0.008)
            h.braid(
                light if j % 2 == 0 else shadow,
                [
                    (x * 0.6, 1.807, 0.035, 0.04),
                    (x, 1.74, 0.059, 0.023, 0.037),
                    (x + s * 0.008, 1.636, 0.062, 0.011, 0.02),
                    (
                        x + s * 0.036,
                        1.49 + j * 0.06 if long else 1.61 + j * 0.013,
                        0.094,
                        0.0004,
                    ),
                ],
            )
        if name == "luna" and s == 1:
            moon = []
            for j in range(17):
                a = j * math.pi / 10
                moon.append(
                    (
                        0.127 + 0.038 * math.cos(a),
                        1.756 + 0.044 * math.sin(a),
                        0.103,
                        0.011 * math.sin(j * math.pi / 16) + 0.0002,
                    )
                )
            h.braid(gold, moon)
            h.gem(jewel, 0.134, 1.747, 0.109, 0.008, 0.019, 0.005)
        elif long and s == 1:
            h.gem(gold, 0.119, 1.748, 0.091, 0.011, 0.046, 0.009)
            h.gem(gleam, 0.119, 1.748, 0.091, 0.036, 0.01, 0.009)
            h.gem(jewel, 0.119, 1.748, 0.099, 0.008, 0.012, 0.006)
    locks = Piece("looseHair", (0, 1.77, -0.04), h) if name != "ceo" else h
    for i in range(25):
        a = math.pi / 2 + i * math.pi / 24
        x, z = math.sin(a), math.cos(a)
        reach = rng.uniform(0.03, 0.105)
        end = 1.587 + rng.uniform(-0.064, 0.088)
        if long and name != "scout":
            end = 1.03 + rng.uniform(-0.14, 0.3)
        length = 1.6 - end
        locks.braid(
            light if i % 4 else shadow,
            [
                (0.024, 1.853, -0.016, 0.022),
                (0.045 * x, 1.86, z * 0.057, 0.036, 0.014),
                (0.103 * x, 1.824, z * 0.107, 0.044, 0.024),
                (0.127 * x, 1.77, z * 0.141, 0.042, 0.027),
                (0.136 * x, 1.72, z * 0.145, 0.034, 0.02),
                (0.134 * x, 1.675, z * 0.14, 0.032, 0.015),
                (
                    0.153 * x
                    + length * 0.13
                    + (0.05 * math.sin(a * 3) if name == "luna" else 0),
                    1.63 - length * 0.6,
                    z * 0.125 - length * 0.33,
                    0.022,
                    0.014,
                ),
                (
                    (0.118 + reach * 0.51) * x + length * 0.29,
                    1.611 - length * 0.82,
                    z * 0.148 - length * 0.475,
                    0.013,
                    0.009,
                ),
                (
                    (0.111 + reach) * x + length * 0.38,
                    end,
                    z * 0.154 - length * 0.51,
                    0.0004,
                ),
            ],
            8,
        )
    if not long:
        for i in range(17):
            a = math.pi * (0.5 + i / 16)
            x, z = math.sin(a), math.cos(a)
            h.braid(
                light,
                [
                    (0.08 * x, 1.816, z * 0.096, 0.017),
                    (0.126 * x, 1.796, 0.146 * z, 0.035, 0.023),
                    (0.151 * x, 1.747, 0.16 * z, 0.024, 0.013),
                    (
                        0.166 * x - 0.042,
                        1.69 + 0.054 * math.sin(i * 2),
                        0.181 * z,
                        0.0004,
                    ),
                ],
            )
    if name == "ken":
        h.gem("c79342", 0, 1.84, -0.09, 0.052, 0.046, 0.063)
        for i in range(9):
            a = math.tau * i / 9
            h.braid(
                light if i % 3 else shadow,
                [
                    (0, 1.82, -0.091, 0.018),
                    (0.04 * math.sin(a), 1.93, -0.14, 0.033),
                    (0.12 * math.sin(a), 1.856, -0.23, 0.032),
                    (0.18 * math.sin(a), 1.714 + 0.064 * math.cos(a), -0.32, 0.0004),
                ],
            )
    if name == "scout":
        for i in range(8):
            a = math.tau * i / 8
            locks.braid(
                light if i % 2 else shadow,
                [
                    (0, 1.807, -0.098, 0.03),
                    (0.05 * math.sin(a), 1.823, -0.213, 0.05),
                    (0.07 * math.sin(a), 1.577, -0.309, 0.039),
                    (0.135, 1.18 + 0.1 * math.sin(a), -0.42, 0.001),
                ],
            )
    if name in ("maker", "pilot"):
        h.rings(
            ink,
            [
                (0, 1.807, 0, 0.147, 0.151),
                (0, 1.845, 0, 0.158, 0.158),
                (0.038, 1.879, -0.01, 0.167, 0.169),
                (0.036, 1.918, -0.01, 0.099, 0.12),
                (0.028, 1.926, 0, 0.001, 0.001),
            ],
            24,
        )
        h.rings(gold, [(0, 1.826, 0, 0.155, 0.158), (0, 1.832, 0, 0.157, 0.16)], 24)
        h.gem(gold, -0.087, 1.85, 0.141, 0.023, 0.042, 0.01)
        h.gem(jewel, -0.087, 1.85, 0.15, 0.012, 0.021, 0.006)
    elif name in ("ceo", "ken", "scout"):
        h.braid(
            light,
            [
                (0, 1.82, 0, 0.024),
                (-0.034, 1.888, 0.01, 0.011),
                (-0.084, 1.9, 0, 0.0002),
            ],
        )


    if name == "ceo":
        return
    # One articulated head supports four workplace silhouettes. The accessories follow the head through typing, greeting and walking.
    specs = Piece("readingFrames", h.pivot, h)
    audio = Piece("studioHeadphones", h.pivot, h)
    bun = Piece("pinnedHair", h.pivot, h)
    for side in (-1, 1):
        specs.seam(ink, [(side * 0.045 + 0.037 * math.cos(a * math.tau / 24), 1.695 + 0.029 * math.sin(a * math.tau / 24), 0.134) for a in range(25)], 0.003)
        specs.seam(gold, [(side * 0.081, 1.698, 0.134), (side * 0.117, 1.711, 0.015)], 0.003)
        audio.gem(ink, side * 0.154, 1.687, 0, 0.048, 0.082, 0.068, 14)
        audio.gem(jewel, side * 0.189, 1.687, 0, 0.017, 0.045, 0.045, 12)
        bun.gem(light, side * 0.112, 1.85, -0.127, 0.087, 0.084, 0.074, 14)
        bun.gem(gold, side * 0.162, 1.838, -0.066, 0.027, 0.03, 0.022)
    specs.seam(ink, [(-0.011, 1.704, 0.134), (0.011, 1.704, 0.134)], 0.003)
    audio.seam(ink, [(0.173 * math.cos(i * math.pi / 22), 1.697 + 0.246 * math.sin(i * math.pi / 22), -0.014) for i in range(23)], 0.014)
    audio.seam(ink, [(-0.165, 1.67, 0.028), (-0.124, 1.61, 0.138), (-0.039, 1.61, 0.151)], 0.006)
    for style, fabric in enumerate(("214c56", "623751", "244473")):
        jacket = Piece("officeJacket" + str(style))
        jacket.rings(fabric, [(0, 1.025, 0, 0.226, 0.172), (0, 1.2, 0, 0.201, 0.152), (0, 1.34, 0, 0.22, 0.185), (0, 1.425, 0, 0.235, 0.16), (0, 1.52, 0, 0.104, 0.113)])
        for side in (-1, 1):
            collar = [(side * 0.092, 1.492, 0.104), (side * 0.064, 1.425, 0.161)]
            if name == "ken":
                # Both lapels end underneath the pointed scarf.
                collar = [(side * 0.034, 1.386, 0.17), (side * 0.019, 1.345, 0.188)]
            jacket.seam(linen, [*collar, (0, 1.307, 0.189)], 0.009)
        jacket.gem(gold, 0, 1.293, 0.19, 0.016, 0.02, 0.006)
        jacket.gem(linen, -0.104, 1.358, 0.168, 0.051, 0.03, 0.006, 4)
        if name == "ken":
            jacket.rings("e4a34d", [(0, 1.467, 0, 0.158, 0.142), (0, 1.5, 0, 0.153, 0.142), (0, 1.531, 0, 0.113, 0.118)])
            folds = [
                [(-0.149, 1.508, 0.073), (-0.078, 1.487, 0.151), (-0.03, 1.482, 0.171), (0.067, 1.497, 0.159), (0.135, 1.511, 0.094)],
                [(-0.125, 1.454, 0.136), (-0.068, 1.439, 0.172), (-0.026, 1.427, 0.19), (0.05, 1.445, 0.18), (0.118, 1.467, 0.148)],
                [(-0.035, 1.365, 0.20), (-0.024, 1.355, 0.203), (-0.014, 1.343, 0.206), (0.001, 1.358, 0.202), (0.016, 1.37, 0.199)],
            ]
            jacket.grid("efb253", folds[:2], flip=True)
            jacket.grid("d58931", folds[1:], flip=True)
            jacket.seam("a45c27", folds[1], 0.002)
            jacket.gem(gleam, 0.059, 1.464, 0.175, 0.017, 0.023, 0.009, 4)
            jacket.gem(jewel, 0.059, 1.464, 0.181, 0.011, 0.016, 0.008, 4)


def coat(name):
    _, _, cloth, accent, jewel, *_ = cast[name]
    slender = name in ("mira", "luna", "pilot", "scout")
    silk, trim = {
        "mira": (0, 1),
        "ken": (2, 5),
        "luna": (0, 4),
        "ceo": (2, 3),
        "scout": (3, 5),
        "maker": (1, 2),
        "pilot": (2, 1),
    }[name]
    shoulder = 0.166 if slender else 0.208
    waist = 0.111 if slender else 0.136
    hem, span, depth = (0.762, 0.263, 0.181) if slender else (0.915, 0.202, 0.128)
    if name == "luna":
        # End the bodice at the belt so it cannot poke through the pleats.
        hem, span, depth = 1.052, 0.13, 0.097
    shawl = name in ("mira", "luna", "ken")
    t = Piece("coat")
    t.rings(skin, [(0, 1.427, 0, 0.067, 0.064), (0, 1.62, 0, 0.049, 0.057)])
    t.rings(
        ink,
        [
            (0, 0.82, 0, 0.154, 0.09),
            (0, 0.92, 0, 0.167, 0.105),
            (0, 1.085, 0, waist, 0.092),
        ],
    )
    t.rings(
        cloth,
        [
            (0, hem, 0, span, depth),
            (0, 1.072, 0, waist, 0.091)
            if name == "luna"
            else (0, 0.964, 0, 0.207 if slender else 0.189, 0.151 if slender else 0.12),
            (0, 1.106, 0, waist, 0.087),
            (0, 1.21, 0.003, waist + 0.024, 0.106),
            (0, 1.32, 0.016, shoulder - 0.018, 0.127),
            (0, 1.424, 0, shoulder, 0.114),
            (0, 1.471, 0, 0.134, 0.092),
            (0, 1.51, 0, 0.07, 0.067),
        ],
    )
    t.rings(
        accent,
        [
            (0, 1.427, 0, 0.133, 0.106),
            (0, 1.54, 0, 0.103, 0.089),
            (0, 1.548, 0, 0.061, 0.071),
        ],
    )
    # A folded shoulder mantle with a pointed front for the guides. Ken wears a high wrapped scarf.
    if shawl:
        wrap = Piece("dressShawl")
        rows = []
        for f in (0, 0.23, 0.54, 0.86, 1):
            row = []
            for j in range(49):
                a = j * math.tau / 48
                front = max(0, math.cos(a))
                drape = 0.205 if name == "luna" else 0.156
                if name == "ken":
                    drape = 0.125 + 0.055 * math.sin(a + 0.67)
                x = (0.09 + (shoulder + 0.045) * math.sin(f * 1.52)) * math.sin(a)
                y = 1.524 - f * (drape + 0.073 * front**6) + 0.007 * math.cos(6 * a) * f
                z = (0.098 + 0.085 * math.sin(f * 1.52)) * math.cos(a)
                row.append((x, y, z))
            rows.append(row)
        wrap.grid(accent, rows[:-1], flip=True)
        border = [
            [silk_uv(trim, abs((i % 12) / 6 - 1), v) for i in range(49)]
            for v in (0.19, 0)
        ]
        wrap.grid("silk.jpg", rows[-2:], flip=True, uv=border)
        wrap.seam(gold, rows[-1], 0.006)
        wrap.seam(gleam, rows[-2], 0.0025)
        if name == "ken":
            for i in range(3):
                wrap.braid(
                    "e2a146" if i != 1 else "bc6525",
                    [
                        (-0.177, 1.502, -0.05, 0.028),
                        (-0.13, 1.477 + i * 0.024, 0.107, 0.035),
                        (0.036, 1.451 + i * 0.032, 0.145, 0.033),
                        (0.153, 1.494 + i * 0.019, 0.067, 0.033),
                        (0.12, 1.51, -0.07, 0.021),
                    ],
                    8,
                )
        if name == "luna":
            # A fluted overskirt with a separate inset silk hem.
            pleats, atlas = [], []
            for f in (0, 0.35, 0.64, 0.9, 1):
                row, coords = [], []
                for i in range(65):
                    a = i * math.tau / 64
                    wave = math.cos(16 * a)
                    radius = 0.134 + 0.238 * math.sin(1.54 * f) + 0.018 * wave * f
                    y = 1.052 - f * (0.61 - 0.163 * math.cos(a) + 0.012 * wave)
                    row.append((radius * math.sin(a), y, radius * 0.79 * math.cos(a)))
                    coords.append(silk_uv(trim, abs((i % 32) / 16 - 1), 1 - f))
                pleats.append(row)
                atlas.append(coords)
            t.grid(accent, pleats[:3], flip=True)
            t.grid("silk.jpg", pleats[2:], flip=True, uv=atlas[2:])
            t.grid(
                ink, [[(x * 0.992, y, z * 0.992) for x, y, z in row] for row in pleats]
            )
            t.seam(gold, pleats[-1], 0.007)
    for y, w, d, c in [
        (1.532, 0.108, 0.097, gold),
        (1.072, waist + 0.018, 0.1, leather),
        (1.094, waist + 0.012, 0.097, gold),
        (1.046, waist + 0.026, 0.103, gold),
        (hem + 0.011, span + 0.003, depth + 0.001, gold),
    ]:
        dy = 0.024 if c == leather else 0.006
        t.rings(c, [(0, y - dy, 0, w, d), (0, y + dy, 0, w, d)])
    for s, tag in [(-1, "L"), (1, "R")]:
        t.seam(
            gold,
            [
                (0.02 * s, 1.475, 0.115),
                (0.055 * s, 1.32, 0.137),
                (0.019 * s, 1.106, 0.103),
                (0.8 * span * s, hem + 0.015, 0.62 * depth),
            ],
        )
        # Under a shawl the lapel starts inside the shawl's collar, so its top cannot poke through it.
        t.braid(
            accent,
            [
                (0.085 * s, 1.476, 0.068, 0.028, 0.018)
                if shawl
                else (0.118 * s, 1.481, 0.079, 0.05, 0.029),
                (0.073 * s, 1.34, 0.138, 0.038, 0.022),
                (0.0, 1.154, 0.105, 0.001),
            ],
        )
        arm = Piece("arm" + tag, (s * shoulder, 1.417, 0))
        x = s * shoulder
        arm.rings(
            cloth,
            [
                (x, 1.477, 0, 0.015, 0.042),
                (x, 1.406, 0, 0.085, 0.086),
                (x + 0.036 * s, 1.313, 0, 0.068, 0.071),
                (x + 0.054 * s, 1.147, 0, 0.065, 0.067),
                (x + 0.065 * s, 1.115, 0.009, 0.052, 0.062),
            ],
        )
        if not shawl:
            arm.rings(
                accent,
                [
                    (x, 1.498, 0, 0.014, 0.033),
                    (x, 1.459, 0, 0.082, 0.107),
                    (x, 1.372, 0, 0.108, 0.116),
                ],
            )
            arm.rings(gold, [(x, 1.361, 0, 0.108, 0.117), (x, 1.379, 0, 0.11, 0.117)])
            arm.gem(gold, x, 1.394, 0.116, 0.026, 0.06, 0.008)
            arm.gem(jewel, x, 1.393, 0.124, 0.015, 0.033, 0.006)
        arm.rings(
            gold,
            [
                (x + 0.047 * s, 1.261, 0, 0.069, 0.073),
                (x + 0.046 * s, 1.27, 0, 0.069, 0.074),
            ],
        )
        arm.gem(accent, x + 0.045 * s, 1.262, 0.074, 0.017, 0.038, 0.007)
        fore = Piece("cuff" + tag, (x + 0.054 * s, 1.156, 0), arm)
        x += s * 0.069
        fore.rings(
            ink,
            [
                (x, 1.148, 0.009, 0.043, 0.048),
                (x, 1.11, 0.019, 0.049, 0.05),
                (x + 0.011 * s, 0.928, 0.049, 0.043, 0.044),
                (x + 0.011 * s, 0.9, 0.052, 0.046, 0.05),
            ],
        )
        fore.rings(
            cloth,
            [
                (x - 0.015 * s, 1.2, 0, 0.048, 0.051),
                (x - 0.01 * s, 1.154, 0.004, 0.071, 0.074),
                (x, 1.02, 0.038, 0.083, 0.084),
            ],
        )
        fore.rings(
            gold, [(x, 1.012, 0.039, 0.084, 0.086), (x, 1.031, 0.036, 0.084, 0.086)]
        )
        fore.rings(
            leather,
            [
                (x + 0.011 * s, 0.938, 0.053, 0.037, 0.048),
                (x + 0.01 * s, 0.858, 0.069, 0.038, 0.055),
                (x, 0.778, 0.092, 0.023, 0.035),
                (x, 0.77, 0.1, 0.001, 0.001),
            ],
        )
        fore.braid(
            leather,
            [
                (x, 0.898, 0.093, 0.022),
                (x - 0.011 * s, 0.852, 0.137, 0.017),
                (x - 0.015 * s, 0.825, 0.139, 0.004),
            ],
        )
        fore.gem(gold, x + s * 0.041, 0.866, 0.071, 0.008, 0.024, 0.017)
        x = s * 0.094
        leg = Piece("leg" + tag, (x, 0.948, 0))
        leg.rings(
            ink,
            [
                (x, 0.994, 0, 0.084, 0.095),
                (x, 0.859, 0, 0.095, 0.099),
                (x, 0.633, 0.012, 0.067, 0.071),
                (x, 0.522, 0.019, 0.056, 0.054),
                (x, 0.478, 0.015, 0.043, 0.043),
            ],
        )
        leg.rings(
            accent, [(x, 0.656, 0.012, 0.074, 0.076), (x, 0.702, 0.012, 0.078, 0.081)]
        )
        boot = Piece("boot" + tag, (x, 0.514, 0.019), leg)
        boot.rings(
            leather,
            [
                (x, 0.55, 0.013, 0.062, 0.063),
                (x, 0.422, -0.003, 0.065, 0.077),
                (x, 0.326, -0.014, 0.062, 0.079),
                (x, 0.124, 0, 0.043, 0.054),
                (x, 0.064, 0.01, 0.048, 0.069),
            ],
        )
        boot.rings(
            gold, [(x, 0.536, 0.014, 0.067, 0.069), (x, 0.551, 0.014, 0.068, 0.069)]
        )
        boot.gem(gold, x, 0.483, 0.082, 0.021, 0.068, 0.01)
        boot.rings(
            ink,
            [
                (x, 0.004, 0.058, 0.058, 0.128),
                (x, 0.033, 0.059, 0.064, 0.137),
                (x, 0.074, 0.07, 0.064, 0.139),
                (x, 0.117, 0.025, 0.046, 0.068),
                (x, 0.156, 0, 0.039, 0.05),
            ],
        )
        boot.rings(
            gold, [(x, 0.035, 0.061, 0.065, 0.139), (x, 0.044, 0.061, 0.065, 0.139)]
        )
        t.gem(gold, s * 0.023, 1.072, 0.109, 0.028, 0.036, 0.01)
        for i in range(4):
            y = 1.32 - 0.055 * i
            t.gem(gold, 0.029 * s, y, 0.162 - 0.012 * i, 0.007, 0.01, 0.008)
        if name == "luna":
            t.seam(gold, [pleats[i][(s * 6) % 64] for i in range(5)])
        elif slender:
            t.seam(
                gold,
                [
                    (0.005 * s, 0.793, 0.182),
                    (0.106 * s, 0.837, 0.151),
                    (0.166 * s, 0.901, 0.101),
                    (0.188 * s, 0.966, 0.065),
                ],
                0.005,
            )
            t.gem(gold, 0.084 * s, 0.906, 0.151, 0.021, 0.052, 0.01)
            t.gem(jewel, 0.084 * s, 0.906, 0.159, 0.011, 0.029, 0.006)
        else:
            t.seam(
                gold,
                [
                    (s * 0.055, 1.062, 0.104),
                    (s * 0.108, 0.968, 0.1),
                    (s * 0.143, 0.924, 0.092),
                ],
            )
            t.gem(jewel, s * 0.107, 0.964, 0.107, 0.012, 0.024, 0.007)
        capelet = Piece("sash" + tag, (0, 1.076, 0))
        length = {"ken": 0.48, "luna": 0.77, "scout": 0.54, "maker": 0.61}.get(name, 1)
        capelet.braid(
            accent,
            [
                (0.111 * s, 1.077, 0.056, 0.021),
                (0.196 * s, 1.004, 0.092, 0.033, 0.012),
                (0.238 * s, 1.004 - 0.147 * length, 0.092, 0.041, 0.012),
                (0.285 * s, 1.004 - 0.381 * length, 0.03, 0.049, 0.012),
                (0.325 * s, 1.004 - 0.548 * length, -0.042, 0.002),
            ],
        )
        capelet.gem(gold, 0.285 * s, 1.004 - 0.381 * length, 0.044, 0.018, 0.04, 0.006)
    # The brooch rays stay faceted like the gems, under the auto-smooth angle their pentagonal sections would fall below.
    pin = Piece("dressPin")
    start = len(pin.faces)
    for i in range(8):
        a = math.tau * i / 8
        pin.braid(
            gold,
            [
                (0, 1.405, 0.174, 0.009),
                (0.034 * math.cos(a), 1.405 + 0.034 * math.sin(a), 0.194, 0.009),
                (0.065 * math.cos(a), 1.405 + 0.065 * math.sin(a), 0.189, 0.001),
            ],
        )
    pin.flat.update(range(start, len(pin.faces)))
    pin.gem(gold, 0, 1.405, 0.162, 0.048, 0.06, 0.038)
    pin.gem(jewel, 0, 1.405, 0.187, 0.029, 0.039, 0.023)
    pin.gem(gleam, -0.012, 1.42, 0.21, 0.007, 0.013, 0.004)
    cape = Piece("mantle", (0, 1.46, -0.087))
    # Panelled silk with an asymmetric split hem and narrow gold binding.
    for s in [-1, 1]:
        rows = []
        for i in range(17):
            f = i / 16
            row = []
            for j in range(13):
                u = j / 12
                spread = 0.245 + f * 0.11 + 0.056 * math.sin(6 * f)
                x = s * (spread * u + 0.122 * f * f) + f * f * 0.133
                y = (
                    1.477
                    - f
                    * (
                        1.09
                        + 0.122 * s
                        - 0.22 * abs(u - 0.34)
                        + 0.067 * math.sin(u * 7)
                    )
                    - 0.047 * u
                )
                z = (
                    -0.128
                    - 0.39 * f * f
                    - 0.06 * f
                    + 0.03 * math.cos(10 * u + 3 * f) * f
                    + 0.054 * u * u
                )
                row.append((x, y, z))
            rows.append(row)
        atlas = [
            [silk_uv(trim if s == 1 else silk, j / 12, 1 - i / 16) for j in range(13)]
            for i in range(17)
        ]
        for k, c in enumerate(["silk.jpg", ink]):
            cape.grid(
                c,
                [[(x, y, z + 0.005 * k) for x, y, z in row] for row in rows],
                flip=(s == 1) == bool(k),
                uv=atlas if not k else None,
            )
        for k in (0, 11, 12):
            cape.seam(
                gold,
                [(r[k][0], r[k][1], r[k][2] - 0.005) for r in rows],
                0.004 if k != 12 else 0.009,
            )
        cape.seam(gold, rows[-1], 0.008)
        cape.seam(gold, rows[-2], 0.003)
        for i in (7, 12, 15):
            x, y, z = rows[i][4]
            cape.gem(gold, x, y, z - 0.007, 0.023, 0.057, 0.008)
            cape.gem(jewel, x, y, z - 0.014, 0.012, 0.032, 0.007)
        cape.seam(
            gold, [(0, 1.373, -0.16), (s * 0.114, 1.203, -0.184), (0, 1.038, -0.229)]
        )
        cape.seam(
            gleam,
            [(0, 1.333, -0.164), (s * 0.077, 1.208, -0.19), (0, 1.094, -0.221)],
            0.003,
        )
        for i in range(6):
            cape.gem(
                gold,
                s * (0.123 + i * 0.01),
                1.309 - i * 0.026,
                -0.19,
                0.012,
                0.021,
                0.007,
            )
    cape.gem(gold, 0, 1.214, -0.203, 0.042, 0.125, 0.016)
    cape.gem(gleam, 0, 1.214, -0.203, 0.101, 0.036, 0.014)
    cape.gem(jewel, 0, 1.214, -0.226, 0.024, 0.054, 0.014)
    for i in range(2 if name in ("ken", "pilot", "ceo") else 0):
        cape.braid(
            accent if i else gold,
            [
                (0.088, 1.468, -0.086, 0.034),
                (0.286, 1.385, -0.174, 0.048, 0.019),
                (0.379, 1.255, -0.239, 0.038, 0.008),
                (0.558 + i * 0.032, 1.218 - 0.083 * i, -0.269, 0.033, 0.009),
                (0.651 + i * 0.052, 1.265 - 0.091 * i, -0.298, 0.001),
            ],
        )


bpy.ops.wm.read_factory_settings(use_empty=True)
pieces = []
for name in cast:
    if "--office-staff" in sys.argv and name == "ceo":
        continue
    head(name)
    coat(name)
    save(name)

if "--office-staff" in sys.argv:
    sys.exit(0)

# The panorama wraps around the playable terrace, with mirrored spans to close the seam behind the camera.
sky = Piece("cloudSea")
rows, uv = [], []
for i in range(2):
    row, coords = [], []
    for j in range(193):
        a = (j - 96) * math.tau / 192
        row.append((42 * math.sin(a), -17 + i * 38, -42 * math.cos(a)))
        coords.append((1 - abs(((j / 48 + 0.5) % 2) - 1), i))
    rows.append(row)
    uv.append(coords)
sky.grid("harbor.jpg", rows, uv=uv)
save("horizon")

ivory, marble, blue, azure, bronze = "fff5dc", "ccc9da", "60739a", "227285", "925e41"


def ring(piece, color, x, y, z, radius, wire, plane=False, start=0, end=math.tau, n=96):
    path = []
    for i in range(n + 1):
        a = start + (end - start) * i / n
        c, s = radius * math.cos(a), radius * math.sin(a)
        path.append((x + s, y + c if plane else y, z if plane else z + c))
    piece.seam(color, path, wire)


# The collectible and its companion share a faceted core. Each feather pivots with its wing.
for companion in (False, True):
    core = Piece("heart")
    core.gem("189999", 0, 0, 0, 0.105, 0.19, 0.105, 8)
    for j in range(8):
        a = j * math.tau / 8
        x, z = math.cos(a), math.sin(a)
        core.braid(
            gold,
            [
                (0, -0.212, 0, 0.007),
                (x * 0.124, 0, z * 0.124, 0.011),
                (0, 0.212, 0, 0.007),
            ],
        )
        core.gem(gleam, x * 0.113, 0, z * 0.113, 0.014, 0.057, 0.014)
    ring(core, gold, 0, 0.238, 0, 0.129, 0.008, n=36)
    core.gem(gleam, 0, 0.247, 0, 0.017, 0.042, 0.017)
    core.gem(gold, 0, -0.235, 0, 0.019, 0.06, 0.019)
    if companion:
        for s, tag in [(-1, "L"), (1, "R")]:
            wing = Piece("wing" + tag, (s * 0.084, 0, 0))
            for i in range(5):
                y = 0.125 - i * 0.056
                tip = 0.396 - 0.035 * i
                wing.braid(
                    gleam if i == 0 else "b4f7ff",
                    [
                        (s * 0.071, 0, 0, 0.018),
                        (s * 0.19, y * 0.57, -0.008, 0.026, 0.011),
                        (s * tip * 0.79, y, -0.034, 0.032, 0.014),
                        (s * tip, y * 1.67, -0.076, 0.0001),
                    ],
                    6,
                )
            wing.gem(gold, s * 0.115, 0.02, 0.017, 0.021, 0.056, 0.021)
    else:
        for radius, color in [(0.25, gleam), (0.303, gold)]:
            ring(core, color, 0, 0, 0, radius, 0.009, plane=True, n=48)
        for i in range(12):
            a = i * math.tau / 12
            x, y = math.cos(a), math.sin(a)
            reach = 0.42 if i % 3 == 0 else 0.317
            core.braid(
                gold,
                [
                    (0.152 * x, 0.152 * y, 0, 0.001),
                    (0.26 * x, 0.26 * y, 0, 0.033),
                    (reach * x, reach * y, 0, 0.001),
                ],
            )
        ring(core, gold, 0, 0, 0, 0.208, 0.01, n=36)
    save("spirit" if companion else "star")


def post(p, x, z, h):
    p.rings(
        ivory,
        [
            (x, 0, z, 0.22, 0.22),
            (x, 0.36, z, 0.21, 0.21),
            (x, 0.48, z, 0.137, 0.137),
            (x, h - 0.35, z, 0.112, 0.112),
            (x, h - 0.24, z, 0.206, 0.206),
            (x, h, z, 0.196, 0.196),
            (x, h + 0.2, z, 0.003, 0.003),
        ],
        12,
    )
    for y, r in [
        (0.14, 0.23),
        (0.4, 0.18),
        (0.6, 0.151),
        (h - 0.41, 0.124),
        (h - 0.24, 0.211),
        (h - 0.06, 0.206),
    ]:
        p.rings(gold, [(x, y - 0.033, z, r, r), (x, y + 0.033, z, r, r)], 12)
    p.gem(azure, x, h + 0.25, z, 0.167, 0.58, 0.167)
    p.gem(gleam, x, h + 0.88, z, 0.038, 0.28, 0.038)


p = Piece("promenade")
p.rings(
    marble,
    [(0, -0.7, 0, 10, 10), (0, -0.045, 0, 10, 10), (0, -0.045, 0, 0.0001, 0.0001)],
    80,
)
rng = random.Random(116)
for j in range(-5, 6):
    for k in range(-5, 6):
        x, z = j * 1.69, k * 1.69
        if x * x + z * z > 81:
            continue
        p.rings(
            rng.choice(["ced1dc", "e6dcda", "d5d5e1", "d4d4e0"]),
            [
                (x, -0.046, z, 1.193, 1.193),
                (x, -0.006, z, 1.193, 1.193),
                (x, -0.006, z, 0.001, 0.001),
            ],
            4,
            math.pi / 4,
        )
# Inset compass rose with graduated rings and eight long diamond points.
for r, y, col in [
    (2.51, 0.001, blue),
    (2.45, 0.002, ivory),
    (2.41, 0.004, azure),
    (2.23, 0.006, gold),
    (2.21, 0.007, marble),
    (1.96, 0.008, blue),
    (1.93, 0.01, ivory),
    (1.91, 0.012, "b5bdd2"),
]:
    p.rings(col, [(0, y, 2.1, r, r), (0, y, 2.1, 0.001, 0.001)], 96)
for i in range(96):
    a = math.tau * i / 96
    x, z = math.cos(a), math.sin(a)
    p.seam(
        gold if i % 4 == 0 else gleam,
        [(r * x, 0.015, 2.1 + r * z) for r in (2.26, 2.39 if i % 4 == 0 else 2.32)],
        0.012,
    )
    if i % 6 == 0:
        long = 1.86 if i % 12 == 0 else 1.18
        for sign, c in [(1, gold), (-1, ivory)]:
            p.grid(
                c,
                [
                    [
                        (0.25 * x, 0.017, 2.1 + 0.25 * z),
                        (
                            0.45 * x + sign * z * 0.18,
                            0.017,
                            2.1 + 0.45 * z - sign * x * 0.18,
                        ),
                    ],
                    [
                        (long * x, 0.017, 2.1 + long * z),
                        (long * x + 0.001 * z, 0.017, 2.1 + long * z - 0.001 * x),
                    ],
                ],
                flip=sign == 1,
            )
for r in (0.24, 0.45, 1.45, 1.57):
    ring(p, gold, 0, 0.016, 2.1, r, 0.007)
for s in (-1, 1):
    for x in (3.8, 3.91, 4.02):
        p.seam(gold if x != 3.91 else blue, [(x * s, 0, -7), (x * s, 0, 7)], 0.021)
    for j in range(6):
        z = -6 + 2.5 * j
        post(p, s * 6.64, z, 4.8)
        if j == 5:
            continue
        for h, r, c in [(4.71, 1.25, ivory), (4.71, 1.175, gold), (4.71, 1.052, azure)]:
            p.seam(
                c,
                [
                    (
                        s * 6.64,
                        h - 1.3 + r * math.sin(i * math.pi / 20),
                        z + 1.25 + r * math.cos(i * math.pi / 20),
                    )
                    for i in range(21)
                ],
                0.058,
            )
    for j in range(7):
        x = s * (j + 0.42)
        p.rings(
            ivory,
            [
                (x, 0, -6.7, 0.11, 0.11),
                (x, 0.68, -6.7, 0.061, 0.061),
                (x, 0.89, -6.7, 0.116, 0.116),
            ],
            8,
        )
        p.gem(gold, x, 0.935, -6.7, 0.071, 0.126, 0.071)
for y, w, c in [
    (0.77, 0.032, gold),
    (0.85, 0.061, ivory),
    (0.912, 0.012, gold),
    (0.18, 0.035, ivory),
]:
    p.seam(c, [(-6.6, y, -6.7), (6.6, y, -6.7)], w)
save("bay")

# Cut crystal cherry sprays: individual boughs, petals, long leaves and hanging racemes.
p = Piece("sakura")


def bloom(x, y, z, angle, radius, flip):
    # Bow each cluster around the branch and stagger the tips to preserve parallax from the path.
    rows, uv = [], []
    for i in range(5):
        row, tex = [], []
        for j in range(9):
            u, v = j / 8, i / 4
            lateral = (u - 0.5) * radius * 2
            forward = (1 - (2 * u - 1) ** 2 - (2 * v - 1) ** 2) * radius * 0.25
            row.append(
                (
                    x + lateral * math.cos(angle) - forward * math.sin(angle),
                    y + (v - 0.5) * radius * 1.23 + 0.08 * lateral,
                    z + lateral * math.sin(angle) + forward * math.cos(angle),
                )
            )
            tex.append((1 - u if flip else u, v))
        rows.append(row)
        uv.append(tex)
    p.grid("blossom.png", rows, uv=uv)


def spray(x, y, z, r, count, colors):
    for _ in range(count):
        a = rng.random() * math.tau
        u = rng.random() ** 0.45 * r
        px, pz = x + math.cos(a) * u, z + math.sin(a) * u
        py = y + rng.uniform(-0.17, 0.18) * r - 0.13 * u
        w = rng.uniform(0.065, 0.17) * r
        tilt = rng.uniform(-0.68, 0.68)
        p.braid(
            rng.choice(colors),
            [
                (px - w * 1.36, py - tilt * w, pz, 0.001),
                (px, py, pz, w, w * 0.61),
                (px + w * 1.36, py + tilt * w, pz, 0.001),
            ],
            5,
        )
        if rng.random() < 0.46:
            p.gem(
                rng.choice(colors),
                px + w,
                py + tilt * w,
                pz + w * 0.6,
                w * 0.44,
                w * 0.35,
                w * 0.53,
                5,
            )


for s in (-1, 1):
    x = 5.3 * s
    bark = "513147"
    p.braid(
        bark,
        [
            (x, 0, -3.5, 0.315),
            (x - 0.29 * s, 1.45, -3.6, 0.244),
            (x + 0.14 * s, 2.45, -3.43, 0.19),
            (x - 0.26 * s, 3.4, -3.36, 0.134),
            (x - 1.2 * s, 4.4, -3.8, 0.014),
        ],
        9,
    )
    for j in range(9):
        a = 2.4 * j
        tip = x + 2.18 * math.sin(a) - 0.84 * s
        z = -3.7 + 1.41 * math.cos(a)
        y = 3.8 + math.sin(a * 0.6) * 0.73
        fork = 1.62 + 0.097 * j
        p.braid(
            bark,
            [
                (x + (fork - 2.1) * 0.38 * s, fork, -3.52, 0.103),
                (x + 0.23 * (tip - x), fork + 0.46, -3.42, 0.079),
                ((x + tip) * 0.5, 2.73 + 0.23 * math.cos(a), z * 0.42 - 2, 0.059),
                (tip - 0.24 * s, y - 0.36, z, 0.057),
                (tip, y, z, 0.009),
            ],
        )
        bloom(tip, y, z, 0.39 * math.sin(a), 1.31 + 0.16 * math.cos(a), s < 0)
        bloom(tip + 0.16 * s, y + 0.08, z - 0.24, a + 1.4, 1.09, s > 0)
        for k in range(3):
            u, z0 = tip + rng.uniform(-0.68, 0.68), z + rng.uniform(-0.77, 0.77)
            h = rng.uniform(0.24, 1.19)
            p.seam(bark, [(tip, y, z), (u, y - 0.21, z0), (u, y - h, z0)], 0.009)
            for l in range(12):
                p.gem(
                    rng.choice(["faa3bb", "fff1db", "e276a6"]),
                    u + rng.uniform(-0.046, 0.046),
                    y - h * l / 12,
                    z0,
                    0.055,
                    0.067,
                    0.044,
                    4,
                )
    for j in range(9):
        xc, zc = x + rng.uniform(-0.6, 0.6), rng.uniform(-5, -1.1)
        p.rings(
            blue,
            [
                (xc, 0, zc, 0.67, 0.67),
                (xc, 0.33, zc, 0.63, 0.63),
                (xc, 0.36, zc, 0.01, 0.01),
            ],
            10,
        )
        ring(p, gold, xc, 0.324, zc, 0.655, 0.034, n=16)
        for k in range(34):
            u, v = rng.uniform(-0.5, 0.5), rng.uniform(-0.5, 0.5)
            p.braid(
                rng.choice(["194c56", "45968b", "77b394"]),
                [
                    (xc + u, 0.28, zc + v, 0.015),
                    (xc + u * 1.27, 0.48, zc + v, 0.054, 0.018),
                    (xc + u * 1.52, rng.uniform(0.5, 0.76), zc + v * 1.34, 0.001),
                ],
                4,
            )
        spray(xc, 0.71, zc, 0.66, 28, ["fff3df", "fbaeb4", "e095a9"])
        for angle in (0.12, 1.38, 2.34):
            bloom(xc, 0.675, zc, angle, 0.5, s < 0)
save("garden")
