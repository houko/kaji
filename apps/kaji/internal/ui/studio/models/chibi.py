"""Build the Studio cast with Blender 5.2: blender -b --python-exit-code 1 -P chibi.py -- <Showcase/GLB> <output-directory> [role]."""

import sys
from pathlib import Path

import bpy
import numpy as np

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


def retopologize(source):
    # The sculpt has hundreds of tiny tunnels in the curls and folds. Direct collapse preserves these at the expense of the face and silhouette.
    ob = source.copy()
    ob.data = source.data.copy()
    bpy.context.scene.collection.objects.link(ob)
    bpy.context.view_layer.objects.active = ob
    ob.select_set(True)
    source.select_set(False)
    me = ob.data
    me.remesh_voxel_size = .009
    me.use_remesh_preserve_volume = True
    bpy.ops.object.voxel_remesh()
    mod = ob.modifiers.new("triangles", "TRIANGULATE")
    bpy.ops.object.modifier_apply(modifier=mod.name)
    rig.decimate(ob, 5000)
    me.validate()
    while me.uv_layers:
        me.uv_layers.remove(me.uv_layers[0])
    me.uv_layers.new()
    bpy.ops.object.mode_set(mode="EDIT")
    bpy.ops.mesh.select_all(action="SELECT")
    bpy.ops.uv.smart_project(angle_limit=1.36, island_margin=.003, margin_method="FRACTION")
    bpy.ops.object.mode_set(mode="OBJECT")
    me.materials.clear()
    mat = bpy.data.materials.new("costume")
    mat.use_nodes = True
    me.materials.append(mat)
    tree = mat.node_tree
    shader = next(n for n in tree.nodes if n.type == "BSDF_PRINCIPLED")
    tex = tree.nodes.new("ShaderNodeTexImage")
    tex.image = bpy.data.images.new("albedo", width=1536, height=1536, alpha=False)
    tree.nodes.active = tex
    scene = bpy.context.scene
    scene.render.engine = "CYCLES"
    scene.cycles.samples = 1
    source.select_set(True)
    bpy.ops.object.bake(type="DIFFUSE", pass_filter={"COLOR"}, margin=6, margin_type="EXTEND", use_selected_to_active=True, cage_extrusion=.018, max_ray_distance=.06)
    tree.links.new(tex.outputs["Color"], shader.inputs["Base Color"])
    bpy.data.objects.remove(source, do_unlink=True)
    return ob


def build(role, source, out):
    filename, size, digest = SOURCES[role]
    path = str(source / filename)
    rig.check_source(path, dict(file=filename, bytes=size, sha256=digest))
    cfg = rig.load_config(role)
    ob = rig.import_mesh(path)
    ob.animation_data_clear()
    ob.shape_key_clear()
    ob = retopologize(ob)
    skin(ob, role, cfg)
    for staff in ([False] if role == "ceo" else [False, True]):
        if staff:
            rig.reduce(ob, 2100)
            ob.data.validate()
            if len(ob.data.polygons) > 3000:
                raise ValueError(f"{role} exceeds the staff triangle budget")
        dst = str(out / (role + ("_staff" if staff else "") + ".glb"))
        rig.export(ob, dst, 448 if staff else 896)
        rig.normalize_joints(dst, cfg)


if __name__ == "__main__":
    source, out, *roles = sys.argv[sys.argv.index("--") + 1:]
    for role in roles or SOURCES:
        build(role, Path(source), Path(out))
