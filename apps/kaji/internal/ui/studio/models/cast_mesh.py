"""Shared Blender mesh, portrait material and joint export helpers for both Studio casts."""

import itertools
import math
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


def material(key, polished):
    if m := bpy.data.materials.get(key):
        return m
    m = bpy.data.materials.new(key)
    m.use_nodes = True
    shader = m.node_tree.nodes.get("Principled BSDF")
    m.use_backface_culling = True
    shader.inputs["Roughness"].default_value = 0.82
    if polished and key in (gold, gleam, "925e41"):
        shader.inputs["Metallic"].default_value = .48
        shader.inputs["Roughness"].default_value = .29
    elif polished and key in ("189999", "227285", "b4f7ff"):
        shader.inputs["Roughness"].default_value = .23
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


pieces = []


class Piece:
    def __init__(self, name, pivot=(0, 0, 0), parent=None, *, polished=True):
        self.polished = polished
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
            self.mesh.materials.append(material(color, self.polished))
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


def save(name, directory=out):
    for p in pieces:
        p.finish()
    bpy.ops.export_scene.gltf(
        filepath=str(directory / (name + ".glb")),
        export_format="GLB",
        export_animations=False,
        export_yup=True,
        export_cameras=False,
        export_lights=False,
    )
    bpy.ops.wm.read_factory_settings(use_empty=True)
    pieces.clear()
