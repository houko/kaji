"""Build the Studio cast with Blender 5.2: blender -b --python-exit-code 1 -P chibi.py -- <Showcase/GLB> <output-directory> [role]."""

import math
import sys
from pathlib import Path

import bmesh
import bpy
import numpy as np
from mathutils import Matrix
from mathutils.bvhtree import BVHTree

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import rig

# Hunyuan showcase meshes, with the baked Blender adjustments. Keep the high resolution inputs outside the application.
SOURCES = {
    "mira": ("01-Tide.glb", 21064256, "adf54be51e87945dc32cd031825bf7829c8fec8c13101d3a137778acd939093d"),
    "scout": ("02-Marigold.glb", 19173096, "b1e419469e757f6db70aaf97dde41b713f3c731bc282309e3ddc405427f17cdb"),
    "luna": ("03-Frost.glb", 19703332, "deae1a78fb70ee7616d64ff816101722c99e831b8434d5d37bb1ec9b9bbe9ee1"),
    "maker": ("04-Nova.glb", 23508540, "84660588b7f0fcd946077e775dc3571fa14d7c13b702e393f80180a6f90c0944"),
    "pilot": ("05-Eclipse.glb", 21254168, "4a5b13969bf771f7cf719fa570bc30a39c1d106e2f421e469e490707bba02679"),
    "ceo": ("06-Moon.glb", 19821632, "9b109c5e24582fb4ac4fce320b1697e31efaa2727a9878364d4233eb9dde73b0"),
    "ken": ("07-Coral.glb", 20003040, "a6e4ff4cbfe758912c2b816193d6f3f8d36ce121645d40343d782595a33e439e"),
}

# Centre of support in the 1.9 m reference frame (X, Z), chin height and front of the cheek. The bounding box also includes the hair, trailing skirts and props.
LANDMARKS = {
    "mira": (0, .18, 1.10, .26),
    "scout": (.02, .15, 1.13, .15),
    "luna": (.03, .32, 1.00, .21),
    "maker": (.075, -.02, 1.10, .22),
    "pilot": (.14, -.10, 1.00, .27),
    "ceo": (0, .115, 1.10, .24),
    "ken": (.02, -.18, 1.13, .28),
}


def skin(ob, role, cfg):
    dx, dz, chin, cheek = LANDMARKS[role]
    points = np.array([rig.b2g(v.co) for v in ob.data.vertices])
    x, y, z = points.T
    y -= y.min()
    points *= 1.9 / y.max()
    x -= dx
    z -= dz
    # Keep the established arm and hip pivots for the desk and walk cycles. The larger head rotates about the collar.
    cfg.JOINTS["head"] = ((0, chin + .02, 0), "coat")
    armature = rig.armature(cfg)
    step = rig.smoothstep
    side = np.abs(x)
    # The pole and axe are a single rigid prop, including the top that extends past the hair.
    pole = (role == "pilot") & (x < -.36) & (z > .03)
    head = step(chin - .09, chin + .1, y) * ~pole
    face = (y > chin) & (y < chin + .50) & (side < .32) & (z > cheek - .15) & ~pole
    # Long hair sits outside the sleeves and behind the shoulders. Fade its motion into the back panel, away from the knees.
    hair = step(.08, -.25, z) * step(.18, .46, y)
    if role in ("mira", "scout", "maker"):
        hair = np.maximum(hair, step(.29, .44, side) * step(.26, .55, y))
    back = .68 * hair * (1 - head) * ~pole
    free = (1 - head - back) * ~pole
    # Skirts bridge both thighs. A narrow blend down the middle lets the two legs advance independently below the hem.
    hem = {"ceo": .5, "maker": .6, "ken": .48, "mira": .22, "scout": .14, "luna": .10, "pilot": .18}[role]
    right = step(-.03, .03, x)
    knee = step(.60, .39, y)
    legs = free * step(.86, .55, y)
    cloth = step(hem - .05, hem + .12, y)
    if role in ("luna", "pilot"):
        cloth = np.maximum(cloth, step(.1, .24, side))
    stride = right * (1 - cloth) + step(-.38, .38, x) * cloth
    # The showcase poses already hold a prop or reach forward. Limit the arm swing so both hands stay with the prop.
    sleeve = step(.08, .22, side) * step(.50, .33, side) * step(.64, .83, y)
    arms = (free - legs) * sleeve * (.48 if role in ("maker", "ken") else .23)
    cuff = step(1.11, .87, y)
    weights = {"head": head, "mantle": back, "coat": 1 - head - back - legs - arms}
    for suffix, foot, hand in [("L", 1 - stride, 1 - right), ("R", stride, right)]:
        weights["boot" + suffix] = legs * foot * knee
        weights["leg" + suffix] = legs * foot * (1 - knee)
        weights["arm" + suffix] = arms * hand * (1 - cuff)
        weights["cuff" + suffix] = arms * hand * cuff
    points *= (cfg.TOP - cfg.SOLE) / 1.9
    y += cfg.SOLE
    for v, p in zip(ob.data.vertices, points):
        v.co = rig.g2b(p)
    for name, values in weights.items():
        group = ob.vertex_groups.new(name=name)
        for i in np.flatnonzero(values > .0001):
            group.add([int(i)], float(values[i]), "REPLACE")
    ob.parent = armature
    ob.modifiers.new("skin", "ARMATURE").object = armature
    # The flowing lower layers turn their inner surface towards the camera when sitting.
    lining = (y < .84) & (z < -.13) & ~pole
    rig.split(ob, lining, face)


# Coordinates on the 1.9 m sculpt, before the support offset. Pick the surface again after each collapse so the pin sits flush on both meshes.
HAIRPINS = {
    "ceo": (.32, 1.59, "star", "35467d", "b5eaff"),
    "mira": (.318, 1.44, "fan", "215ba7", "7cdafa"),
    "scout": (.224, 1.65, "flower", "d85023", "ffcc5c"),
    "luna": (.32, 1.48, "star", "7968bb", "e7cfff"),
    "pilot": (.29, 1.30, "fan", "882642", "ef5673"),
    "maker": (-.32, 1.53, "star", "512691", "77e4ff"),
    "ken": (-.26, 1.55, "flower", "c44342", "ff9c76"),
}


def hairpin(ob, role, cfg):
    u, v, shape, enamel, stone = HAIRPINS[role]
    dx = LANDMARKS[role][0]
    scale = (cfg.TOP - cfg.SOLE) / 1.9
    mesh = bmesh.new()
    mesh.from_mesh(ob.data)
    hit = BVHTree.FromBMesh(mesh).ray_cast(rig.g2b(((u - dx) * scale, v * scale + cfg.SOLE, 1)), (0, 1, 0))[0]
    if hit is None:
        raise ValueError(f"{role}: pin misses the hair")
    # Follow the curve of the temple. Use the outer edge of the pin for the drop so the chain stays clear of the fringe.
    side = math.copysign(1, u)
    turn = side * .48
    head = ob.vertex_groups["head"].index
    weights = mesh.verts.layers.deform.active
    for name, color in (("filigree", "f6bd60"), ("enamel", enamel), ("crystal", stone), ("pearl", "fff6dd")):
        mat = bpy.data.materials.new(name)
        mat.use_nodes = True
        shader = next(n for n in mat.node_tree.nodes if n.type == "BSDF_PRINCIPLED")
        shader.inputs["Base Color"].default_value = (*[(c / 255) ** 2.2 for c in bytes.fromhex(color)], 1)
        shader.inputs["Metallic"].default_value = .48 if name == "filigree" else .04
        shader.inputs["Roughness"].default_value = .24 if name == "crystal" else .36
        ob.data.materials.append(mat)
    first = len(ob.data.materials) - 4

    frame = Matrix.Translation(hit) @ Matrix.Rotation(turn, 4, "Z")

    def jewel(slot, a, b, depth, w, h, r, angle=0):
        transform = frame @ Matrix.Translation(rig.g2b((a, b, depth))) @ Matrix.Rotation(angle, 4, "Y") @ Matrix.Diagonal((w, r, h, 1))
        verts = bmesh.ops.create_icosphere(mesh, subdivisions=2, radius=1, matrix=transform)["verts"]
        for vert in verts:
            vert[weights][head] = 1
            for face in vert.link_faces:
                face.material_index = first + slot
                face.smooth = slot != 2

    # Recessed bezel, overlapping enamel leaves and an inset brilliant.
    jewel(0, 0, 0, .004, .065, .065, .031)
    if shape == "fan":
        for direction in (-1, 1):
            for k in range(3):
                a = direction * (.71 + k * .49)
                length = .075 - .014 * k
                for slot, inset in ((0, 0), (1, .006)):
                    jewel(slot, length * math.sin(a), length * math.cos(a), .024 + inset, .029 - inset, length - inset, .012, a)
    else:
        count = 8 if shape == "star" else 6
        for k in range(count):
            a = math.tau * k / count
            length = (.068 if k % 2 == 0 else .047) if shape == "star" else .049
            width = .019 if shape == "star" else .034
            for slot, inset in ((0, 0), (1, .005)):
                jewel(slot, length * math.sin(a), length * math.cos(a), .022 + inset, width - inset, length - inset, .013, a)
    jewel(0, 0, 0, .041, .042, .042, .018)
    jewel(2, 0, 0, .054, .031, .032, .022)
    jewel(3, -.009, .012, .073, .007, .007, .004)
    for length, offset in ((5, .065), (8, .024)):
        for k in range(length):
            jewel(3 if k % 2 else 0, side * offset, -.044 - .016 * k, .037 + .004 * k, .007, .010, .007)
        jewel(2, side * offset, -.056 - .016 * length, .037 + .004 * length, .016, .031, .016)
    mesh.to_mesh(ob.data)
    mesh.free()
    ob.data.update()


def build(role, source, out):
    filename, size, digest = SOURCES[role]
    path = str(source / filename)
    rig.check_source(path, dict(file=filename, bytes=size, sha256=digest))
    cfg = rig.load_config(role)
    ob = rig.import_mesh(path)
    ob.animation_data_clear()
    ob.shape_key_clear()
    # Keep the sculpt's own UV islands and thin curls. Voxel remeshing fuses the ribbons to the hair and rebaking projects their colour onto the cheeks.
    bpy.ops.object.shade_smooth()
    # Showcase lights the albedo twice through an emissive copy. Use the painted map alone under the scene lights.
    mat = ob.data.materials[0]
    mat.name = "costume"
    tree = mat.node_tree
    shader = next(n for n in tree.nodes if n.type == "BSDF_PRINCIPLED")
    for link in list(shader.inputs["Emission Color"].links):
        tree.links.remove(link)
    shader.inputs["Emission Strength"].default_value = 0
    shader.inputs["Specular IOR Level"].default_value = .5
    skin(ob, role, cfg)
    for staff in ([False] if role == "ceo" else [False, True]):
        if staff:
            rig.reduce(ob, 40000)
            ob.data.validate()
            if len(ob.data.polygons) > 44000:
                raise ValueError(f"{role} exceeds the staff triangle budget")
        dst = str(out / (role + ("_staff" if staff else "") + ".glb"))
        original = ob.data
        ob.data = original.copy()
        hairpin(ob, role, cfg)
        rig.export(ob, dst, 2048 if staff else 4096)
        rig.normalize_joints(dst, cfg)
        ob.data = original


if __name__ == "__main__":
    source, out, *roles = sys.argv[sys.argv.index("--") + 1:]
    for role in roles or SOURCES:
        build(role, Path(source), Path(out))
