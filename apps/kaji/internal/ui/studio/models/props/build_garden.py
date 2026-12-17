"""Build two branching courtyard trees for the rooftop gardens."""

import math
import random
import sys
from pathlib import Path

import bpy
from mathutils import Vector


def paint(name, rgb):
    mat = bpy.data.materials.new(name)
    tree = mat.node_tree
    tree.nodes.clear()
    shader = tree.nodes.new("ShaderNodeBsdfPrincipled")
    output = tree.nodes.new("ShaderNodeOutputMaterial")
    tree.links.new(shader.outputs["BSDF"], output.inputs["Surface"])
    shader.inputs["Base Color"].default_value = (*rgb, 1)
    shader.inputs["Roughness"].default_value = .88
    shader.inputs["Emission Color"].default_value = (*rgb, 1)
    shader.inputs["Emission Strength"].default_value = .22
    return mat


def branch(start, tip, base, end):
    axis = tip - start
    bpy.ops.mesh.primitive_cone_add(vertices=6, radius1=base, radius2=end, depth=axis.length, location=(start + tip) * .5)
    obj = bpy.context.object
    obj.rotation_euler = axis.to_track_quat("Z", "Y").to_euler()
    obj.data.materials.append(bark)


for name, colors in (
    ("zelkova", ((.018, .14, .10), (.045, .32, .18), (.24, .54, .22))),
    ("cherry", ((.48, .085, .14), (.94, .29, .32), (1, .58, .50))),
):
    bpy.ops.wm.read_factory_settings(use_empty=True)
    rng = random.Random(name)
    bark = paint("branch", (.16, .072, .042))
    foliage = [paint(name + str(i), c) for i, c in enumerate(colors)]
    fork = Vector((.07, -.04, .58))
    branch(Vector((0, 0, 0)), fork, .092, .054)
    branch(fork, Vector((0, 0, 1.46)), .054, .018)
    for i in range(9):
        angle = i * 2.4
        radial = Vector((math.cos(angle), math.sin(angle), 0))
        tip = radial * (.59 - .051 * i) + Vector((0, 0, .96 + i * .079))
        branch(fork.lerp(Vector((0, 0, 1.42)), i / 11), tip, .033, .011)
        for j in range(2):
            center = tip + radial * (.15 - .24 * j) + Vector((0, 0, .15 * j))
            bpy.ops.mesh.primitive_ico_sphere_add(subdivisions=1, radius=1, location=center)
            crown = bpy.context.object
            crown.scale = (.39, .34, .22 + .05 * j)
            crown.rotation_euler = (.18, -.16, angle)
            for v in crown.data.vertices:
                v.co *= rng.uniform(.82, 1.18)
            crown.data.materials.append(foliage[min(2, i // 4 + j)])
    bpy.ops.object.select_all(action="SELECT")
    bpy.ops.object.join()
    bpy.context.object.name = name
    bpy.ops.object.transform_apply(location=True, rotation=True, scale=True)
    bpy.ops.export_scene.gltf(filepath=str(Path(sys.argv[-1]) / (name + ".glb")), export_format="GLB", export_yup=True, export_texcoords=False)
