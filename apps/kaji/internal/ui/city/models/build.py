"""Build the waterfront with Blender 5.2 in background mode. Pass the Kiln asset cache directory after --."""

import hashlib
import json
import shutil
import sys
from functools import lru_cache
from itertools import pairwise
from math import cos, pi, sin, tau
from pathlib import Path
from random import Random

import bmesh
import bpy
from mathutils import Vector
from mathutils.geometry import interpolate_bezier

ROOT = Path(__file__).resolve().parent
SOURCE = Path(sys.argv[sys.argv.index("--") + 1])
# Fetch each input with yldm kiln assets -o <source>/<id> get polyhaven:<id>.
for asset in json.loads((ROOT / "sources.json").read_text()):
    for filename, digest in asset["sha256"].items():
        original = SOURCE / asset["id"] / filename
        if hashlib.sha256(original.read_bytes()).hexdigest() != digest:
            raise ValueError(f"Input mismatch: {original}")
        if original.suffix == ".hdr":
            shutil.copyfile(original, ROOT / filename)

rng = Random(246)
bpy.ops.wm.read_factory_settings(use_empty=True)
scene = bpy.context.scene
materials = {}
tiling = {}
pigments = {}


def linear(hexcode):
    return tuple((int(hexcode[k : k + 2], 16) / 255) ** 2.2 for k in (0, 2, 4))


def finish(name, color, rough=0.65, metal=0, glow=0, scan=None, repeat=3):
    material = bpy.data.materials.new(name)
    material.use_nodes = True
    materials[name] = material
    tiling[name] = repeat
    tree = material.node_tree
    shader = tree.nodes.get("Principled BSDF")
    rgb = linear(color)
    if not scan and not glow and not metal and rough >= 0.6:
        pigments[name] = (*rgb, 1)
    shader.inputs["Base Color"].default_value = (*rgb, 1)
    shader.inputs["Roughness"].default_value = rough
    shader.inputs["Metallic"].default_value = metal
    if glow:
        shader.inputs["Emission Color"].default_value = (*rgb, 1)
        shader.inputs["Emission Strength"].default_value = glow
    if not scan:
        return

    def texture(kind):
        tex = tree.nodes.new("ShaderNodeTexImage")
        path = SOURCE / scan / f"{scan}_{kind}_1k.jpg"
        tex.image = bpy.data.images.load(str(path))
        if kind != "diff":
            tex.image.colorspace_settings.name = "Non-Color"
        return tex.outputs["Color"]

    tree.links.new(texture("diff"), shader.inputs["Base Color"])
    normal = tree.nodes.new("ShaderNodeNormalMap")
    normal.inputs["Strength"].default_value = 0.65
    tree.links.new(texture("nor_gl"), normal.inputs["Color"])
    tree.links.new(normal.outputs["Normal"], shader.inputs["Normal"])
    channels = tree.nodes.new("ShaderNodeSeparateColor")
    tree.links.new(texture("arm"), channels.inputs["Color"])
    tree.links.new(channels.outputs[1], shader.inputs["Roughness"])
    tree.links.new(channels.outputs[2], shader.inputs["Metallic"])


finish("road", "ffffff", scan="asphalt_02", repeat=5.8)
finish("paving", "ffffff", scan="concrete_pavement", repeat=3.6)
finish("brick", "ffffff", scan="red_brick_03", repeat=3.5)
finish("concrete", "ffffff", scan="grey_plaster", repeat=4.2)
finish("walnut", "ffffff", scan="dark_wood", repeat=2)
finish("bark", "ffffff", scan="bark_brown_02", repeat=1.32)
finish("sandstone", "ddcbb1", 0.74)
finish("sage", "95a358", 0.74)
finish("iris", "997cba", 0.62)
finish("pigment", "ffffff", 0.69)
pigment = materials["pigment"].node_tree
color_node = pigment.nodes.new("ShaderNodeVertexColor")
color_node.layer_name = "Color"
pigment.links.new(
    color_node.outputs["Color"],
    pigment.nodes.get("Principled BSDF").inputs["Base Color"],
)
finish("brass", "c39a5e", 0.32, 0.8)
finish("steel", "878e91", 0.29, 0.84)
finish("frame", "292e31", 0.38, 0.52)
finish("bronze", "715543", 0.33, 0.56)
finish("glazing", "84919a", 0.088, 0.61)
finish("tower", "a2b6bc", 0.17, 0.69)
finish("water", "31515a", 0.17, 0.55)
finish("paint", "d4cfbc", 0.74)
finish("curb", "999794")
finish("linen", "dbceaf")
finish("forest", "183b35")
finish("burgundy", "702624")
finish("indigo", "1c2c3c")
finish("earth", "573827")
finish("clay", "b96b4a")
finish("ink", "101419")
finish("olive", "808244")
finish("leaf", "526839")
finish("pine", "233a2b")
finish("skin", "b77f66")
finish("honey", "d89674")
finish("umber", "854b37")
finish("lips", "8b5048")
finish("walnut_hair", "52332a")
finish("ochre", "d8a432")
finish("denim", "3a4a5b")
finish("cream", "fff0cd", 0.4, 0, 0.32)
finish("lamp", "ffcf90", 0.4, 0, 1)
finish("neon", "ff614a", 0.4, 0, 1)
finish("aqua", "64dcd9", 0.4, 0, 0.86)
finish("lit", "696d70", 0.21, 0.57)
finish("display", "647078", 0.13, 0.62)
materials["display"].surface_render_method = "BLENDED"
materials["display"].node_tree.nodes.get("Principled BSDF").inputs[
    "Alpha"
].default_value = 0.24


# Scene coordinates are in metres, Y up. The Blender exporter converts Z up back to glTF Y up.
def xyz(p):
    return Vector((p[0], -p[2], p[1]))


def node(name, at=(0, 0, 0), parent=None):
    obj = bpy.data.objects.new(name, None)
    scene.collection.objects.link(obj)
    obj.parent = parent
    obj.location = xyz(at)
    return obj


@lru_cache(maxsize=128)
def rounded_box(w, h, d, radius):
    # Bevel in metres before placing the part so long slats and narrow trim have circular edge profiles.
    mesh = bmesh.new()
    bmesh.ops.create_cube(mesh, size=1)
    bmesh.ops.scale(mesh, vec=(w, h, d), verts=list(mesh.verts))
    bmesh.ops.bevel(
        mesh,
        geom=list(mesh.edges),
        affect="EDGES",
        offset=radius,
        segments=3,
        profile=0.5,
    )
    faces = [[v.co.copy() for v in f.verts] for f in mesh.faces]
    mesh.free()
    return faces


class Section:
    def __init__(self, name, at=(0, 0, 0), yaw=0, parent=None):
        self.obj = node(name, at, parent)
        self.obj.rotation_euler.z = yaw
        self.verts = []
        self.faces = []
        self.surface = []
        self.uv = []
        self.edge_normals = {}

    def face(self, mat, pts, shared=None, projection=None):
        # Share positions within each continuous surface. Caps and adjacent parts get separate normals, and UVs stay per corner.
        if shared is None:
            shared = {}
        # Split convex end caps into triangles without applying per-instance mesh modifiers.
        if len(pts) > 4:
            for i in range(1, len(pts) - 1):
                self.face(mat, (pts[0], pts[i], pts[i + 1]), shared)
            return
        pts = [xyz(p) for p in pts]
        indices = []
        for p in pts:
            index = shared.setdefault(tuple(p), len(self.verts))
            if index == len(self.verts):
                self.verts.append(p)
            indices.append(index)
        self.faces.append(tuple(indices))
        self.surface.append(mat)
        if projection is None:
            projection = (pts[1] - pts[0]).cross(pts[2] - pts[0])
        skip = max(range(3), key=lambda k: abs(projection[k]))
        u, v = [k for k in range(3) if k != skip]
        self.uv.extend((p[u] / tiling[mat], p[v] / tiling[mat]) for p in pts)

    def box(self, mat, x, y, z, w, h, d, tilt=0, radius=0):
        if radius:
            # Keep the broad faces planar and share the exact tangent normal across UV seams on the fillet.
            core = tuple(size / 2 - radius for size in (w, h, d))
            if min(core) <= 0:
                raise ValueError("Fillet must fit inside the part")

            def rotate(p):
                a, b, c = p
                return Vector(
                    (a, b * cos(tilt) - c * sin(tilt), c * cos(tilt) + b * sin(tilt))
                )

            shared = {}
            center = Vector((x, y, z))
            for face in rounded_box(w, h, d, radius):
                points = [center + rotate(p) for p in face]
                self.face(mat, points, shared)
                for p, point in zip(face, points):
                    i = shared[tuple(xyz(point))]
                    delta = Vector([a - max(-b, min(b, a)) for a, b in zip(p, core)])
                    self.edge_normals[i] = xyz(rotate(delta.normalized()))
            return
        corners = []
        for i in range(8):
            a, b, c = (i % 2 - 0.5) * w, ((i // 2) % 2 - 0.5) * h, (i // 4 - 0.5) * d
            corners.append(
                (
                    x + a,
                    y + b * cos(tilt) - c * sin(tilt),
                    z + c * cos(tilt) + b * sin(tilt),
                )
            )
        for ids in (
            (4, 5, 7, 6),
            (0, 2, 3, 1),
            (0, 4, 6, 2),
            (1, 3, 7, 5),
            (2, 6, 7, 3),
            (0, 1, 5, 4),
        ):
            self.face(mat, [corners[k] for k in ids])

    def tube(self, mat, a, b, radius, end=None, sides=10, caps=True):
        a, b = Vector(a), Vector(b)
        axis = (b - a).normalized()
        u = axis.orthogonal().normalized()
        v = axis.cross(u)
        offsets = [
            u * cos(tau * i / sides) + v * sin(tau * i / sides) for i in range(sides)
        ]
        lo = [a + p * radius for p in offsets]
        hi = [b + p * (radius if end is None else end) for p in offsets]
        shared = {}
        for i in range(sides):
            self.face(mat, (lo[i - 1], lo[i], hi[i], hi[i - 1]), shared)
        if caps:
            self.face(mat, list(reversed(lo)))
            self.face(mat, hi)

    def post(self, mat, x, y, z, r, h, end=None, sides=12):
        self.tube(mat, (x, y, z), (x, y + h, z), r, end, sides)

    def branch(self, start, bend, end, r0, r1, sides):
        # Transport a radial basis along the curve instead of joining separate cylinders at the bend.
        path = interpolate_bezier(
            start, start.lerp(bend, 0.8), bend.lerp(end, 0.2), end, 6
        )
        u = (bend - start).orthogonal().normalized()
        rings = []
        for j, center in enumerate(path):
            axis = (path[min(j + 1, len(path) - 1)] - path[max(0, j - 1)]).normalized()
            v = axis.cross(u).normalized()
            u = v.cross(axis)
            radius = r0 + (r1 - r0) * j / (len(path) - 1)
            rings.append(
                [
                    center
                    + (u * cos(tau * i / sides) + v * sin(tau * i / sides)) * radius
                    for i in range(sides)
                ]
            )
        shared = {}
        for a, b in pairwise(rings):
            for i in range(sides):
                self.face("bark", (a[i - 1], a[i], b[i], b[i - 1]), shared)

    def blade(self, mat, root, mid, tip, width):
        # Two curved halves meet at the midrib. Narrow the shoulders towards both ends.
        ridge = (tip - root).cross(width).normalized() * (width.length * 0.32)
        shared = {}
        bend = mid - (root + tip) * 0.5
        for sign in (-1, 1):
            left = mid + (root - tip) * 0.21 + width * (sign * 0.81) - bend * 0.18
            right = mid + (tip - root) * 0.23 + width * (sign * 0.64) - bend * 0.21
            points = (root, left, mid + width * sign, right, tip)
            if sign > 0:
                points = points[::-1]
            for a, b in pairwise(points):
                self.face(mat, (mid + ridge, a, b), shared, xyz(ridge))

    def loft(self, mat, rows, sides=12):
        rings = [
            [
                (x + rx * cos(tau * i / sides), y, z + rz * sin(tau * i / sides))
                for i in range(sides)
            ]
            for x, y, z, rx, rz in rows
        ]
        self.face(mat, rings[0])
        shared = {}
        for a, b in pairwise(rings):
            for i in range(sides):
                self.face(mat, (a[i - 1], b[i - 1], b[i], a[i]), shared)
        self.face(mat, list(reversed(rings[-1])))

    def sign(self, mat, text, x, y, z, size):
        font = bpy.data.curves.new(text, "FONT")
        font.body = text
        font.align_x, font.align_y = "CENTER", "CENTER"
        font.size, font.extrude, font.resolution_u = size, 0.008, 3
        font.space_character = 1.18
        obj = bpy.data.objects.new(text, font)
        scene.collection.objects.link(obj)
        obj.parent = self.obj
        obj.location = xyz((x, y, z))
        obj.rotation_euler.x = pi / 2
        obj.data.materials.append(materials[mat])

    def finish(self):
        data = bpy.data.meshes.new(self.obj.name + "_mesh")
        data.from_pydata(self.verts, [], self.faces, shade_flat=False)
        uv = data.uv_layers.new()
        uv.data.foreach_set("uv", [c for pair in self.uv for c in pair])
        # Batch small, matte details into one draw per mesh. Keep PBR scans, metal and light sources on their own shaders.
        if len(pigments.keys() & set(self.surface)) > 1:
            colors = data.color_attributes.new(
                name="Color", type="BYTE_COLOR", domain="POINT"
            )
            for i, key in enumerate(self.surface):
                if key in pigments:
                    for v in self.faces[i]:
                        colors.data[v].color = pigments[key]
                    self.surface[i] = "pigment"
        keys = list(dict.fromkeys(self.surface))
        for k in keys:
            data.materials.append(materials[k])
        data.polygons.foreach_set(
            "material_index", [keys.index(k) for k in self.surface]
        )
        data.update()
        if self.edge_normals:
            normals = [(0, 0, 0)] * len(self.verts)
            for i, normal in self.edge_normals.items():
                normals[i] = normal
            data.normals_split_custom_set_from_vertices(normals)
        obj = bpy.data.objects.new(data.name, data)
        obj.parent = self.obj
        scene.collection.objects.link(obj)
        return obj


# Each shop has a street address, a clear three-metre portal and a separate upper-floor treatment.
SHOP = [
    ("BLOOM PARK", "BOTANICAL STUDIO", "sandstone", "forest", 2),
    ("CLOUD CAFÉ", "COFFEE   •   BAKERY", "brick", "frame", 3),
    ("PIXEL", "ARCADE", "frame", "indigo", 5),
    ("NIGHT MARKET", "GROCERY   /   04", "brick", "burgundy", 1),
    ("VINYL CLUB", "RECORDS", "concrete", "walnut", 4),
    ("OBSERVATORY", "OBSERVATORY", "concrete", "bronze", 2),
]


def window(m, x, y, z, w, h, pane="glazing"):
    b = m.box
    b("frame", x, y, z, w + 0.16, h + 0.17, 0.15)
    b(pane, x, y, z + 0.085, w, h, 0.036)
    b("steel", x, y - h * 0.5 - 0.09, z + 0.08, w + 0.26, 0.046, 0.27)
    b("frame", x, y, z + 0.122, 0.055, h, 0.075)
    b("frame", x, y + h * 0.26, z + 0.12, w, 0.045, 0.071)
    b("steel", x, y + h * 0.5 + 0.099, z + 0.055, w + 0.23, 0.081, 0.198)
    # External Venetian blinds at different heights reveal the glazing behind the slats.
    count = int(5 * x + 11 * y) % 5
    for j in range((0, 2, 4, 7, 13)[count]):
        b(
            "bronze" if pane == "lit" else "steel",
            x,
            y + h * 0.5 - 0.061 - j * 0.089,
            z + 0.119,
            w - 0.088,
            0.048,
            0.064,
            0.32,
        )


def corner_shop(m, side, trim, floors):
    # The returns of the two end shops face Star Gate. Keep the relief inside the existing setback.
    def panel(mat, depth, y, z, thickness, h, w):
        m.box(mat, side * (6.2 + depth), y, z, thickness, h, w)

    panel("frame", 0.035, 0.21, -5, 0.12, 0.42, 9.94)
    panel(trim, 0.08, 3.93, -5, 0.21, 1.07, 10.08)
    for y in (3.42, 4.39):
        panel("brass", 0.201, y, -5, 0.03, 0.032, 10.12)
    for bay in range(4):
        z = -1.42 - bay * 2.38
        panel("frame", 0.019, 1.86, z, 0.052, 2.89, 2.18)
        panel("glazing", 0.051, 1.83, z, 0.021, 2.65, 2.02)
        panel("bronze", 0.086, 2.66, z, 0.09, 0.045, 2.14)
        panel("brass", 0.08, 1.57, z, 0.05, 2.09, 0.026)
        panel("walnut", 0.118, 0.55, z, 0.24, 0.13, 2.25)
        panel("lamp", 0.092, 3.18, z, 0.036, 0.034, 1.94)
        if bay % 2 == 0:
            for j in range(13):
                panel("walnut", 0.158, 1.88, z + (j - 6) * 0.153, 0.164, 2.55, 0.064)
        else:
            for j in range(4):
                panel("bronze", 0.101, 3.09 - j * 0.104, z, 0.09, 0.024, 2.04)
        for floor in range(floors):
            y = 6.24 + floor * 3.25
            panel("frame", 0.03, y, z, 0.101, 2.42, 1.94)
            panel(
                "lit" if (bay + floor) % 3 else "glazing",
                0.092,
                y,
                z,
                0.036,
                2.24,
                1.76,
            )
            panel("frame", 0.13, y, z, 0.086, 2.29, 0.067)
            panel("sandstone", 0.12, y - 1.24, z, 0.312, 0.116, 2.08)
    # Bracket lights pick out the masonry piers between windows.
    for i in range(3):
        z = -2.61 - i * 2.38
        panel("frame", 0.15, 2.32, z, 0.24, 0.71, 0.164)
        panel("lamp", 0.227, 2.32, z, 0.139, 0.52, 0.177)
        for y in (2.04, 2.6):
            panel("brass", 0.22, y, z, 0.186, 0.039, 0.201)


def store(v):
    name, sub, wall, trim, floors = SHOP[v]
    at = ((v % 3 - 1) * 13, 0, -8 if v < 3 else 8)
    m = Section("venue_" + str(v), at, pi if v >= 3 else 0)
    b = m.box
    top = 4.85 + floors * 3.25
    if v in (0, 3):
        corner_shop(m, -1 if v == 0 else 1, trim, floors)
    b(wall, 0, (top + 4.4) / 2, -5.7, 12.42, top - 4.4, 10.8)
    b("frame", 0, 4.45, -3.94, 12.73, 0.34, 8.24)
    b("concrete", 0, top, -5.62, 12.78, 0.25, 11.2)
    b("steel", 0, top + 0.19, -0.2, 12.72, 0.065, 0.39)
    b("frame", 2, top + 0.81, -5.2, 3.4, 1.5, 2.38)
    for j in range(floors):
        y = 6.27 + 3.25 * j
        b("frame", 0, y - 1.54, -0.29, 12.47, 0.09, 0.11)
        for k in range(4):
            x = (k - 1.5) * 3
            window(
                m,
                x,
                y,
                -0.25,
                2.4,
                2.24,
                "lit" if (k + 2 * j + v) % 5 == 1 else "glazing",
            )
            if v in (0, 1, 4) and (j + v) % 2:
                b("concrete", x, y - 1.28, 0.08, 2.89, 0.14, 0.8)
                for a in range(12):
                    b(
                        "frame",
                        x + (a - 5.5) * 0.225,
                        y - 0.78,
                        0.51,
                        0.024,
                        1.02,
                        0.026,
                    )
                b("frame", x, y - 0.26, 0.51, 2.63, 0.042, 0.054)
        if v in (2, 5):
            for k in range(9):
                b("steel", (k - 4) * 1.48, y, -0.012, 0.082, 3.24, 0.39)
    if v in (0, 1, 3, 4):
        for s in (-1, 1):
            b("concrete", s * 5.985, top / 2 + 2.3, 0.013, 0.39, top - 4.61, 0.67)
            m.post("steel", 5.713 * s, 4.52, 0.091, 0.064, top - 4.52)
            for j in range(floors):
                b("frame", s * 5.716, 5 + j * 3.25, 0.08, 0.166, 0.049, 0.186)
        for i in range(3):
            b(
                "concrete",
                0,
                top - 0.21 + i * 0.132,
                0.022 + i * 0.081,
                12.53,
                0.111,
                0.862,
            )
    for s in (-1, 1):
        b(wall, 6.07 * s, 2.2, -5, 0.24, 4.4, 10)
        b(trim, 3.56 * s, 2.2, -3.48, 0.19, 4.5, 6.9)
        b("frame", s * 3.46, 0.15, -3.44, 0.11, 0.3, 6.85)
        showcase(m, v, s, trim)
        b("concrete", 3.75 * s, 0.18, 0.14, 3.74, 0.34, 0.4, radius=0.028)
        b(wall, 5.9 * s, 1.87, -0.01, 0.46, 3.77, 0.61)
        b("frame", 1.69 * s, 1.68, 0.05, 0.21, 3.42, 0.35, radius=0.018)
        b("brass", 1.57 * s, 1.7, 0.14, 0.036, 3.33, 0.08)
        b(trim, s * 1.41, 1.55, -0.95, 0.09, 3.11, 1.67)
        b("brass", s * 1.33, 1.23, -1.61, 0.044, 0.83, 0.045)
        b("steel", 5.57 * s, 2.41, 0.35, 0.05, 1.13, 0.08)
        b("lamp", 5.57 * s, 2.41, 0.41, 0.061, 0.84, 0.059)
        b("frame", s * 5.82, 3.17, 0.89, 0.05, 0.05, 1.17)
        b(trim, 3.74 * s, 3.11, 0.77, 3.91, 0.085, 1.46, 0.23, radius=0.021)
        b(trim, 3.74 * s, 2.88, 1.47, 3.91, 0.21, 0.06, radius=0.012)
        # Sewn ribs, edge piping and folded steel outriggers on the fabric awnings.
        for j in range(5):
            x = s * (1.85 + j * 0.946)
            b("bronze", x, 3.158, 0.77, 0.017, 0.022, 1.461, 0.23)
            b("bronze", x, 2.89, 1.504, 0.017, 0.2, 0.014)
        for j in range(2):
            b("linen", 3.74 * s, 2.835 + j * 0.094, 1.505, 3.91, 0.011, 0.008)
        b("brass", 3.74 * s, 2.798, 1.51, 3.9, 0.015, 0.03)
        b("lamp", 3.75 * s, 3, 0.6, 3.49, 0.021, 0.031)
        for x in (1.94, 5.38):
            m.tube("frame", (s * x, 3.91, 0.1), (s * x, 2.99, 1.43), 0.018)
        if v in (0, 1, 4):
            b("frame", s * 3.88, 0.45, 0.55, 2.76, 0.55, 0.6, radius=0.046)
            b("earth", s * 3.88, 0.74, 0.55, 2.68, 0.045, 0.55)
            for i in range(18):
                sprig(
                    m,
                    (
                        s * 3.88 + rng.uniform(-1.26, 1.26),
                        0.75,
                        0.52 + rng.uniform(-0.15, 0.15),
                    ),
                    0.27,
                )
    b(trim, 0, 3.93, 0.04, 11.41, 1.07, 0.35, radius=0.048)
    for y in (3.46, 4.407):
        b("brass", 0, y, 0.225, 11.39, 0.026, 0.03)
    for s in (-1, 1):
        b("bronze", s * 2.71, 3.94, 0.227, 0.018, 0.63, 0.031)
        b("frame", s * 1.69, 0.255, 0.142, 0.34, 0.49, 0.36, radius=0.028)
        b("brass", s * 1.69, 0.505, 0.15, 0.35, 0.038, 0.37)
    b("steel", 0, 4.47, 0.25, 11.71, 0.066, 0.53)
    b("lamp", 0, 3.367, 0.19, 3.18, 0.032, 0.095)
    m.sign("cream" if v != 2 else "aqua", name, 0, 3.97, 0.26, 0.65 if v != 3 else 0.56)
    m.sign("cream", sub, 3.82, 3.97, 0.26, 0.165)
    m.sign("cream", "N.  0" + str(v + 1), -3.96, 3.97, 0.26, 0.28)
    b("frame", 0, 3.28, -0.87, 3.27, 0.24, 2.25)
    for x in (-1.04, 0, 1.04):
        m.post("lamp", x, 3.143, -0.55, 0.063, 0.021)
    if v == 5:
        m.loft(
            "steel",
            [
                (
                    0,
                    top + 3.9 * sin(i * pi / 18),
                    -4,
                    3.9 * cos(i * pi / 18),
                    3.9 * cos(i * pi / 18),
                )
                for i in range(9)
            ],
            36,
        )
        m.tube("frame", (0, top + 2, -4), (3, top + 4, -1), 0.45)
        m.tube("brass", (3, top + 4, -1), (3.17, top + 4.12, -0.83), 0.51)
    m.finish()


def sprig(m, root, height):
    p = Vector(root)
    for i in range(9):
        angle = tau * i / 9 + rng.random() * 0.33
        w = height * rng.uniform(0.09, 0.21)
        side = Vector((cos(angle) * w, 0, -sin(angle) * w))
        mid = p + Vector((sin(angle) * 0.36, 0.72, cos(angle) * 0.36)) * height
        tip = (
            p
            + Vector((sin(angle) * 0.76, rng.uniform(0.56, 1.42), cos(angle) * 0.76))
            * height
        )
        mat = rng.choice(["pine", "olive", "leaf"])
        m.blade(mat, p, mid, tip, side)


def street():
    m = Section("quay")
    b = m.box
    b("water", 0, -0.52, 0, 220, 0.3, 220)
    b("concrete", -8, -0.52, 0, 64, 0.6, 53)
    b("road", -8, -0.15, 0, 64, 0.14, 7.42)
    for s in (-1, 1):
        b("paving", -8, -0.118, s * 11.67, 64, 0.226, 15.89)
        for j in range(-30, 20):
            b("curb", j * 1.23, -0.102, 3.73 * s, 1.216, 0.21, 0.31)
        b("paint", -8, -0.074, 3.33 * s, 64, 0.008, 0.086)
        for j in range(-11, 8):
            b("paint", j * 3, -0.074, s * 0.048, 1.74, 0.008, 0.056)
        for j in (-18, -9, 5, 17):
            b("frame", j, -0.075, s * 3.45, 0.75, 0.015, 0.19)
            for k in range(12):
                b("steel", j + (k - 5.5) * 0.053, -0.063, s * 3.45, 0.022, 0.008, 0.176)
        for j in (-20, -16, -10, -6, -3, 3, 6, 10, 16, 20):
            m.post("frame", j, 0, s * 4.02, 0.078, 0.83, sides=24)
            m.post("steel", j, 0.66, s * 4.02, 0.083, 0.081, sides=24)
            m.post("brass", j, 0.83, s * 4.02, 0.081, 0.025, sides=24)
        for j in (-19.4, -6.5, 6.5, 19.4):
            m.post("frame", j, 0, s * 4.4, 0.069, 4.54, 0.051, sides=24)
            m.post("frame", j, 0, s * 4.4, 0.14, 0.48, 0.1, sides=24)
            m.tube("frame", (j, 4.44, s * 4.4), (j, 4.64, s * 3), 0.04)
            b("frame", j, 4.66, s * 2.88, 0.34, 0.095, 0.81, radius=0.036)
            b("lamp", j, 4.602, s * 2.88, 0.31, 0.023, 0.72, radius=0.009)
    for x in (-13, 0, 13):
        for j in range(-5, 6):
            b("paint", x, -0.064, j * 0.64, 2.63, 0.01, 0.32)
        for s in (-1, 1):
            b("paint", x + 2.19 * s, -0.069, 1.7 * s, 0.39, 0.01, 3.3)
            b("ochre", x, 0.002, s * 4.19, 2.34, 0.012, 0.33)
    for x in (-15, 4.81, 17):
        m.post("frame", x, -0.077, 1.37, 0.394, 0.016, sides=32)
        m.post("steel", x, -0.056, 1.37, 0.353, 0.01, sides=32)
        m.post("frame", x, -0.044, 1.37, 0.31, 0.01, sides=32)
    for i in range(-10, 11):
        m.post("steel", 23, 0, i * 1.79, 0.048, 1.19, sides=24)
    for y in (0.32, 0.58, 0.84, 1.19):
        m.tube("steel", (23, y, -18), (23, y, 18), 0.033)
    m.finish()


def skyline():
    # Back streets use curtain walls with deep reveals and roof service floors.
    for row in range(3):
        for k in range(5):
            width = rng.uniform(8.6, 11.1)
            h = (10, 22, 15, 29, 12)[(k + row) % 5] + rng.random() * 8
            px = (k - 2) * 12.83
            at = (
                (px, 0, -28)
                if row == 0
                else ((-px, 0, 29) if row == 1 else (-34, 0, px))
            )
            m = Section(f"block_{row}_{k}", at, (0, pi, pi / 2)[row])
            b = m.box
            b("tower", 0, h / 2, 0, width, h, 10)
            for j in range(1, int(h / 3.1)):
                y = j * 3.1
                b("steel", 0, y, 0, width + 0.06, 0.24, 10.14)
                b("frame", 0, y + 0.2, 5.015, width, 0.13, 0.055)
                for i in range(6):
                    if rng.random() < 0.27:
                        b(
                            "lit",
                            (i - 2.5) * width / 6,
                            y + 1.56,
                            5.025,
                            width / 6 - 0.15,
                            2.47,
                            0.055,
                        )
            for i in range(7):
                b("frame", (i - 3) * width / 6, h / 2, 5.08, 0.074, h, 0.14)
            for s in (-1, 1):
                for i in range(7):
                    b(
                        "frame",
                        s * (width / 2 + 0.04),
                        h / 2,
                        (i - 3) * 1.65,
                        0.14,
                        h,
                        0.081,
                    )
                for j in range(1, int(h / 3.1)):
                    b(
                        "frame",
                        s * (width / 2 + 0.04),
                        j * 3.1 + 0.2,
                        0,
                        0.09,
                        0.125,
                        10.07,
                    )
            b("concrete", 0, h + 0.12, 0, width + 0.3, 0.36, 10.29)
            b("frame", 0, h + 1.17, 0, width * 0.72, 2.08, 8.6)
            m.post("steel", 0.8, h, 0, 0.052, 5)
            m.post("neon", 0.8, h + 5, 0, 0.09, 0.14)
            m.finish()
    m = Section("viaduct")
    for j in range(-4, 5):
        m.box("concrete", -24, 2.55, j * 8, 1.52, 5.46, 1.23)
        m.box("concrete", -24, 5.19, j * 8, 4, 0.57, 1.67)
        m.post("frame", -25.23, 5.9, j * 8, 0.057, 4.32)
    m.box("concrete", -24, 5.63, 0, 4.4, 0.64, 83)
    for y in (6.08, 6.22, 6.38):
        m.box("steel", -21.85, y, 0, 0.08, 0.06, 83)
    for x in (-24.79, -23.34):
        m.box("steel", x, 6, 0, 0.085, 0.11, 83)
    m.box("frame", -24, 9.77, 0, 0.033, 0.045, 82)
    m.finish()
    m = Section("train", (-24, 6.1, 0))
    for j in (-1, 0, 1):
        z = j * 9.08
        m.box("steel", 0, 1.62, z, 2.74, 2.76, 8.93)
        m.box("frame", 0, 1.94, z, 2.76, 1.22, 8.95)
        m.box("burgundy", 0, 1.18, z, 2.8, 0.28, 8.98)
        m.box("frame", 0, 0.29, z, 1.92, 0.56, 8.29)
        m.box("frame", 0, 3.12, z, 1.75, 0.29, 5.99)
        for a in range(-3, 4):
            m.box("lit", 1.39, 1.93, z + a * 1.26, 0.041, 0.96, 1.08)
    m.finish()


def harbor():
    m = Section("pier")
    m.box("concrete", 40, -0.04, 0, 11, 0.57, 24)
    for side in (-1, 1):
        for x in (39, 41):
            m.tube("steel", (x, 0.18, side * 4.43), (40, 10.5, 0), 0.25, 0.15)
    m.finish()
    m = Section("wheel", (40, 10.5, 0))
    m.tube("steel", (-1.75, 0, 0), (1.75, 0, 0), 0.7, sides=48)
    for side in (-1, 1):
        m.tube("frame", (side * 1.75, 0, 0), (side * 1.89, 0, 0), 0.87, sides=48)
        m.tube("brass", (side * 1.89, 0, 0), (side * 1.94, 0, 0), 0.61, sides=48)
        # Close the rim at the same 32 truss anchors, with four arc segments per bay.
        for mat, offset, radius, thickness, sides in (
            ("steel", 1, 9, 0.107, 10),
            ("frame", 1, 8.52, 0.047, 8),
            ("lamp", 1.12, 9, 0.025, 6),
        ):
            rings = []
            for j in range(128):
                angle = tau * j / 128
                ring = []
                for k in range(sides):
                    phase = tau * k / sides
                    r = radius + thickness * sin(phase)
                    ring.append(
                        (
                            side * offset + thickness * cos(phase),
                            r * cos(angle),
                            r * sin(angle),
                        )
                    )
                rings.append(ring)
            shared = {}
            for j, ring in enumerate(rings):
                prev = rings[j - 1]
                for k in range(sides):
                    m.face(mat, (prev[k - 1], prev[k], ring[k], ring[k - 1]), shared)
    for i in range(32):
        a = tau * i / 32

        def tip(x, angle):
            return x, 9 * cos(angle), 9 * sin(angle)

        for side in (-1, 1):
            m.tube("steel", (side * 0.75, 0, 0), tip(side, a), 0.022, sides=5)
            inner = (side, 8.52 * cos(a), 8.52 * sin(a))
            m.tube("steel", inner, tip(side, a + tau / 32), 0.036, sides=4, caps=False)
        m.tube("steel", tip(-1, a), tip(1, a), 0.08, sides=6)
    m.finish()
    pod = Section("cab0", (40, 19.5, 0))
    pod.box("frame", 0, -0.46, 0, 1.9, 0.96, 1.25, radius=0.074)
    pod.box("glazing", 0, -0.39, 0, 1.94, 0.66, 1.28, radius=0.064)
    pod.box("lit", -0.986, -0.39, 0, 0.03, 0.55, 1.1)
    pod.box("burgundy", 0, -0.93, 0, 1.86, 0.31, 1.21, radius=0.112)
    pod.box("steel", 0, -0.021, 0, 2.04, 0.105, 1.37, radius=0.046)
    pod.box("frame", 0, -1.101, 0, 1.65, 0.091, 1.09, radius=0.038)
    for s in (-1, 1):
        for z in (-0.61, 0, 0.61):
            pod.box("frame", s * 0.987, -0.397, z, 0.05, 0.694, 0.059)
        pod.box("brass", s * 0.973, -0.755, 0, 0.043, 0.049, 1.27)
        pod.box("frame", 0, -0.397, s * 0.649, 0.06, 0.714, 0.054)
    mesh = pod.finish()
    for i in range(1, 16):
        cab = mesh.copy()
        scene.collection.objects.link(cab)
        cab.name = f"cab{i}"
        cab.parent = None
        cab.location = xyz((40, 10.5 + 9 * cos(tau * i / 16), 9 * sin(tau * i / 16)))


def showcase(m, v, side, trim):
    x = 3.72 * side
    b = m.box
    b("display", x, 1.66, 0.065, 3.53, 2.59, 0.019)
    b("walnut", x, 1.7, -1.9, 3.68, 3.35, 0.1)
    for edge in (-1, 1):
        b("frame", x + edge * 1.8, 1.65, -0.93, 0.13, 3.35, 2.07)
    b(trim, x, 0.17, -0.93, 3.62, 0.35, 2.07)
    b(trim, x, 3.16, -0.93, 3.62, 0.39, 2.07)
    for j in (-1, 0, 1):
        b("frame", x + j * 1.74, 1.67, 0.096, 0.064, 2.71, 0.093)
        b("frame", x + j * 0.97, 2.72, -0.81, 0.023, 0.64, 0.023)
        m.post("brass", x + j * 0.97, 2.39, -0.81, 0.18, 0.27, 0.055)
        m.post("lamp", x + j * 0.97, 2.38, -0.81, 0.156, 0.018)
    b("frame", x, 2.3, 0.1, 3.55, 0.06, 0.11)
    b("frame", x, 2.98, 0.1, 3.55, 0.11, 0.14)
    if v in (0, 1, 3):
        b("walnut", x, 0.81, -0.83, 3.31, 0.86, 0.92)
        b("lamp", x, 1.23, -0.83, 3.32, 0.035, 0.94)
        for i in range(9):
            px = x + (i - 4) * 0.33
            if v == 0:
                m.post("clay", px, 1.26, -0.81, 0.099, 0.28, 0.152)
                sprig(m, (px, 1.54, -0.8), rng.uniform(0.26, 0.69))
            else:
                mat = rng.choice(["brass", "forest", "clay", "linen"])
                m.post(mat, px, 1.27, -0.74, 0.1, rng.uniform(0.18, 0.39))
                m.post("cream", px, 1.33, -0.74, 0.103, 0.07)
    else:
        b("ink", x, 1.45, -1.43, 3.43, 2.13, 0.14)
        for j in range(6):
            b(
                ["aqua", "lamp", "neon"][v % 3],
                x + (j - 2.5) * 0.48,
                1.42,
                -1.28,
                0.026,
                1 + sin(j) * 0.69,
                0.06,
            )


def terrace():
    # The pier and campus share a staggered 20 m stone course with recessed joints. Only its upper faces are exposed.
    m = Section("terrace", (40, 0.245, 0), pi / 2)
    m.obj.scale = (1.19, 1.24, 1)
    for row in range(11):
        z = row * 0.8 - 4.4
        for i in range(16 + row % 2):
            start = (i - 0.5 * (row % 2)) * 1.25 - 10
            x0 = max(-10, start) + 0.004
            x1 = min(10, start + 1.25) - 0.004
            m.face(
                "paving",
                [
                    (x0, 0.002, z),
                    (x0, 0.002, z + 0.794),
                    (x1, 0.002, z + 0.794),
                    (x1, 0.002, z),
                ],
            )
    m.finish()


def garden_seat():
    # One waterfront bench doubles as the campus tree pit. Origin is at the centre of the root ball.
    m = Section("garden_seat", (21.82, 0, -9.26), -pi / 2)
    b = m.box
    b("frame", 0, 0.165, 0, 4.18, 0.32, 1.49)
    b("earth", 0, 0.337, 0, 4.22, 0.045, 1.5)
    for s in (-1, 1):
        for j in range(5):
            b(
                "paving",
                (j - 2) * 0.88,
                0.238,
                s * 0.79,
                0.871,
                0.326,
                0.12,
                radius=0.015,
            )
        b("paving", s * 2.136, 0.238, 0, 0.12, 0.326, 1.45, radius=0.015)
        b("bronze", 0, 0.398, s * 0.788, 4.4, 0.027, 0.13, radius=0.01)
        b("bronze", s * 2.135, 0.398, 0, 0.13, 0.027, 1.45, radius=0.01)
        b("frame", 0, 0.367, 1.1 + s * 0.16, 4.25, 0.064, 0.053)
    for x in (-1.83, 0, 1.83):
        for z in (0.936, 1.26):
            b("frame", x, 0.195, z, 0.067, 0.39, 0.058)
        b("frame", x, 0.047, 1.1, 0.065, 0.052, 0.38)
        b("frame", x, 0.401, 1.1, 0.083, 0.05, 0.498)
    for j in range(6):
        z = 0.902 + j * 0.081
        b("walnut", 0, 0.456, z, 4.46, 0.06, 0.072, radius=0.011)
        b("bronze", 0, 0.482, z + 0.035, 4.46, 0.008, 0.005)
        for x in (-1.83, 0, 1.83):
            m.post("steel", x, 0.486, z, 0.007, 0.002, sides=6)
    # Arching blades and flowering spikes leave an opening around the tree trunk.
    r = Random(37)
    for i in range(35):
        x = (i % 12 - 5.5) * 0.328 + r.uniform(-0.08, 0.08)
        z = (i // 12 - 1) * 0.453 + r.uniform(-0.08, 0.08)
        if x * x + z * z < 0.11:
            continue
        base = Vector((x, 0.355, z))
        h = r.uniform(0.27, 0.56)
        for j in range(14):
            a = j * 2.4 + i
            radial = Vector((cos(a), 0, sin(a)))
            width = Vector((-sin(a), 0, cos(a))) * r.uniform(0.015, 0.038)
            rise = h * r.uniform(0.57, 1.06)
            mid = base + radial * 0.11 + Vector((0, rise * 0.72, 0))
            tip = base + radial * r.uniform(0.13, 0.32) + Vector((0, rise, 0))
            m.blade(r.choice(["leaf", "olive", "sage"]), base, mid, tip, -width)
        if i % 3:
            tip = base + Vector((0.053, h + 0.08, 0.025))
            m.tube("leaf", base, tip, 0.006, sides=8, caps=False)
            color = "iris" if i % 4 else "linen"
            m.loft(
                color,
                [
                    (tip.x, tip.y - 0.012, tip.z, 0.008, 0.008),
                    (tip.x, tip.y, tip.z, 0.023, 0.023),
                    (tip.x, tip.y + 0.027, tip.z, 0.031, 0.031),
                    (tip.x, tip.y + 0.055, tip.z, 0.027, 0.027),
                    (tip.x, tip.y + 0.071, tip.z, 0.018, 0.018),
                    (tip.x, tip.y + 0.075, tip.z, 0.009, 0.009),
                ],
                16,
            )
            # Cup the outer petals around the bud and curl their rounded lips outwards.
            for petal in range(5):
                a = i * 2.4 + petal * tau / 5
                outward = Vector((cos(a), 0, sin(a)))
                across = Vector((-sin(a), 0, cos(a)))
                rows = []
                for height, radius, width in (
                    (-0.006, 0.012, 0.008),
                    (0.019, 0.035, 0.023),
                    (0.052, 0.039, 0.029),
                    (0.078, 0.035, 0.026),
                    (0.099, 0.047, 0.018),
                ):
                    row = []
                    for t in (-1, -0.5, 0, 0.5, 1):
                        y = height - max(0, height - 0.06) * 0.27 * t**2
                        center = tip + Vector((0, y, 0))
                        row.append(
                            center
                            + outward * (radius - width * 0.36 * t**2)
                            + across * width * t
                        )
                    rows.append(row)
                shared = {}
                for lo, hi in pairwise(rows):
                    for k in range(4):
                        m.face(color, (lo[k], hi[k], hi[k + 1], lo[k + 1]), shared)
    m.finish()


def tree():
    m = Section("zelkova", (-6.5, 0, -6.9))
    r = Random(48)
    m.loft(
        "bark",
        [
            (0, 0, 0, 0.247, 0.212),
            (0.008, 0.14, 0, 0.205, 0.184),
            (0.016, 0.36, 0, 0.175, 0.159),
            (-0.009, 0.73, 0.014, 0.149, 0.146),
            (-0.043, 1.08, 0.025, 0.129, 0.136),
            (-0.019, 1.39, 0.018, 0.119, 0.126),
            (0.022, 1.76, 0, 0.117, 0.112),
            (0.018, 1.96, 0, 0.122, 0.12),
            (0, 2.14, 0, 0.141, 0.135),
            (0.056, 2.61, 0, 0.067, 0.069),
        ],
        28,
    )
    for j in range(9):
        angle = j * 2.4
        radius = r.uniform(0.43, 1.08)
        root = Vector((0, 1.98 + 0.052 * j, 0))
        elbow = root + Vector(
            (radius * cos(angle), r.uniform(0.86, 1.7), radius * sin(angle))
        )
        joint = root.lerp(elbow, 0.52) + Vector((0.086, -0.105, 0.065))
        m.branch(root, joint, elbow, 0.089, 0.041, 16)
        for k in range(5):
            a = angle + (k - 2) * 0.73
            branch = elbow + Vector(
                (0.86 * cos(a), r.uniform(0.33, 1.86), 0.86 * sin(a))
            )
            bend = elbow.lerp(branch, 0.5) + Vector(
                (0.14 * cos(a), -0.12, 0.14 * sin(a))
            )
            m.branch(elbow, bend, branch, 0.04, 0.014, 8)
            for t in range(8):
                direction = t * 2.4 + a
                radial = Vector((cos(direction), 0, sin(direction)))
                side = Vector((-sin(direction), 0, cos(direction)))
                twig = radial * r.uniform(0.42, 0.96) + Vector(
                    (0, r.uniform(-0.66, 0.76), 0)
                )
                end = branch + twig
                m.tube("earth", branch, end, 0.011, 0.003, 3, caps=False)
                for f in range(7):
                    base = branch + twig * (0.24 + f * 0.12)
                    reach = side * ((-1 if f % 2 else 1) * r.uniform(0.12, 0.27))
                    span = (
                        reach + radial * 0.115 + Vector((0, r.uniform(-0.12, 0.13), 0))
                    )
                    mid = base + span * 0.46 + Vector((0, 0.027, 0))
                    edge = radial * 0.069 + Vector((0, r.uniform(-0.046, 0.035), 0))
                    tip = base + span
                    mat = r.choice(
                        ["pine", "leaf", "leaf", "olive"]
                        if twig.y < 0
                        else ["leaf", "olive", "sage"]
                    )
                    m.blade(mat, base, mid, tip, edge if f % 2 else -edge)
    obj = m.finish()
    for j, (x, z) in enumerate(
        [
            (6.42, -6.86),
            (-19.5, -6.93),
            (19.5, -6.94),
            (-6.4, 6.91),
            (6.53, 6.94),
            (19.5, 6.92),
        ]
    ):
        copy = obj.copy()
        scene.collection.objects.link(copy)
        copy.parent = None
        copy.location = xyz((x, 0, z))
        copy.rotation_euler.z = j * 1.44
        copy.scale = (0.83, 0.83, rng.uniform(0.78, 1.3))


def commuter(n):
    coat = ["indigo", "burgundy", "forest", "earth"][n]
    # Joint origins are the hips, shoulders and knees. The run-time gait swings opposite limbs in phase.
    body = Section(f"commuter{n}", (n * 6 - 10, 0, 5.5))
    body.obj.scale *= [1, 0.94, 1.05, 0.97][n]
    body.loft(
        coat,
        [
            (0, 0.765, 0, 0.216, 0.159),
            (0, 0.886, 0, 0.207, 0.146),
            (0, 1.02, 0, 0.16, 0.119),
            (0, 1.31, 0.004, 0.205, 0.14),
            (0, 1.4, 0, 0.221, 0.112),
            (0, 1.424, 0, 0.177, 0.101),
            (0, 1.446, 0, 0.085, 0.079),
        ],
        24,
    )
    skin = ["skin", "honey", "umber", "skin"][n]
    hair = ["ink", "earth", "ink", "walnut_hair"][n]
    body.post(skin, 0, 1.389, 0, 0.059, 0.154)
    # The profile moves forward from the throat to the chin, then recedes from the brow.
    body.loft(
        skin,
        [
            (0, 1.483, 0.064, 0.028, 0.044),
            (0, 1.497, 0.042, 0.052, 0.071),
            (0, 1.534, 0.027, 0.068, 0.084),
            (0, 1.579, 0.014, 0.081, 0.096),
            (0, 1.602, 0.01, 0.079, 0.093),
            (0, 1.627, 0.009, 0.082, 0.101),
            (0, 1.671, 0.001, 0.086, 0.101),
            (0, 1.709, -0.014, 0.071, 0.081),
            (0, 1.724, -0.016, 0.053, 0.062),
            (0, 1.732, -0.017, 0.034, 0.042),
        ],
        32,
    )
    body.loft(
        skin,
        [
            (0, 1.557, 0.108, 0.014, 0.009),
            (0, 1.565, 0.118, 0.013, 0.014),
            (0, 1.612, 0.098, 0.008, 0.009),
        ],
        14,
    )
    body.loft(
        "lips",
        [
            (0, 1.525, 0.109, 0.016, 0.003),
            (0, 1.531, 0.11, 0.023, 0.004),
            (0, 1.535, 0.108, 0.015, 0.003),
        ],
        14,
    )
    for s in (-1, 1):
        body.loft(
            skin,
            [
                (s * 0.079, 1.54, 0, 0.008, 0.008),
                (s * 0.086, 1.576, 0, 0.013, 0.018),
                (s * 0.08, 1.601, 0, 0.007, 0.011),
            ],
            14,
        )
        body.tube(
            "ink",
            (s * 0.018, 1.596, 0.103),
            (s * 0.047, 1.599, 0.089),
            0.0047,
            0.003,
            6,
        )
        body.tube(
            hair, (s * 0.017, 1.617, 0.11), (s * 0.054, 1.619, 0.088), 0.004, 0.002, 6
        )
    body.loft(
        hair,
        [
            (0, 1.549, -0.07, 0.066, 0.04),
            (0, 1.611, -0.038, 0.091, 0.086),
            (0, 1.671, -0.004, 0.096, 0.117),
            (0, 1.717, -0.014, 0.086, 0.105),
            (0.008, 1.746, -0.019, 0.054, 0.069),
            (0.011, 1.755, -0.018, 0.024, 0.034),
            (0.011, 1.757, -0.018, 0.009, 0.012),
        ],
        32,
    )
    if n == 1:
        body.loft(
            hair,
            [
                (0, 1.631, -0.118, 0.043, 0.04),
                (0, 1.69, -0.127, 0.06, 0.057),
                (0, 1.734, -0.132, 0.035, 0.037),
            ],
            20,
        )
    elif n == 3:
        body.loft(
            hair,
            [
                (0, 1.342, -0.15, 0.119, 0.047),
                (0, 1.452, -0.108, 0.113, 0.064),
                (0, 1.578, -0.075, 0.104, 0.058),
                (0, 1.683, -0.047, 0.088, 0.078),
            ],
        )
    # Split lapels follow the torso inset. The shoulder seam stays on the rotating arm.
    body.loft("linen", [(0, 1.392, 0.01, 0.094, 0.091), (0, 1.458, 0, 0.078, 0.077)])
    for s in (-1, 1):
        body.face(
            "linen",
            [
                (0, 1.209, 0.147),
                (s * 0.12, 1.388, 0.107),
                (s * 0.069, 1.445, 0.08),
                (0, 1.427, 0.111),
            ],
        )
        body.tube(coat, (s * 0.122, 1.394, 0.104), (0, 1.156, 0.143), 0.025, 0.009, 6)
        body.tube(
            "bronze",
            (s * 0.079, 0.98, 0.113),
            (s * 0.147, 1.043, 0.065),
            0.008,
            sides=6,
        )
    for j in range(3):
        body.tube(
            "brass",
            (0, 1.126 - j * 0.082, 0.114),
            (0, 1.126 - j * 0.082, 0.137),
            0.009,
            sides=7,
        )
    if n in (0, 2):
        body.loft(
            "earth",
            [
                (0, 0.991, -0.165, 0.119, 0.063),
                (0, 1.051, -0.177, 0.149, 0.09),
                (0, 1.29, -0.167, 0.143, 0.086),
                (0, 1.362, -0.147, 0.113, 0.059),
            ],
        )
        body.box("bronze", 0, 1.111, -0.257, 0.195, 0.102, 0.03, radius=0.013)
        body.box("brass", 0, 1.142, -0.276, 0.176, 0.008, 0.008)
        for s in (-1, 1):
            body.tube(
                "earth", (s * 0.028, 1.34, -0.19), (s * 0.14, 1.421, 0.048), 0.019
            )
            body.tube(
                "earth", (s * 0.14, 1.421, 0.048), (s * 0.152, 1.06, 0.077), 0.019
            )
    else:
        body.tube("earth", (0.15, 1.404, 0.079), (0, 1.168, 0.152), 0.013)
        body.tube("earth", (0, 1.168, 0.152), (-0.17, 0.896, 0.103), 0.013)
        body.loft(
            "earth",
            [
                (-0.15, 0.738, 0.116, 0.102, 0.045),
                (-0.15, 0.872, 0.129, 0.114, 0.054),
                (-0.15, 0.918, 0.12, 0.087, 0.039),
            ],
        )
        body.box("brass", -0.15, 0.852, 0.185, 0.029, 0.022, 0.007)
    body.finish()
    for i, s in enumerate((-1, 1)):
        arm = Section(f"arm{n}_{i}", (0.211 * s, 1.34, 0), parent=body.obj)
        arm.loft(
            coat,
            [
                (s * 0.038, -0.536, 0.058, 0.047, 0.044),
                (s * 0.042, -0.33, -0.027, 0.052, 0.055),
                (s * 0.024, -0.23, -0.033, 0.067, 0.066),
                (0, 0, 0, 0.074, 0.081),
                (-0.004 * s, 0.034, 0, 0.069, 0.076),
                (-0.013 * s, 0.057, 0, 0.054, 0.058),
                (-0.024 * s, 0.07, 0, 0.034, 0.038),
            ],
            18,
        )
        arm.loft(
            skin,
            [
                (0.039 * s, -0.649, 0.082, 0.018, 0.031),
                (0.041 * s, -0.581, 0.071, 0.034, 0.047),
                (0.037 * s, -0.53, 0.055, 0.032, 0.034),
            ],
            14,
        )
        arm.loft(
            "linen",
            [
                (0.038 * s, -0.549, 0.058, 0.047, 0.043),
                (0.038 * s, -0.528, 0.055, 0.05, 0.047),
            ],
            18,
        )
        arm.tube(
            skin,
            (0.037 * s, -0.565, 0.095),
            (0.019 * s, -0.606, 0.113),
            0.015,
            0.009,
            7,
        )
        arm.finish()
        leg = Section(f"thigh{n}_{i}", (0.093 * s, 0.866, 0), parent=body.obj)
        leg.loft(
            "denim",
            [
                (0, -0.418, 0, 0.061, 0.067),
                (0, -0.371, 0, 0.07, 0.076),
                (0, -0.113, -0.007, 0.082, 0.096),
                (0, 0.03, 0, 0.083, 0.092),
            ],
            20,
        )
        leg.finish()
        shin = Section(f"knee{n}_{i}", (0, -0.408, 0), parent=leg.obj)
        shin.loft(
            "denim",
            [
                (0, -0.38, 0, 0.051, 0.051),
                (0, -0.15, -0.018, 0.066, 0.068),
                (0, -0.052, -0.009, 0.062, 0.067),
                (0, 0.036, 0, 0.064, 0.066),
            ],
            20,
        )
        shin.loft(
            "ink",
            [
                (0, -0.449, 0.052, 0.058, 0.138),
                (0, -0.426, 0.053, 0.061, 0.139),
                (0, -0.406, 0.05, 0.059, 0.137),
                (0, -0.392, 0.034, 0.058, 0.118),
                (0, -0.368, -0.017, 0.054, 0.072),
            ],
            20,
        )
        shin.loft(
            "bronze",
            [(0, -0.456, 0.052, 0.059, 0.14), (0, -0.44, 0.052, 0.06, 0.14)],
            20,
        )
        shin.finish()


def interior(v):
    name, _, wall, trim, _ = SHOP[v]
    m = Section(
        f"room_{v}", ((v % 3 - 1) * 13, 0, -8 if v < 3 else 8), pi if v >= 3 else 0
    )
    b = m.box
    b("walnut" if v in (1, 4) else "paving", 0, 0.018, -3.5, 7, 0.08, 7)
    b("walnut" if v == 4 else wall, 0, 2.12, -6.79, 7, 4.35, 0.23)
    b("ink" if v in (2, 5) else "concrete", 0, 4.19, -3.4, 7, 0.16, 6.75)
    for j in range(13):
        b(
            "frame" if v in (2, 5) else "walnut",
            (j - 6) * 0.55,
            4.065,
            -3.4,
            0.09,
            0.132,
            6.65,
        )
    for side in (-1, 1):
        x = side * 2.33
        m.post("frame", x, 3.07, -3.7, 0.023, 1.09)
        m.post("brass", x, 2.92, -3.7, 0.34, 0.26, 0.086, 24)
        m.post("lamp", x, 2.9, -3.7, 0.31, 0.021, sides=24)
        for y in (0.79, 1.46, 2.13, 2.8):
            b("walnut", side * 3.19, y, -4.46, 0.48, 0.068, 4)
            b("lamp", side * 3.16, y - 0.042, -4.46, 0.04, 0.021, 3.78)
            for k in range(10):
                z = -6.13 + 0.37 * k
                if v == 0:
                    m.post("clay", 3.17 * side, y + 0.035, z, 0.094, 0.22, 0.138, 8)
                    sprig(m, (3.17 * side, y + 0.25, z), 0.3)
                elif v in (1, 3):
                    mat = rng.choice(["forest", "clay", "burgundy", "linen", "earth"])
                    m.post(mat, side * 3.17, y + 0.035, z, 0.114, 0.276, 0.128, 10)
                    m.post("paint", side * 3.17, y + 0.114, z, 0.126, 0.115, sides=10)
                    m.post("brass", side * 3.17, y + 0.314, z, 0.131, 0.024, sides=10)
                else:
                    b(
                        rng.choice(["ink", "denim", "earth", "frame", "linen"]),
                        3.14 * side,
                        y + 0.23,
                        z,
                        0.346,
                        0.39,
                        0.325,
                    )
        x = side * 2.24
        if v in (2, 4, 5):
            continue
        b("frame", x, 1.99, -6.39, 1.18, 3.91, 0.39)
        for i in range(4):
            y = 1.25 + i * 0.64
            b("brass", x, y, -6.18, 1.16, 0.044, 0.49)
            b("lamp", x, y + 0.04, -6.1, 1.1, 0.022, 0.09)
            for k in (-1, 0, 1):
                px = x + k * 0.328
                m.post(
                    "clay" if v == 0 else "bronze",
                    px,
                    y + 0.04,
                    -6.1,
                    0.11,
                    0.22,
                    0.136,
                )
                if v == 0:
                    sprig(m, (px, y + 0.26, -6.09), 0.278)
                else:
                    m.post("linen", px, y + 0.08, -6.1, 0.135, 0.135)
                    m.post("ink", px, y + 0.26, -6.1, 0.135, 0.032)
    b(trim, 0, 0.51, -5.45, 5.86, 0.95, 1.31)
    for i in range(57):
        b(
            "walnut" if v in (0, 1, 3, 4) else "steel",
            (i - 28) * 0.1,
            0.53,
            -4.782,
            0.076,
            0.86,
            0.063,
        )
    b("brass", 0, 0.17, -4.74, 5.9, 0.084, 0.052)
    b("concrete", 0, 1, -5.38, 5.97, 0.092, 1.54)
    b("lamp", 0, 0.934, -4.706, 5.86, 0.021, 0.043)
    if v not in (2, 5):
        b(trim, 0, 3.36, -6.47, 3.2, 0.86, 0.19)
        m.sign("cream", name, 0, 3.39, -6.34, 0.32)
    if v == 0:
        for row in range(3):
            y = 2.49 - 0.59 * row
            b("walnut", 0, y - 0.21, -5.19, 2.63, 0.06, 0.51)
            if row == 0:
                for side in (-1, 1):
                    b("brass", side * 1.33, 1.986, -5.3, 0.042, 1.88, 0.04)
            for i in range(3):
                x = 0.83 * (i - 1)
                m.post(
                    ["clay", "linen", "forest"][(i + row) % 3],
                    x,
                    y - 0.18,
                    -5.2,
                    0.141,
                    0.255,
                    0.19,
                    20,
                )
                m.post("brass", x, y + 0.052, -5.2, 0.197, 0.038, sides=20)
                sprig(m, (x, y + 0.09, -5.2), rng.uniform(0.23, 0.34))
        for s in (-1, 1):
            m.post("concrete", s * 2.15, 1.046, -5.4, 0.239, 0.54, 0.31)
            for _ in range(7):
                sprig(m, (s * 2.15, 1.58, -5.4), rng.uniform(0.52, 1.2))
    elif v == 1:
        b("forest", 0, 2.41, -6.59, 3.12, 1.12, 0.115)
        for j, line in enumerate(
            [
                "ESPRESSO      3.0     /     FLAT WHITE      4.5",
                "CAPPUCCINO   4.0     /     POUR OVER     5.0",
                "HOUSE BLEND      •      SINGLE ORIGIN",
            ]
        ):
            m.sign("cream", line, 0, 2.73 - 0.28 * j, -6.49, 0.101)
        for i, label in enumerate(["01", "02", "03"]):
            x = 1.03 * (i - 1)
            m.post("bronze", x, 1.05, -5.2, 0.284, 0.058, sides=24)
            m.post(
                ["earth", "linen", "clay"][i], x, 1.108, -5.2, 0.239, 0.807, sides=32
            )
            m.post("brass", x, 1.914, -5.2, 0.247, 0.067, sides=32)
            m.post("bronze", x, 1.98, -5.2, 0.085, 0.042)
            m.post("forest", x, 1.345, -5.2, 0.242, 0.373, sides=32)
            m.sign("cream", label, x, 1.458, -4.942, 0.085)
        for side in (-1, 1):
            x = side * 2.211
            b("steel", x, 1.135, -5.366, 1.05, 0.15, 0.77)
            b("frame", x, 1.524, -5.577, 1, 0.693, 0.278)
            b("bronze", x, 1.849, -5.39, 1.089, 0.34, 0.716)
            for k in (-1, 1):
                px = x + 0.238 * k
                m.post("steel", px, 1.547, -5.18, 0.09, 0.139)
                m.tube("ink", (px, 1.573, -5.18), (px + 0.127, 1.573, -4.9), 0.034)
                m.tube("cream", (px, 1.88, -5.043), (px, 1.88, -5.01), 0.07)
                for j in range(3):
                    m.post(
                        "paint", px, 2.022 + 0.084 * j, -5.3, 0.068, 0.113, 0.093, 20
                    )
                m.post("paint", px, 1.212, -5.18, 0.062, 0.13, 0.089, 20)
    elif v == 2:
        b("ink", 0, 2.066, -5.6, 3.04, 2.04, 0.53)
        for i in range(6):
            x, y = (i % 3 - 1) * 0.83, 2.49 - (i // 3) * 0.59
            b("aqua", x, y, -5.29, 0.769, 0.531, 0.05)
            b("indigo", x, y, -5.244, 0.722, 0.488, 0.05)
        b("denim", 0, 1.17, -5.119, 3.05, 0.173, 0.711, 0.26)
        for side in (-1, 1):
            x = side * 2.276
            b("ink", x, 2.04, -5.69, 1.292, 2.051, 0.89)
            b("neon", x, 2.798, -5.21, 1.161, 0.278, 0.09)
            b("indigo", x, 2.033, -5.19, 1.068, 1.051, 0.124)
            m.sign("cream", "P L A Y", x, 2.797, -5.144, 0.109)
            for k in range(12):
                b(
                    "aqua",
                    x + (k - 5.5) * 0.071,
                    2.04,
                    -5.12,
                    0.052,
                    0.44 + 0.32 * cos(k * 0.79),
                    0.01,
                )
            m.post("steel", side, 1.27, -5.04, 0.028, 0.21)
            m.post("neon", side, 1.45, -5.04, 0.079, 0.097)
            for k in range(3):
                m.post("aqua", side * (0.719 - k * 0.14), 1.267, -5, 0.047, 0.034)
    elif v == 3:
        for i in range(3):
            x = (i - 1) * 1.03
            b("earth", x, 1.21, -5.2, 0.95, 0.322, 0.82)
            for j in range(3):
                b("walnut", x, 1.11 + j * 0.105, -4.78, 0.96, 0.084, 0.038)
            for j in range(32):
                px = x + (j % 4 - 1.5) * 0.208 + rng.uniform(-0.018, 0.018)
                pz = -5.21 + (j // 4 % 4 - 1.5) * 0.176
                y = 1.435 + 0.181 * (j // 16) + rng.uniform(-0.038, 0.038)
                if i == 0:
                    m.loft(
                        "burgundy",
                        [
                            (px, y + dy, pz, r, r)
                            for dy, r in [
                                (-0.1, 0.04),
                                (-0.04, 0.098),
                                (0.042, 0.093),
                                (0.093, 0.049),
                            ]
                        ],
                        8,
                    )
                    m.tube(
                        "earth",
                        (px, y + 0.072, pz),
                        (px + 0.037, y + 0.179, pz),
                        0.007,
                        sides=5,
                    )
                    m.face(
                        "leaf",
                        [
                            (px, y + 0.11, pz),
                            (px + 0.12, y + 0.17, pz),
                            (px + 0.037, y + 0.173, pz),
                        ],
                    )
                elif i == 1 and j % 4 in (0, 2):
                    m.loft(
                        "ochre",
                        [
                            (px + 0.098, y + dy, pz, r * 2, r)
                            for dy, r in [
                                (-0.086, 0.067),
                                (-0.032, 0.096),
                                (0.044, 0.087),
                                (0.079, 0.041),
                            ]
                        ],
                        10,
                    )
                    for k in (-1, 0, 1):
                        m.tube(
                            "linen",
                            (px + 0.073 + k * 0.088, y + 0.043, pz + 0.077),
                            (px + 0.118 + k * 0.088, y + 0.08, pz),
                            0.009,
                            sides=5,
                        )
                elif i == 2 and j % 16 == 0:
                    for layer in range(5):
                        h = y - 0.08 + layer * 0.043
                        m.post("ochre", x, h, -5.2, 0.365, 0.041, sides=24)
                        m.post("clay", x, h + 0.041, -5.2, 0.318, 0.009, sides=24)
                    for k in range(7):
                        m.post(
                            "burgundy",
                            x + 0.212 * cos(0.9 * k),
                            h + 0.05,
                            -5.2 + 0.212 * sin(0.9 * k),
                            0.061,
                            0.017,
                        )
        for s in (-1, 1):
            x = s * 2.24
            m.post("steel", x, 1.05, -5.36, 0.314, 0.106)
            m.post("steel", x, 1.151, -5.36, 0.07, 0.71)
            m.post("brass", x, 1.862, -5.36, 0.097, 0.172, 0.453, 24)
            m.tube("frame", (x, 1.57, -5.34), (x, 1.57, -5.15), 0.295, sides=32)
            m.tube("linen", (x, 1.57, -5.15), (x, 1.57, -5.12), 0.25, sides=32)
            m.tube("burgundy", (x, 1.57, -5.1), (x + 0.081, 1.75, -5.1), 0.018)
    elif v == 4:
        for s in (-1, 1):
            x = s * 2.239
            b("walnut", x, 1.968, -5.47, 1.111, 1.819, 0.772)
            b("ink", x, 1.968, -5.064, 1.027, 1.742, 0.053)
            for y, r in ((1.616, 0.411), (2.47, 0.24)):
                for z, mat, radius in (
                    (-5.03, "steel", r),
                    (-5.01, "frame", r * 0.94),
                    (-4.99, "ink", r * 0.686),
                    (-4.966, "bronze", r * 0.344),
                ):
                    m.tube(mat, (x, y, z), (x, y, z + 0.023), radius, sides=32)
            x = s * 0.827
            m.tube("ink", (x, 2.167, -6.64), (x, 2.167, -6.565), 0.68, sides=48)
            for r in (0.22, 0.36, 0.47, 0.58):
                m.tube(
                    "brass" if r == 0.22 else "frame",
                    (x, 2.167, -6.56),
                    (x, 2.167, -6.545),
                    r,
                    r - 0.02,
                    40,
                )
        b("frame", 0, 1.346, -5.43, 3, 0.574, 0.53)
        for i in range(5):
            x = (i - 2) * 0.59
            b("linen", x, 1.524, -5.133, 0.522, 0.648, 0.139)
            if i < 4:
                b("ink", x + 0.29, 1.719, -5.033, 0.181, 0.42, 0.11)
            for k in range(3 + i % 3):
                b("lamp", x, 1.971 + k * 0.084, -5.455, 0.171, 0.049, 0.013)
    else:
        b("indigo", 0, 2.411, -6.111, 3.71, 2.266, 0.199)
        for _ in range(120):
            x, y = rng.uniform(-1.78, 1.78), rng.uniform(1.33, 3.491)
            m.tube(
                "cream",
                (x, y, -6.019),
                (x, y, -5.993),
                rng.uniform(0.005, 0.013),
                sides=6,
            )
        b("steel", 0, 1.216, -5.44, 3.316, 0.389, 0.418)
        for x in (-1.03, 0, 1.03):
            m.tube("brass", (x, 1.27, -5.24), (x, 1.27, -5.149), 0.182, sides=36)
            m.tube("frame", (x, 1.27, -5.15), (x, 1.27, -5.105), 0.152, sides=36)
        for side in (-1, 1):
            x = side * 2.33
            for k in range(3):
                m.tube(
                    "steel",
                    (
                        x + 0.391 * sin(tau * k / 3),
                        1.05,
                        -5.44 + 0.391 * cos(tau * k / 3),
                    ),
                    (x, 1.9, -5.44),
                    0.027,
                )
            m.tube(
                "brass",
                (x - side * 0.48, 1.764, -5.24),
                (x + side * 0.58, 2.59, -5.86),
                0.111,
                0.194,
                28,
            )
            m.tube(
                "ink",
                (x - side * 0.48, 1.764, -5.24),
                (x - side * 0.65, 1.632, -5.14),
                0.073,
            )
            m.tube(
                "steel",
                (x + side * 0.58, 2.59, -5.86),
                (x + side * 0.66, 2.652, -5.91),
                0.222,
                sides=28,
            )
    m.finish()


def export():
    street()
    terrace()
    garden_seat()
    skyline()
    harbor()
    for i in range(6):
        store(i)
        interior(i)
    tree()
    for i in range(4):
        commuter(i)
    bpy.context.view_layer.update()
    bpy.ops.export_scene.gltf(
        filepath=str(ROOT / "waterfront.glb"),
        export_format="GLB",
        export_animations=False,
        export_apply=False,
        export_yup=True,
        export_tangents=True,
        export_all_vertex_colors=False,
        export_image_format="AUTO",
        export_image_quality=82,
    )


export()
