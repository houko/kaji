"""Bake the official dark-background lockup into a metre-wide raised sign."""

import sys
from pathlib import Path

import bpy
from mathutils import Vector


bpy.ops.wm.read_factory_settings(use_empty=True)
source = Path(__file__).with_name("yldm-horizontal-reverse.svg")
bpy.ops.import_curve.svg(filepath=str(source))
curves = list(bpy.context.scene.objects)
for obj in curves:
    obj.data.resolution_u = 24
    obj.data.extrude = 0.001
    obj.data.bevel_depth = .00009
    obj.data.bevel_resolution = 3
    obj.data.fill_mode = "BOTH"
    obj.select_set(True)

for mat in {obj.active_material for obj in curves}:
    color = mat.diffuse_color[:]
    mat.name = "yldm-" + mat.name.replace(".", "-")
    tree = mat.node_tree
    tree.nodes.clear()
    shader = tree.nodes.new("ShaderNodeBsdfPrincipled")
    output = tree.nodes.new("ShaderNodeOutputMaterial")
    tree.links.new(shader.outputs["BSDF"], output.inputs["Surface"])
    shader.inputs["Base Color"].default_value = color
    shader.inputs["Roughness"].default_value = .36

bpy.context.view_layer.objects.active = curves[0]
bpy.ops.object.convert(target="MESH")
bpy.ops.object.join()
sign = bpy.context.object
sign.name = "YLDM"
bpy.ops.object.transform_apply(location=True, rotation=True, scale=True)
lo, hi = Vector(sign.bound_box[0]), Vector(sign.bound_box[6])
width = hi.x - lo.x
center = (lo + hi) / 2
for vertex in sign.data.vertices:
    x, y, z = (vertex.co - center) / width
    vertex.co = (x, -z, y)
sign.data.update()
bpy.ops.export_scene.gltf(filepath=sys.argv[-1], export_format="GLB", export_yup=True)
