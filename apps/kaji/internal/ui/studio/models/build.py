"""Rebuild the original Skyport meshes with Python 3, Blender 5.2 and Kiln. Pass --skyport to rebuild only the world and its cast, --layout to write only office.layout.json, or --office to export only the office floor and room models without Blender."""

import json
import math
import random
import re
import shutil
import subprocess
import struct
import sys
import tempfile
from contextlib import contextmanager
from pathlib import Path

out = Path(__file__).resolve().parent


# ---- Office floor layout ----
# LAYOUT is the single source for the office floor. Room geometry here is in room-local metres: origin at the room centre, local +Z toward the door and the camera, yaw 0 faces +Z and turns like math3d rotY. Room centres and the corridor graph are world metres. `python3 build.py --layout` writes office.layout.json without Blender or Kiln.
def _yaw_to(src, dst):
    return math.atan2(dst[0] - src[0], dst[1] - src[1])


def _rect(x0, z0, x1, z1):
    return {"min": [min(x0, x1), min(z0, z1)], "max": [max(x0, x1), max(z0, z1)]}


def _shift(b, dx, dz=0):
    # b moved dx along x and dz along z, as a corner piece follows the corner of a wider or narrower zone.
    return {"min": [b["min"][0] + dx, b["min"][1] + dz], "max": [b["max"][0] + dx, b["max"][1] + dz]}


# Only the meeting room and security close their glass walls around the room; every other department is an open zone on the floor, its back edge a glass screen.
_ENCLOSED = {"meeting", "security"}
# Reception keeps a solid brand wall with the lift doors behind its desk.
_SOLID_BACK = _ENCLOSED | {"lobby"}


def _room_walls(rid, hw, door):
    # The back line, 0.15 thick, covers the glass partition in an open zone and the wall of a closed room. A closed room adds side walls 0.12 thick and a front wall 0.12 thick with the door gap left open.
    walls = [_rect(-hw, -2.575, hw, -2.425)]
    if rid in _ENCLOSED:
        walls += [
            _rect(-hw - 0.06, -2.575, -hw + 0.06, 2.5),
            _rect(hw - 0.06, -2.575, hw + 0.06, 2.5),
            _rect(-hw - 0.06, 2.44, door[0], 2.56),
            _rect(door[1], 2.44, hw + 0.06, 2.56),
        ]
    return walls


# Rows run along X for the shared and split benches, along Z for the spine and perimeter desks. Seat order stays back-left, back-right, front-left, front-right.
_SPLIT = {"product", "launch", "engineering"}
_SPINE = {"data", "design", "marketing"}
_PERIMETER = {"support", "ops"}
_ROW_Z = -0.3
_SPINE_Z = -0.17
_PAIR_X = 1.39
_SIDE_X = 0.87


def _desk_seats(rid):
    seats = []
    if rid in _SPINE or rid in _PERIMETER:
        outward = rid in _PERIMETER
        for z in (_SPINE_Z - 0.75, _SPINE_Z + 0.75):
            for side in (-1, 1):
                x = side * (_SIDE_X if outward else 1.0)
                yaw = side * (1 if outward else -1) * math.pi / 2
                # Walk up behind the chair, from the middle aisle or the outside edge of the team.
                ax = side * (0.08 if outward else 1.83)
                seats.append({"pos": [x, z], "yaw": yaw, "kind": "chair", "approach": [ax, z], "approachYaw": yaw})
        if outward:
            obstacles = [_rect(side * (_SIDE_X - 0.32), _SPINE_Z - 1.47, side * (_SIDE_X + 1), _SPINE_Z + 1.47) for side in (-1, 1)]
        else:
            obstacles = [_rect(-0.71, _SPINE_Z - 1.47, 0.71, _SPINE_Z + 1.47)]
            # The shorter chair rows leave a path around the ends of the long tabletop.
            obstacles += [_rect(side * 0.71, _SPINE_Z - 1.08, side * 1.31, _SPINE_Z + 1.08) for side in (-1, 1)]
    else:
        split = rid in _SPLIT
        for z, yaw in ((_ROW_Z - 1, 0), (_ROW_Z + 1, math.pi)):
            for side in (-1, 1):
                x = side * (_PAIR_X if split else 0.84)
                ax = side * (0.16 if split else 2.1)
                seats.append({"pos": [x, z], "yaw": yaw, "kind": "chair", "approach": [ax, z], "approachYaw": math.copysign(math.pi / 2, x - ax)})
        if split:
            obstacles = [_rect(side * _PAIR_X - 0.81, _ROW_Z - 1.3, side * _PAIR_X + 0.81, _ROW_Z + 1.3) for side in (-1, 1)]
        else:
            obstacles = [_rect(-1.65, _ROW_Z - 1.3, 1.65, _ROW_Z + 1.3)]
    obstacles.append(_rect(-1.6, -2.45, -0.8, -1.65))
    return seats, obstacles


# Every room except the lobby keeps a plant in its front-right corner, beside the door.
_FRONT_PLANT = _rect(2.42, 1.86, 2.88, 2.36)

# Department pieces in the front-left of each room (x -2.85..-0.35, z 1.15..2.38), clear of the lead's call spot and the door; a desk zone moves them _FRONT_DZ toward the corridor to leave a walkway in front of its bench. They are low enough that the 55 degree camera still sees every desk over them.
_FRONT = {
    "product": [_rect(-2.75, 1.2, -1.25, 1.5), _rect(-1.25, 1.6, -0.55, 2.3)],
    "design": [_rect(-2.55, 1.4, -1.25, 2.3), _rect(-1.05, 1.75, -0.55, 2.25)],
    "engineering": [_rect(-2.6, 1.42, -1.8, 2.22), _rect(-1.7, 1.62, -0.9, 2.38)],
    "launch": [_rect(-2.7, 1.4, -1.7, 2.35), _rect(-1.25, 1.75, -0.75, 2.25)],
    "data": [_rect(-2.8, 1.7, -1.6, 2.15), _rect(-1.25, 1.7, -0.75, 2.2)],
    "marketing": [_rect(-2.8, 1.25, -1.7, 1.42), _rect(-2.5, 1.7, -2.0, 2.2), _rect(-1.25, 1.75, -0.75, 2.25)],
    "support": [_rect(-2.75, 1.7, -2.35, 2.1), _rect(-2.0, 1.7, -1.2, 2.2)],
    "ops": [_rect(-2.55, 1.6, -1.65, 2.2), _rect(-1.3, 1.75, -0.7, 2.3)],
    "security": [_rect(-2.8, 1.2, -1.3, 1.6), _rect(-1.15, 1.75, -0.65, 2.25)],
    "meeting": [_rect(-2.6, 1.45, -2.0, 2.05), _rect(-1.55, 1.85, -1.05, 2.35)],
    "lounge": [_rect(-2.9, 0.95, -2.55, 2.35), _rect(-2.25, 1.6, -1.55, 2.3), _rect(-1.5, 1.85, -0.9, 2.38)],
}

_FRONT_DZ = 0.5

# Rooms with a free-standing prop in the back-right (north-east) corner.
_CORNER_PROP = {"design", "engineering", "launch", "marketing", "ops", "security"}


def _meeting_seats():
    centre = (0, -0.6)

    def ring(deg, r):
        a = math.radians(deg)
        return [centre[0] + r * math.sin(a), centre[1] - r * math.cos(a)]

    # Chairs at 0, -60, +60 and -120 degrees from -Z; the +120 chair, on the door's side (the door is at local x 0.9..2.3), stays empty. Each approach is the gap beside its chair.
    seats = []
    for deg, gap in [(0, 30), (-60, -90), (60, 90), (-120, -150)]:
        pos, near = ring(deg, 1.5), ring(gap, 1.55)
        seats.append({"pos": pos, "yaw": _yaw_to(pos, centre), "kind": "chair", "approach": near, "approachYaw": _yaw_to(near, pos)})
    obstacles = [_rect(-1.0, -1.6, 1.0, 0.4)]
    for deg in (0, -60, 60, 120, -120):
        x, z = ring(deg, 1.5)
        obstacles.append(_rect(x - 0.3, z - 0.3, x + 0.3, z + 0.3))
    return seats, obstacles


def _lounge_seats():
    seats = []
    for side, yaw in ((-1, math.pi / 2), (1, -math.pi / 2)):
        for z in (-1.1, 0.0):
            seats.append({"pos": [side * 1.35, z], "yaw": yaw, "kind": "sofa", "approach": [side * 0.75, z], "approachYaw": -yaw})
    obstacles = [
        _rect(-2.0, -1.7, -1.2, 0.6),
        _rect(1.2, -1.7, 2.0, 0.6),
        _rect(-0.45, -0.9, 0.45, -0.3),
        # Coffee bar along the back wall and the two back-corner plants.
        _rect(-1.2, -2.425, 1.2, -1.9),
        _rect(-2.8, -2.425, -2.3, -1.8),
        _rect(2.3, -2.425, 2.8, -1.8),
    ]
    return seats, obstacles


def _lobby_seats():
    seats = [{"pos": [0, -0.78], "yaw": 0, "kind": "chair", "approach": [0, 1.25], "approachYaw": math.pi}]
    # The waiting sofa by the door seats three, facing +X.
    for z in (0.8, 1.4, 2.0):
        seats.append({"pos": [-1.75, z], "yaw": math.pi / 2, "kind": "sofa", "approach": [-1.05, z], "approachYaw": -math.pi / 2})
    obstacles = [
        # Visitor counter, low work surface and operator chair.
        _rect(-1.5, -0.45, 1.5, 0.9),
        _rect(-0.35, -1.105, 0.35, -0.45),
        _rect(-2.4, 0.5, -1.6, 2.3),
        _rect(2.3, 1.7, 2.8, 2.2),
        _rect(-2.8, -0.75, -2.3, -0.25),
    ]
    return seats, obstacles


# North is production, east is infrastructure. The meeting room, executive suite and project wall face the public atrium. Reception links the lounge to launch and marketing.
# id, kind, centre x, centre z, half width, accent (sign colour), carpet colour
_ROOMS = [
    ("product", "desk", -7.3, -8.6, 3, "gold", "apricot"),
    ("design", "desk", 0, -8.6, 3, "rose", "lilac"),
    ("engineering", "desk", 7.3, -8.6, 3, "blue", "slate"),
    ("launch", "desk", 7.3, 8.6, 3, "red", "coral"),
    ("data", "desk", -14.6, -8.6, 3, "purple", "mint"),
    ("marketing", "desk", 14.6, 8.6, 3, "plum", "blush2"),
    ("support", "desk", -14.6, 8.6, 3, "jade", "sand"),
    ("ops", "desk", 14.6, -8.6, 3, "pine", "sage"),
    ("lobby", "lobby", 0, 8.6, 3, "teal", "stone"),
    ("security", "desk", 11.95, 0, 3.05, "steel", "navy"),
    ("meeting", "meeting", -11.95, 0, 3.05, "vellum", "vellum"),
    ("lounge", "lounge", -7.3, 8.6, 3, "moss", "moss2"),
]

# Only the executive desk is solid. The public floor in front of it is walkable.
_CORE = (-4.45, -2.5, -1.2, -0.5)


def _corridor_props():
    return [
        {"kind": "facilities", "rect": [-17.6, -2.5, -15, 2.5], "yaw": 0},
        {"kind": "servers", "rect": [15, -2.5, 17.6, 2.5], "yaw": 0},
        {"kind": "project", "rect": [-0.55, -2.5, 4.25, -1.95], "yaw": 0},
        {"kind": "plant", "rect": [-4.55, 1.9, -4.1, 2.38], "yaw": 0},
        {"kind": "plant", "rect": [4.1, 1.9, 4.55, 2.38], "yaw": 0},
        {"kind": "bar", "rect": [-3.8, 1.95, -1.6, 2.5], "yaw": 0},
        {"kind": "bench", "rect": [1.55, 1.95, 3.9, 2.5], "yaw": math.pi},
    ]


# The corridor graph's junction grid: the walkways along the floor's west and east edges and the corridors beside the core, crossed by the corridors behind the north row, either side of the core and along the south edge.
_GRID_X = [-18.35, -6.7, 6.7, 18.35]
_GRID_Z = [-11.85, -4.3, 4.3, 11.85]


def _aisles(north):
    # The middle of each aisle between neighbouring zones of the north or south row, west to east.
    row = sorted((cx - hw, cx + hw) for _, _, cx, cz, hw, _, _ in _ROOMS if (cz < 0 if north else cz > 0))
    return [round((row[k][1] + row[k + 1][0]) / 2, 4) for k in range(len(row) - 1)]


def _round(v):
    if isinstance(v, float):
        r = round(v, 4)
        return 0 if r == 0 else r
    if isinstance(v, list):
        return [_round(x) for x in v]
    if isinstance(v, dict):
        return {k: _round(x) for k, x in v.items()}
    return v


def _layout():
    rooms = []
    for rid, kind, cx, cz, hw, accent, carpet in _ROOMS:
        # A zone's way in is near its front-right corner (reception's in the middle, facing the entrance).
        door = [-1.2, 1.2] if kind == "lobby" else [round(hw - 2.1, 4), round(hw - 0.7, 4)]
        mid = (door[0] + door[1]) / 2
        if kind == "desk":
            seats, obstacles = _desk_seats(rid)
        else:
            seats, obstacles = {"meeting": _meeting_seats, "lounge": _lounge_seats, "lobby": _lobby_seats}[kind]()
        # The corner prop, the front pieces and the plant keep to the zone's corners; a glass office is too narrow for any of them.
        dx = hw - 3
        roomy = hw >= 3
        if rid in _CORNER_PROP and roomy:
            obstacles.append(_shift(_rect(2.0, -2.425, 2.9, -1.75), dx))
        if roomy:
            dz = _FRONT_DZ if kind == "desk" else 0
            obstacles = obstacles + [_shift(b, -dx, dz) for b in _FRONT.get(rid, [])]
        if kind != "lobby":
            obstacles.append(_shift(_FRONT_PLANT, dx))
        room = {
            "id": rid,
            "kind": kind,
            "center": [cx, cz],
            "half": [hw, 2.5],
            "accent": accent,
            "carpet": carpet,
            "door": door,
            "doorway": [mid, 3.3],
            # Stand in the clear aisle when inspecting the engineering pairs so the CEO does not cover a seated employee.
            "inside": [0 if rid == "engineering" else mid, 1.6],
            # The 2D sign floats over the name plate on its totem beside the way in, clear of anyone standing just inside: left of it, or right of reception's.
            "sign": [round(door[1] + 0.95 if kind == "lobby" else door[0] - 0.8, 4), 0.75, 2.56],
            "lamp": [0, 2.6, -0.3],
            "seats": seats,
        }
        if kind == "desk":
            # The 3D model and the software map share this tabletop footprint in seat coordinates.
            half = 0.72 if rid in _SPINE or rid in _PERIMETER else 0.78
            room["desk"] = _rect(-half, 0.305, half, 0.995)
        # Only rooms that take assignments have a lead who presents at the board or calls the CEO from the door.
        if kind in ("desk", "meeting"):
            room["present"] = [-1.2, -2.05, math.pi / 2]
            # The lead calls from beside the door, not in it: the CEO arrives at the inside point and would stand on top of them.
            room["call"] = [round(mid - 1.05, 4), 1.75, 0.5]
        if rid in _ENCLOSED:
            room["closed"] = True
        room["obstacles"] = obstacles + _room_walls(rid, hw, door)
        # Glass hides nothing; only a solid back wall does.
        room["occluders"] = [dict(_rect(-hw, -2.575, hw, -2.425), height=2.4)] if rid in _SOLID_BACK else []
        rooms.append(room)

    # Corridor graph: 16 junctions (row-major, north to south, west to east), then one junction per aisle between neighbouring zones on each corridor the aisle joins, then one node per room doorway in rooms order. Four east-west corridors cross the floor: behind the north row, on either side of the core and along the south edge. The walkways at the east and west edges join them all; the corridors beside the core join only the two that pass it; each aisle in the north row joins the corridor behind it to the one in front, and each aisle in the south row the corridor south of the core to the one along the south edge.
    xs, zs = _GRID_X, _GRID_Z
    nodes = [[x, z] for z in zs for x in xs]
    edges = []
    for zi in range(len(zs)):
        for xi in range(len(xs)):
            i = zi * len(xs) + xi
            if zi + 1 < len(zs) and (xi in (0, len(xs) - 1) or zi == 1):
                edges.append([i, i + len(xs)])
    rows = [[zi * len(xs) + xi for xi in range(len(xs))] for zi in range(len(zs))]
    for north, row in ((True, 0), (False, 2)):
        for x in _aisles(north):
            pair = []
            for zi in (row, row + 1):
                pair.append(len(nodes))
                rows[zi].append(len(nodes))
                nodes.append([x, zs[zi]])
            edges.append(pair)
    for row in rows:
        row.sort(key=lambda i: nodes[i][0])
        edges += [[row[k], row[k + 1]] for k in range(len(row) - 1)]
    doors = {}
    for room in rooms:
        x = room["center"][0] + room["doorway"][0]
        z = room["center"][1] + room["doorway"][1]
        n = len(nodes)
        nodes.append([x, z])
        doors[room["id"]] = n
        # Link the door to the junctions on either side of it along the nearest east-west corridor.
        row = rows[min(range(len(zs)), key=lambda k: abs(zs[k] - z))]
        west = max(k for k in range(len(row)) if nodes[row[k]][0] < x)
        edges.append([row[west], n])
        edges.append([n, row[west + 1]])
    return _round(
        {
            "version": 1,
            "bounds": {"min": [-18.8, -12.3], "max": [18.8, 12.3]},
            "props": [dict(_rect(*p["rect"]), kind=p["kind"], yaw=p["yaw"]) for p in _corridor_props()],
            "core": _rect(*_CORE),
            "rooms": rooms,
            "graph": {"nodes": nodes, "edges": edges, "doors": doors},
        }
    )


LAYOUT = _layout()

if "--layout" in sys.argv or "--office" in sys.argv:
    (out / "office.layout.json").write_text(json.dumps(LAYOUT, indent=1) + "\n")
if "--layout" in sys.argv:
    sys.exit(0)

tmp = tempfile.TemporaryDirectory()
root = Path(tmp.name)
palette = {
    "ink": "192140",
    "boot": "313350",
    "hair": "f9f2dd",
    "skin": "ffceb0",
    "blush": "f59384",
    "jade": "18c5b6",
    "teal": "077f95",
    "gold": "ffbb45",
    "snow": "fffbee",
    "steel": "506384",
    "shade": "93a7c4",
    "stone": "e8e3d9",
    "tile": "bfc9da",
    "blue": "438cbe",
    "tint": "73cbe1",
    "sea": "39bcca",
    "ice": "abedff",
    "cloud": "fffcf8",
    "far": "91bdd0",
    "hill": "6faeb6",
    "bark": "795365",
    "moss": "257d78",
    "leaf": "6fbd65",
    "lime": "bdde65",
    "plum": "cc5683",
    "rose": "fb92ac",
    "pink": "ffc4cc",
    "wine": "692f55",
    "red": "da526b",
    "purple": "8063d4",
    "bronze": "9b5f42",
    "vellum": "ffe6bb",
    "indigo": "272441",
    "pine": "1d5263",
    "garnet": "822d49",
    "brass": "d39d5a",
    "screenoff": "2b3550",
    "apricot": "f6c98a",
    "lilac": "c9b5f0",
    "slate": "7f93b5",
    "coral": "f2a0a0",
    "mint": "a8e0c8",
    "blush2": "f7b6c8",
    "sand": "e9d6ad",
    "sage": "9cc3a8",
    "navy": "4a5a7d",
    "moss2": "8fc7a0",
    "roast": "452718",
    "oak": "e3bc8b",
    "graphite": "343b42",
    "felt": "738783",
    "fabric": "a5b5b1",
    "weave": "95a8a2",
    "limestone": "dbdad3",
    "ash": "cda97e",
}
# The office finishes its surfaces by material, as (roughness, metallic): brushed steel and brass, glossy screens and glass, satin wood and lacquer, soft fabric. Every other material, and the whole campus, keeps the flat 0.72 it was lit for.
_OFFICE_FINISH = {
    "oak": (0.58, 0),
    "graphite": (0.52, 0.1),
    "felt": (0.91, 0),
    "fabric": (0.88, 0),
    "weave": (0.88, 0),
    "steel": (0.54, 0.24),
    "limestone": (0.84, 0),
    "ash": (0.66, 0),
    "brass": (0.35, 0.9),
    "screen": (0.1, 0),
    "screenoff": (0.08, 0),
    "ice": (0.1, 0),
    "ink": (0.5, 0),
    "bark": (0.6, 0),
    "vellum": (0.6, 0),
    "bronze": (0.6, 0),
    "plum": (0.85, 0),
    "pink": (0.85, 0),
    "wine": (0.85, 0),
}
# The finish table in force, and every material file as last written, by name.
_finish = {}
_materials = {}


def _material(name, color, roughness=0.72, **extra):
    roughness, metallic = _finish.get(name, (roughness, 0))
    doc = {"type": "material", "version": 1, "name": name, "baseColor": "#" + color, "roughness": roughness}
    if metallic:
        doc["metallic"] = metallic
    doc.update(extra)
    _materials[name] = doc
    (root / (name + ".material.yaml")).write_text(json.dumps(doc))


def _glow(name, color, strength):
    # Glowing surfaces use their own materials (screen, lamp, sign_<accent>) carrying an emissive colour, which kiln keeps in the glb and the engine reads back as Material.Emissive.
    emissive = "".join(f"{round(int(color[i:i + 2], 16) * strength):02x}" for i in (0, 2, 4))
    _material(name, color, emissive="#" + emissive)


def _write_materials(finish):
    global _finish
    _finish = finish
    for key, value in palette.items():
        _material(key, value)
    _glow("screen", "9fe8ff", 0.7)
    # Glass blends over what stands behind it: kiln exports the opacity as glTF's BLEND alpha mode. The campus reception screen and the flask use the opaque palette tint instead, so their look stays as it was.
    _material("glass", "d4f1fb", roughness=0.08, opacity=0.3)
    _glow("lamp", "fff1d6", 0.8)
    for room in LAYOUT["rooms"]:
        _glow("sign_" + room["accent"], palette[room["accent"]], 0.6)


_write_materials({})

objects = []
# Set while the office models build: their furniture-scale boxes get bevelled edges.
_office = False
_FLAT = {"screen", "lamp", "glass"}


def _bevel(color, w, h, d):
    # A box at least 5 cm thick and at most 2.5 m long is furniture: round its edges 1-2 cm. Thin plates (boards, carpets, inlays, sign faces), walls, floors and glowing or glass faces stay sharp, where a bevel adds triangles nobody sees.
    if not _office or color in _FLAT or color.startswith("sign_"):
        return 0
    thin, long = min(w, h, d), max(w, h, d)
    if thin < 0.05 or long > 2.5:
        return 0
    return round(min(0.02, thin * 0.2), 4)


# Office walls are cut away when they face the camera. Everything built inside `with _wall(side, height)` goes into one group named wall.<side>.<height in cm>.<n>, which officescene.go lowers to a wainscot when the wall's outward normal (n, s, w or e: world -Z, +Z, -X, +X) turns toward the camera; decor.<side>.<height>.<n> holds what hangs on that wall (boards, clocks, lifts), which goes down with it and hides once it is low.
_into = None
_walls = 0


@contextmanager
def _wall(side, height, decor=False):
    global _into, _walls
    node = {"id": f"{'decor' if decor else 'wall'}.{side}.{round(height * 100)}.{_walls}", "x": 0, "y": 0, "posZ": 0, "rotX": 0, "rotY": 0, "children": []}
    _walls += 1
    (_into["children"] if _into else objects).append(node)
    outer, _into = _into, node
    try:
        yield
    finally:
        _into = outer


def part(color, x, y, z, w, h, d, shape="box", rx=0, ry=0, rz=0, parent=None, bevel=None):
    node = {
        "id": f"part{len(objects)}",
        "mesh": shape,
        "material": color + ".material.yaml",
        "x": x,
        "y": y,
        "posZ": z,
        "scaleX": w,
        "scaleY": h,
        "scaleZ": d,
        "rotX": rx,
        "rotY": ry,
        "rotZ": rz,
    }
    if shape == "box" and (b := _bevel(color, w, h, d) if bevel is None else bevel):
        # A bevelled box takes its real size: scaling one would stretch its rounded edges.
        for key in ("mesh", "scaleX", "scaleY", "scaleZ"):
            del node[key]
        node["csg"] = {"shape": "box", "size": [w, h, d], "bevel": b, "bevelSegments": 2}
    parent = parent or _into
    if parent is not None:
        node["id"] = parent["id"] + "_" + str(len(parent["children"]))
        parent["children"].append(node)
    else:
        objects.append(node)


def oval(*args, **kw):
    part(*args, shape="sphere", **kw)


def export(name, *, inventory=False):
    if skyport_only and (inventory or name in {"petal", "shadow"}):
        objects.clear()
        return
    scene = root / (name + ".scene.yaml")
    scene.write_text(
        json.dumps(
            {
                "version": 4,
                "name": name,
                "layers": [{"name": "main", "objects": objects}],
            }
        )
    )
    dest = root / (name + ".glb")
    subprocess.run(["kiln", "export", str(scene), "-o", str(dest)], check=True)
    if _office:
        _merge_materials(dest)
    if inventory:
        render(
            name,
            dest,
            "-orbit",
            "19,13",
            size="640x640" if name == "pane-browser" else "192x192",
        )
    else:
        (out / dest.name).write_bytes(dest.read_bytes())
    objects.clear()


# Blender supplies the joint meshes, UV-mapped faces, panoramic sky and terrace. Kiln assembles the district sets and renders all inventory models.
skyport_only = "--skyport" in sys.argv


def plant(x, z, scale=1):
    if _office:
        _place("plant", x, 0, z, ry=(x+z)*.6, scale=(scale, scale*(.91+.115*math.sin(3*x+z)), scale))
        return
    part("bronze", x, 0.27 * scale, z, 0.42 * scale, 0.54 * scale, 0.42 * scale, "cylinder")
    part("brass", x, 0.55 * scale, z, 0.47 * scale, 0.05 * scale, 0.47 * scale, "cylinder")
    for k in range(5):
        a = k * math.tau / 5
        oval(
            "leaf" if k % 2 else "moss",
            x + 0.17 * scale * math.sin(a),
            (0.86 + 0.12 * (k % 3)) * scale,
            z + 0.17 * scale * math.cos(a),
            0.4 * scale,
            0.52 * scale,
            0.4 * scale,
        )


# ---- Office floor models ----
# Each office_<id>.glb shares LAYOUT's room-local frame: origin at the room centre, floor at y=0, local +Z toward the door and the camera. office_floor.glb is in world metres around the floor centre. Furniture sits on the obstacle rects in LAYOUT, so the walkable floor and the models agree.
def group(x, y, z, ry=0, rx=0, parent=None):
    # An empty transform node; parts and groups placed in it compose its yaw and tilt in order.
    node = {"x": x, "y": y, "posZ": z, "rotX": rx, "rotY": ry, "children": []}
    parent = parent or _into
    if parent is not None:
        node["id"] = parent["id"] + "_" + str(len(parent["children"]))
        parent["children"].append(node)
    else:
        node["id"] = f"part{len(objects)}"
        objects.append(node)
    return node


def box(color, x0, y0, z0, x1, y1, z1, parent=None, bevel=None):
    # An axis-aligned box between two corners given in any order.
    part(color, (x0 + x1) / 2, (y0 + y1) / 2, (z0 + z1) / 2, abs(x1 - x0), abs(y1 - y0), abs(z1 - z0), parent=parent, bevel=bevel)


# ---- Hero props ----
# Chairs, monitors, desks, plants, sofas, beanbags, board frames, racks, coolers, bookcases and lift doors are kiln CAD models (props/*.cad.yaml, exported by props/build_props.sh). Each is placed as a model node, so kiln export bakes it into the room and shares one mesh between its repeats there.
def _glb_read(path):
    data = Path(path).read_bytes()
    size = struct.unpack_from("<I", data, 12)[0]
    doc = json.loads(data[20 : 20 + size])
    rest = 20 + size
    blob = data[rest + 8 : rest + 8 + struct.unpack_from("<I", data, rest)[0]] if rest < len(data) else b""
    return doc, bytes(blob)


def _glb_write(path, doc, blob):
    text = json.dumps(doc, separators=(",", ":")).encode()
    text += b" " * (-len(text) % 4)
    blob += b"\0" * (-len(blob) % 4)
    chunks = struct.pack("<II", len(text), 0x4E4F534A) + text + struct.pack("<II", len(blob), 0x004E4942) + blob
    Path(path).write_bytes(struct.pack("<III", 0x46546C67, 2, 12 + len(chunks)) + chunks)


def _linear(hexcolor):
    # A #rrggbb colour as glTF's linear factors.
    out = []
    for i in (1, 3, 5):
        c = int(hexcolor[i : i + 2], 16) / 255
        out.append(c / 12.92 if c <= 0.04045 else ((c + 0.055) / 1.055) ** 2.4)
    return out


def _gltf_material(name):
    # The glTF material kiln export writes for build.py's material file of that name.
    doc = _materials[name]
    m = {
        "name": name + ".material.yaml",
        "pbrMetallicRoughness": {"baseColorFactor": _linear(doc["baseColor"]) + [1], "metallicFactor": doc.get("metallic", 0), "roughnessFactor": doc["roughness"]},
    }
    if "emissive" in doc:
        m["emissiveFactor"] = _linear(doc["emissive"])
    return m


def _palette_name(material):
    # The build.py material a kiln cad material was written as: the one of the same colour that glows, or not, like it.
    color = material["pbrMetallicRoughness"]["baseColorFactor"][:3]
    for name, doc in _materials.items():
        if ("emissive" in doc) == ("emissiveFactor" in material) and "opacity" not in doc:
            if all(abs(a - b) < 1e-4 for a, b in zip(_linear(doc["baseColor"]), color)):
                return name
    raise ValueError(f"prop colour {color} is not in the palette")


_ACCESSOR = {5126: "f", 5123: "H", 5125: "I"}


def _accessor(doc, blob, index):
    a = doc["accessors"][index]
    view = doc["bufferViews"][a["bufferView"]]
    n = a["count"] * {"SCALAR": 1, "VEC3": 3}[a["type"]]
    return list(struct.unpack_from(f"<{n}{_ACCESSOR[a['componentType']]}", blob, view.get("byteOffset", 0) + a.get("byteOffset", 0)))


def _pack_prop(src, dst, drop, only):
    # kiln cad drops material names and turns every pattern copy into its own mesh. Merge the prop into one mesh per material, named and finished like build.py's own material of that colour, so the room merges it with its other parts and the engine draws it in a few batches. A status strip keeps a mesh of its own, so officescene.go's statusStrips finds it by height. Each mesh node sits at the centre of its bounds.
    doc, blob = _glb_read(src)
    groups = {}
    for node in doc["nodes"]:
        path = node.get("name", "").split(".")
        if "mesh" not in node or path[-1] in drop or path[0] in drop or (only and path[0] != only):
            continue
        for prim in doc["meshes"][node["mesh"]]["primitives"]:
            key = (_palette_name(doc["materials"][prim["material"]]), path[-1] == "strip")
            pos, nrm, idx = groups.setdefault(key, ([], [], []))
            base = len(pos) // 3
            pos += _accessor(doc, blob, prim["attributes"]["POSITION"])
            nrm += _accessor(doc, blob, prim["attributes"]["NORMAL"])
            idx += [i + base for i in _accessor(doc, blob, prim["indices"])]
    packed = {"asset": {"version": "2.0", "generator": "build.py"}, "scene": 0, "scenes": [{"nodes": []}], "nodes": [], "meshes": [], "accessors": [], "bufferViews": []}
    data = bytearray()

    def accessor(fmt, values, target, **fields):
        packed["bufferViews"].append({"buffer": 0, "byteOffset": len(data), "byteLength": struct.calcsize(f"<{len(values)}{fmt}"), "target": target})
        data.extend(struct.pack(f"<{len(values)}{fmt}", *values))
        data.extend(b"\0" * (-len(data) % 4))
        packed["accessors"].append({"bufferView": len(packed["bufferViews"]) - 1, **fields})
        return len(packed["accessors"]) - 1

    names = []
    for (name, strip), (pos, nrm, idx) in groups.items():
        lo = [min(pos[k::3]) for k in range(3)]
        hi = [max(pos[k::3]) for k in range(3)]
        mid = [(a + b) / 2 for a, b in zip(lo, hi)]
        pos = [v - mid[k % 3] for k, v in enumerate(pos)]
        count = len(pos) // 3
        wide = count > 0xFFFF
        if name not in names:
            names.append(name)
        prim = {
            "attributes": {
                "POSITION": accessor("f", pos, 34962, componentType=5126, count=count, type="VEC3", min=[a - m for a, m in zip(lo, mid)], max=[b - m for b, m in zip(hi, mid)]),
                "NORMAL": accessor("f", nrm, 34962, componentType=5126, count=count, type="VEC3"),
            },
            "indices": accessor("I" if wide else "H", idx, 34963, componentType=5125 if wide else 5123, count=len(idx), type="SCALAR"),
            "material": names.index(name),
        }
        # Project in prop space so the finish rotates with each desk. Roll the weave onto the inclined back.
        if name in ("oak", "weave", "limestone", "ash"):
            uv = []
            for x, y, z in zip(pos[0::3], pos[1::3], pos[2::3]):
                if name == "limestone":
                    uv.extend((x * 12, z * 8))
                elif name == "ash":
                    uv.extend((x * 6, z * 7))
                elif name == "oak":
                    uv.extend((0.5 + x / 1.56, 0.5 + (z + 0.0175 - y) / 0.69))
                else:
                    uv.extend((0.5 + x / 0.428, 0.5 - (y * math.cos(0.146) - z * math.sin(0.146)) / 0.331))
            prim["attributes"]["TEXCOORD_0"] = accessor("f", uv, 34962, componentType=5126, count=count, type="VEC2")
        packed["meshes"].append({"primitives": [prim]})
        packed["nodes"].append({"name": "strip" if strip else name, "mesh": len(packed["meshes"]) - 1, "translation": mid})
        packed["scenes"][0]["nodes"].append(len(packed["nodes"]) - 1)
    packed["materials"] = [_gltf_material(name) for name in names]
    for name in ("oak", "weave", "limestone", "ash"):
        if name not in names:
            continue
        texture = root / name / (name + "_basecolor.png")
        if not texture.exists():
            subprocess.run(["kiln", "texture", str(out / "props" / (name + ".texture.yaml")), "-o", str(texture.parent)], check=True, stdout=subprocess.DEVNULL)
        png = texture.read_bytes()
        image = len(packed.setdefault("images", []))
        packed["images"].append({"bufferView": len(packed["bufferViews"]), "mimeType": "image/png", "name": name})
        packed["bufferViews"].append({"buffer": 0, "byteOffset": len(data), "byteLength": len(png)})
        data.extend(png)
        data.extend(b"\0" * (-len(data) % 4))
        packed.setdefault("textures", []).append({"source": image})
        pbr = packed["materials"][names.index(name)]["pbrMetallicRoughness"]
        pbr["baseColorFactor"] = [1, 1, 1, 1]
        pbr["baseColorTexture"] = {"index": image}
    packed["buffers"] = [{"byteLength": len(data)}]
    _glb_write(dst, packed, bytes(data))


_props = root / "props"
_packed = {}


def _prop(name, source=None, drop=(), only=None):
    # The packed model of a prop, exported from props/ on first use, as a path relative to the scene files beside it (kiln takes no absolute model paths). source names the exported file when the prop is a variant with parts dropped or a single group selected.
    if not _props.exists():
        _props.mkdir()
        subprocess.run(["sh", str(out / "props" / "build_props.sh"), str(_props)], check=True)
    if name not in _packed:
        _packed[name] = root / (name + ".prop.glb")
        _pack_prop(_props / ((source or name) + ".glb"), _packed[name], drop, only)
    return _packed[name].name


# Apply the interior finishes after matching the original CAD swatches, so the outdoor palette stays independent.
_INTERIOR = {
    "indigo": "425762", "steel": "718183", "brass": "b9a281", "ink": "334451",
    "vellum": "e1c6a4", "snow": "faf7ee", "stone": "e4dfd4", "shade": "a5b6b3",
    "gold": "e6ad66", "pine": "345d62", "teal": "437a77", "jade": "59ab99",
    "rose": "dc958b", "plum": "ae6970", "purple": "637b86", "blue": "6b99ad",
    "leaf": "79a57a", "moss": "417963", "lime": "c6cc83", "bark": "775c47",
    "slate": "9aaeb1", "ice": "cce5ec", "mint": "c0d4c8", "navy": "536971",
    "lilac": "b6a7bd", "coral": "ce8d7a", "wine": "844e4d", "red": "be6961",
}


def _merge_materials(path):
    # kiln export keeps each embedded model's materials apart, suffixing repeated names (steel.material.yaml.001). Every prop material is a copy of build.py's own, so fold each back into the first of its name: the office lookups in officescene.go match exact names, and fewer materials draw in fewer batches.
    doc, blob = _glb_read(path)
    keep, index = [], {}
    remap = []
    for m in doc.get("materials", []):
        name = re.sub(r"(\.\d{3})+$", "", m.get("name", ""))
        if name not in index:
            index[name] = len(keep)
            finish = _INTERIOR.get(name.removesuffix(".material.yaml"))
            if finish:
                m["pbrMetallicRoughness"]["baseColorFactor"] = _linear("#" + finish) + [1]
            keep.append(dict(m, name=name))
        remap.append(index[name])
    for mesh in doc.get("meshes", []):
        for prim in mesh["primitives"]:
            if "material" in prim:
                prim["material"] = remap[prim["material"]]
    doc["materials"] = keep
    _glb_write(path, doc, blob)


def _place(name, x, y, z, ry=0, scale=1, parent=None, **pack):
    # A prop's model placed with its origin at (x, y, z), turned ry, with a uniform scale or three axis factors.
    node = {"id": f"part{len(objects)}", "model": _prop(name, **pack), "x": x, "y": y, "posZ": z, "rotY": ry}
    if isinstance(scale, tuple):
        node.update(scaleX=scale[0], scaleY=scale[1], scaleZ=scale[2])
    elif scale != 1:
        node.update(scaleX=scale, scaleY=scale, scaleZ=scale)
    parent = parent or _into
    if parent is not None:
        node["id"] = parent["id"] + "_" + str(len(parent["children"]))
        parent["children"].append(node)
    else:
        objects.append(node)


def doorway(x0, x1, z, post_h=0.8, lintel="ink"):
    # Low posts stand just outside the opening x0..x1. There is no lintel: seen from the high office camera a 2.1 m door frame would hide whoever stands just inside the door.
    box(lintel, x0 - 0.1, 0, z - 0.07, x0, post_h, z + 0.07)
    box(lintel, x1, 0, z - 0.07, x1 + 0.1, post_h, z + 0.07)


def sign_plate(x, y, z, w=1.6, h=0.32, accent="gold"):
    # A glowing name plate and a status light on a face of width w centred at x; z is that face.
    box("sign_" + accent, x - w / 2 + 0.1, y - h / 2 + 0.07, z, x + w / 2 - 0.28, y + h / 2 - 0.07, z + 0.02)
    box("lamp", x + w / 2 - 0.22, y - 0.05, z, x + w / 2 - 0.12, y + 0.05, z + 0.03)


def carpet(w, d, color):
    box(color, -w / 2, 0, -d / 2, w / 2, 0.012, d / 2)


def glass_wall(x0, z0, x1, z1, h=2.2, panes=3):
    # A steel-framed glass partition between two floor points, centred on the line, with a brass base and mullions between its panes.
    along_x = abs(x1 - x0) >= abs(z1 - z0)
    if along_x:
        xa, xb, za, zb = min(x0, x1), max(x0, x1), z0 - 0.04, z0 + 0.04
    else:
        xa, xb, za, zb = x0 - 0.04, x0 + 0.04, min(z0, z1), max(z0, z1)
    box("glass", xa, 0.08, za, xb, h - 0.06, zb)
    for y in (.86, .945):
        box("stone", xa-.002, y, za-.002, xb+.002, y+.024, zb+.002)
    box("steel", xa, 0, za - 0.01, xb, 0.08, zb + 0.01)
    box("steel", xa, h - 0.06, za - 0.01, xb, h, zb + 0.01)
    for k in range(panes + 1):
        t = k / panes
        if along_x:
            x = xa + (xb - xa) * t
            box("steel", x - 0.025, 0, za - 0.01, x + 0.025, h, zb + 0.01)
        else:
            z = za + (zb - za) * t
            box("steel", xa - 0.01, 0, z - 0.025, xb + 0.01, h, z + 0.025)


def room_shell(room):
    door = room["door"]
    hw = room["half"][0]
    if room["id"] in _SOLID_BACK:
        # Steel frame, snow face above an ink skirting.
        with _wall("n", 2.4):
            box("steel", -hw, 0, -2.575, hw, 2.4, -2.425)
            box("ink", -hw + 0.07, 0, -2.585, hw - 0.07, 0.5, -2.415)
            box("snow", -hw + 0.1, 0.55, -2.425, hw - 0.1, 2.3, -2.405)
    if room["id"] in _ENCLOSED:
        # A closed room: glass on the three sides around its solid back wall, the door gap framed in steel.
        for s, side in ((-1, "w"), (1, "e")):
            with _wall(side, 2.2):
                glass_wall(s * hw, -2.5, s * hw, 2.5, panes=3)
        with _wall("s", 2.2):
            glass_wall(-hw, 2.5, door[0], 2.5, panes=max(1, round((door[0] + hw) / 1.4)))
            glass_wall(door[1], 2.5, hw, 2.5, panes=1)
            doorway(door[0], door[1], 2.5, post_h=2.2, lintel="steel")
            box("steel", door[0] - 0.1, 2.14, 2.43, door[1] + 0.1, 2.2, 2.57)
        # The name plate stands on the glass beside the door, under the 2D sign.
        sign_plate(room["sign"][0], 0.24, room["sign"][2], 1.4, 0.32, room["accent"])
    else:
        if room["id"] not in _SOLID_BACK:
            # Mount boards on a clear glass partition so the floor surface remains continuous.
            _open_back(hw)
        # The zone's name stands on a low totem at its front edge, under the 2D sign.
        sx = room["sign"][0]
        box("steel", sx - 0.6, 0, 2.47, sx + 0.6, 0.42, 2.55)
        sign_plate(sx, 0.24, room["sign"][2], 1.2, 0.32, room["accent"])
    # Keep open work areas on the continuous floor. Only social spaces have soft floor finishes.
    if room["kind"] in ("lounge", "meeting"):
        part(room["carpet"], 0, 0.008, -0.45, 4.75, 0.016, 3.66, "cylinder")
    elif room["kind"] == "lobby":
        carpet(2 * hw - 0.2, 4.8, room["carpet"])


def _open_back(hw):
    with _wall("n", 2.32):
        _open_back_parts(hw)


def _open_back_parts(hw):
    box("glass", -hw + 0.02, 0.085, -2.52, hw - 0.02, 2.32, -2.48)
    box("steel", -hw, 0, -2.545, hw, 0.085, -2.455)
    # A low oak sill and two narrow ceramic frit bands catch light without closing off the view.
    part("vellum", 0, .14, -2.48, 2*hw, .105, .125)
    for y in (.87, .945):
        part("stone", 0, y, -2.453, 2*hw-.05, .022, .01)
    panes = max(2, round(2 * hw / 2))
    for k in range(panes + 1):
        x = -hw + k * 2 * hw / panes
        box("steel", x - 0.023, 0, -2.535, x + 0.023, 2.36, -2.465)
    box("stone", -hw, 2.32, -2.555, hw, 2.38, -2.445)


def _display(g, rid, seat):
    # Keep the display anchored to the same VESA bracket as the engineering monitor.
    dual = rid in {"ops", "data"}
    w = 0.662 if dual else 0.8
    if not dual:
        part("graphite", -0.038, 1.025, 0.278, 0.27, 0.045, 0.033, parent=g)
    part("graphite", 0.066, 1.025, 0.166, w, 0.402, 0.039, parent=g, bevel=0.009)
    face = group(0.066, 1.025, 0.145, parent=g)
    part("screenoff", 0, 0, 0, w - 0.026, 0.372, 0.004, parent=face)

    def panel(color, x, y, width, height):
        part(color, x, y, -0.004, width, height, 0.003, parent=face)

    panel("slate", 0, 0.151, w - 0.074, 0.02)
    if rid in {"data", "ops"}:
        for k in range(7):
            height = 0.06 + 0.031 * ((k * 5 + seat) % 7)
            panel("tint" if rid == "data" else "mint", 0.202 - k * 0.067, -0.127 + height / 2, 0.043, height)
    elif rid in {"design", "marketing"}:
        panel("snow", 0.09, -0.011, 0.408, 0.256)
        for k, color in enumerate(("coral", "sage", "tint", "sand")):
            panel(color, -0.208, 0.087 - k * 0.064, 0.099, 0.049)
        part(("moss", "coral", "steel", "sage")[seat], 0.136, -0.015, -0.008, 0.168, 0.163, 0.004, parent=face)
        part("sand", 0.014, -0.047, -0.011, 0.132, 0.095, 0.003, parent=face)
    elif rid == "product":
        for col, color in enumerate(("tint", "coral", "mint")):
            for row in range(1 + (col + seat) % 3):
                panel(color, 0.216 - col * 0.216, 0.067 - row * 0.082, 0.18, 0.06)
    elif rid == "support":
        for k in range(4):
            panel("tint" if k % 2 else "fabric", 0.115 if k % 2 else -0.115, 0.089 - k * 0.068, 0.36 - k * 0.036, 0.046)
    else:
        for k in range(4):
            panel("mint" if k != seat else "apricot", 0.286, 0.08 - k * 0.067, 0.031, 0.031)
            panel("shade", 0.055 - k * 0.031, 0.08 - k * 0.067, 0.337 + k * 0.062, 0.015)


def _headset(g):
    # A padded headset hangs on the free side opposite the mouse.
    stand = group(-0.554, 0.72, 0.115, ry=0.23, parent=g)
    part("graphite", 0, 0.008, 0, 0.166, 0.016, 0.113, parent=stand)
    part("graphite", 0, 0.142, 0.022, 0.016, 0.258, 0.018, parent=stand)
    part("felt", 0, 0.269, 0, 0.084, 0.018, 0.099, parent=stand)
    for k in range(9):
        a = math.pi * (k - 4) / 9
        part("graphite", 0.097 * math.sin(a), 0.183 + 0.097 * math.cos(a), -0.026, 0.037, 0.016, 0.035, rz=-a, parent=stand)
    for side in (-1, 1):
        part("graphite", side * 0.098, 0.15, -0.026, 0.017, 0.076, 0.027, parent=stand)
        oval("felt", side * 0.091, 0.114, -0.026, 0.061, 0.114, 0.086, parent=stand)
        oval("graphite", side * 0.107, 0.114, -0.026, 0.04, 0.105, 0.084, parent=stand)


def chair(x, z, yaw=0):
    # Compensate for the task chair's offset from the workstation pivot.
    _place("task_chair", x + 0.65 * math.sin(yaw), 0, z + 0.65 * math.cos(yaw), ry=yaw, source="meridian", only="chair")


def rack(x, z, units=3, yaw=0):
    # A server cabinet facing local +Z with one LED per unit, 3 or 4 units (props/rack.cad.yaml).
    _place({3: "rack", 4: "rack4"}[units], x, 0, z, ry=yaw)


def sofa(x, z, yaw, length=1.8):
    # Seat faces local +Z with its cushion top at 0.45; the low front seam sits below the cushion. 1.8 or 2.2 long (props/sofa.cad.yaml).
    _place({1.8: "sofa", 2.2: "sofa_long"}[length], x, 0, z, ry=yaw)


def oak_top(x, y, z, width, depth, parent=None):
    # Resize only the slab, never the equipment or seat. y is the finished surface.
    _place("oak_slab", x, y - 0.72, z, scale=(width / 1.56, 1, depth / 0.69), parent=parent, source="meridian", only="worktop")


def round_table(x, z, r, height=0.72):
    _place("round_top", x, height - 0.022, z, scale=(r, 1, r))
    post = min(0.204, r * 0.28)
    part("graphite", x, (height - 0.044) / 2, z, post, height - 0.044, post, "cylinder")
    part("graphite", x, 0.015, z, r * 0.95, 0.03, r * 0.95, "cylinder")


def _work_surface(x, z, y, width, depth):
    oak_top(x, y, z, width, depth)
    part("felt", x, y + 0.004, z - 0.11, 1.04, 0.008, 0.39)
    part("graphite", x, y + 0.021, z - 0.16, 0.504, 0.026, 0.154)
    for i in range(4):
        part("stone", x, y + 0.037, z - 0.208 + i * 0.032, 0.466, 0.006, 0.023)
    oval("snow", x - 0.383, y + 0.029, z - 0.16, 0.076, 0.046, 0.115)
    _place("monitor_lobby", x + 0.04, y, z + 0.18, ry=math.pi)


def _reception_counter():
    # Two levels keep the seated operator's keyboard low and the guest check-in shelf accessible.
    _work_surface(0, -0.105, 0.72, 2.87, 0.69)
    for s in (-1, 1):
        part("stone", 1.145 * s, 0.356, -0.054, 0.49, 0.656, 0.599)
    part("graphite", 0, 0.065, 0.483, 2.72, 0.13, 0.6)
    part("stone", 0, 0.532, 0.488, 2.88, 0.869, 0.671, bevel=0.058)
    part("felt", 0, 0.525, 0.829, 1.39, 0.7, 0.016)
    logo_letters(0, 0.535, 0.857, 0.236, "snow")
    for side in (-1, 1):
        for i in range(7):
            part("sand", side * (0.764 + i * 0.093), 0.527, 0.835, 0.064, 0.79, 0.036)
    oak_top(0, 1.0, 0.526, 2.98, 0.746)
    _place("plant", -1.136, 1.0, 0.573, scale=0.35)
    part("graphite", 0.762, 1.013, 0.578, 0.345, 0.026, 0.252, ry=0.15)
    part("tint", 0.762, 1.028, 0.578, 0.306, 0.005, 0.21, ry=0.15)
    part("graphite", 0.322, 1.018, 0.596, 0.196, 0.036, 0.196, "cylinder")
    oval("stone", 0.322, 1.039, 0.596, 0.156, 0.137, 0.156)
    part("graphite", 0.322, 1.112, 0.596, 0.052, 0.026, 0.052, "cylinder")


def _stroke(color, x0, y0, x1, y1, z, width=0.08, depth=0.03):
    # A flat bar from (x0, y0) to (x1, y1) on a wall-facing plane at z.
    part(color, (x0 + x1) / 2, (y0 + y1) / 2, z, math.hypot(x1 - x0, y1 - y0) + width, width, depth, rz=math.atan2(y1 - y0, x1 - x0))


_GLYPHS = {
    # Unit strokes in a 0.75 x 1 cell centred on the origin.
    "K": [(-0.25, -0.5, -0.25, 0.5), (-0.2, 0.0, 0.3, 0.5), (-0.05, 0.12, 0.3, -0.5)],
    "A": [(-0.33, -0.5, 0.0, 0.5), (0.33, -0.5, 0.0, 0.5), (-0.17, -0.12, 0.17, -0.12)],
    "J": [(0.22, 0.5, 0.22, -0.38), (-0.25, -0.5, 0.22, -0.5), (-0.25, -0.5, -0.25, -0.22), (-0.05, 0.5, 0.36, 0.5)],
    "I": [(0.0, 0.5, 0.0, -0.5), (-0.2, 0.5, 0.2, 0.5), (-0.2, -0.5, 0.2, -0.5)],
}


def logo_letters(x, y, z, h=0.6, color="gold", text="KAJI"):
    pitch = h * 1.1
    for i, ch in enumerate(text):
        cx = x + (i - (len(text) - 1) / 2) * pitch
        for x0, y0, x1, y1 in _GLYPHS[ch]:
            _stroke(color, cx + x0 * h, y + y0 * h, cx + x1 * h, y + y1 * h, z, width=h * 0.14)


def lift_door(x, z):
    # A 1.0 x 2.1 lift on the wall face at z with a floor indicator above and a call button on its outer side (props/lift_door.cad.yaml).
    _place("lift_door" if x > 0 else "lift_door_l", x, 0, z)


def clock(x, y, z):
    part("ink", x, y, z + 0.015, 0.46, 0.03, 0.46, "cylinder", rx=math.pi / 2)
    part("snow", x, y, z + 0.035, 0.4, 0.01, 0.4, "cylinder", rx=math.pi / 2)
    for theta, length in ((0.6, 0.16), (-1.9, 0.11)):
        part("ink", x + length / 2 * math.sin(theta), y + length / 2 * math.cos(theta), z + 0.045, 0.025, length, 0.01, rz=-theta)


_WALL = -2.405  # the back wall's front face


def board(x, y, z, w, h, kind):
    # A wall board centred at (x, y) on the wall face at z, built outward toward +Z: frame, face, then content one layer proud.
    face = {"status": "ink", "countdown": "screen", "chart": "screenoff"}.get(kind, "snow")
    front = z + 0.04

    def item(color, u, v, du, dv, layer=0, rz=0):
        part(color, x + u, y + v, front + 0.005 + layer * 0.01, du, dv, 0.01, rz=rz)

    if kind == "poster":
        cols = ["rose", "gold", "sea", "plum", "jade", "blue"]
        for i in range(6):
            u, v = (i % 3 - 1) * w / 3, (0.5 - i // 3) * h / 2
            tilt = 0.03 * (-1) ** i
            part("snow", x + u, y + v, z + 0.01, w / 3 - 0.2, h / 2 - 0.12, 0.02, rz=tilt)
            part(cols[i], x+u, y+v+.06, z+.025, w/3-.32, h/4-.02, .01, rz=tilt)
            part("vellum", x+u-.123, y+v+.095, z+.033, .131, .009, .131, "cylinder", rx=math.pi/2)
            part("snow", x+u+.093, y+v+.007, z+.036, .152, .093, .01, rz=.34)
            part("graphite", x+u-.07, y+v-.151, z+.025, .338, .023, .009)
        return
    if kind == "screens":
        part("ink", x, y, z + 0.02, w + 0.1, h + 0.1, 0.04)
        for i in range(6):
            u, v = (i % 3 - 1) * w / 3, (0.5 - i // 3) * h / 2
            item("screen", u, v, w / 3 - 0.08, h / 2 - 0.08)
            item("jade", u, v - 0.02 * (i % 2), w / 3 - 0.3, 0.04, layer=1, rz=0.25 * math.sin(i * 1.7))
        return
    if kind == "cctv":
        part("ink", x, y, z + 0.02, w + 0.1, h + 0.1, 0.04)
        for i in range(4):
            u, v = (i % 2 - 0.5) * w / 2, (0.5 - i // 2) * h / 2
            item("screen", u, v, w / 2 - 0.08, h / 2 - 0.08)
            item("screenoff", u + (0.25 if i % 2 else -0.2), v - 0.04, 0.16, 0.26, layer=1)
        return
    # The frame (props/board.cad.yaml) comes in the three sizes the boards use.
    _place({(2.6, 1.1): "board", (2.2, 1.0): "board_countdown", (1.32, 0.8): "board_mobile"}[(round(w, 2), round(h, 2))], x, y, z)
    part(face, x, y, z + 0.035, w, h, 0.01)
    if kind in ("kanban", "whiteboard"):
        heads = ["red", "gold", "jade"] if kind == "kanban" else []
        for c, head in enumerate(heads):
            item(head, (c - 1) * w / 3, h / 2 - 0.09, w / 3 - 0.12, 0.08)
        notes = ["gold", "rose", "ice", "lime"]
        if kind == "kanban":
            for c in range(3):
                for k in range(4):
                    u = (c - 1) * w / 3 + (k % 2 - 0.5) * 0.36
                    v = h/2-.33-(k//2)*.34
                    item(notes[(c+k)%4], u, v, .3, .26, rz=.06*(-1)**(k+c))
                    item("felt", u-.018, v+.038, .187, .018, layer=1)
                    item("felt", u-.05, v-.023, .119, .014, layer=1)
        else:
            for k in range(8):
                item(notes[k % 4], -w / 2 + 0.3 + (k % 4) * 0.36, h / 2 - 0.25 - (k // 4) * 0.34, 0.28, 0.26, rz=0.06 * (-1) ** k)
            item("ink", w / 4 + 0.05, 0.05, w / 2 - 0.5, 0.02)
            part("steel", x, y - h / 2 - 0.06, z + 0.05, w, 0.04, 0.08)
    elif kind == "swatch":
        cols = ["rose", "gold", "jade", "blue", "plum"]
        for i in range(15):
            item(cols[(i + i // 5) % 5], (i % 5 - 2) * w / 5, (1 - i // 5) * h / 3, w / 5 - 0.12, h / 3 - 0.1)
    elif kind == "status":
        fills = [(0.9, "jade"), (0.55, "gold"), (0.75, "jade"), (0.3, "red"), (1.0, "jade"), (0.65, "gold")]
        for i, (frac, color) in enumerate(fills):
            u, v = (i % 3 - 1) * w / 3, (0.5 - i // 3) * h / 2
            cw = w / 3 - 0.14
            item("screenoff", u, v, cw, h / 2 - 0.14)
            item(color, u - cw / 2 + 0.05 + (cw - 0.1) * frac / 2, v, (cw - 0.1) * frac, 0.12, layer=1)
    elif kind == "countdown":
        for u, strokes in zip((-.72, -.34, .34, .72), ("abcdef", "bc", "abcdg", "abcdef")):
            item("ink", u, .1, .3, .42)
            for segment, dx, dy in (("a",0,.155), ("b",.085,.078), ("c",.085,-.078), ("d",0,-.155), ("e",-.085,-.078), ("f",-.085,.078), ("g",0,0)):
                if segment in strokes:
                    item("mint", u+dx, .1+dy, .024 if dx else .156, .137 if dx else .024, layer=1)
        for v in (0.2, 0.0):
            item("ink", 0, v, 0.07, 0.07)
        item("screenoff", 0, -0.32, w - 0.4, 0.1)
        item("gold", -(w - 0.4) / 2 + (w - 0.4) * 0.33, -0.32, (w - 0.4) * 0.66, 0.1, layer=1)
    elif kind == "chart":
        item("snow", -w / 4, -0.42, w / 2 - 0.1, 0.02)
        item("snow", -w / 2 + 0.1, -0.02, 0.02, 0.8)
        for i, bar in enumerate([0.5, 0.8, 0.65, 1.1, 0.9, 1.35]):
            bh = bar * 0.6
            item("jade" if i % 2 else "sea", -w / 2 + 0.25 + i * 0.18, -0.41 + bh / 2, 0.12, bh, layer=1)
        pts = [(0.15, -0.3), (0.42, -0.02), (0.68, -0.12), (0.95, 0.18), (1.18, 0.34)]
        for (u0, v0), (u1, v1) in zip(pts, pts[1:]):
            part("gold", x + (u0 + u1) / 2, y + (v0 + v1) / 2, front + 0.005, math.hypot(u1 - u0, v1 - v0) + 0.04, 0.04, 0.01, rz=math.atan2(v1 - v0, u1 - u0))
    elif kind == "ticket":
        for c, head in enumerate(["red", "gold", "jade"]):
            u = (c - 1) * w / 3
            item(head, u, h / 2 - 0.1, w / 3 - 0.15, 0.1)
            for row in range(3 - c % 2):
                v = h/2-.32-row*.26
                item("stone", u, v, w/3-.25, .2)
                item(head, u-.214, v, .063, .074, layer=1)
                item("graphite", u+.022, v, .267, .031, layer=1)


# Corner props stand in LAYOUT's back-right corner rect (2.0..2.9, -2.425..-1.75), centred near (2.45, -2.09).
def easel(x, z):
    g = group(x, 0, z, ry=-0.4)
    for s in (-1, 1):
        part("bark", s * 0.24, 0.8, 0.08, 0.04, 1.62, 0.04, rz=s * 0.14, parent=g)
    part("bark", 0, 0.75, -0.1, 0.04, 1.5, 0.04, rx=0.3, parent=g)
    part("bark", 0, 0.68, 0.12, 0.66, 0.04, 0.1, parent=g)
    part("snow", 0, 1.06, 0.1, 0.62, 0.62, 0.03, rx=-0.1, parent=g)
    oval("sea", -0.1, 1.12, 0.13, 0.24, 0.24, 0.03, rx=-0.1, parent=g)
    part("rose", 0.12, 0.96, 0.13, 0.26, 0.04, 0.02, rz=0.4, rx=-0.1, parent=g)


def rocket(x, z):
    part("steel", x, 0.125, z, 0.64, 0.25, 0.64, "cylinder")
    part("jade", x, 0.27, z, 0.58, 0.04, 0.58, "cylinder")
    oval("vellum", x, 0.79, z, 0.3, 1.0, 0.3)
    oval("pine", x, 1.25, z, 0.2, 0.34, 0.2)
    for s in (-1, 1):
        oval("pine", x + s * 0.15, 0.55, z, 0.18, 0.5, 0.16, rz=s * 0.4)
    oval("ice", x, 0.95, z + 0.135, 0.12, 0.12, 0.06)


def megaphone(x, z):
    part("steel", x - 0.2, 0.02, z + 0.1, 0.4, 0.04, 0.4, "cylinder")
    part("brass", x - 0.2, 0.67, z + 0.1, 0.05, 1.3, 0.05)
    part("brass", x - 0.2, 1.35, z + 0.1, 0.18, 0.3, 0.18, "cylinder", rx=1.2)
    part("gold", x - 0.2, 1.41, z + 0.26, 0.4, 0.05, 0.4, "cylinder", rx=1.2)
    part("steel", x + 0.22, 0.4, z - 0.07, 0.4, 0.8, 0.4, "cylinder")
    part("vellum", x + 0.22, 0.92, z - 0.07, 0.26, 0.24, 0.2, ry=0.3)


def cabinet(x):
    box("steel", x - 0.4, 0, -2.4, x + 0.4, 1.5, -1.9)
    for k in range(3):
        y = 0.3 + k * 0.45
        part("shade", x, y, -1.895, 0.7, 0.4, 0.01)
        part("gold", x + 0.25, y, -1.885, 0.06, 0.06, 0.02)


def vault(x, y, z):
    part("steel", x, y, z + 0.06, 1.1, 0.12, 1.1, "cylinder", rx=math.pi / 2)
    part("shade", x, y, z + 0.14, 0.92, 0.04, 0.92, "cylinder", rx=math.pi / 2)
    for k in range(4):
        part("brass", x, y, z + 0.17, 0.06, 0.62, 0.03, rz=k * math.pi / 4)
    oval("gold", x, y, z + 0.18, 0.2, 0.2, 0.08)


def shield(x, y, z):
    part("blue", x, y + 0.06, z + 0.02, 0.42, 0.3, 0.04)
    part("blue", x, y - 0.1, z + 0.02, 0.3, 0.3, 0.04, rz=math.pi / 4)
    part("gold", x, y, z + 0.045, 0.07, 0.4, 0.01)


def _theme(rid, hw):
    # The department's wall board sits behind the lead's presenting spot (x -2.6..0.2); corner props and secondary wall pieces fill the right half, following the zone's back-right corner. A glass office, 4.6 m wide, hangs a narrower board and keeps one piece beside it.
    corner = (hw - 0.55, -2.09)
    if hw < 3:
        with _wall("n", 2.4, decor=True):
            board(-0.9, 1.5, _WALL, 1.8, 1.0, {"ops": "screens", "security": "cctv"}[rid])
            if rid == "security":
                vault(1.25, 1.4, _WALL)
            else:
                clock(1.25, 1.75, _WALL)
        return
    with _wall("n", 2.4, decor=True):
        _theme_wall(rid)
    _theme_floor(rid, corner)


def _theme_wall(rid):
    # The pieces hanging on the back wall.
    if rid == "data":
        board(-1.2, 1.5, _WALL, 2.6, 1.1, "chart")
        for x in (0.58, 1.55, 2.52):
            part("ink", x, 1.6, _WALL + 0.02, 0.8, 0.55, 0.04)
            part("screen", x, 1.62, _WALL + 0.045, 0.5, 0.12, 0.01)
    elif rid == "marketing":
        board(-1.2, 1.55, _WALL, 2.6, 1.3, "poster")
    elif rid == "launch":
        board(-1.2, 1.5, _WALL, 2.2, 1.0, "countdown")
    elif rid == "security":
        board(-1.2, 1.5, _WALL, 2.4, 1.1, "cctv")
        vault(0.95, 1.4, _WALL)
        shield(2.45, 1.95, _WALL)
    else:
        kind = {"product": "kanban", "design": "swatch", "engineering": "status", "support": "ticket", "ops": "screens"}[rid]
        board(-1.2, 1.5, _WALL, 2.6, 1.1, kind)
    if rid in ("product", "support"):
        clock(1.2, 1.75, _WALL)
    elif rid == "engineering":
        clock(1.0, 1.75, _WALL)


def _theme_floor(rid, corner):
    # The free-standing pieces in the back-right corner.
    if rid == "design":
        easel(*corner)
    elif rid == "engineering":
        for dx in (-0.22, 0.22):
            rack(corner[0] + dx, -2.1)
    elif rid == "launch":
        rocket(*corner)
    elif rid == "marketing":
        megaphone(*corner)
    elif rid == "ops":
        rack(corner[0], -2.1, units=4)
    elif rid == "security":
        cabinet(corner[0])


# Prop variants are packed once. The room uses instances of the same tabletop, chair and accessories.
def desk_station(x, z, yaw, rid, seat, width):
    source = "meridian_short" if width < 1.5 else "meridian"
    omit = ("notes", "coffee")
    if rid != "engineering":
        omit += ("editor",)
        if rid not in {"data", "ops"}:
            omit += ("terminal", "pivot", "power", "clip", "bridge")
    _place(rid + "_desk", x, 0, z, ry=yaw, source=source, drop=omit)
    g = group(x, 0, z, ry=yaw)
    if rid != "engineering":
        _display(g, rid, seat)
    if rid == "support":
        _headset(g)
    if rid == "design":
        for i, color in enumerate(("sand", "coral", "sage", "steel")):
            part(color, -0.558, 0.725 + i * 0.006, 0.06 + i * 0.03, 0.157, 0.009, 0.089, ry=0.13 * i, parent=g)
    if rid == "security":
        part("graphite", -0.55, 0.741, 0.081, 0.177, 0.042, 0.125, parent=g)
        part("mint", -0.55, 0.765, 0.049, 0.121, 0.007, 0.013, parent=g)
    if rid in {"product", "launch", "marketing"}:
        # A compact phone on a leaning dock.
        part("graphite", -0.52, 0.729, 0.063, 0.127, 0.018, 0.104, parent=g)
        part("graphite", -0.52, 0.819, 0.053, 0.099, 0.186, 0.019, rx=0.27, parent=g)
        part("tint" if seat % 2 else "sage", -0.52, 0.821, 0.042, 0.085, 0.151, 0.005, rx=0.27, parent=g)

    # Alternate personal effects without putting anything in the keyboard or mouse reach.
    setting = (seat + {"product": 1, "launch": 2, "marketing": 3, "data": 2, "ops": 1, "security": 3}.get(rid, 0)) % 4
    if rid == "design" and seat < 2:
        setting = 2
    if setting in (0, 1):
        _place("journal", 0, 0, 0, parent=g, source="meridian", only="notes")
    if setting in (0, 3):
        _place("coffee_mug", 0, 0, 0, parent=g, source="meridian", only="coffee")
    if setting == 1:
        _place("plant", 0.596, 0.72, 0.113, scale=0.205, parent=g)
    elif setting == 2:
        # The angled tablet rests on a folding cover with a stylus beside it.
        pad = group(0.553, 0.761, -0.083, ry=-0.19, rx=-0.23, parent=g)
        part("graphite", 0, 0, 0, 0.232, 0.015, 0.288, parent=pad)
        part("cloud", 0, 0.009, 0, 0.209, 0.004, 0.26, parent=pad)
        part("moss", 0, 0.012, 0.088, 0.175, 0.003, 0.033, parent=pad)
        for row, length in enumerate((0.138, 0.095, 0.157)):
            part("slate", 0.084 - length / 2, 0.012, 0.028 - row * 0.034, length, 0.003, 0.009, parent=pad)
        part("felt", 0.536, 0.748, 0.012, 0.165, 0.056, 0.034, ry=-0.19, parent=g, bevel=0)
        part("snow", 0.694, 0.727, -0.084, 0.013, 0.014, 0.197, ry=-0.12, parent=g)
    elif setting == 3:
        # A pair of marked-up printouts and a coral page tab.
        for i in range(2):
            sheet = group(0.56 + i * 0.035, 0.722 + i * 0.004, -0.132, ry=0.23 - i * 0.37, parent=g)
            part("cloud", 0, 0, 0, 0.179, 0.004, 0.23, parent=sheet)
        for line in range(4):
            part("slate", 0, 0.003, 0.075 - line * 0.035, 0.134, 0.002, 0.008, parent=sheet)
        part("coral", -0.079, 0.005, 0.049, 0.058, 0.004, 0.038, parent=sheet)


def _desk_room(room):
    rid = room["id"]
    low, high = room["desk"]["min"], room["desk"]["max"]
    reach = (high[1] + low[1]) / 2
    for seat_index, seat in enumerate(room["seats"]):
        x, z = seat["pos"]
        # Snap rounded layout angles to keep the screen, seat and typing light on one axis.
        yaw = round(seat["yaw"] / (math.pi / 2)) * (math.pi / 2)
        desk_station(x + reach * math.sin(yaw), z + reach * math.cos(yaw), yaw, rid, seat_index, high[0] - low[0])
    _theme(rid, room["half"][0])


def _meeting_room(room):
    round_table(0, -0.6, 1.0)
    # Conference hub with a recessed power ring, two open pads and the facilitator's notebook.
    part("graphite", 0, 0.741, -0.6, 0.31, 0.042, 0.31, "cylinder")
    part("felt", 0, 0.765, -0.6, 0.252, 0.009, 0.252, "cylinder")
    part("mint", 0, 0.772, -0.6, 0.111, 0.006, 0.111, "cylinder")
    for index in (0, 1, 2):
        seat = room["seats"][index]
        x, z = seat["pos"]
        g = group(x, 0.72, z, ry=seat["yaw"])
        if index == 0:
            part("graphite", 0, 0.012, 0.72, 0.453, 0.024, 0.29, parent=g)
            part("slate", 0, 0.027, 0.744, 0.389, 0.006, 0.153, parent=g)
            part("graphite", 0, 0.152, 0.898, 0.453, 0.288, 0.019, rx=0.22, parent=g)
            part("tint", 0, 0.153, 0.886, 0.425, 0.256, 0.004, rx=0.22, parent=g)
        else:
            part("snow", 0, 0.005, 0.75, 0.255, 0.01, 0.331, ry=0.1, parent=g)
            part("felt", 0.11, 0.016, 0.73, 0.014, 0.012, 0.204, ry=0.1, parent=g)
            part("ice", -0.278, 0.088, 0.77, 0.105, 0.176, 0.105, "cylinder", parent=g)
    # The four assignable seats plus the chair at +120 degrees, by the door, that always stays empty.
    for s in room["seats"]:
        chair(s["pos"][0], s["pos"][1], s["yaw"])
    a = math.radians(120)
    x, z = 1.5 * math.sin(a), -0.6 - 1.5 * math.cos(a)
    chair(x, z, math.atan2(-x, -0.6 - z))
    with _wall("n", 2.4, decor=True):
        board(-1.2, 1.5, _WALL, 2.6, 1.1, "whiteboard")
        part("ink", 1.55, 1.55, _WALL + 0.02, 1.5, 0.9, 0.04)
        part("screenoff", 1.55, 1.55, _WALL+.043, 1.4, .8, .006)
        part("screen", 1.311, 1.819, _WALL+.053, .691, .046, .008)
        for i, height in enumerate((.112, .218, .151, .301, .344, .438)):
            part("jade" if i < 5 else "gold", 1.046+i*.191, 1.282+height/2, _WALL+.054, .133, height, .009)
        part("stone", 1.55, 1.262, _WALL+.056, 1.16, .02, .01)


def _lounge_room(room):
    for s in (-1, 1):
        sofa(s * 1.6, -0.55, -s * math.pi / 2, length=2.2)
    oak_top(0, 0.425, -0.6, 0.9, 0.6)
    for side in (-1, 1):
        part("graphite", side * 0.36, 0.195, -0.6, 0.038, 0.39, 0.48)
    _place("coffee_mug", -0.373, -0.295, -0.648, source="meridian", only="coffee")
    part("moss", -0.132, 0.439, -0.603, 0.248, 0.028, 0.325, ry=-0.21)
    part("snow", -0.132, 0.458, -0.603, 0.21, 0.01, 0.271, ry=-0.21)
    box("stone", -1.2, 0, -2.42, 1.2, 0.955, -1.92)
    oak_top(0, 0.99, -2.17, 2.44, 0.54)
    for x in (-0.8, 0, 0.8):
        part("fabric", x, 0.493, -1.915, 0.769, 0.898, 0.021)
        part("graphite", x, 0.793, -1.891, 0.178, 0.022, 0.03)
    espresso_machine(-.63, .99, -2.162)
    part("felt", .462, 1.0, -2.12, .857, .02, .249)
    for k in range(3):
        part("snow", 0.2 + k * 0.25, 1.07, -2.1, 0.1, 0.12, 0.1, "cylinder")
    with _wall("n", 2.32, decor=True):
        part("ice", 0, 1.825, _WALL + 0.01, 2.2, 0.55, 0.02)
        part("ice", 0, 2.1, _WALL + 0.008, 2.2, 0.016, 0.5, "cylinder", rx=math.pi / 2)
        part("brass", 0, 1.95, _WALL + 0.03, 0.05, 0.8, 0.02)
        part("brass", 0, 2.1, _WALL + 0.03, 2.2, 0.04, 0.02)
        part("brass", 0, 1.55, _WALL + 0.03, 2.3, 0.05, 0.06)
    for s in (-1, 1):
        plant(s * 2.55, -2.1)


def _lobby_room(room):
    _reception_counter()
    recep = room["seats"][0]
    chair(recep["pos"][0], recep["pos"][1], recep["yaw"])
    # KAJI brand wall between the two lifts.
    with _wall("n", 2.4, decor=True):
        part("pine", 0, 1.17, _WALL + .014, 3.4, 2.34, .035)
        logo_letters(0, 1.51, _WALL + .048, .47, "snow")
        for side in (-1, 1):
            for k in range(4):
                part("vellum", side * (1.31 + k*.106), 1.17, _WALL+.052, .064, 2.34, .055)
        part("lamp", 0, 2.29, _WALL+.088, 2.49, .025, .052)
        part("vellum", 0, 2.35, _WALL+.068, 3.4, .07, .16)
        for s in (-1, 1):
            lift_door(s * 2.3, _WALL + 0.01)
    sofa(-2.0, 1.4, math.pi / 2)
    plant(2.55, 1.95)
    plant(-2.55, -0.5)


# ---- Front-of-room and corridor props ----
# Each sits inside its rect in LAYOUT (_FRONT, _FRONT_PLANT or the floor's props), so the collision and the model agree.
def beanbag(x, z, color):
    # A jade, gold or rose sack (props/beanbag.cad.yaml).
    _place("beanbag_" + color, x, 0, z)


def shelf(x0, x1, z, books=True):
    # A bookcase between x0 and x1, its open front facing +Z from z (props/shelf.cad.yaml): the data room's 1.2 x 0.9 x 0.45 case filled with books, or the lounge's empty 0.35 x 1.1 x 0.35 one.
    _place("shelf" if books else "shelf_tall", (x0 + x1) / 2, 0, z)
    if books:
        _place("books", (x0 + x1) / 2, 0, z)


def mobile_board(x0, x1, z, kind):
    # A wheeled whiteboard facing +Z, its face spanning x0..x1.
    w = x1 - x0
    xc = (x0 + x1) / 2
    for s in (-1, 1):
        box("steel", xc + s * (w / 2 - 0.03) - 0.025, 0.08, z - 0.025, xc + s * (w / 2 - 0.03) + 0.025, 1.6, z + 0.025)
        part("ink", xc + s * (w / 2 - 0.03), 0.04, z, 0.08, 0.08, 0.3)
    board(xc, 1.1, z + 0.03, w - 0.08, 0.8, kind)


def high_table(x, z, r=0.32):
    round_table(x, z, r, 1.04)


def drafting_table(x, z):
    g = group(x, 0, z)
    for sx in (-1, 1):
        for sz in (-1, 1):
            part("steel", sx * 0.55, 0.42, sz * 0.32, 0.04, 0.84, 0.04, parent=g)
    t = group(0, 0.86, 0, rx=0.35, parent=g)
    oak_top(0, 0.02, 0, 1.24, 0.78, parent=t)
    part("snow", -0.1, 0.025, 0.02, 0.7, 0.01, 0.5, parent=t)
    part("rose", 0.15, 0.033, -0.05, 0.22, 0.01, 0.16, parent=t)
    part("jade", -0.3, 0.033, 0.12, 0.18, 0.01, 0.12, parent=t)


def swatch_stand(x, z):
    part("steel", x, 0.6, z, 0.05, 1.2, 0.05, "cylinder")
    part("steel", x, 0.02, z, 0.42, 0.04, 0.42, "cylinder")
    for k, c in enumerate(("rose", "gold", "jade", "purple", "blue")):
        a = k * math.tau / 5
        part(c, x + 0.13 * math.sin(a), 0.95 + 0.04 * k, z + 0.13 * math.cos(a), 0.09, 0.45, 0.09, "cylinder")


def crates(x, z):
    part("bronze", x - 0.25, 0.25, z + 0.15, 0.5, 0.5, 0.5)
    part("bronze", x + 0.25, 0.22, z + 0.2, 0.44, 0.44, 0.44, ry=0.2)
    part("vellum", x - 0.05, 0.69, z + 0.1, 0.4, 0.38, 0.4, ry=-0.15)
    for dx in (-0.25, 0.25):
        part("brass", x + dx, 0.25 if dx < 0 else 0.22, z + (0.41 if dx < 0 else 0.43), 0.42, 0.05, 0.01)
    part("vellum", x + 0.1, 0.25, z - 0.25, 0.48, 0.5, 0.42)


def bell(x, z):
    for s in (-1, 1):
        part("bark", x + s * 0.2, 0.55, z, 0.05, 1.1, 0.05)
    part("bark", x, 1.08, z, 0.46, 0.05, 0.05)
    part("gold", x, 0.86, z, 0.26, 0.3, 0.26, "cylinder")
    part("gold", x, 0.72, z, 0.32, 0.04, 0.32, "cylinder")
    part("steel", x, 0.02, z, 0.5, 0.04, 0.3)


def globe(x, z):
    part("bark", x, 0.38, z, 0.06, 0.76, 0.06, "cylinder")
    part("bark", x, 0.02, z, 0.4, 0.04, 0.4, "cylinder")
    oval("sea", x, 0.98, z, 0.42, 0.42, 0.42)
    oval("leaf", x + 0.08, 1.05, z + 0.14, 0.18, 0.14, 0.1)
    oval("leaf", x - 0.12, 0.92, z + 0.12, 0.12, 0.16, 0.1)
    _place("globe_hoop", x, .98, z, ry=-.42, source="hoops", only="meridian")


def backdrop(x0, x1, z, color):
    xc = (x0 + x1) / 2
    for s in (-1, 1):
        box("ink", xc + s * (x1 - x0) / 2 - 0.02, 0, z - 0.02, xc + s * (x1 - x0) / 2 + 0.02, 1.7, z + 0.02)
    box(color, x0 + 0.03, 0.05, z - 0.01, x1 - 0.03, 1.6, z + 0.01)
    box("snow", x0 + 0.03, 0.05, z + 0.01, x1 - 0.03, 0.2, z + 0.14)


def ring_light(x, z):
    part("ink", x, 0.65, z, 0.04, 1.3, 0.04, "cylinder")
    for a in (0, math.tau / 3, 2 * math.tau / 3):
        part("ink", x + 0.14 * math.sin(a), 0.1, z + 0.14 * math.cos(a), 0.03, 0.22, 0.03, rx=0.6 * math.cos(a), rz=-0.6 * math.sin(a))
    _place("diffuser", x, 1.45, z, source="hoops", only="diffuser")
    part("graphite", x, 1.346, z, .019, .196, .019)
    part("ink", x, 1.45, z, .085, .147, .02)
    part("tint", x, 1.45, z+.012, .074, .124, .006)


def camera_tripod(x, z, yaw):
    g = group(x, 0, z, ry=yaw)
    for a in (0, math.tau / 3, 2 * math.tau / 3):
        part("ink", 0.16 * math.sin(a), 0.5, 0.16 * math.cos(a), 0.03, 1.0, 0.03, rx=0.3 * math.cos(a), rz=-0.3 * math.sin(a), parent=g)
    part("graphite", 0, 1.07, 0, .246, .158, .163, parent=g)
    part("ink", 0, 1.07, .114, .141, .134, .141, "cylinder", rx=math.pi/2, parent=g)
    part("ink", .06, 1.17, 0, .071, .041, .077, parent=g)
    part("screen", 0, 1.07, -.086, .175, .094, .008, parent=g)
    part("pine", 0, 1.07, .19, .102, .017, .102, "cylinder", rx=math.pi/2, parent=g)


def cooler(x, z):
    # A water cooler, its taps on +Z (props/cooler.cad.yaml).
    _place("cooler", x, 0, z)


def printer(x, z):
    box("steel", x - 0.4, 0, z - 0.25, x + 0.4, 0.6, z + 0.25)
    for row in range(3):
        part("stone", x, .136+row*.178, z+.25, .745, .163, .026)
        part("felt", x, .172+row*.178, z+.27, .185, .022, .014)
    box("snow", x - 0.32, 0.6, z - 0.22, x + 0.32, 0.88, z + 0.2)
    box("ink", x - 0.25, 0.8, z + 0.2, x + 0.25, 0.83, z + 0.24)
    box("snow", x - 0.18, 0.885, z - 0.15, x + 0.18, 0.895, z + 0.1)
    part("jade", x + 0.24, 0.86, z + 0.21, 0.04, 0.03, 0.01)


def tool_cart(x, z):
    for y in (0.15, 0.5, 0.85):
        box("red", x - 0.42, y - 0.03, z - 0.27, x + 0.42, y + 0.03, z + 0.27)
    for sx in (-1, 1):
        for sz in (-1, 1):
            part("steel", x+sx*.4, .47, z+sz*.25, .03, .818, .03)
            part("graphite", x+sx*.4, .055, z+sz*.25, .11, .056, .11, "cylinder", rx=math.pi/2)
    part("steel", x - 0.15, 0.95, z, 0.3, 0.08, 0.12)
    part("gold", x + 0.2, 0.93, z + 0.05, 0.08, 0.06, 0.2)
    part("ink", x, 0.58, z + 0.05, 0.6, 0.12, 0.3)


def ups_boxes(x, z):
    part("ink", x - 0.15, 0.3, z, 0.3, 0.6, 0.45)
    part("ink", x + 0.17, 0.22, z + 0.05, 0.26, 0.44, 0.4)
    for dx, y in ((-0.15, 0.5), (0.17, 0.36)):
        part("jade", dx + x, y, z + 0.24, 0.12, 0.03, 0.01)


def lockers(x0, x1, z, h=1.5):
    box("steel", x0, 0, z - 0.4, x1, h, z)
    n = max(1, round((x1 - x0) / 0.37))
    w = (x1 - x0) / n
    for k in range(n):
        xa = x0 + k * w
        box("navy" if k % 2 else "slate", xa + 0.02, 0.06, z, xa + w - 0.02, h - 0.06, z + 0.012)
        for y in (h - 0.2, h - 0.28):
            box("ink", xa + 0.08, y, z + 0.012, xa + w - 0.08, y + 0.02, z + 0.02)
        part("brass", xa + w - 0.07, h / 2, z + 0.02, 0.03, 0.08, 0.02)


def safe(x, z):
    part("ink", x, 0.38, z, 0.46, 0.76, 0.46)
    part("steel", x, 0.4, z + 0.235, 0.36, 0.6, 0.01)
    part("brass", x + 0.06, 0.45, z + 0.25, 0.12, 0.03, 0.12, "cylinder", rx=math.pi / 2)
    part("brass", x - 0.1, 0.45, z + 0.25, 0.03, 0.14, 0.03)


def flipchart(x, z):
    for s in (-1, 1):
        part("bark", x + s * 0.25, 0.75, z, 0.04, 1.5, 0.04, rz=s * 0.08)
    part("bark", x, 0.75, z - 0.25, 0.04, 1.5, 0.04, rx=-0.15)
    part("snow", x, 1.2, z + 0.03, 0.58, 0.7, 0.02)
    for k, c in enumerate(("blue", "red", "jade")):
        part(c, x - 0.05 + 0.04 * k, 1.35 - 0.15 * k, z + 0.045, 0.36 - 0.08 * k, 0.03, 0.005)
    part("brass", x, 1.57, z + 0.03, 0.62, 0.04, 0.04)


def side_table(x, z):
    round_table(x, z, 0.25, 0.57)
    part("ice", x - 0.05, 0.68, z, 0.12, 0.22, 0.12, "cylinder")
    for dx in (0.12, 0.15):
        part("snow", x + dx, 0.6, z + (0.1 if dx < 0.13 else -0.08), 0.07, 0.08, 0.07, "cylinder")


def arcade(x, z, yaw):
    g = group(x, 0, z, ry=yaw)
    part("purple", 0, 0.8, 0, 0.6, 1.6, 0.55, parent=g)
    part("ink", 0, 1.22, 0.28, 0.5, 0.42, 0.02, parent=g)
    part("screenoff", 0, 1.22, .295, .44, .36, .006, parent=g)
    for i in range(9):
        part(("jade","gold","rose")[i%3], .093*(i%3-1), 1.354-.038*(i//3), .302, .084, .027, .006, parent=g)
    part("screen", -.055, 1.096, .302, .103, .016, .008, parent=g)
    oval("lamp", .024, 1.172, .302, .024, .024, .008, parent=g)
    part("graphite", 0, .485, .278, .339, .47, .016, parent=g)
    part("brass", .09, .634, .292, .068, .027, .016, parent=g)
    for side in (-1, 1):
        part("vellum", side*.292, .799, .281, .018, 1.561, .024, parent=g)
    part("purple", 0, 0.92, 0.33, 0.6, 0.08, 0.2, rx=-0.3, parent=g)
    part("red", -0.12, 0.98, 0.37, 0.05, 0.08, 0.05, "cylinder", parent=g)
    for k in range(2):
        part("gold", 0.06 + 0.1 * k, 0.97, 0.37, 0.05, 0.03, 0.05, "cylinder", parent=g)
    part("lamp", 0, 1.53, 0.28, 0.5, 0.1, 0.02, parent=g)


def bench(x, z, yaw, length=1.4):
    # A slatted bench facing local +Z with its back rest behind.
    g = group(x, 0, z, ry=yaw)
    oak_top(0, 0.46, 0.04, length, 0.36, parent=g)
    for s in (-1, 1):
        part("graphite", s * (length / 2 - 0.11), 0.214, 0.04, 0.06, 0.428, 0.314, parent=g)
        part("graphite", s * (length / 2 - 0.11), 0.567, -0.153, 0.041, 0.378, 0.04, parent=g)
        part("fabric", s * length / 4, 0.671, -0.13, length / 2 - 0.025, 0.282, 0.087, parent=g)


def vending(x, z, yaw):
    # A drinks machine 0.9 wide, its glass front on local +Z.
    g = group(x, 0, z, ry=yaw)
    part("teal", 0, 0.925, 0, 0.9, 1.85, 0.44, parent=g)
    part("ink", -0.12, 1.15, 0.225, 0.6, 1.2, 0.01, parent=g)
    colors = ["red", "gold", "jade", "rose", "blue"]
    for row in range(4):
        for col in range(3):
            part(colors[(row + col) % len(colors)], -0.32 + 0.2 * col, 0.72 + row * 0.28, 0.232, 0.12, 0.16, 0.01, parent=g)
    part("lamp", 0.33, 1.4, 0.226, 0.14, 0.4, 0.01, parent=g)
    part("ink", -0.12, 0.24, 0.226, 0.5, 0.22, 0.01, parent=g)


def core(x0, z0, x1, z1):
    # Keep the executive desktop and decision tray inside the original footprint.
    box("slate", x0, 0, z0, x1, 0.014, 0.5)
    with _wall("n", 2.08):
        box("pine", x0, 0, z0, x1, 2.05, z0 + 0.12)
    for x in (x0, x1):
        box("brass", x, 0, z0, x + 0.06, 2.08, z0 + 0.15)
        box("glass", x, 0, z0 + 0.15, x + 0.05, 1.12, z1)
    with _wall("n", 2.08, decor=True):
        logo_letters(-2.82, 1.43, z0 + 0.14, .32, "snow")
        for x in (x0+.12, x1-.12):
            for k in range(4):
                part("vellum", x+(.11*k if x < -2.82 else -.11*k), 1.025, z0+.14, .069, 2.05, .045)
        part("lamp", (x0+x1)/2, 1.995, z0+.145, x1-x0-1.13, .023, .035)
    chair(-2.8, -1.68, 0)
    _work_surface(-2.8, -0.905, 0.82, 2.62, 0.79)
    for x in (-3.826, -1.774):
        part("graphite", x, 0.041, -0.901, 0.421, 0.082, 0.642)
        part("stone", x, 0.431, -0.901, 0.449, 0.71, 0.674)
    part("felt", -2.8, 0.475, -0.596, 1.638, 0.519, 0.045)
    _place("plant", -3.749, 0.82, -0.826, scale=0.31)
    for k in range(3):
        part(("graphite", "snow", "moss")[k], -2.0, 0.837 + k * 0.034, -0.928, 0.431, 0.034, 0.337, ry=0.06 * k)
    plant(-4.1, -2, 1.05)


def facilities(x0, z0, x1, z1, servers):
    box("slate" if servers else "stone", x0, 0, z0, x1, 0.02, z1)
    box("steel", x0, 0, z0, x1, 1.82, z0 + 0.14)
    if servers:
        for x in (x0 + 0.7, x1 - 0.88):
            for z in (-1.8, -0.45, 0.9):
                rack(x, z, units=4)
        return
    for z in (-2.2, -0.66, 0.88):
        box("shade", x0, 0, z, x1 - 0.75, 1.44, z + 0.08)
        part("snow", x0 + 0.63, 0.24, z + 0.72, 0.46, 0.48, 0.65, "cylinder")
    box("vellum", x1 - 0.6, 0, -2.2, x1, 0.8, 2.3)
    for z in (-1.5, 0, 1.5):
        part("snow", x1 - 0.34, 0.85, z, 0.42, 0.1, 0.52)
    box("steel", x0, 0, z1 - 0.08, x1, 1.45, z1)
    # An opaque, ribbed canopy keeps the stalls out of view even from a vertical camera.
    box("stone", x0, 1.48, z0, x1, 1.58, z1)
    for i in range(8):
        x = x0 + (x1-x0)*(i+.5)/8
        part("vellum", x, 1.597, (z0+z1)/2, (x1-x0)/8-.021, .034, z1-z0-.09)
    for z in (z0+.57, z1-.57):
        part("felt", (x0+x1)/2, 1.633, z, x1-x0-.3, .044, .44)
        for side in (-1,1):
            _place("plant", (x0+x1)/2+side*.44, 1.655, z, scale=.39)


def project_wall(x0, z0, x1, z1):
    with _wall("n", 2.21):
        box("pine", x0, 0, z0, x1, 2.15, z1 - 0.09)
        box("brass", x0, 2.15, z0, x1, 2.21, z1)
        box("ink", x0 + 0.12, 0.34, z1 - 0.09, x1 - 0.12, 2.03, z1)
        for i, color in enumerate(("gold", "rose", "blue", "jade")):
            x = x0 + 0.75 + i * 1.1
            part(color, x, 1.68, z1 + 0.02, 0.83, 0.09, 0.04)
            for j in range(3):
                cy = 1.35 - j * .31
                part("steel", x, cy, z1+.016, .83, .22, .032)
                part(color, x-.322, cy, z1+.039, .072, .014, .072, "cylinder", rx=math.pi/2)
                part("cloud", x-.015, cy+.025, z1+.042, .4, .024, .009)
                part("fabric", x-.101, cy-.037, z1+.042, .23, .021, .009)
    part("teal", 1.82, 0.014, 0, 4.05, 0.015, 2.66, "cylinder")
    part("mint", 1.82, 0.023, 0, 3.9, 0.015, 2.51, "cylinder")


def espresso_machine(x, y, z):
    g = group(x, y, z)
    part("graphite", 0, .238, -.072, .395, .468, .2, parent=g)
    part("steel", 0, .037, .024, .39, .066, .36, parent=g)
    part("felt", 0, .071, .123, .307, .009, .131, parent=g)
    part("stone", 0, .373, .034, .409, .181, .307, parent=g)
    part("graphite", 0, .249, .115, .125, .078, .105, parent=g)
    part("ink", 0, .376, .192, .198, .079, .012, parent=g)
    for side in (-1, 1):
        part("lamp", side*.055, .378, .2, .044, .015, .005, parent=g)
        part("steel", side*.149, .375, .199, .056, .021, .056, "cylinder", rx=math.pi/2, parent=g)
    part("snow", 0, .129, .108, .106, .107, .106, "cylinder", parent=g)
    part("roast", 0, .183, .108, .085, .004, .085, "cylinder", parent=g)
    part("snow", .061, .138, .108, .034, .042, .016, parent=g)


def coffee_bar(x0, z0, x1, z1):
    # A coffee bar along the core's south face, its counter toward the corridor.
    box("stone", x0, 0, z0, x1, 1.005, z1)
    oak_top((x0 + x1) / 2, 1.04, (z0 + z1) / 2, x1 - x0, z1 - z0)
    espresso_machine(x0+.55, 1.04, (z0+z1)/2)
    for i in range(3):
        x = x0 + (i+.5)*(x1-x0)/3
        part("fabric", x, .512, z1+.008, (x1-x0)/3-.025, .893, .022)
        part("graphite", x, .858, z1+.035, .152, .016, .04)
    for k in range(4):
        part("snow", x0 + 1.09 + k * 0.17, 1.1, (z0 + z1) / 2, 0.1, 0.12, 0.1, "cylinder")
    _place("plant", x1-.25, 1.04, (z0+z1)/2, scale=.36)


def _front(rid, hw, kind):
    # The pieces keep to the zone's front-left corner and the plant to its front-right; a glass office is too narrow for either.
    if hw < 3:
        return
    start = len(objects)
    _front_pieces(rid)
    for o in objects[start:]:
        o["x"] -= hw - 3
        if kind == "desk":
            o["posZ"] += _FRONT_DZ
    if rid != "lobby":
        plant(2.65 + (hw - 3), 2.11, 0.95)


def _front_pieces(rid):
    if rid == "product":
        mobile_board(-2.7, -1.3, 1.35, "kanban")
        high_table(-0.9, 1.95)
        part("gold", -0.98, 1.05, 1.9, 0.12, 0.02, 0.12)
        part("rose", -0.82, 1.05, 2.02, 0.12, 0.02, 0.12)
    elif rid == "design":
        drafting_table(-1.9, 1.85)
        swatch_stand(-0.8, 2.0)
    elif rid == "engineering":
        beanbag(-2.2, 1.82, "jade")
        beanbag(-1.3, 2.0, "gold")
        round_table(-1.76, 2.18, .192, .423)
        part("felt", -1.76, .438, 2.18, .166, .028, .207, ry=.221)
    elif rid == "launch":
        crates(-2.2, 1.85)
        bell(-1.0, 2.0)
    elif rid == "data":
        shelf(-2.8, -1.6, 2.15)
        globe(-1.0, 1.95)
    elif rid == "marketing":
        backdrop(-2.8, -1.7, 1.33, "plum")
        ring_light(-2.25, 1.95)
        camera_tripod(-1.0, 2.0, -math.pi / 2 - 0.4)
    elif rid == "support":
        cooler(-2.55, 1.9)
        printer(-1.6, 1.95)
    elif rid == "ops":
        tool_cart(-2.1, 1.9)
        ups_boxes(-1.0, 2.02)
    elif rid == "security":
        lockers(-2.8, -1.3, 1.6)
        safe(-0.9, 2.0)
    elif rid == "meeting":
        flipchart(-2.3, 1.75)
        side_table(-1.3, 2.1)
    elif rid == "lounge":
        shelf(-2.9, -2.55, 2.35, books=False)
        arcade(-1.9, 1.95, math.pi / 4)
        beanbag(-1.2, 2.12, "rose")


@contextmanager
def furnishing(name):
    global _into
    node = group(0, 0, 0)
    node["id"] = name
    outer, _into = _into, node
    try:
        yield
    finally:
        _into = outer


def _atrium(x0, z0, x1, z1):
    # Keep all three options within the same footprint so changing a furnishing cannot block an existing route.
    with furnishing("atriumCafe"):
        coffee_bar(x0, z0, x1, z1)
    with furnishing("atriumLibrary"):
        box("bark", x0, 0, z0, x1, 1.3, z0 + 0.08)
        for x in (x0, x1 - 0.07):
            box("bark", x, 0, z0, x + 0.07, 1.3, z1)
        for y in (0.05, 0.45, 0.85, 1.25):
            box("bark", x0, y, z0, x1, y + 0.05, z1)
            if y < 1:
                for i in range(15):
                    x = x0 + 0.1 + i * 0.133
                    box(("jade", "gold", "coral", "vellum", "blue")[i % 5], x, y + 0.05, z0 + 0.15, x + 0.12, y + 0.3 + 0.03 * (i % 3), z1 - 0.03)
    with furnishing("atriumGallery"):
        for k, color in enumerate(("rose", "gold", "teal")):
            x, z = x0 + 0.4 + k * 0.7, (z0 + z1) / 2
            part("vellum", x, 0.39, z, 0.46, 0.78, 0.46, "cylinder")
            part("brass", x, 0.8, z, 0.5, 0.04, 0.5, "cylinder")
            for n in range(5):
                part(color, x, 0.89 + 0.135 * n, z, 0.4 - n * 0.044, 0.15, 0.32, ry=0.57 * n)


def _corridor_props_model():
    core(*LAYOUT["core"]["min"], *LAYOUT["core"]["max"])
    for p in LAYOUT["props"]:
        (x0, z0), (x1, z1) = p["min"], p["max"]
        x, z, yaw = (x0 + x1) / 2, (z0 + z1) / 2, p["yaw"]
        if p["kind"] == "project":
            project_wall(x0, z0, x1, z1)
        elif p["kind"] in {"facilities", "servers"}:
            facilities(x0, z0, x1, z1, p["kind"] == "servers")
        elif p["kind"] == "plant":
            with furnishing("atriumPlantW" if x < 0 else "atriumPlantE"):
                plant(x, z, 0.95)
        elif p["kind"] == "bench":
            bench(x, z, yaw, length=max(x1 - x0, z1 - z0))
        elif p["kind"] == "cooler":
            cooler(x, z)
        elif p["kind"] == "vending":
            vending(x, z, yaw)
        elif p["kind"] == "bar":
            _atrium(x0, z0, x1, z1)


def _office_floor():
    # The shell follows the layout: the slab reaches 0.3 m past the walkable bounds, and the walls, columns and window band stand on its edge.
    bx1, bz1 = LAYOUT["bounds"]["max"]
    sx, sz = bx1 + 0.3, bz1 + 0.3
    xs, zs = _GRID_X, _GRID_Z
    # The corridor ring reaches from the core to the rows north and south and to the boardroom and the data team west and east.
    rows = [r for r in LAYOUT["rooms"] if r["center"][1] == 0]
    ring_x = min(abs(r["center"][0]) - r["half"][0] for r in rows)
    north = [r for r in LAYOUT["rooms"] if r["center"][1] < 0]
    ring_z = min(abs(r["center"][1]) - r["half"][1] for r in north)
    # Slab and the indigo ground disc that replaces the sky around the building, wide enough that its edge stays beyond the far plane of the overview turned east or west.
    _place("limestone_floor", 0, 0, 0, scale=(2*sx, 1, 2*sz), source="finish", only="paving")
    part("indigo", 0, -0.35, 0, 240, 0.3, 240, "cylinder")
    # Stone perimeter walkway, 1.5 m wide.
    for s in (-1, 1):
        box("stone", -sx, 0, s * zs[-1] - 0.75, sx, 0.008, s * zs[-1] + 0.75)
        box("stone", s * xs[-1] - 0.75, 0, -(zs[-1] - 0.75), s * xs[-1] + 0.75, 0.008, zs[-1] - 0.75)
    # A flush timber insert marks the central hall. The movement grid has no physical rails.
    _place("ash_floor", 0, 0, 0, scale=(2*ring_x, 1, 2*ring_z), source="finish", only="parquet")
    for side in (-1, 1):
        part("bark", side*ring_x, .003, 0, .024, .006, 2*ring_z)
        part("bark", 0, .003, side*ring_z, 2*ring_x, .006, .024)
    # Corner columns.
    for cx in (-1, 1):
        for cz in (-1, 1):
            part("snow", cx * (bx1 + 0.1), 1.5, cz * (bz1 + 0.1), 0.44, 3.0, 0.44)
            part("brass", cx * (bx1 + 0.1), 3.04, cz * (bz1 + 0.1), 0.52, 0.08, 0.52)
    # North wall: sill, opaque window band, header and mullions every 3 m.
    with _wall("n", 2.76):
        box("snow", -sx, 0, -sz, sx, 0.9, -sz + 0.15)
        box("ice", -sx, 0.9, -sz + 0.035, sx, 2.6, -sz + 0.115)
        box("stone", -sx, 2.6, -sz - 0.005, sx, 2.76, -sz + 0.155)
        box("vellum", -sx, .88, -sz, sx, .95, -sz+.28)
        box("snow", -sx, 2.23, -sz+.114, sx, 2.27, -sz+.16)
        # A two-depth skyline within the glazing recess, lowered with the window wall.
        skyline = random.Random(67)
        for layer in range(2):
            for i in range(44):
                height = skyline.uniform(.25, 1.12) - layer*.19
                x = (i-21.5)*.835 + layer*.27
                part("far" if layer else "tint", x, .9+height/2, -sz+.12+layer*.01, skyline.uniform(.49,.83), height, .008)
        for i in range(-5, 6):
            part("snow", 3*i, 1.745, -sz+.185, .092, 1.7, .08)
        n = int(sx // 3)
        for k in range(-n, n + 1):
            box("steel", 3 * k - 0.04, 0.9, -sz + 0.015, 3 * k + 0.04, 2.6, -sz + 0.135)
    # East and west sills.
    for s in (-1, 1):
        box("snow", s * (sx - 0.075) - 0.075, 0, -sz + 0.15, s * (sx - 0.075) + 0.075, 0.9, sz - 0.15)
        box("brass", s * (sx - 0.075) - 0.095, 0.9, -sz + 0.15, s * (sx - 0.075) + 0.095, 0.94, sz - 0.15)
    # South kerb, low so it never blocks the camera, open in front of the lobby.
    lobby = next(r for r in LAYOUT["rooms"] if r["id"] == "lobby")
    g0, g1 = lobby["center"][0] + lobby["door"][0], lobby["center"][0] + lobby["door"][1]
    for x0, x1 in ((-sx, g0), (g1, sx)):
        box("snow", x0, 0, sz - 0.15, x1, 0.3, sz)
        box("brass", x0, 0.3, sz - 0.17, x1, 0.34, sz + 0.02)
    box("brass", g0, 0, sz - 0.14, g1, 0.02, sz - 0.01)
    _corridor_props_model()


def build_office():
    global _office
    _write_materials(_OFFICE_FINISH)
    _office = True
    _office_floor()
    export("office_floor")
    for room in LAYOUT["rooms"]:
        room_shell(room)
        {"desk": _desk_room, "meeting": _meeting_room, "lounge": _lounge_room, "lobby": _lobby_room}[room["kind"]](room)
        _front(room["id"], room["half"][0], room["kind"])
        export("office_" + room["id"])
    _office = False
    _write_materials({})


build_office()
if "--office" in sys.argv:
    sys.exit(0)


blender = shutil.which("blender") or "/Applications/Blender.app/Contents/MacOS/Blender"
subprocess.run(
    [
        blender,
        "--background",
        "--factory-startup",
        "-t",
        "3",
        "--python-exit-code",
        "1",
        "--python",
        str(out / "cast.py"),
    ],
    check=True,
)
rng = random.Random(38)
oval("rose", 0, 0, 0, 0.086, 0.023, 0.056)
export("petal")


def inlay(x, y, z, w, h):
    # Recessed enamel with paired corner lozenges.
    for s in (-1, 1):
        part("brass", x + s * w / 2, y, z, 0.046, h, 0.06)
        part("brass", x, y + s * h / 2, z, w, 0.046, 0.06)
        for t in (-1, 1):
            u, v = x + s * w / 2, y + t * h / 2
            part("gold", u, v, z + 0.045, 0.15, 0.15, 0.05, rz=math.pi / 4)
            part("pine", u, v, z + 0.077, 0.096, 0.096, 0.025, rz=math.pi / 4)
            part(
                "brass",
                u - s * 0.125,
                v - t * 0.125,
                z,
                0.35,
                0.025,
                0.04,
                rz=-s * t * math.pi / 4,
            )


def finial(x, y, z, radius):
    for i in range(4):
        part(
            "brass" if i % 2 else "gold",
            x,
            y,
            z,
            radius * 0.15,
            radius * (1 if i % 2 else 1.75),
            0.053,
            rz=math.pi * i / 4,
        )
    part("gold", x, y, z + 0.036, radius * 0.69, radius * 0.69, 0.044, rz=math.pi / 4)
    part("pine", x, y, z + 0.062, radius * 0.52, radius * 0.52, 0.021, rz=math.pi / 4)
    part("ice", x, y, z + 0.085, radius * 0.31, radius * 0.31, 0.028, rz=math.pi / 4)


# Mission stations on the far edge of the terrace.
for sign in [-1, 1]:
    part("gold", sign * 1.67, 1.13, 0, 0.09, 2.26, 0.095)
    part("steel", sign * 1.67, 0.067, 0, 0.45, 0.134, 0.76)
part("ink", 0, 1.96, 0, 3.66, 2, 0.14)
part("indigo", 0, 1.96, 0.077, 3.5, 1.84, 0.04)
inlay(0, 1.96, 0.137, 3.52, 1.85)
finial(0, 2.96, 0.19, 0.33)
for i in range(6):
    part(
        ["bronze", "garnet", "pine"][i % 3],
        i % 3 * 0.95 - 0.94,
        1.6 + i // 3 * 0.71,
        0.13,
        0.66,
        0.51,
        0.02,
        rz=0.075 * (-1) ** i,
    )
    part(
        "brass",
        i % 3 * 0.95 - 0.94,
        1.793 + i // 3 * 0.71,
        0.16,
        0.08,
        0.08,
        0.031,
        rz=0.785,
    )
    for k in range(2):
        part(
            "snow",
            i % 3 * 0.95 - 0.94,
            1.61 + i // 3 * 0.71 - 0.102 * k,
            0.16,
            0.38 - 0.08 * k,
            0.031,
            0.018,
        )
export("product")
for sign in [-1, 1]:
    part("steel", sign * 1.94, 1.6, 0, 0.9, 3.2, 0.84)
    for k in range(10):
        part("ink", sign * 1.94, 0.24 + k * 0.301, 0.421, 0.78, 0.24, 0.025)
        part("jade", sign * 1.94, 0.24 + k * 0.301, 0.446, 0.56, 0.024, 0.018)
part("ink", 0, 1.86, 0, 3, 1.82, 0.18)
inlay(0, 1.86, 0.129, 2.9, 1.72)
finial(0, 2.78, 0.17, 0.24)
for k in range(8):
    part(
        ["ice", "jade", "gold"][k % 3],
        -0.7 + (k % 4) * 0.29,
        2.48 - k * 0.164,
        0.108,
        1 + (k % 3) * 0.26,
        0.065,
        0.022,
    )
export("engineering")
part("steel", 0, 0.192, 0, 3.4, 0.384, 3.4, "cylinder")
part("jade", 0, 0.413, 0, 3.1, 0.07, 3.1, "cylinder")
oval("vellum", 0, 2.23, 0, 1.61, 3.87, 1.61)
oval("pine", 0, 3.59, 0, 1.21, 1.33, 1.21)
for y, r in [(1.34, 1.46), (1.45, 1.5), (3.16, 1.44), (3.26, 1.39)]:
    part("brass", 0, y, 0, r, 0.059, r, "cylinder")
finial(0, 1.901, 0.812, 0.31)
for sign in [-1, 1]:
    oval("pine", sign * 0.766, 1.25, 0, 0.64, 1.81, 0.59, rz=sign * 0.41)
oval("ink", 0, 2.58, 0.732, 0.83, 0.83, 0.23)
oval("ice", 0, 2.58, 0.812, 0.67, 0.67, 0.17)
export("launch")

# Design studio: a swatch wall between two drafting easels.
part("ink", 0, 1.96, 0, 3.66, 2, 0.14)
inlay(0, 1.96, 0.087, 3.52, 1.85)
finial(0, 2.96, 0.14, 0.33)
for i in range(15):
    part(
        ["rose", "gold", "jade", "blue", "plum"][i % 5],
        -1.32 + (i % 5) * 0.66,
        1.42 + (i // 5) * 0.52,
        0.1,
        0.5,
        0.38,
        0.025,
    )
for sign in [-1, 1]:
    x = sign * 2.55
    for leg in [-1, 1]:
        part("bark", x + leg * 0.38, 0.95, 0.5, 0.06, 1.9, 0.06, rz=leg * 0.18)
    part("bark", x, 0.88, 0.62, 0.06, 1.76, 0.06, rx=-0.32)
    part("bark", x, 0.92, 0.36, 1.05, 0.06, 0.12)
    part("snow", x, 1.58, 0.4, 1.12, 1.24, 0.035, rx=-0.08)
    part("brass", x, 1.58, 0.37, 1.2, 1.32, 0.02, rx=-0.08)
    oval("sea" if sign < 0 else "rose", x - 0.15, 1.7, 0.44, 0.42, 0.42, 0.04)
    part("ink", x + 0.2, 1.38, 0.44, 0.5, 0.04, 0.02, rz=0.3)
export("design")

# Meeting room: a round table before a whiteboard of sticky notes.
part("steel", 0, 1.86, -0.1, 4.2, 2.1, 0.12)
part("snow", 0, 1.86, -0.02, 4, 1.92, 0.05)
finial(0, 3.05, 0.04, 0.3)
for i in range(12):
    part(
        ["gold", "rose", "ice", "lime"][i % 4],
        -1.5 + (i % 6) * 0.6,
        2.36 - (i // 6) * 0.62,
        0.02,
        0.4,
        0.4,
        0.018,
        rz=0.06 * (-1) ** i,
    )
part("ink", -0.4, 1.12, 0.02, 2.4, 0.03, 0.012)
part("steel", 0, 0.9, 0, 4.1, 0.05, 0.16)
part("bark", 0, 0.78, 1.6, 2, 0.08, 2, "cylinder")
part("brass", 0, 0.8, 1.6, 2.04, 0.03, 2.04, "cylinder")
part("steel", 0, 0.38, 1.6, 0.24, 0.76, 0.24, "cylinder")
part("steel", 0, 0.03, 1.6, 0.9, 0.06, 0.9, "cylinder")
# Chairs ring the far half of the table so the near side stays open to the cast.
for k in range(5):
    a = math.pi * (0.1 + 0.2 * k)
    for radius, y, h, d in [(1.25, 0.46, 0.07, 0.48), (1.5, 0.78, 0.6, 0.07)]:
        part("teal", radius * math.cos(a), y, 1.6 - radius * math.sin(a), 0.48, h, d, ry=a - math.pi / 2)
    part("steel", 1.25 * math.cos(a), 0.22, 1.6 - 1.25 * math.sin(a), 0.07, 0.44, 0.07)
part("brass", 0, 3.4, 1.6, 0.03, 1.6, 0.03)
part("gold", 0, 2.55, 1.6, 0.7, 0.12, 0.7, "cylinder")
oval("vellum", 0, 2.45, 1.6, 0.5, 0.18, 0.5)
export("meeting")

# Lounge: sofa, coffee bar and plants under an arched window.
part("ice", 0, 2.3, -0.1, 2.6, 2.2, 0.06)
for i in range(19):
    a = math.pi * (i / 18 - 0.5)
    part("brass", 1.3 * math.sin(a), 3.4 + 1.3 * math.cos(a), -0.06, 0.24, 0.07, 0.07, rz=-a)
part("ice", 0, 3.6, -0.1, 2.3, 0.9, 0.06)
for x in [-1.3, 0, 1.3]:
    part("brass", x, 2.3, -0.04, 0.06, 2.2, 0.05)
part("brass", 0, 2.3, -0.04, 2.6, 0.06, 0.05)
part("plum", 0, 0.32, 1.1, 2.6, 0.36, 0.95)
part("plum", 0, 0.82, 0.7, 2.6, 0.7, 0.24)
for sign in [-1, 1]:
    part("wine", sign * 1.38, 0.5, 1.1, 0.24, 0.62, 0.98)
for k in range(3):
    oval("pink", -0.8 + k * 0.8, 0.62, 1.1, 0.7, 0.22, 0.7)
    oval("rose" if k % 2 else "vellum", -0.8 + k * 0.8, 0.92, 0.88, 0.36, 0.36, 0.14)
part("bark", 2.65, 0.55, 0.6, 1.1, 1.1, 0.7)
part("brass", 2.65, 1.12, 0.6, 1.18, 0.05, 0.78)
part("steel", 2.5, 1.42, 0.45, 0.4, 0.56, 0.36)
part("ink", 2.5, 1.38, 0.64, 0.24, 0.14, 0.02)
for k in range(3):
    part("snow", 2.4 + k * 0.22, 1.21, 0.86, 0.12, 0.13, 0.12, "cylinder")
part("bark", 0, 0.36, 2.15, 1.2, 0.06, 0.6)
for leg in [-1, 1]:
    part("bark", leg * 0.5, 0.17, 2.15, 0.06, 0.34, 0.5)
part("snow", 0.2, 0.44, 2.15, 0.14, 0.12, 0.14, "cylinder")
plant(-2.6, 0.5, 1.2)
plant(-3.4, 1.4, 0.9)
export("lounge")

# Reception: a curved front desk below the company crest.
part("stone", 0, 2.2, -0.1, 4.4, 2.6, 0.12)
finial(0, 2.75, 0.02, 0.62)
for sign in [-1, 1]:
    part("teal", sign * 1.75, 2.2, -0.02, 0.32, 2.4, 0.05)
for k in range(9):
    a = math.pi * (k / 8 - 0.5) * 0.7
    part("bark", 1.7 * math.sin(a), 0.5, 1.4 - 1.7 * math.cos(a) * 0.45, 0.62, 1, 0.3, ry=-a)
    part("brass", 1.7 * math.sin(a), 1.02, 1.4 - 1.7 * math.cos(a) * 0.45, 0.66, 0.05, 0.36, ry=-a)
part("steel", -0.5, 1.22, 0.75, 0.5, 0.36, 0.04, rx=-0.2)
part("tint", -0.5, 1.22, 0.78, 0.44, 0.3, 0.02, rx=-0.2)
oval("rose", 0.6, 1.16, 0.8, 0.22, 0.2, 0.22)
plant(-2.9, 0.6, 1.1)
plant(2.9, 0.6, 1.1)
export("lobby")

# Data: a dashboard wall of bar and line charts above two analyst desks.
part("ink", 0, 2.1, -0.1, 4.6, 2.5, 0.12)
inlay(0, 2.1, -0.02, 4.45, 2.35)
for i, h in enumerate([0.5, 0.8, 0.65, 1.1, 0.9, 1.35]):
    part("jade" if i % 2 else "sea", -1.9 + i * 0.3, 1.25 + h / 2, 0.02, 0.2, h, 0.03)
pts = [(0.3, 1.5), (0.75, 1.9), (1.2, 1.7), (1.65, 2.35), (2.0, 2.6)]
for (x0, y0), (x1, y1) in zip(pts, pts[1:]):
    a = math.atan2(y1 - y0, x1 - x0)
    part("gold", (x0 + x1) / 2, (y0 + y1) / 2, 0.03, math.hypot(x1 - x0, y1 - y0), 0.05, 0.03, rz=a)
for x, y in pts:
    oval("snow", x, y, 0.05, 0.1, 0.1, 0.05)
for sign in [-1, 1]:
    part("bark", sign * 1.3, 0.72, 1.2, 1.6, 0.06, 0.7)
    part("steel", sign * 1.3, 0.36, 1.2, 0.08, 0.72, 0.5)
    part("ink", sign * 1.3, 1.05, 1.0, 0.7, 0.44, 0.04)
    part("ice", sign * 1.3, 1.05, 1.03, 0.62, 0.36, 0.01)
export("data")

# Marketing: campaign posters, a display stand and a brass megaphone.
for i, c in enumerate(["rose", "gold", "sea", "plum"]):
    x = -2.1 + i * 1.4
    part("snow", x, 2.3, -0.08, 1.1, 1.5, 0.04, rz=0.04 * (-1) ** i)
    part(c, x, 2.45, -0.05, 0.9, 0.8, 0.02, rz=0.04 * (-1) ** i)
    part("ink", x, 1.85, -0.05, 0.7, 0.08, 0.02)
    part("ink", x, 1.72, -0.05, 0.5, 0.06, 0.02)
part("steel", 0, 0.42, 1.3, 1.2, 0.84, 1.2, "cylinder")
part("gold", 0, 0.86, 1.3, 1.26, 0.05, 1.26, "cylinder")
part("vellum", -0.2, 1.1, 1.3, 0.3, 0.44, 0.3)
part("rose", 0.25, 1.02, 1.25, 0.24, 0.28, 0.24, "cylinder")
part("brass", 2.4, 0.6, 1.1, 0.08, 1.2, 0.08)
part("brass", 2.4, 1.3, 1.25, 0.36, 0.2, 0.36, "cylinder", rx=1.2)
part("gold", 2.4, 1.38, 1.5, 0.6, 0.06, 0.6, "cylinder", rx=1.2)
export("marketing")

# Support: headset stations facing a ticket board.
part("steel", 0, 2.2, -0.1, 4.4, 2, 0.1)
part("snow", 0, 2.2, -0.04, 4.2, 1.82, 0.03)
for col, c in enumerate(["red", "gold", "jade"]):
    part(c, -1.4 + col * 1.4, 3.0, -0.01, 1.2, 0.14, 0.02)
    for row in range(3 - col % 2):
        part("vellum", -1.4 + col * 1.4, 2.6 - row * 0.4, -0.01, 1.0, 0.3, 0.02)
for k in range(3):
    x = -1.8 + k * 1.8
    part("bark", x, 0.72, 1.2, 1.3, 0.06, 0.66)
    part("steel", x, 0.36, 1.2, 0.08, 0.72, 0.5)
    part("ink", x, 1.0, 1.0, 0.56, 0.36, 0.04)
    for s in [-1, 1]:
        oval("ink", x + 0.45 + s * 0.12, 0.84, 1.3, 0.08, 0.1, 0.08)
    part("ink", x + 0.45, 0.94, 1.3, 0.28, 0.03, 0.04)
export("support")

# Operations: server racks with status lights around a monitoring screen.
for sign in [-1, 1]:
    for j in range(2):
        x = sign * (1.7 + j * 0.75)
        part("ink", x, 1.1, 0.2, 0.66, 2.2, 0.7)
        for k in range(8):
            part("steel", x, 0.3 + k * 0.24, 0.56, 0.58, 0.18, 0.02)
            oval("jade" if (k + j) % 3 else "gold", x + 0.2, 0.3 + k * 0.24, 0.58, 0.04, 0.04, 0.02)
part("ink", 0, 2.0, -0.05, 2.2, 1.4, 0.1)
part("pine", 0, 2.0, 0.01, 2.05, 1.25, 0.02)
for i in range(16):
    part("jade", -0.9 + i * 0.12, 2.0 + 0.3 * math.sin(i * 0.8), 0.03, 0.1, 0.04, 0.02)
part("bark", 0, 0.72, 1.3, 1.8, 0.06, 0.7)
part("steel", 0, 0.36, 1.3, 0.08, 0.72, 0.5)
export("ops")

# Security: a round vault door flanked by locked cabinets and a shield crest.
part("steel", 0, 1.9, -0.05, 3.2, 3.6, 0.12)
part("steel", 0, 1.7, 0.05, 2.1, 0.22, 2.1, "cylinder", rx=math.pi / 2)
part("shade", 0, 1.7, 0.18, 1.8, 0.06, 1.8, "cylinder", rx=math.pi / 2)
for i in range(6):
    a = i * math.pi / 3
    part("brass", 0.42 * math.sin(a), 1.7 + 0.42 * math.cos(a), 0.24, 0.07, 0.62, 0.05, rz=-a)
oval("gold", 0, 1.7, 0.26, 0.24, 0.24, 0.1)
part("blue", 0, 3.3, 0.02, 0.6, 0.5, 0.04)
part("blue", 0, 3.0, 0.02, 0.42, 0.42, 0.04, rz=math.pi / 4)
part("gold", 0, 3.2, 0.05, 0.12, 0.4, 0.02)
for sign in [-1, 1]:
    x = sign * 2.5
    part("steel", x, 1.0, 0.3, 0.9, 2, 0.6)
    for k in range(3):
        part("shade", x, 0.4 + k * 0.6, 0.61, 0.8, 0.5, 0.02)
        part("gold", x + 0.3, 0.4 + k * 0.6, 0.63, 0.06, 0.06, 0.02)
export("security")
part("shade", 0, 0.006, 0, 0.99, 0.008, 0.634, "cylinder")
export("shadow")


# Campus destinations. The rear of each set is at local Z=0, facing the plaza.
# Keep the central aisle clear for the player and three visiting employees.
def pillar(x, z, c="snow", height=4.6):
    part(c, x, height / 2, z, 0.36, height, 0.36, "cylinder")
    for y in [0.19, height - 0.19]:
        part("brass", x, y, z, 0.51, 0.16, 0.51, "cylinder")
        for dy in [-0.127, 0.127]:
            part("gold", x, y + dy, z, 0.416, 0.048, 0.416, "cylinder")
    part("brass", x, height / 2, z + 0.18, 0.023, height - 0.54, 0.022)
    finial(x, height - 0.48, z + 0.21, 0.197)


def arc(x, y, z, radius, color, thick=0.09, steps=36):
    for i in range(steps):
        a = i * math.tau / steps
        part(
            color,
            x + radius * math.sin(a),
            y + radius * math.cos(a),
            z,
            radius * math.tau / steps * 1.04,
            thick,
            0.13,
            rz=-a,
        )


def banner(x, z, color):
    pillar(x, z, "steel", 5.45)
    part("gold", x, 5.39, z, 0.15, 0.42, 0.15, rz=0.785)
    part("gold", x, 4.96, z, 1.59, 0.07, 0.09)
    part(color, x, 3.76, z + 0.15, 1.31, 2.37, 0.043)
    part(color, x, 2.59, z + 0.15, 0.923, 0.923, 0.04, rz=0.785)
    for side in [-1, 1]:
        part("gold", x + side * 0.58, 3.76, z + 0.18, 0.034, 2.3, 0.024)
    part("gold", x, 3.71, z + 0.21, 0.68, 0.68, 0.04, rz=0.785)
    part(color, x, 3.71, z + 0.25, 0.43, 0.43, 0.036, rz=0.785)
    part("snow", x, 3.71, z + 0.29, 0.24, 0.24, 0.034, rz=0.785)


# A suspended brass astrolabe. Leave the sightline through the centre open to the sky.
for sign in (-1, 1):
    pillar(sign * 3.37, 0, "stone", 4.25)
    for j in range(4):
        height = 1.7 - j * 0.33
        part("snow", sign * (2.46 + j * 0.17), height / 2, 0, 0.16, height, 0.33)
        part("gold", sign * (2.46 + j * 0.17), height, 0, 0.17, 0.063, 0.39)
    part("gold", sign * 3.37, 4.29, 0, 0.22, 0.49, 0.22, rz=0.785)
    part("teal", sign * 3.37, 3.26, 0.26, 0.32, 1.96, 0.04)
for radius, c, thick in [
    (2.38, "steel", 0.094),
    (2.32, "gold", 0.042),
    (2.24, "snow", 0.028),
    (1.97, "gold", 0.024),
]:
    arc(0, 2.42, 0, radius, c, thick, 72)
for i in range(48):
    a = i * math.pi / 24
    part(
        "gold",
        2.139 * math.sin(a),
        2.42 + 2.139 * math.cos(a),
        0.06,
        0.027,
        0.214 if i % 4 == 0 else 0.083,
        0.06,
        rz=-a,
    )
    if i % 6 == 0:
        part(
            "gold",
            2.34 * math.sin(a),
            2.42 + 2.34 * math.cos(a),
            0.14,
            0.19,
            0.19,
            0.072,
            rz=0.785,
        )
        part(
            "teal",
            2.34 * math.sin(a),
            2.42 + 2.34 * math.cos(a),
            0.185,
            0.126,
            0.126,
            0.05,
            rz=0.785,
        )
for i in range(8):
    a = i * math.pi / 4
    part(
        "gold",
        0.28 * math.sin(a),
        3.44 + 0.28 * math.cos(a),
        0.06,
        0.056,
        0.78 if i % 2 == 0 else 0.34,
        0.064,
        rz=-a,
    )
arc(0, 3.44, 0, 0.47, "brass", 0.021, 48)
arc(0, 3.44, 0, 0.51, "gold", 0.012, 48)
for sign in [-1, 1]:
    for i in range(3):
        x = sign * (1.22 + i * 0.29)
        y = 2.42 + math.sqrt(1.97**2 - x**2)
        length = 0.65 - i * 0.18
        part("brass", x, y - length / 2, 0, 0.015, length, 0.013)
        finial(x, y - length, 0.02, 0.136 - 0.017 * i)
part("gold", 0, 3.44, 0.12, 0.383, 0.383, 0.08, rz=0.785)
part("jade", 0, 3.44, 0.17, 0.302, 0.302, 0.068, rz=0.785)
part("snow", 0, 3.44, 0.21, 0.105, 0.105, 0.033, rz=0.785)
export("plaza")

# Observatory for planning and checking work across the fleet.
for sign in [-1, 1]:
    banner(sign * 3.6, 1.5, "blue")
part("steel", 0, 1.91, -0.23, 6.5, 3.8, 0.32)
part("ink", 0, 1.91, 0, 6.15, 3.47, 0.23)
inlay(0, 1.91, 0.158, 6.13, 3.49)
finial(0, 3.78, 0.244, 0.427)
for i in range(12):
    part("blue", -2.74 + i * 0.49, 1.9, 0.122, 0.009, 3.4, 0.016)
for i in range(7):
    part("blue", 0, 0.48 + i * 0.46, 0.122, 6.05, 0.009, 0.016)
for j, c in enumerate(["jade", "ice", "teal"]):
    arc(0, 2, 0.19, 0.42 + j * 0.51, c, 0.032)
for i in range(8):
    x = math.sin(2.39 * i) * 2.65
    y = 2 + 1.17 * math.cos(1.72 * i)
    oval("gold" if i % 3 else "red", x, y, 0.32, 0.18, 0.18, 0.14)
part("brass", 0, 2, 0.26, 0.049, 2.74, 0.12, rz=0.62)
for j in range(56):
    a = j * math.tau / 56
    part(
        "gold",
        1.52 * math.sin(a),
        2 + 1.52 * math.cos(a),
        0.27,
        0.016,
        0.155 if j % 7 == 0 else 0.062,
        0.028,
        rz=-a,
    )
export("observatory")

# The archive stacks hold repository folios and a rolling ladder.
for shelf in range(-1, 2):
    x = shelf * 2.3
    part("indigo", x, 2, -0.45, 2.29, 4, 0.25)
    finial(x, 3.94, 0.51, 0.291)
    for i in range(6):
        y = 0.3 + i * 0.69
        part("ink", x, y, 0, 2.29, 0.093, 0.8)
        part("gold", x, y, 0.41, 2.18, 0.04, 0.04)
        if i == 5:
            break
        for j in range(8):
            h = rng.uniform(0.36, 0.58)
            part(
                rng.choice(
                    ["garnet", "pine", "bark", "indigo", "vellum", "steel", "wine"]
                ),
                x - 0.86 + j * 0.246,
                y + 0.05 + h / 2,
                0.09,
                0.226,
                h,
                0.49,
            )
            for dy in [0.1, h - 0.012]:
                part("brass", x - 0.86 + j * 0.246, y + dy, 0.34, 0.203, 0.025, 0.022)
for x in [-3.4, -1.15, 1.15, 3.4]:
    pillar(x, 0.45, "bark", 4)
for x in [1.69, 2.58]:
    part("gold", x, 1.85, 0.9, 0.074, 3.78, 0.074, rx=-0.24)
for j in range(8):
    part("gold", 2.14, 0.25 + j * 0.44, 1.31 - 0.107 * j, 0.92, 0.065, 0.085)
export("archive")

# Recruitment garden with a conservatory and suspended star lanterns.
for sign in (-1, 1):
    pillar(sign * 2.74, 0, "wine", 3.96)
    part("wine", sign * 1.49, 4.33, 0, 3.46, 0.31, 0.88, rz=-sign * 0.31)
    part("gold", sign * 1.49, 4.19, 0.48, 3.6, 0.06, 0.05, rz=-sign * 0.31)
    part("indigo", sign * 2.7, 1.18, 1.36, 1.45, 2.36, 0.83)
    inlay(sign * 2.7, 1.18, 1.80, 1.32, 2.26)
    finial(sign * 2.7, 1.32, 1.84, 0.6)
    for i in range(2):
        arc(sign * 2.7, 1.32, 1.802, 0.44 + i * 0.094, "brass", 0.019)
    for j in range(5):
        x = sign * (0.36 + j * 0.55)
        y = 3.3 - 0.36 * math.sin(j * 1.9)
        part("gold", x, 4, 0, 0.022, 2, 0.025)
        oval("vellum" if j % 2 else "garnet", x, y, 0.1, 0.34, 0.59, 0.34)
        for dy in (-0.207, 0.207):
            part("brass", x, y + dy, 0.1, 0.271, 0.048, 0.271, "cylinder")
        finial(x, y, 0.267, 0.14)
        part("wine", x, y - 0.31, 0.1, 0.22, 0.1, 0.22, "cylinder")
        part("gold", x, y - 0.49, 0.1, 0.055, 0.32, 0.05)
part("wine", 0, 3.84, 0, 6.65, 0.2, 0.58)
part("brass", 0, 3.91, 0.31, 6.75, 0.042, 0.03)
finial(0, 4.1, 0.48, 0.454)
export("guild")

# Clockwork mill with selectable schedules and workflows.
for x, y, r in [(-2, 2.68, 1.07), (1.9, 1.6, 1.38), (-0.19, 1.42, 0.88)]:
    part("steel", x, y, 0, 2 * r, 0.18, 2 * r, "cylinder", rx=math.pi / 2)
    arc(x, y, 0.16, r * 0.91, "brass", 0.054, 48)
    arc(x, y, 0.16, r * 0.65, "gold", 0.021, 48)
    for k in range(48):
        a = math.tau * k / 48
        part(
            "vellum",
            x + r * 0.78 * math.sin(a),
            y + r * 0.78 * math.cos(a),
            0.18,
            0.026,
            r * (0.17 if k % 4 == 0 else 0.06),
            0.05,
            rz=-a,
        )
    for k in range(12):
        a = math.tau * k / 12
        part(
            "gold", x + r * math.sin(a), y + r * math.cos(a), 0, 0.22, 0.35, 0.2, rz=-a
        )
    for a in [0, 0.97]:
        part(
            "snow",
            x - r * 0.32 * math.sin(a),
            y + r * 0.32 * math.cos(a),
            0.23,
            0.079,
            r * 0.71,
            0.06,
            rz=a,
        )
    oval("jade", x, y, 0.27, 0.25, 0.25, 0.16)
for x in [-3.53, 3.53]:
    pillar(x, 0, "teal", 4.18)
part("gold", 0, 3.95, 0, 7.6, 0.17, 0.31)
export("mill")

# Signal house, a glowing model of the connected computers.
for sign in (-1, 1):
    for i in range(3):
        x = sign * (1.92 + i * 0.59)
        h = 2.85 + math.cos(i * 2.3)
        part("steel", x, h / 2, 0, 0.47, h, 0.56)
        part("brass", x, h, 0, 0.58, 0.09, 0.63)
        finial(x, h + 0.166, 0, 0.24)
        for k in range(6):
            part("jade", x, h - 0.22 - k * 0.24, 0.29, 0.32, 0.084, 0.036)
arc(0, 2.48, 0, 1.42, "teal", 0.14)
arc(0, 2.48, 0.08, 1.17, "gold", 0.052)
oval("pine", 0, 2.48, 0, 1.83, 1.83, 1.83)
arc(0, 2.48, 0.75, 0.669, "brass", 0.031)
finial(0, 2.48, 0.96, 0.65)
for i in range(5):
    a = i * math.tau / 5
    oval("snow", 1.42 * math.cos(a), 2.48 + 1.42 * math.sin(a), 0.16, 0.27, 0.27, 0.27)
part("steel", 0, 0.48, 0, 2.76, 0.95, 1.53, "cylinder")
export("relay")

# Atelier. A screen, workbench and model on its adjustable plinth.
for i in range(2):
    x = -1.42 + i * 2.84
    part("steel", x, 1.51, 0, 0.156, 3, 0.17)
    part("ink", x, 2.59, 0.06, 2.77, 1.96, 0.22)
    part("indigo" if i else "pine", x, 2.59, 0.176, 2.55, 1.75, 0.035)
    inlay(x, 2.59, 0.202, 2.59, 1.82)
    finial(x, 3.56, 0.248, 0.267)
    for k in range(7):
        part(
            "snow" if k % 2 else "gold",
            x - 0.5 + k % 3 * 0.32,
            3.24 - k * 0.216,
            0.22,
            1.05 + 0.25 * math.sin(k),
            0.034,
            0.038,
        )
part("bark", 0, 1.23, 0.15, 6.6, 0.21, 1.4)
for sign in [-1, 1]:
    part("steel", sign * 2.6, 0.6, 0.1, 0.53, 1.2, 0.97)
    banner(sign * 3.69, 1.54, "plum")
export("atelier")

# The studio hall: a round floor whose twelve brass spokes lead to the room sets at radius 16.
part("stone", 0, -0.1, 0, 35, 0.2, 35, "cylinder")
for radius, color, y in [(17.4, "brass", 0.004), (17.1, "stone", 0.008), (12.4, "tile", 0.012), (11.9, "stone", 0.016), (4.6, "tile", 0.02), (4.2, "stone", 0.024)]:
    part(color, 0, y, 0, 2 * radius, 0.01, 2 * radius, "cylinder")
for i in range(12):
    a = math.pi + i * math.tau / 12
    part("brass", -7.6 * math.sin(a), 0.03, -7.6 * math.cos(a), 0.07, 0.012, 6.6, ry=a)
    part("gold", -12.1 * math.sin(a), 0.032, -12.1 * math.cos(a), 0.36, 0.014, 0.36, ry=a + math.pi / 4)
for i in range(8):
    a = i * math.pi / 4
    part("gold" if i % 2 == 0 else "brass", 0, 0.03 + i * 0.001, 0, 0.32, 0.012, 3.4 if i % 2 == 0 else 2.2, ry=a)
part("jade", 0, 0.04, 0, 0.9, 0.014, 0.9, ry=math.pi / 4)
part("snow", 0, 0.046, 0, 0.42, 0.014, 0.42, ry=math.pi / 4)
for i in range(36):
    a = i * math.tau / 36
    part("snow", 17.25 * math.sin(a), 0.5, 17.25 * math.cos(a), 0.16, 1, 0.16, "cylinder")
for i in range(36):
    a = (i + 0.5) * math.tau / 36
    part("brass", 17.25 * math.sin(a), 1.02, 17.25 * math.cos(a), 3.04, 0.08, 0.12, ry=a)
export("hall")

# The radio has no 3D renderer. Bake original portraits and equipment from the same material library for both the phone and the desktop inventory.
thumbnails = out.parent.parent / "motion" / "art"
thumbnails.mkdir(exist_ok=True)


def render(name, model, *camera, size="192x192"):
    subprocess.run(
        [
            "kiln",
            "render",
            "-device",
            "cpu",
            "-transparent",
            "-ss",
            "2",
            "-size",
            size,
            *camera,
            "-o",
            str(thumbnails / (name + ".png")),
            str(model),
        ],
        check=True,
    )


for person in ["pilot", "maker", "scout", "mira", "ken", "luna"]:
    render(
        "party-" + person,
        out / (person + ".glb"),
        "-cam-pos",
        "0.68,1.27,3.35",
        "-look-at",
        "0,0.94,0",
        size="320x448",
    )

for area in [
    "archive",
    "guild",
    "product",
    "plaza",
    "relay",
    "mill",
    "atelier",
    "observatory",
]:
    render(
        area,
        out / (area + ".glb"),
        "-orbit",
        "15,11",
        size="640x400" if area in {"mill", "archive", "observatory"} else "256x160",
    )

for mascot in ["star", "spirit"]:
    render(mascot, out / (mascot + ".glb"), "-orbit", "-16,8")


# Eight objects for the Atelier slots. Only the final transparent miniatures ship with the radio. The source geometric models live in the temporary build.
def book(color, x):
    part("snow", x, 0, 0, 0.86, 1.02, 0.22)
    for z in [-0.14, 0.14]:
        part(color, x, 0, z, 0.96, 1.12, 0.064)
    part("gold", x - 0.46, 0, 0, 0.09, 1.12, 0.34)
    for y in [-0.43, 0.43]:
        part("gold", x, y, 0.178, 0.92, 0.042, 0.036)
    part("gold", x, 0, 0.183, 0.35, 0.35, 0.046, rz=math.pi / 4)
    part("ice", x, 0, 0.224, 0.22, 0.22, 0.056, rz=math.pi / 4)


book("teal", 0)
export("pane-editor", inventory=True)
book("red", -0.54)
book("blue", 0.54)
export("pane-diff", inventory=True)

# The guild courier carries sealed letters.
part("snow", 0, 0, 0, 1.6, 0.96, 0.19)
for sign in [-1, 1]:
    part("gold", sign * 0.4, 0.21, 0.105, 0.93, 0.064, 0.033, rz=sign * 0.53)
    part("gold", sign * 0.4, -0.21, 0.105, 0.93, 0.064, 0.033, rz=-sign * 0.53)
oval("red", 0, 0, 0.17, 0.42, 0.42, 0.16)
part("gold", 0, 0, 0.26, 0.18, 0.18, 0.05, rz=0.785)
export("pane-chat", inventory=True)

# A glass computer terminal on brass feet.
part("gold", 0, 0, 0, 1.52, 1.04, 0.23)
part("ink", 0, 0, 0.12, 1.41, 0.93, 0.08)
for sign in [-1, 1]:
    part("jade", -0.31, sign * 0.12, 0.18, 0.36, 0.085, 0.05, rz=-sign * 0.72)
    part("steel", sign * 0.42, -0.57, 0, 0.26, 0.17, 0.15)
part("ice", 0.20, -0.19, 0.18, 0.52, 0.09, 0.05)
export("pane-terminal", inventory=True)

# A forked branch token, the world globe and a sealed script.
for x, y, c in [(-0.38, -0.5, "gold"), (-0.38, 0.5, "jade"), (0.38, 0.5, "rose")]:
    oval("gold", x, y, 0, 0.5, 0.5, 0.42)
    oval(c, x, y, 0.1, 0.34, 0.34, 0.31)
part("gold", -0.38, 0, 0, 0.081, 1, 0.16)
part("gold", 0, 0, 0, 0.095, 1.2, 0.14, rz=-0.65)
export("pane-git", inventory=True)

oval("blue", 0, 0, 0, 1.17, 1.17, 1.17)
for i in range(32):
    a = i * math.tau / 32
    part(
        "gold",
        0.64 * math.cos(a),
        0.64 * math.sin(a),
        0,
        0.14,
        0.06,
        0.08,
        rz=a + math.pi / 2,
    )
    part("ice", 0.59 * math.cos(a), 0, 0.59 * math.sin(a), 0.06, 0.04, 0.13, ry=-a)
    part("ice", 0, 0.59 * math.cos(a), 0.59 * math.sin(a), 0.04, 0.06, 0.13, rx=a)
part("gold", 0, -0.71, 0, 0.13, 0.18, 0.12)
part("steel", 0, -0.82, 0, 0.72, 0.08, 0.26)
export("pane-browser", inventory=True)

part("stone", 0, 0, 0, 0.93, 1.05, 0.23)
for sign in [-1, 1]:
    oval("gold", 0, sign * 0.5, 0, 1.32, 0.22, 0.26)
    part("red", sign * 0.24, 0, 0.14, 0.095, 0.95, 0.07)
for i in range(3):
    part("teal", 0, i * 0.16 - 0.16, 0.14, 0.26, 0.06, 0.04)
export("pane-scripts", inventory=True)

oval("snow", 0, 0, 0, 1.52, 1.18, 0.25)
for i, c in enumerate(["red", "gold", "jade", "blue", "purple"]):
    a = i * math.pi / 4
    oval(c, 0.52 * math.cos(a), 0.42 * math.sin(a), 0.16, 0.26, 0.23, 0.14)
part("teal", 0.15, -0.18, 0.24, 1.42, 0.088, 0.1, rz=0.7)
oval("plum", 0.71, 0.31, 0.24, 0.37, 0.17, 0.17, rz=0.7)
export("pane-design", inventory=True)

# The field kit uses a brass lockbox for secrets, a reagent flask for environment variables and an astrolabe for the signal house.
part("teal", 0, -0.15, 0, 1.42, 0.76, 0.83)
part("steel", 0, 0.35, 0, 1.42, 0.24, 0.83)
for x in [-0.52, 0.52]:
    part("gold", x, -0.02, 0, 0.11, 1.03, 0.88)
    oval("gold", x, -0.52, 0, 0.23, 0.18, 0.68)
for y in [-0.43, 0.20, 0.46]:
    part("gold", 0, y, 0, 1.49, 0.076, 0.9)
part("gold", 0, 0.1, 0.48, 0.35, 0.35, 0.09, rz=math.pi / 4)
oval("ink", 0, 0.15, 0.54, 0.11, 0.11, 0.05)
part("ink", 0, 0.065, 0.54, 0.05, 0.12, 0.04)
export("lockbox", inventory=True)

oval("ice", 0, -0.05, 0, 1.09, 1.1, 1.09)
oval("teal", 0, -0.17, 0, 1.13, 0.91, 1.13)
oval("jade", 0, -0.05, 0, 1.15, 0.15, 1.15)
oval("tint", 0, 0.43, 0, 0.5, 0.55, 0.5)
oval("gold", 0, 0.6, 0, 0.62, 0.18, 0.62)
part("bark", 0, 0.74, 0, 0.33, 0.25, 0.32)
oval("gold", 0, -0.56, 0, 0.8, 0.16, 0.8)
for x, y, z, r in [
    (-0.21, 0.24, 0.42, 0.16),
    (-0.32, 0.10, 0.42, 0.07),
    (0.17, -0.19, 0.53, 0.17),
]:
    oval("snow", x, y, z, r, r, 0.05)
export("flask", inventory=True)

oval("gold", 0, 0, 0, 1.52, 1.52, 0.33)
oval("ink", 0, 0, 0.08, 1.4, 1.4, 0.32)
for i in range(24):
    angle = i * math.tau / 24
    part(
        "gold" if i % 6 == 0 else "ice",
        0.62 * math.cos(angle),
        0.62 * math.sin(angle),
        0.18,
        0.16 if i % 6 == 0 else 0.065,
        0.035,
        0.06,
        rz=angle,
    )
for i in range(4):
    angle = i * math.pi / 2 + 0.39
    part(
        ["red", "gold", "snow", "gold"][i],
        0.29 * math.cos(angle),
        0.29 * math.sin(angle),
        0.26,
        0.55,
        0.12,
        0.066,
        rz=angle,
    )
oval("gold", 0, 0, 0.32, 0.36, 0.36, 0.17)
oval("jade", 0, 0, 0.4, 0.21, 0.21, 0.12)
export("astrolabe", inventory=True)
