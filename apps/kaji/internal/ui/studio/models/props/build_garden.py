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
    bpy.ops.mesh.primitive_cone_add(vertices=10, radius1=base, radius2=end, depth=axis.length, location=(start + tip) * .5)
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
    for i in range(5):
        a = i * math.tau / 5
        branch(fork * .33, Vector((.239*math.cos(a), .239*math.sin(a), .026)), .063, .019)
    for i in range(9):
        angle = i * 2.4
        radial = Vector((math.cos(angle), math.sin(angle), 0))
        tip = radial * (.59 - .051 * i) + Vector((0, 0, .96 + i * .079))
        branch(fork.lerp(Vector((0, 0, 1.42)), i / 11), tip, .033, .011)
        for j in range(2):
            center = tip + radial * (.15 - .24 * j) + Vector((0, 0, .15 * j))
            bpy.ops.mesh.primitive_ico_sphere_add(subdivisions=2, radius=1, location=center)
            crown = bpy.context.object
            crown.scale = (.39, .34, .22 + .05 * j)
            crown.rotation_euler = (.18, -.16, angle)
            for v in crown.data.vertices:
                v.co *= rng.uniform(.82, 1.18)
            crown.data.materials.append(foliage[min(2, i // 4 + j)])
        # Fork the outer twigs below the crown, where the sky can be seen between the leaves.
        tangent = Vector((-radial.y, radial.x, 0))
        for side in (-1, 1):
            bud = tip + radial*.312 + tangent*(side*.213) - Vector((0, 0, .103))
            branch(tip, bud, .013, .006)
            blades = 5 if name == "cherry" else 3
            for k in range(blades):
                a = k * math.tau / blades
                offset = tangent*math.cos(a) + Vector((0, 0, math.sin(a)))
                bpy.ops.mesh.primitive_ico_sphere_add(subdivisions=1, radius=1, location=bud+.072*offset)
                leaf = bpy.context.object
                leaf.rotation_euler = offset.to_track_quat("Z", "Y").to_euler()
                leaf.scale = (.056, .043, .074) if name == "cherry" else (.046, .024, .136)
                leaf.data.materials.append(foliage[1 + k%2])
    bpy.ops.object.select_all(action="SELECT")
    bpy.ops.object.join()
    bpy.context.object.name = name
    bpy.ops.object.transform_apply(location=True, rotation=True, scale=True)
    bpy.ops.export_scene.gltf(filepath=str(Path(sys.argv[-1]) / (name + ".glb")), export_format="GLB", export_yup=True, export_texcoords=False)

# One pane atlas for the distant curtain walls. Recessed floor rails, reflected sky, blinds and occasional warm rooms share a single texture.
def glazing():
    width, height = 96, 192
    image = bpy.data.images.new("glazing", width=width, height=height, alpha=False)
    pixels = []
    for y in range(height):
        row, v = divmod(y, 16)
        for x in range(width):
            bay, u = divmod(x, 12)
            light = (bay * 29 + row * 7 + row * bay) % 31
            sky = .18 + .34 * row / 12 + (light % 5) * .022
            if (x + y // 2) % 96 < 17:
                sky += .09
            color = (.52 * sky, .77 * sky, sky)
            if light in (3, 21):
                color = (.94, .69, .36)
            elif light % 4 == 0 and v > 6:
                color = (.48, .58, .65)
            if u == 0 or v == 0 or v == 14:
                color = (.085, .15, .23)
            elif v < 4:
                color = (.28, .4, .52)
            elif v == 15 or u == 1:
                color = (.61, .72, .78)
            pixels.extend((*color, 1))
    image.pixels.foreach_set(pixels)
    image.filepath_raw = str(Path(sys.argv[-1]) / "glazing.png")
    image.file_format = "PNG"
    image.save()


glazing()

# Directional satin finish for the moving panels. Horizontal brush lines stay attached to the door UVs.
def brushed():
    rng = random.Random(238)
    image = bpy.data.images.new("brushed", width=64, height=128, alpha=False)
    pixels = []
    for y in range(128):
        grain = rng.uniform(-.025, .025)
        for x in range(64):
            u = x / 64 + y / 460
            value = .77 + .13 * math.sin(u * math.tau) + .065 * math.cos(u * 13) + grain
            pixels.extend((value, value, value, 1))
    image.pixels.foreach_set(pixels)
    image.filepath_raw = str(Path(sys.argv[-1]) / "brushed.png")
    image.file_format = "PNG"
    image.save()


brushed()
