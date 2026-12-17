"""Export the existing Skyport illustrations as single-sided, UV-mapped prints."""

import math
import sys
from pathlib import Path

import bpy


bpy.ops.wm.read_factory_settings(use_empty=True)
art = Path(__file__).resolve().parents[3] / "motion" / "art"
dest = Path(sys.argv[-1])
for source in sorted([*art.glob("guide-*.jpg"), *art.glob("party-*.png"), art / "harbor.jpg"]):
    image = bpy.data.images.load(str(source))
    name = source.stem
    bpy.ops.mesh.primitive_plane_add(size=1, rotation=(math.pi / 2, 0, 0))
    obj = bpy.context.object
    obj.name = name
    obj.scale.x = image.size[0] / image.size[1]
    bpy.ops.object.transform_apply(location=False, rotation=True, scale=True)
    mat = bpy.data.materials.new(name)
    tree = mat.node_tree
    tree.nodes.clear()
    shader = tree.nodes.new("ShaderNodeBsdfPrincipled")
    output = tree.nodes.new("ShaderNodeOutputMaterial")
    tex = tree.nodes.new("ShaderNodeTexImage")
    tex.image = image
    tree.links.new(tex.outputs["Color"], shader.inputs["Base Color"])
    shader.inputs["Roughness"].default_value = 0.88
    if source.suffix == ".png":
        tree.links.new(tex.outputs["Alpha"], shader.inputs["Alpha"])
    tree.links.new(shader.outputs["BSDF"], output.inputs["Surface"])
    obj.data.materials.append(mat)
    bpy.ops.export_scene.gltf(filepath=str(dest / (name + ".glb")), export_format="GLB", use_selection=True)
    bpy.data.objects.remove(obj, do_unlink=True)
