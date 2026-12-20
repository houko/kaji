"""Rig a generated character mesh for the studio: Blender 5.2 -b -P rig.py -- <name> <src.glb> <out.glb> [staff].

The current chibi cast uses chibi.py with the helpers below. For the original cast the source is one textured mesh without a skeleton. The output is the same mesh decimated to FACES triangles, scaled to the cast's height and skinned to joint nodes with the names, hierarchy and rest translations cast.py gives its rigid characters, so pose.go poses it unchanged: every joint node has an identity rest rotation and sits at the pivot of the matching cast.py part.

This file holds the shared machinery: import and weld, fit, bone heat, decimation, weight filling, loose-part copying, smoothing and normalisation, the forearm turn, the settle warp, the material split, export, the GLB rewrite and validation. Everything character-specific lives in a config module, rig/<name>.py next to this file, loaded by the name on the command line. A config defines:

- SOURCE: the generated mesh it was tuned on (file, bytes, sha256, about, where). rig.py refuses a source whose size or SHA-256 differs, so the committed GLB always matches a recorded input.
- TOP, SOLE: the height the mesh is scaled to, from cast.py's rigid character.
- JOINTS: name -> (pivot, parent) for exactly the joints in CAST_JOINTS below, with coat the root.
- BONES: name -> (head or None, tail) for the bone heat armature; a None head starts at the joint's pivot.
- HEAT: "whole" or "parts", how bind() runs bone heat (see bind()).
- FIT: the feet and thigh bands fit() centres the body on.
- FOREARM_TURN: radians straighten() turns each forearm inward about its cuff pivot.
- LEG_TUCK: how far straighten() shears each leg inward per metre below its hip pivot (0 leaves the legs as generated).
- SETTLE: the parameters of settle()'s warp (see settle()).
- layers(L): the colour and position rules that reassign layered cloth and hair. L carries the mesh in game space (x, y, z), its texture colour (r, g, b, col), the bone heat weights W (edit in place) with joint indices J, the connected components (comp, labels, sizes, main), the one-ring nbrs, and helpers vote(), near() and smoothstep(). It returns the masks cape (double-sided material), face (unlit material), fixed (vertices whose weights are final; every other vertex copies the nearest fixed one), smooth (where the smoothing pass may blend) and settle (what settle() draws in). models/rig/mira.py is the reference.

Only the legacy, pre-showcase meshes described below are external. The current cast and its checksums live in assets/studio. They are kept with the concept images in the studio-anime-cast task's screenshot folder on the developer machine, then the shared data disk:

- mira: screenshots/kaji/studio-anime-cast/concept/mira-ai.glb (rigged, committed as mira.glb).
- ken, luna, ceo, scout, pilot, maker: screenshots/kaji/studio-anime-cast/assets/<name>/<name>-ai.glb, beside that character's concept turnaround and sheet.png. Each config is tuned against its own mesh.

The output is deterministic for a given source and config, so a rebuild can be checked byte for byte against the committed GLB. To rebuild after changing a config, the weights or the materials:

1. /Applications/Blender.app/Contents/MacOS/Blender -b -P rig.py -- <name> <path>/<name>-ai.glb <name>.glb (Blender 5.2; build.py never runs this file, and Blender is not on PATH on macOS). For a staff model (every character but the CEO) run it again with staff and <name>_staff.glb as the output: the same rig collapsed to STAFF_FACES triangles with a STAFF_TEXTURE texture, which office.scene.yaml gives the staff pool.
2. python3 build.py --skyport. cast.py keeps any character GLB that has a skin instead of rebuilding it rigid, and build.py renders the party portrait (motion/art/party-<name>.png) from the rigged file.
"""

import hashlib
import importlib.util
import json
import math
import os
import struct
import sys
from types import SimpleNamespace

import bmesh
import bpy
import numpy as np
from mathutils import Vector
from mathutils.kdtree import KDTree

# Coordinates in this file match the game (+Y up, +Z forward); g2b converts them to Blender's (+Z up, -Y forward).
TEXTURE = 1024  # largest texture edge in the output
FACES = 7000  # triangles after decimation; the sources have about 21,000
# The staff pool's copy (the staff argument): up to eleven instances of each staff model fill the other rooms at once, and the engine skins every visible one on the CPU each frame, so they get a coarser mesh and a smaller texture. At office distances the difference does not show; the current room's cast keeps the full model.
STAFF_FACES = 2500
STAFF_TEXTURE = 512

# The joints pose.go drives (jointNames) plus the coat root, as cast.py names its rigid parts. Every config rigs exactly these.
CAST_JOINTS = {"coat", "legL", "bootL", "legR", "bootR", "armL", "cuffL", "armR", "cuffR", "head", "mantle", "sashL", "sashR"}


def g2b(p):
    return Vector((p[0], -p[2], p[1]))


def b2g(v):
    return (v.x, v.z, -v.y)


def smoothstep(a, b, x):
    t = np.clip((x - a) / (b - a), 0.0, 1.0)
    return t * t * (3 - 2 * t)


def import_mesh(src):
    bpy.ops.wm.read_factory_settings(use_empty=True)
    bpy.ops.import_scene.gltf(filepath=src)
    meshes = [o for o in bpy.context.scene.objects if o.type == "MESH"]
    if len(meshes) != 1:
        sys.exit(f"rig.py: expected one mesh in {src}, found {len(meshes)}")
    ob = meshes[0]
    ob.name = ob.data.name = "body"
    bpy.context.view_layer.objects.active = ob
    ob.select_set(True)
    bpy.ops.object.transform_apply(location=True, rotation=True, scale=True)
    # The generator splits vertices along UV seams. Weld them so the weights stay continuous across seams; the UVs live on the face corners and survive.
    bm = bmesh.new()
    bm.from_mesh(ob.data)
    bmesh.ops.remove_doubles(bm, verts=bm.verts, dist=1e-6)
    bm.to_mesh(ob.data)
    bm.free()
    return ob


def decimate(ob, faces=FACES):
    """Collapse the mesh to faces triangles after bone heat, which finds no solution on the collapsed surface, and before weights(), so the layer rules and the smoothing work on the topology that ships; the collapse carries the heat weights along. The studio skins every visible character on the CPU each frame, base mesh first (game scenemodel renderer_skin.go), so the vertex count is the cost; LODs would add to it, not replace it. The generator's normals go with the old topology: the decimated mesh is shaded smooth."""
    bpy.ops.object.select_all(action="DESELECT")
    ob.select_set(True)
    bpy.context.view_layer.objects.active = ob
    bpy.ops.mesh.customdata_custom_splitnormals_clear()
    before = len(ob.data.polygons)
    mod = ob.modifiers.new("decimate", "DECIMATE")
    mod.decimate_type = "COLLAPSE"
    mod.ratio = faces / before
    mod.use_collapse_triangulate = True
    bpy.ops.object.modifier_move_to_index(modifier=mod.name, index=0)
    bpy.ops.object.modifier_apply(modifier=mod.name)
    bpy.ops.object.shade_smooth()
    print(f"rig.py: decimated {before} to {len(ob.data.polygons)} triangles, {len(ob.data.vertices)} vertices")


def fit(ob, cfg):
    """Scale the mesh to the config's height with the soles on the floor, the feet centred on X and the thighs centred on Z."""
    TOP, SOLE, F = cfg.TOP, cfg.SOLE, cfg.FIT
    lo, hi = F["thighs"]
    vs = ob.data.vertices
    ys = [v.co.z for v in vs]
    s = (TOP - SOLE) / (max(ys) - min(ys))
    lift = SOLE - min(ys) * s
    for v in vs:
        v.co = v.co * s
        v.co.z += lift
    feet = [v.co.x for v in vs if v.co.z < F["feet"]]
    dx = -(min(feet) + max(feet)) / 2
    thighs = [-v.co.y for v in vs if lo < v.co.z < hi and abs(v.co.x + dx) < F["thigh_x"] and -v.co.y > F["thigh_z"]]
    dz = -(min(thighs) + max(thighs)) / 2
    for v in vs:
        v.co.x += dx
        v.co.y -= dz
    ob.data.update()
    print(f"rig.py: scale {s:.4f}, shift x {dx:+.4f} z {dz:+.4f}")


def armature(cfg):
    """One bone per joint, placed along the body part it moves (the config's BONES) so bone heat follows the anatomy. Neither the bone positions nor their orientations reach the GLB: normalize_joints() puts every joint node at its JOINTS pivot with an identity rest rotation."""
    data = bpy.data.armatures.new("rig")
    rig = bpy.data.objects.new("rig", data)
    bpy.context.scene.collection.objects.link(rig)
    bpy.context.view_layer.objects.active = rig
    bpy.ops.object.mode_set(mode="EDIT")
    for name, (pivot, parent) in cfg.JOINTS.items():
        b = data.edit_bones.new(name)
        head, tail = cfg.BONES[name]
        b.head = g2b(head or pivot)
        b.tail = g2b(tail)
        if parent:
            b.parent = data.edit_bones[parent]
    bpy.ops.object.mode_set(mode="OBJECT")
    return rig


def bind(ob, rig, cfg):
    """Bone heat. HEAT "whole" binds the mesh in one solve. Bone heat blocks each vertex's view of the bones with the whole mesh, so a part enclosed by another (a body under a coat) sees no bone, and if any part's system is singular Blender fails every bone ("failed to find solution"), leaving the mesh unweighted. HEAT "parts" binds each connected part on its own and joins them back; the vertex order changes, deterministically."""
    parts = [ob]
    if cfg.HEAT == "parts":
        bpy.ops.object.select_all(action="DESELECT")
        ob.select_set(True)
        bpy.context.view_layer.objects.active = ob
        bpy.ops.object.mode_set(mode="EDIT")
        bpy.ops.mesh.select_all(action="SELECT")
        bpy.ops.mesh.separate(type="LOOSE")
        bpy.ops.object.mode_set(mode="OBJECT")
        parts = sorted((o for o in bpy.context.scene.objects if o.type == "MESH"), key=lambda o: o.name)
    elif cfg.HEAT != "whole":
        sys.exit(f"rig.py: HEAT must be whole or parts, not {cfg.HEAT!r}")
    for part in parts:
        bpy.ops.object.select_all(action="DESELECT")
        part.select_set(True)
        rig.select_set(True)
        bpy.context.view_layer.objects.active = rig
        bpy.ops.object.parent_set(type="ARMATURE_AUTO")
    if len(parts) > 1:
        bpy.ops.object.select_all(action="DESELECT")
        for part in parts:
            part.select_set(True)
        bpy.context.view_layer.objects.active = ob
        bpy.ops.object.join()
    missing = [n for n in cfg.JOINTS if n not in ob.vertex_groups]
    for n in missing:
        ob.vertex_groups.new(name=n)
    print("rig.py: bone heat left", sum(1 for v in ob.data.vertices if not v.groups), "vertices unweighted")


def base_colors(ob):
    """The base colour texture's sRGB colour at each vertex, averaged over its face corners."""
    me = ob.data
    shader = next(n for n in me.materials[0].node_tree.nodes if n.type == "BSDF_PRINCIPLED")
    img = shader.inputs["Base Color"].links[0].from_node.image
    w, h = img.size
    px = np.empty(w * h * 4, np.float32)
    img.pixels.foreach_get(px)
    px = px.reshape(h, w, 4)[:, :, :3]
    uv = np.empty(len(me.loops) * 2, np.float32)
    me.uv_layers.active.data.foreach_get("uv", uv)
    uv = uv.reshape(-1, 2)
    corner = np.empty(len(me.loops), np.int32)
    me.loops.foreach_get("vertex_index", corner)
    ix = np.clip((uv[:, 0] % 1) * w, 0, w - 1).astype(int)
    iy = np.clip((uv[:, 1] % 1) * h, 0, h - 1).astype(int)
    col = np.zeros((len(me.vertices), 3))
    np.add.at(col, corner, px[iy, ix])
    return col / np.maximum(np.bincount(corner, minlength=len(me.vertices)), 1)[:, None]


def components(edges, n):
    parent = np.arange(n)

    def find(a):
        while parent[a] != a:
            parent[a] = parent[parent[a]]
            a = parent[a]
        return a

    for a, b in edges:
        ra, rb = find(a), find(b)
        if ra != rb:
            parent[ra] = rb
    return np.array([find(i) for i in range(n)])


def weights(ob, cfg):
    """Read bone heat's weights, fill the vertices it missed from their neighbours, let the config's layers() reassign the layers heat cannot tell apart, copy every loose vertex layers() left out of fixed from the nearest fixed vertex, smooth the seams, keep at most four influences and write the vertex groups back. Then straighten the forearms and settle the loose layers."""
    me = ob.data
    n = len(me.vertices)
    names = list(cfg.JOINTS)
    J = {k: i for i, k in enumerate(names)}
    gi = {g.index: J[g.name] for g in ob.vertex_groups if g.name in J}
    W = np.zeros((n, len(names)))
    for v in me.vertices:
        for g in v.groups:
            if g.group in gi:
                W[v.index, gi[g.group]] = g.weight
    P = np.array([b2g(v.co) for v in me.vertices])
    x, y, z = P.T
    col = base_colors(ob)
    r, g, b = col.T
    edges = np.empty(len(me.edges) * 2, np.int32)
    me.edges.foreach_get("vertices", edges)
    edges = edges.reshape(-1, 2)
    nbrs = [[] for _ in range(n)]
    for a, c in edges:
        nbrs[a].append(c)
        nbrs[c].append(a)
    comp = components(edges, n)
    labels, sizes = np.unique(comp, return_counts=True)
    main = comp == labels[sizes.argmax()]
    # Vertices heat missed take their neighbours' weights.
    for _ in range(50):
        empty = (W.sum(1) == 0).nonzero()[0]
        if not len(empty):
            break
        for i in empty:
            nb = [c for c in nbrs[i] if W[c].sum() > 0]
            if nb:
                W[i] = W[nb].mean(0)

    def vote(mask, within, rounds=2):
        # Majority vote over the one-ring, so texture noise does not leave stray vertices in or out of a layer.
        for _ in range(rounds):
            share = np.array([mask[nb].mean() if nb else mask[i] for i, nb in enumerate(nbrs)])
            mask = within & ((share > 0.5) | (mask & (share == 0.5)))
        return mask

    def near(hexes, tol):
        # Vertices whose texture colour lies within tol (sRGB, 0..1, Euclidean) of any of the "rrggbb" colours.
        out = np.zeros(n, bool)
        for h in hexes:
            ref = np.array([int(h[i : i + 2], 16) / 255 for i in (0, 2, 4)])
            out |= np.linalg.norm(col - ref, axis=1) < tol
        return out

    # layers() edits W in place and returns its masks; see models/rig/mira.py for the contract.
    L = SimpleNamespace(n=n, W=W, J=J, x=x, y=y, z=z, r=r, g=g, b=b, col=col, main=main, comp=comp, labels=labels, sizes=sizes, nbrs=nbrs, vote=vote, near=near, smoothstep=smoothstep)
    out = cfg.layers(L)
    missing = {"cape", "face", "fixed", "smooth", "settle"} - set(out)
    if missing:
        sys.exit(f"rig.py: layers() returned no {sorted(missing)}")
    if not out["face"].any():
        sys.exit("rig.py: layers() found no face; the unlit face material needs at least one triangle")
    fixed = out["fixed"]
    near_ = fixed.nonzero()[0]
    kd = KDTree(len(near_))
    for k, i in enumerate(near_):
        kd.insert(me.vertices[i].co, k)
    kd.balance()
    for i in (~fixed).nonzero()[0]:
        W[i] = W[near_[kd.find(me.vertices[i].co)[1]]]
    # A light smoothing pass over the body blends the seams the rules leave, without crossing between loose parts.
    smooth = out["smooth"]
    for _ in range(2):
        avg = np.array([W[nb].mean(0) if nb else W[i] for i, nb in enumerate(nbrs)])
        W[smooth] = 0.5 * W[smooth] + 0.5 * avg[smooth]
    # At most four influences, normalised, nothing below 1 %.
    order = np.argsort(-W, axis=1)
    W[np.arange(n)[:, None], order[:, 4:]] = 0
    W[W < 0.01] = 0
    bare = int((W.sum(1) == 0).sum())
    if bare:
        sys.exit(f"rig.py: {bare} vertices have no weight left; bone heat probably failed (try HEAT = \"parts\") or layers() cleared them")
    W /= W.sum(1, keepdims=True)
    for grp in list(ob.vertex_groups):
        ob.vertex_groups.remove(grp)
    groups = [ob.vertex_groups.new(name=k) for k in names]
    for i in range(n):
        for j in W[i].nonzero()[0]:
            groups[j].add([i], float(W[i, j]), "REPLACE")
    straighten(ob, W, J, cfg)
    settle(ob, out["settle"], cfg.SETTLE)
    return out["cape"], out["face"]


def straighten(ob, W, J, cfg):
    """The generated pose flares the forearms out from the elbows, where cast.py hangs the hands under them (pose.go's typing and seated poses aim the hands from there). Turn each forearm the config's FOREARM_TURN radians inward about its cuff pivot by its cuff weight, as the skin would pose it, and make that the rest shape. Then tuck the legs in by the config's LEG_TUCK."""
    angle = cfg.FOREARM_TURN
    me = ob.data
    P = np.array([b2g(v.co) for v in me.vertices])
    corner = np.empty(len(me.loops), np.int32)
    me.loops.foreach_get("vertex_index", corner)
    N = np.array([b2g(c.vector) for c in me.corner_normals])
    for side, sign in (("L", 1), ("R", -1)):
        w = W[:, J["cuff" + side]]
        c, s = math.cos(sign * angle), math.sin(sign * angle)
        e = np.array(cfg.JOINTS["cuff" + side][0])

        def turn(v):
            return np.stack([v[:, 0] * c - v[:, 1] * s, v[:, 0] * s + v[:, 1] * c, v[:, 2]], 1)

        P += w[:, None] * (turn(P - e) + e - P)
        wc = w[corner][:, None]
        N += wc * (turn(N) - N)
    # Some generated stances plant the feet wider than cast.py, which stands them under the hip pivots. Shear each leg inward below its hip pivot by its leg plus boot weight, LEG_TUCK per metre of drop, and turn its normals by the shear angle times that weight. A shear keeps the soles flat on the floor, where a turn about the hip would tilt each foot and sink its inner edge.
    if cfg.LEG_TUCK:
        for side, sign in (("L", 1), ("R", -1)):
            w = W[:, J["leg" + side]] + W[:, J["boot" + side]]
            hip = cfg.JOINTS["leg" + side][0][1]
            P[:, 0] += sign * cfg.LEG_TUCK * w * np.maximum(hip - P[:, 1], 0)
            a = sign * math.atan(cfg.LEG_TUCK) * w[corner]
            c, s = np.cos(a), np.sin(a)
            N = np.stack([N[:, 0] * c - N[:, 1] * s, N[:, 0] * s + N[:, 1] * c, N[:, 2]], 1)
    # The collapse leaves a few zero-area triangles whose corner normals are zero; they stay pointing up rather than turning into NaN.
    length = np.linalg.norm(N, axis=1, keepdims=True)
    N = np.where(length > 1e-9, N / np.maximum(length, 1e-9), (0.0, 1.0, 0.0))
    for v, p in zip(me.vertices, P):
        v.co = g2b(p)
    me.normals_split_custom_set([tuple(g2b(n)) for n in N])
    me.update()


def settle(ob, loose, p):
    """The generator blows capes and long hair out to the side and back (Mira's up to 0.7 m from the spine at knee height): from above that reads as a flap off the shoulder, and seated it stands out behind the chair. Draw the loose layers back toward the body below the shoulders, more the lower they hang, with one warp so the hair stays in front of the cape. p is the config's SETTLE."""
    me = ob.data
    P = np.array([b2g(v.co) for v in me.vertices])
    x, y, z = P[loose].T
    s = smoothstep(p["top"], p["bottom"], y)
    # Only what hangs behind the arms moves sideways; the hair beside them stays clear of the sleeves.
    arms = p["arms"]
    side = np.maximum(np.abs(x) - arms, 0)
    x = np.sign(x) * (np.minimum(np.abs(x), arms) + side * (1 - p["pull"] * s * smoothstep(*p["behind"], z)))
    back = np.minimum(z + p["back"], 0)
    z = z - back * p["fold"] * s
    P[loose] = np.stack([x, y, z], 1)
    for i in loose.nonzero()[0]:
        me.vertices[i].co = g2b(P[i])
    me.update()


def split(ob, cape, face):
    """Give the face and the cape their own copies of the material. The face is unlit (normalize_joints() adds KHR_materials_unlit), as cast.py's painted faces are: cel shading cut the generated face's uneven normals into a hard light band across it. The cape is double-sided, so its inner side shows where the wind turned it toward the camera instead of leaving a one-sided sliver."""
    me = ob.data
    body = me.materials[0]
    body.use_backface_culling = True
    for name, mask, culled in (("face", face, True), ("cape", cape, False)):
        mat = body.copy()
        mat.name = name
        mat.use_backface_culling = culled
        me.materials.append(mat)
        slot = len(me.materials) - 1
        for poly in me.polygons:
            if sum(mask[v] for v in poly.vertices) >= 2:
                poly.material_index = slot
    me.update()


def materials(ob, texture):
    """Keep only the base colour map, at most texture pixels on a side. Textured skinned parts are toon-lit (officescene.go shadeCast), and a fully metallic factor without its metallic-roughness map would make the cloth look like a mirror under both kiln's lights and the studio's, so that map goes. The normal map goes too: toon shading never samples it, yet a material with one makes the engine generate tangents and skin them every frame on every instance."""
    images = set()
    for mat in ob.data.materials:
        tree = mat.node_tree
        shader = next(n for n in tree.nodes if n.type == "BSDF_PRINCIPLED")
        # Solid enamel and jewelry have their own finish and no painted lighting to strip.
        if not shader.inputs["Base Color"].is_linked:
            continue
        for name in ("Metallic", "Roughness", "Normal"):
            for link in list(shader.inputs[name].links):
                tree.links.remove(link)
        shader.inputs["Metallic"].default_value = 0.0
        shader.inputs["Roughness"].default_value = 0.8
        for n in [n for n in tree.nodes if n.type == "NORMAL_MAP"]:
            tree.nodes.remove(n)
        used = {n.image for n in tree.nodes if n.type == "TEX_IMAGE" and n.image and any(l.to_node == shader for o in n.outputs for l in o.links)}
        for n in [n for n in tree.nodes if n.type == "TEX_IMAGE" and n.image not in used]:
            tree.nodes.remove(n)
        images |= used
    for img in images:
        if max(img.size) > texture:
            img.scale(texture, texture)
        print(f"rig.py: texture {img.name} {tuple(img.size)}")


def reduce(ob, faces):
    """Collapse the finished mesh again, to faces triangles, for the staff copy. It runs after weights() and split(), so the layer rules and the material split are the full model's: the collapse carries the vertex groups and each face's material along, and the export keeps the four strongest influences per vertex, normalised. straighten()'s custom normals only turned the smooth normals with the forearms and legs, so they are dropped and the collapsed mesh is shaded smooth from its own shape."""
    bpy.ops.object.select_all(action="DESELECT")
    ob.select_set(True)
    bpy.context.view_layer.objects.active = ob
    bpy.ops.mesh.customdata_custom_splitnormals_clear()
    before = len(ob.data.polygons)
    # An even collapse takes the face down with the rest, and the eyes and mouth painted on it then stretch across a handful of triangles. Hold the face material's vertices out of it with the modifier's inverted vertex group: in Blender 5.2 the collapse then leaves every face triangle as it is (Luna keeps all 665), and the rest of the body pays for them. The body cannot go much lower than that: asked for 1,500 triangles, Luna's collapse stops near 2,000 with the dress and sleeves already torn into slivers, so STAFF_FACES stays at 2,500.
    me = ob.data
    slot = next(i for i, m in enumerate(me.materials) if m.name == "face")
    held = sorted({v for poly in me.polygons if poly.material_index == slot for v in poly.vertices})
    ob.vertex_groups.new(name="staff_face").add(held, 1.0, "REPLACE")
    mod = ob.modifiers.new("reduce", "DECIMATE")
    mod.decimate_type = "COLLAPSE"
    mod.ratio = faces / before
    mod.use_collapse_triangulate = True
    mod.vertex_group = "staff_face"
    mod.invert_vertex_group = True
    bpy.ops.object.modifier_move_to_index(modifier=mod.name, index=0)
    bpy.ops.object.modifier_apply(modifier=mod.name)
    bpy.ops.object.shade_smooth()
    # The helper group must not reach the export as a fourteenth joint influence. Look it up by name: applying the modifier rebuilt the mesh, so a reference taken before it is stale.
    ob.vertex_groups.remove(ob.vertex_groups["staff_face"])
    face = sum(1 for poly in ob.data.polygons if poly.material_index == slot)
    print(f"rig.py: staff copy reduced {before} to {len(ob.data.polygons)} triangles ({face} face), {len(ob.data.vertices)} vertices")


def export(ob, path, texture):
    materials(ob, texture)
    bpy.ops.object.select_all(action="SELECT")
    bpy.ops.export_scene.gltf(
        filepath=path,
        export_format="GLB",
        export_animations=False,
        export_yup=True,
        export_cameras=False,
        export_lights=False,
        export_skins=True,
        export_def_bones=False,
        export_all_influences=False,
        export_image_format="JPEG",
        export_jpeg_quality=95,
    )


def read_glb(path):
    data = open(path, "rb").read()
    n = struct.unpack_from("<I", data, 12)[0]
    doc = json.loads(data[20 : 20 + n])
    m = struct.unpack_from("<I", data, 20 + n)[0]
    return doc, bytearray(data[28 + n : 28 + n + m])


def write_glb(path, doc, blob):
    js = json.dumps(doc, separators=(",", ":")).encode()
    js += b" " * (-len(js) % 4)
    blob = bytes(blob) + b"\0" * (-len(blob) % 4)
    out = struct.pack("<III", 0x46546C67, 2, 28 + len(js) + len(blob))
    out += struct.pack("<II", len(js), 0x4E4F534A) + js
    out += struct.pack("<II", len(blob), 0x004E4942) + blob
    open(path, "wb").write(out)


def normalize_joints(path, cfg):
    """Mark the face material unlit. Give every joint node an identity rest rotation and unit scale, translate it by the pivot offset from its parent, and rewrite the inverse bind matrices to match. The skinned mesh and the armature node are left at the identity, so the mesh's vertices are its bind pose."""
    JOINTS = cfg.JOINTS
    doc, blob = read_glb(path)
    nodes = doc["nodes"]
    (skin,) = doc["skins"]
    names = [nodes[j]["name"] for j in skin["joints"]]
    if sorted(names) != sorted(JOINTS):
        sys.exit(f"rig.py: exported joints {names}")
    for i, n in enumerate(nodes):
        if i in skin["joints"]:
            pivot, parent = JOINTS[n["name"]]
            base = JOINTS[parent][0] if parent else (0, 0, 0)
            n.pop("rotation", None)
            n.pop("scale", None)
            n.pop("matrix", None)
            t = [round(a - b, 6) for a, b in zip(pivot, base)]
            if any(t):
                n["translation"] = t
            else:
                n.pop("translation", None)
        elif "mesh" in n or "children" in n:
            # The mesh node and the armature node: their transforms must already be the identity, or the vertices would not be in bind space.
            for k, ident in (("translation", [0, 0, 0]), ("rotation", [0, 0, 0, 1]), ("scale", [1, 1, 1])):
                if k in n and any(abs(a - b) > 1e-6 for a, b in zip(n[k], ident)):
                    sys.exit(f"rig.py: node {n.get('name')} has {k} {n[k]}")
                n.pop(k, None)
    skin["skeleton"] = next(j for j in skin["joints"] if JOINTS[nodes[j]["name"]][1] is None)
    acc = doc["accessors"][skin["inverseBindMatrices"]]
    view = doc["bufferViews"][acc["bufferView"]]
    off = view.get("byteOffset", 0) + acc.get("byteOffset", 0)
    for k, j in enumerate(skin["joints"]):
        x, y, z = JOINTS[nodes[j]["name"]][0]
        struct.pack_into("<16f", blob, off + 64 * k, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, -x, -y, -z, 1)
    # Blender exports no unlit flag for a Principled material; split() named the face material for this.
    (face,) = [m for m in doc["materials"] if m.get("name") == "face"]
    face.setdefault("extensions", {})["KHR_materials_unlit"] = {}
    used = doc.setdefault("extensionsUsed", [])
    if "KHR_materials_unlit" not in used:
        used.append("KHR_materials_unlit")
    write_glb(path, doc, blob)


def load_config(name):
    """Load rig/<name>.py next to this file and check it against the cast's joints."""
    path = os.path.join(os.path.dirname(os.path.abspath(__file__)), "rig", name + ".py")
    if not os.path.isfile(path):
        sys.exit(f"rig.py: no config {path}")
    sys.dont_write_bytecode = True  # keep __pycache__ out of the source tree
    spec = importlib.util.spec_from_file_location("rig_" + name, path)
    cfg = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(cfg)
    for attr in ("SOURCE", "TOP", "SOLE", "JOINTS", "BONES", "HEAT", "FIT", "FOREARM_TURN", "LEG_TUCK", "SETTLE", "layers"):
        if not hasattr(cfg, attr):
            sys.exit(f"rig.py: {path} defines no {attr}")
    if set(cfg.JOINTS) != CAST_JOINTS or set(cfg.BONES) != CAST_JOINTS:
        sys.exit(f"rig.py: {path} must rig exactly {sorted(CAST_JOINTS)}")
    roots = [k for k, (_, parent) in cfg.JOINTS.items() if parent is None]
    if roots != ["coat"] or any(parent not in (None, *cfg.JOINTS) for _, parent in cfg.JOINTS.values()):
        sys.exit(f"rig.py: {path} must hang every joint from coat, the one root")
    return cfg


def check_source(src, record):
    """The config was tuned on one generated mesh; refuse any other, so the committed GLB always matches its recorded input."""
    data = open(src, "rb").read()
    digest = hashlib.sha256(data).hexdigest()
    if len(data) != record["bytes"] or digest != record["sha256"]:
        sys.exit(f"rig.py: {src} is {len(data)} bytes, SHA-256 {digest}; the config records {record['file']}, {record['bytes']} bytes, SHA-256 {record['sha256']}. Update SOURCE if the mesh was regenerated on purpose.")


def main():
    argv = sys.argv[sys.argv.index("--") + 1 :]
    if len(argv) not in (3, 4) or argv[3:] not in ([], ["staff"]):
        sys.exit("usage: Blender -b -P rig.py -- <name> <src.glb> <out.glb> [staff]")
    name, src, dst = argv[:3]
    staff = argv[3:] == ["staff"]
    cfg = load_config(name)
    check_source(src, cfg.SOURCE)
    ob = import_mesh(src)
    fit(ob, cfg)
    rig = armature(cfg)
    bind(ob, rig, cfg)
    decimate(ob)
    cape, face = weights(ob, cfg)
    split(ob, cape, face)
    if staff:
        reduce(ob, STAFF_FACES)
    export(ob, dst, STAFF_TEXTURE if staff else TEXTURE)
    normalize_joints(dst, cfg)


if __name__ == "__main__":
    main()
