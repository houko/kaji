"""Turn the generated office furniture into the studio's hero props: Blender 5.2 -b -P props_ai.py -- <assets dir> [piece ...].

Each source is one textured mesh from the image-to-3D generator, about 21,000 triangles with three 4096 px maps (base colour, metallic-roughness, normal). This script decimates it to the piece's triangle budget, keeps only the base colour map, as a JPEG of 512 px (1024 for the kanban board, the arcade and the vending machine, whose fronts carry the detail), sets metallic 0 and the piece's roughness, turns it to face local +Z, scales it to its footprint and moves its origin to the convention build.py places it by, then writes props/ai/<output>.glb next to this file. build.py places those files instead of the kiln CAD props (props/*.cad.yaml) for these pieces and bakes them into the office models; it never runs this file. With no piece names every piece is built.

Footprints and origins come from the furniture manifest the sources were generated from (screenshots/kaji/studio-anime-cast/assets/props/props.json): metres, y up, local +Z the front, w along X, d along Z, h along Y. The origin is the floor under the bounding box centre unless ORIGIN says otherwise: "front" puts the front face on z 0 (the bookcase), "wall" puts the back on z 0 and centres the height on y 0 (the wall board), "wallfloor" puts the back on z 0 with the floor at y 0 (the lift door), and "foot" centres x and z on the monitor's foot instead of the panel.

Some faces leave the texture for one of build.py's own materials, so the office treats them like its other parts: a monitor's or the arcade's glass becomes the "screen" material, which glows and dims with the room, and the arcade's marquee, which the generator painted grey, becomes the "lamp" material. build.py swaps in its own definition of each by name. Every desk monitor also gets the status strip props/monitor.cad.yaml has, a "screen" bar low on the panel's back in a node of its own, which officescene.go's statusStrips finds by height. Each such part is its own glTF node at the centre of its bounds.

Sources are not in the repository; each is recorded below by size and SHA-256, and the script refuses one that differs. They are kept with their concept image, prompt and review sheet in the studio-anime-cast task's screenshot folder on the developer machine, then the shared data disk: screenshots/kaji/studio-anime-cast/assets/props/<piece>/<piece>-ai.glb. desk_station, reception_desk and coffee_bar were generated too but are not used: their models came out see-through or the wrong shape, so build.py keeps its CAD and procedural versions.

The output is deterministic for a given source, so a rebuild can be checked byte for byte against the committed files:

1. /Applications/Blender.app/Contents/MacOS/Blender -b -P props_ai.py -- <path>/assets/props (Blender is not on PATH on macOS).
2. python3 build.py --office to bake the office models.
"""

import hashlib
import json
import math
import os
import struct
import sys

import bmesh
import bpy
import numpy as np
from mathutils import Matrix, Vector
from mathutils.bvhtree import BVHTree

HERE = os.path.dirname(os.path.abspath(__file__))
DEST = os.path.join(HERE, "props", "ai")

# piece -> source record (bytes, sha256), triangle budget (faces), largest texture edge, roughness, and optionally a yaw turning its front to +Z (turn), the sharp-edge angle in degrees (angle, default 40; 180 shades smooth throughout), and double-sided (double). Chairs and monitors stand at every desk (about 48 each), so they get budgets at the bottom of the range. The collapse fails suddenly rather than gradually on these meshes: below about 2,000 the chair's casters and back break apart, below 3,000 the bookcase folds and below 3,500 the plant's pot turns into a cone, so check a render after changing a budget.
PIECES = {
    "chair": dict(bytes=6410224, sha256="0181f669892d2275b360278ae1924cfe53fac6ae805783a567420fd8d12e79b4", faces=2000, texture=512, roughness=0.75, angle=180),
    "monitor": dict(bytes=4547008, sha256="0d1829ddcc5d2c780fdd0a8260be4ce965c689c5ece4735c5d995059dfe3bf92", faces=1000, texture=512, roughness=0.5),
    "plant": dict(bytes=6736448, sha256="82b7cc1516336cd80d9ed0f6b1cf26328924061a4499838684781e3c6017717b", faces=3500, texture=512, roughness=0.8, angle=180),
    "sofa": dict(bytes=5478096, sha256="a5f9a21b75a3807a6e8d9e640874a2b35118e1c84d5f562debfc262981b04992", faces=2200, texture=512, roughness=0.85, angle=180),
    "beanbag": dict(bytes=8262528, sha256="74e7a4dfba8c8d5307b97ec3615cee1a4ee7a542d7244aca39b03e36520a2ba6", faces=1800, texture=512, roughness=0.9, turn=math.pi / 2, angle=180),
    "board": dict(bytes=7447696, sha256="997e9fa1e8d8fa4978e9716163837428e29b29bfb36f5c49d6dce32b4fbefbd4", faces=1500, texture=1024, roughness=0.7),
    "rack": dict(bytes=5836900, sha256="3cfc0446810de501d31695e60d0f748722b9f8b6bd534e830b2820c1c07c8abf", faces=1500, texture=512, roughness=0.6),
    "cooler": dict(bytes=5729192, sha256="c29b2eb597acbcdadbc121c459a6a20697fb3d8d53d37f8f2ccc3bc10fd78f99", faces=2000, texture=512, roughness=0.5),
    "shelf_books": dict(bytes=6232504, sha256="c1b61e986ea22369c8d1268fd133e0bfe77f47611dd710a68751f96b691be6d0", faces=3000, texture=512, roughness=0.7, double=True),
    "lift_door": dict(bytes=6214884, sha256="c1f0d2d15e92510ebda6750793a248c810958a876bb9d71d6cd5a02c5576354d", faces=1500, texture=512, roughness=0.5),
    "round_table": dict(bytes=7241624, sha256="af370ae6a2301bcc065d98135048863cb5fe7285a83788bc3d7d1686c1833da5", faces=2000, texture=512, roughness=0.6),
    "arcade": dict(bytes=5531316, sha256="da1944601eb251faf65e986b1a506882accb1b81b52a93d9cea62fc5b1a59018", faces=2000, texture=1024, roughness=0.6),
    "vending": dict(bytes=5763644, sha256="7b8f7cdd6e8e8aa16a34c819b6002d5bc78896b88ce1b5c75106ae2a00face72", faces=2500, texture=1024, roughness=0.5, double=True),
}

# output -> (piece, w, d, h, options). The variants are the sizes build.py places: the dual and lobby screens of desk_station() and _lobby_room(), the lounge's 2.2 m sofa, the beanbag colours and the lift left of x 0, whose call panel is mirrored to -X.
# Options: origin (see the header), seat (source fraction of the height, placed height) for a piecewise vertical stretch that puts a seat top where build.py's sitters sit, strip (add the desk status strip), mirror, tint (#rrggbb the main hue is turned to).
OUTPUTS = {
    "chair": ("chair", 0.5, 0.5, 0.75, dict(seat=(0.60, 0.45))),
    "monitor": ("monitor", 0.55, 0.13, 0.42, dict(origin="foot", strip=True)),
    "monitor_dual": ("monitor", 0.52, 0.13, 0.40, dict(origin="foot", strip=True)),
    "monitor_dual_bare": ("monitor", 0.52, 0.13, 0.40, dict(origin="foot")),
    "monitor_lobby": ("monitor", 0.4, 0.11, 0.31, dict(origin="foot")),
    "plant": ("plant", 0.88, 0.88, 1.2, {}),
    "sofa": ("sofa", 1.8, 0.82, 0.88, {}),
    "sofa_long": ("sofa", 2.2, 0.82, 0.88, {}),
    "beanbag_jade": ("beanbag", 0.77, 0.71, 0.5, {}),
    "beanbag_gold": ("beanbag", 0.77, 0.71, 0.5, dict(tint="ffbb45")),
    "beanbag_rose": ("beanbag", 0.77, 0.71, 0.5, dict(tint="fb92ac")),
    "board": ("board", 2.68, 0.06, 1.18, dict(origin="wall")),
    "rack": ("rack", 0.42, 0.6, 1.9, {}),
    "cooler": ("cooler", 0.32, 0.32, 1.36, {}),
    "shelf_books": ("shelf_books", 1.2, 0.45, 0.9, dict(origin="front")),
    "lift_door": ("lift_door", 1.1, 0.06, 2.2, dict(origin="wallfloor")),
    "lift_door_l": ("lift_door", 1.1, 0.06, 2.2, dict(origin="wallfloor", mirror=True)),
    "round_table": ("round_table", 2.04, 2.04, 0.72, {}),
    "arcade": ("arcade", 0.6, 0.73, 1.6, {}),
    "vending": ("vending", 0.9, 0.44, 1.85, {}),
}


def check_source(path, rec):
    data = open(path, "rb").read()
    digest = hashlib.sha256(data).hexdigest()
    if len(data) != rec["bytes"] or digest != rec["sha256"]:
        sys.exit(f"props_ai.py: {path} is {len(data)} bytes, SHA-256 {digest}; expected {rec['bytes']} bytes, SHA-256 {rec['sha256']}. Update PIECES if the model was regenerated on purpose.")


def import_mesh(path, name, turn):
    bpy.ops.wm.read_factory_settings(use_empty=True)
    bpy.ops.import_scene.gltf(filepath=path)
    (ob,) = [o for o in bpy.context.scene.objects if o.type == "MESH"]
    ob.name = ob.data.name = name
    bpy.context.view_layer.objects.active = ob
    ob.select_set(True)
    bpy.ops.object.transform_apply(location=True, rotation=True, scale=True)
    if turn:
        ob.data.transform(Matrix.Rotation(turn, 4, "Z"))
    # The generator splits vertices along UV seams; weld them so the collapse does not tear the surface open there. The UVs live on the face corners and survive.
    bm = bmesh.new()
    bm.from_mesh(ob.data)
    bmesh.ops.remove_doubles(bm, verts=bm.verts, dist=1e-6)
    bm.to_mesh(ob.data)
    bm.free()
    return ob


def decimate(ob, faces, angle):
    bpy.ops.mesh.customdata_custom_splitnormals_clear()
    before = len(ob.data.polygons)
    mod = ob.modifiers.new("decimate", "DECIMATE")
    mod.decimate_type = "COLLAPSE"
    mod.ratio = faces / before
    mod.use_collapse_triangulate = True
    bpy.ops.object.modifier_apply(modifier=mod.name)
    # Hard furniture edges stay sharp; the rounded cushions shade smooth. Every sharp edge splits the vertices along it in the GLB, so the leaves and the beanbag shade smooth throughout.
    bpy.ops.object.shade_smooth_by_angle(angle=math.radians(angle))
    print(f"props_ai.py: {ob.name} decimated {before} to {len(ob.data.polygons)} triangles, {len(ob.data.vertices)} vertices")


def material(ob, rec):
    """Keep only the base colour map at the piece's texture size: the studio lights the office with its own sun and fill, a metallic factor of 1 without its map turns painted wood into a mirror, and the normal map only makes the engine build tangents."""
    mat = ob.data.materials[0]
    mat.name = ob.name
    tree = mat.node_tree
    shader = next(n for n in tree.nodes if n.type == "BSDF_PRINCIPLED")
    for name in ("Metallic", "Roughness", "Normal"):
        for link in list(shader.inputs[name].links):
            tree.links.remove(link)
    shader.inputs["Metallic"].default_value = 0.0
    shader.inputs["Roughness"].default_value = rec["roughness"]
    for n in [n for n in tree.nodes if n.type == "NORMAL_MAP"]:
        tree.nodes.remove(n)
    img = shader.inputs["Base Color"].links[0].from_node.image
    for n in [n for n in tree.nodes if n.type == "TEX_IMAGE" and n.image != img]:
        tree.nodes.remove(n)
    img.name = ob.name
    img.scale(rec["texture"], rec["texture"])
    mat.use_backface_culling = not rec.get("double")
    return img


def pixels(img):
    w, h = img.size
    px = np.empty(w * h * 4, np.float32)
    img.pixels.foreach_get(px)
    return px.reshape(h, w, 4)


def face_data(ob, img):
    """Per face: the texture's sRGB colour at its corners' mean UV, its centre and normal in game coordinates."""
    me = ob.data
    px = pixels(img)
    h, w = px.shape[:2]
    uv = np.empty(len(me.loops) * 2, np.float32)
    me.uv_layers.active.data.foreach_get("uv", uv)
    uv = uv.reshape(-1, 2)
    start = np.empty(len(me.polygons), np.int32)
    count = np.empty(len(me.polygons), np.int32)
    me.polygons.foreach_get("loop_start", start)
    me.polygons.foreach_get("loop_total", count)
    fuv = np.add.reduceat(uv, start) / count[:, None]
    ix = np.clip((fuv[:, 0] % 1) * w, 0, w - 1).astype(int)
    iy = np.clip((fuv[:, 1] % 1) * h, 0, h - 1).astype(int)
    col = px[iy, ix, :3]
    c = np.empty(len(me.polygons) * 3, np.float32)
    me.polygons.foreach_get("center", c)
    n = np.empty(len(me.polygons) * 3, np.float32)
    me.polygons.foreach_get("normal", n)
    c, n = c.reshape(-1, 3), n.reshape(-1, 3)
    # Blender (x, y, z) to game (x, z, -y).
    return col, c[:, [0, 2, 1]] * [1, 1, -1], n[:, [0, 2, 1]] * [1, 1, -1]


def glass_faces(col, c, n, lo, hi, band):
    """Front-facing faces painted the pale cyan of a lit screen inside the height band (fractions of the height)."""
    r, g, b = col[:, 0], col[:, 1], col[:, 2]
    t = (c[:, 1] - lo[1]) / (hi[1] - lo[1])
    return (n[:, 2] > 0.5) & (g > 0.55) & (b > 0.55) & (b - r > 0.12) & (t > band[0]) & (t < band[1])


def marquee_faces(col, c, n, lo, hi):
    """The arcade's marquee: the front-facing band near the top of the cabinet, which the generator left a flat grey."""
    t = (c[:, 1] - lo[1]) / (hi[1] - lo[1])
    mx, mn = col.max(axis=1), col.min(axis=1)
    return (n[:, 2] > 0.5) & (t > 0.86) & (t < 0.975) & (np.abs(c[:, 0] - (lo[0] + hi[0]) / 2) < 0.4 * (hi[0] - lo[0])) & (mx - mn < 0.12) & (mx > 0.3)


def split_glow(ob, img, piece):
    """Move the glowing faces to plain materials named after build.py's screen and lamp."""
    col, c, n = face_data(ob, img)
    lo, hi = c.min(axis=0), c.max(axis=0)
    masks = {}
    if piece == "monitor":
        masks["screen"] = glass_faces(col, c, n, lo, hi, (0.15, 1.0))
    elif piece == "arcade":
        masks["screen"] = glass_faces(col, c, n, lo, hi, (0.55, 0.86))
        masks["lamp"] = marquee_faces(col, c, n, lo, hi)
    me = ob.data
    for name, mask in masks.items():
        mat = bpy.data.materials.new(name)
        shader = next(nd for nd in mat.node_tree.nodes if nd.type == "BSDF_PRINCIPLED")
        shader.inputs["Metallic"].default_value = 0.0
        me.materials.append(mat)
        slot = len(me.materials) - 1
        for i in np.flatnonzero(mask):
            me.polygons[i].material_index = slot
        print(f"props_ai.py: {piece} {name} {int(mask.sum())} faces")
    me.update()


def tinted(img, hexcolor, name):
    """A copy of the texture with its dominant hue turned to hexcolor: the saturated pixels near that hue take the target's hue and are scaled toward its saturation and value, so the stitching and the brass trim keep their own colours."""
    px = pixels(img).copy()
    rgb = px[:, :, :3]
    mx, mn = rgb.max(axis=2), rgb.min(axis=2)
    d = np.maximum(mx - mn, 1e-6)
    r, g, b = rgb[:, :, 0], rgb[:, :, 1], rgb[:, :, 2]
    hue = np.where(mx == r, ((g - b) / d) % 6, np.where(mx == g, (b - r) / d + 2, (r - g) / d + 4)) / 6
    sat = np.where(mx > 0, (mx - mn) / np.maximum(mx, 1e-6), 0)
    val = mx
    colourful = sat > 0.25
    main = np.median(hue[colourful])
    near = colourful & (np.abs((hue - main + 0.5) % 1 - 0.5) < 0.1)
    tr, tg, tb = (int(hexcolor[i : i + 2], 16) / 255 for i in (0, 2, 4))
    tmx, tmn = max(tr, tg, tb), min(tr, tg, tb)
    th = {tr: ((tg - tb) / (tmx - tmn)) % 6, tg: (tb - tr) / (tmx - tmn) + 2, tb: (tr - tg) / (tmx - tmn) + 4}[tmx] / 6
    ts, tv = (tmx - tmn) / tmx, tmx
    s2 = np.clip(sat * ts / np.median(sat[near]), 0, 1)
    v2 = np.clip(val * tv / np.median(val[near]), 0, 1)
    # Every turned pixel takes the one target hue, so the HSV sector is the same for all of them.
    i = math.floor(th * 6) % 6
    f = th * 6 - math.floor(th * 6)
    p, q, t = v2 * (1 - s2), v2 * (1 - s2 * f), v2 * (1 - s2 * (1 - f))
    out = np.stack([(v2, t, p), (q, v2, p), (p, v2, t), (p, q, v2), (t, p, v2), (v2, p, q)][i], -1)
    rgb[near] = out[near]
    copy = img.copy()
    copy.name = name
    # A copy starts again from the packed 4096 px file, not the scaled pixels.
    copy.scale(*img.size)
    copy.pixels.foreach_set(px.ravel())
    return copy


def mesh_bounds(objs):
    vs = np.concatenate([np.array([tuple(o.matrix_world @ v.co) for v in o.data.vertices]) for o in objs])
    return vs.min(axis=0), vs.max(axis=0)


def place(src, out, w, d, h, opts):
    """Copy the processed piece, then scale it to w x d x h and move its origin as build.py places it."""
    bpy.ops.object.select_all(action="DESELECT")
    ob = src.copy()
    ob.data = src.data.copy()
    ob.name = ob.data.name = out
    bpy.context.scene.collection.objects.link(ob)
    me = ob.data
    co = np.empty(len(me.vertices) * 3, np.float32)
    me.vertices.foreach_get("co", co)
    co = co.reshape(-1, 3)
    # Blender axes: x across, -y the depth toward the front, z the height.
    lo, hi = co.min(axis=0), co.max(axis=0)
    sx, sd, sh = w / (hi[0] - lo[0]), d / (hi[1] - lo[1]), h / (hi[2] - lo[2])
    if opts.get("mirror"):
        co[:, 0] = lo[0] + hi[0] - co[:, 0]
    z = co[:, 2] - lo[2]
    if "seat" in opts:
        frac, seat = opts["seat"]
        src_seat = frac * (hi[2] - lo[2])
        z = np.where(z < src_seat, z * seat / src_seat, seat + (z - src_seat) * (h - seat) / (hi[2] - lo[2] - src_seat))
    else:
        z = z * sh
    x = (co[:, 0] - lo[0]) * sx
    y = (co[:, 1] - lo[1]) * sd
    origin = opts.get("origin", "floor")
    if origin == "foot":
        foot = z < 0.03 * h
        x -= (x[foot].min() + x[foot].max()) / 2
        y -= (y[foot].min() + y[foot].max()) / 2
    else:
        x -= w / 2
        # Blender -y is the game's front: y 0 is the front face, y d the back.
        y -= {"front": 0, "wall": d, "wallfloor": d}.get(origin, d / 2)
    if origin == "wall":
        z -= h / 2
    me.vertices.foreach_set("co", np.stack((x, y, z), 1).ravel())
    if opts.get("mirror"):
        me.flip_normals()
    me.update()
    if "tint" in opts:
        mat = me.materials[0].copy()
        mat.name = out
        tex = next(n for n in mat.node_tree.nodes if n.type == "TEX_IMAGE")
        tex.image = tinted(tex.image, opts["tint"], out)
        me.materials[0] = mat
    parts = [ob]
    # One object per glowing material, its origin at the centre of its bounds; the body keeps the textured faces.
    for slot in range(1, len(me.materials)):
        part = ob.copy()
        part.data = me.copy()
        keep_faces(part.data, slot)
        part.name = part.data.name = me.materials[slot].name
        bpy.context.scene.collection.objects.link(part)
        parts.append(part)
    if len(me.materials) > 1:
        keep_faces(me, 0)
    if opts.get("strip"):
        parts.append(strip(ob, w, h))
    for o in parts[1:]:
        recentre(o)
    for o in parts:
        # Drop the material slots a part no longer uses, so each node carries one primitive.
        used = sorted({p.material_index for p in o.data.polygons})
        mats = [o.data.materials[i] for i in used]
        remap = {old: new for new, old in enumerate(used)}
        for p in o.data.polygons:
            p.material_index = remap[p.material_index]
        o.data.materials.clear()
        for m in mats:
            o.data.materials.append(m)
    return parts


def keep_faces(me, slot):
    bm = bmesh.new()
    bm.from_mesh(me)
    bmesh.ops.delete(bm, geom=[f for f in bm.faces if f.material_index != slot], context="FACES")
    bm.to_mesh(me)
    bm.free()


def strip(body, w, h):
    """props/monitor.cad.yaml's status strip: a screen bar 0.7 of the panel wide and 0.022 high, 0.045 above the panel's lower edge, on the panel's back."""
    me = body.data
    tree = BVHTree.FromPolygons([tuple(v.co) for v in me.vertices], [tuple(p.vertices) for p in me.polygons])
    post = 0.08 * h / 0.42
    y = post + 0.045
    # Cast from behind the panel toward the front either side of the neck; the nearer hit is the panel's back.
    hits = [tree.ray_cast(Vector((sx, 1.0, y)), Vector((0, -1, 0)))[0] for sx in (-0.25 * w, 0.25 * w)]
    back = max(hit.y for hit in hits if hit is not None)
    bm = bmesh.new()
    bmesh.ops.create_cube(bm, size=1.0)
    bmesh.ops.scale(bm, vec=(w * 0.7, 0.004, 0.022), verts=bm.verts)
    bmesh.ops.translate(bm, vec=(0, back + 0.0015, y), verts=bm.verts)
    me = bpy.data.meshes.new("strip")
    bm.to_mesh(me)
    bm.free()
    mat = bpy.data.materials.get("screen") or bpy.data.materials.new("screen")
    me.materials.append(mat)
    ob = bpy.data.objects.new("strip", me)
    bpy.context.scene.collection.objects.link(ob)
    return ob


def recentre(ob):
    lo, hi = mesh_bounds([ob])
    mid = Vector(((lo + hi) / 2).tolist())
    ob.data.transform(Matrix.Translation(-mid))
    ob.location = mid


def export(parts, path):
    bpy.ops.object.select_all(action="DESELECT")
    for o in parts:
        o.select_set(True)
    bpy.ops.export_scene.gltf(
        filepath=path,
        export_format="GLB",
        use_selection=True,
        export_animations=False,
        export_yup=True,
        export_cameras=False,
        export_lights=False,
        export_extras=False,
        export_image_format="JPEG",
        export_jpeg_quality=85,
    )


def read_glb(path):
    data = open(path, "rb").read()
    n = struct.unpack_from("<I", data, 12)[0]
    doc = json.loads(data[20 : 20 + n])
    m = struct.unpack_from("<I", data, 20 + n)[0]
    return doc, bytes(data[28 + n : 28 + n + m])


def write_glb(path, doc, blob):
    js = json.dumps(doc, separators=(",", ":")).encode()
    js += b" " * (-len(js) % 4)
    blob = bytes(blob) + b"\0" * (-len(blob) % 4)
    out = struct.pack("<III", 0x46546C67, 2, 28 + len(js) + len(blob))
    out += struct.pack("<II", len(js), 0x4E4F534A) + js
    out += struct.pack("<II", len(blob), 0x004E4942) + blob
    open(path, "wb").write(out)


def tidy(path, rec):
    """Pin the generator string, and mark the textured material double-sided where the generator left holes in thin panels (the bookcase's back, the vending machine's glass) that would otherwise show the floor through them."""
    doc, blob = read_glb(path)
    doc["asset"] = {"version": "2.0", "generator": "props_ai.py"}
    for m in doc.get("materials", []):
        if m.get("name") in ("screen", "lamp"):
            m.pop("doubleSided", None)
        elif rec.get("double"):
            m["doubleSided"] = True
    write_glb(path, doc, blob)
    tris = sum(doc["accessors"][p["indices"]]["count"] // 3 for mesh in doc["meshes"] for p in mesh["primitives"])
    print(f"props_ai.py: wrote {os.path.relpath(path, HERE)} {os.path.getsize(path)} bytes, {tris} triangles")


def main():
    argv = sys.argv[sys.argv.index("--") + 1 :]
    if not argv:
        sys.exit("usage: Blender -b -P props_ai.py -- <assets dir> [piece ...]")
    assets, wanted = argv[0], argv[1:] or list(PIECES)
    os.makedirs(DEST, exist_ok=True)
    for piece in wanted:
        rec = PIECES[piece]
        src = os.path.join(assets, piece, piece + "-ai.glb")
        check_source(src, rec)
        ob = import_mesh(src, piece, rec.get("turn", 0))
        decimate(ob, rec["faces"], rec.get("angle", 40))
        img = material(ob, rec)
        split_glow(ob, img, piece)
        ob.name = ob.data.name = piece + "_source"
        ob.hide_set(True)
        for out, (p, w, d, h, opts) in OUTPUTS.items():
            if p != piece:
                continue
            parts = place(ob, out, w, d, h, opts)
            path = os.path.join(DEST, out + ".glb")
            export(parts, path)
            tidy(path, rec)
            for o in parts:
                bpy.data.objects.remove(o)


main()
