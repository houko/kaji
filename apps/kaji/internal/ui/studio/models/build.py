"""Rebuild the original Skyport meshes with Python 3, Blender 5.2 and Kiln. Pass --skyport to rebuild only the world and its cast, --layout to write only office.layout.json, or --office to export only the office floor and room models."""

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
blender = shutil.which("blender") or "/Applications/Blender.app/Contents/MacOS/Blender"


# ---- Office floor layout ----
# LAYOUT is the single source for the office floor. Room geometry here is in room-local metres: origin at the room centre, local +Z toward the door and the camera, yaw 0 faces +Z and turns like math3d rotY. Room centres and the corridor graph are world metres. `python3 build.py --layout` writes office.layout.json without Blender or Kiln.
def _yaw_to(src, dst):
    return math.atan2(dst[0] - src[0], dst[1] - src[1])


def _rect(x0, z0, x1, z1):
    return {"min": [min(x0, x1), min(z0, z1)], "max": [max(x0, x1), max(z0, z1)]}


def _shift(b, dx, dz=0):
    # b moved dx along x and dz along z, as a corner piece follows the corner of a wider or narrower zone.
    return {"min": [b["min"][0] + dx, b["min"][1] + dz], "max": [b["max"][0] + dx, b["max"][1] + dz]}


# Only the meeting room and security close their glass walls around the room; every other department is an open zone on the floor, its back edge a low cabinet under a glass screen.
_ENCLOSED = {"meeting", "security"}
# Reception keeps a solid brand wall with the lift doors behind its desk.
_SOLID_BACK = _ENCLOSED | {"lobby"}


def _room_walls(rid, hw, door):
    # The back line, 0.15 thick, is the cabinet and screen in an open zone and the wall of a closed room. A closed room adds side walls 0.12 thick and a front wall 0.12 thick with the door gap left open.
    walls = [_rect(-hw, -2.575, hw, -2.425)]
    if rid in _ENCLOSED:
        walls += [
            _rect(-hw - 0.06, -2.575, -hw + 0.06, 2.5),
            _rect(hw - 0.06, -2.575, hw + 0.06, 2.5),
            _rect(-hw - 0.06, 2.44, door[0], 2.56),
            _rect(door[1], 2.44, hw + 0.06, 2.56),
        ]
    return walls


# A department works at one bench of four desks, two facing two across a planter. The bench is centred on the zone's x at _POD_Z; the lead sits at the back-left desk, facing the camera.
_POD_Z = -0.3
_POD_X = [-0.7, 0.7]
# The bench with its chairs, and how far beside it a seat is walked up to.
_POD_HALF = (1.33, 1.3)
_POD_REACH = 0.45


def _desk_seats():
    seats = []
    for z, yaw in ((_POD_Z - 1.0, 0), (_POD_Z + 1.0, math.pi)):
        for x in _POD_X:
            # Each seat is walked up to from the aisle on its own side of the bench.
            side = -1 if x < 0 else 1
            ax = side * (_POD_HALF[0] + _POD_REACH)
            seats.append({"pos": [x, z], "yaw": yaw, "kind": "chair", "approach": [ax, z], "approachYaw": -side * math.pi / 2})
    obstacles = [_rect(-_POD_HALF[0], _POD_Z - _POD_HALF[1], _POD_HALF[0], _POD_Z + _POD_HALF[1])]
    # The presenter's spot is a 0.4 m circle, kept clear as its bounding square.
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


_RECEPTION_HEIGHT = 3.0
_COUNTER_WIDTH = 3.4
_COUNTER_Z = -0.18
_COUNTER_DEPTH = 0.86


def _lobby_seats():
    seats = [{"pos": [0, -1.3], "yaw": 0, "kind": "stool", "approach": [0, 1.25], "approachYaw": math.pi}]
    # The waiting sofa by the door seats three, facing +X.
    for z in (0.8, 1.4, 2.0):
        seats.append({"pos": [-2.55, z], "yaw": math.pi / 2, "kind": "sofa", "approach": [-1.85, z], "approachYaw": -math.pi / 2})
    obstacles = [
        _rect(-_COUNTER_WIDTH / 2, _COUNTER_Z - _COUNTER_DEPTH / 2, _COUNTER_WIDTH / 2, _COUNTER_Z + _COUNTER_DEPTH / 2),
        _rect(-0.35, -1.65, 0.35, -0.95),
        _rect(-3.2, 0.5, -2.4, 2.3),
        _rect(2.3, 1.7, 2.8, 2.2),
        _rect(-3.12, -1.61, -2.62, -1.11),
    ]
    return seats, obstacles


# The floor plan: a service core in the middle with a corridor around it. The north row, along the windows, is five departments side by side; the west of the core is the boardroom, the east the data team; the south row, by the entrance, is two glass offices, reception, lounge and support. Every zone is 5 m deep and opens south, toward the camera; only its width varies. The corridors between the rows and the core are 5.2 m from zone edge to core wall and those beside it over 7 m, and an aisle of 4 m separates neighbouring zones in a row.
# id, kind, centre x, centre z, half width, accent (sign colour), carpet colour
_ROOMS = [
    ("product", "desk", -10, -10.2, 3, "gold", "apricot"),
    ("design", "desk", 0, -10.2, 3, "rose", "lilac"),
    ("engineering", "desk", 10, -10.2, 3, "blue", "slate"),
    ("launch", "desk", -20, -10.2, 3, "red", "coral"),
    ("data", "desk", 15.95, 0, 4.35, "purple", "mint"),
    ("marketing", "desk", 20, -10.2, 3, "plum", "blush2"),
    ("support", "desk", 18.9, 10.2, 3, "jade", "sand"),
    ("ops", "desk", -11, 10.2, 2.3, "pine", "sage"),
    ("lobby", "lobby", -1.4, 10.2, 3.3, "teal", "stone"),
    ("security", "desk", -19.6, 10.2, 2.3, "steel", "navy"),
    ("meeting", "meeting", -15.95, 0, 4.35, "vellum", "vellum"),
    ("lounge", "lounge", 8.9, 10.2, 3, "moss", "moss2"),
]

# The desk and the project wall face a common open space for reporting.
_CORE = (-4.45, -2.5, -1.2, -0.5)


def _corridor_props():
    return [
        {"kind": "project", "rect": [-0.55, -2.5, 4.25, -1.95], "yaw": 0},
        {"kind": "plant", "rect": [-4.55, 1.9, -4.1, 2.38], "yaw": 0},
        {"kind": "plant", "rect": [4.1, 1.9, 4.55, 2.38], "yaw": 0},
        {"kind": "bar", "rect": [-3.8, 1.95, -1.6, 2.5], "yaw": 0},
        {"kind": "bench", "rect": [1.55, 1.95, 3.9, 2.5], "yaw": math.pi},
    ]

# The corridor graph's junction grid: the walkways along the floor's west and east edges and the corridors beside the core, crossed by the corridors behind the north row, either side of the core and along the south edge.
_PERIMETER = 6.0
_CEILING_Y = 3.60
_STREET_Y = -12
_LIFT_DEPTH = 1.86
_SLAB_X = max(abs(x) + hw for _, _, x, _, hw, _, _ in _ROOMS) + _PERIMETER
_SLAB_Z = max(abs(z) for _, _, _, z, _, _, _ in _ROOMS) + 2.5 + _PERIMETER
_EDGE_X, _EDGE_Z = _SLAB_X - _PERIMETER / 2, _SLAB_Z - _PERIMETER / 2
_GRID_X = [-_EDGE_X, -8.05, 8.05, _EDGE_X]
_GRID_Z = [-_EDGE_Z, -5.1, 5.1, _EDGE_Z]


def _aisles(north, zones):
    # The middle of each aisle between neighbouring zones of the north or south row, west to east.
    row = sorted((cx - hw, cx + hw) for _, _, cx, cz, hw, _, _ in zones if (cz < 0 if north else cz > 0))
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


# R&D keeps the lift and terrace cores but groups production bays around a recessed central planning area.
_RD_CENTERS = {
    "product": (-15, -11.4), "engineering": (-1, -10.6), "launch": (11, -10.6), "ops": (21, -10.6),
    "meeting": (-17, 0), "security": (11.15, 0), "data": (21.95, 0),
    "design": (-21.75, 10.2), "marketing": (-11.75, 10.2), "support": (20.4, 10.2),
}


# Maintain the service core and lift alignment. Cluster the largest teams along the north windows.
_DEPARTMENTS = {
    "engineering": dict(_RD_CENTERS, meeting=(-20, 0), data=(21, 0), engineering=(-18, -11.4), launch=(-3, -10.6), product=(10, -10.6), ops=(21, -10.6), security=(11.15, 0), support=(-21.75, 10.2), design=(-11.75, 10.2), marketing=(20.4, 10.2)),
    "creative": dict(_RD_CENTERS, meeting=(-14, 0), data=(20.5, 0), design=(-19, -11.4), marketing=(-3, -11.4), engineering=(11, -10.6), product=(-21.75, 10.2), launch=(-11.75, 10.2)),
    "publishing": dict(_RD_CENTERS, meeting=(-18.5, 0), data=(21.5, 0), marketing=(-18, -10.6), support=(-2.5, -11.4), launch=(11, -10.6), security=(21, -10.6), ops=(11.15, 0), design=(-21.75, 10.2), product=(-11.75, 10.2), engineering=(20.4, 10.2)),
}


# Only the staffed positions have permanent chairs. The rest are guest positions.
_STATIONS = {
    "research": {"product": 4, "data": 2, "security": 2, "support": 2, "design": 2, "engineering": 2, "ops": 2, "launch": 2},
    "engineering": {"data": 3, "security": 3, "support": 2},
    "creative": {"product": 2, "data": 2, "security": 2, "support": 3, "ops": 2, "marketing": 3},
    "publishing": {"data": 3, "security": 2, "support": 4, "design": 2, "marketing": 3},
}


def _layout(centers=None, name="research"):
    zones = [(rid, kind, *(centers or {}).get(rid, (cx, cz)), hw, accent, carpet) for rid, kind, cx, cz, hw, accent, carpet in _ROOMS]
    rooms = []
    for rid, kind, cx, cz, hw, accent, carpet in zones:
        # A zone's way in is near its front-right corner (reception and lounge face their own central entrances).
        door = [-1.2, 1.2] if kind in ("lobby", "lounge") else [round(hw - 2.1, 4), round(hw - 0.7, 4)]
        mid = (door[0] + door[1]) / 2
        seats, obstacles = {"desk": _desk_seats, "meeting": _meeting_seats, "lounge": _lounge_seats, "lobby": _lobby_seats}[kind]()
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
            "doorway": [mid, _EDGE_Z - cz if cz > 0 else 3.3],
            "inside": [mid, 1.6],
            # The 2D sign floats over the name plate on its totem beside the way in, clear of anyone standing just inside: left of it, or right of reception's.
            "sign": [round(door[1] + 0.75 if kind == "lounge" else door[1] + 0.95 if kind == "lobby" else door[0] - 0.8, 4), 0.75, 2.56],
            "lamp": [0, 2.6, -0.3],
            "seats": seats,
        }
        # Reserve chairs are deployed when a team grows beyond the permanent stations.
        if centers:
            room["stations"] = {"lobby": 0, "meeting": 2 if name == "creative" else 4}.get(rid, _STATIONS[name].get(rid, 4))
        else:
            room["stations"] = {"product": 2, "design": 1, "engineering": 2}.get(rid, 4)
        if kind == "desk" and room["stations"] < 4 and (centers or rid != "product"):
            # Face the exhibit or test console from the aisle side first.
            room["seats"] = seats[2:] + seats[:2]
        if centers and rid == "meeting":
            room["seats"] = [seats[i] for i in (3, 2, 1, 0)]
        # Only rooms that take assignments have a lead who presents at the board or calls the CEO from the door.
        if kind in ("desk", "meeting"):
            room["present"] = [-1.2, -2.05, math.pi / 2]
            # The lead calls from beside the door, not in it: the CEO arrives at the inside point and would stand on top of them.
            room["call"] = [round(mid - 1.05, 4), 1.75, 0.5]
        if rid in _ENCLOSED:
            room["closed"] = True
        if centers and rid == "lobby":
            # The production wall and the two side displays leave the central approach open.
            room["seats"] = []
            obstacles = [_rect(-3.25, -2.425, 3.25, -2.04)]
            for x in (-2.58, 2.58):
                obstacles.append(_rect(x - .58, -.06, x + .58, 1.10))
        if centers and name == "creative" and rid == "meeting":
            # Vocal booth, 1.04 m entrance facing the mixing room, and a microphone stand.
            obstacles.extend([_rect(2.48, -2.30, 2.60, .34), _rect(3.64, .22, 4.29, .34), _rect(3.34, -1.54, 3.74, -1.14)])
        if centers and name in ("engineering", "creative") and rid == "data":
            for x in (-3.31, 3.31):
                obstacles.append(_rect(x - .42, -.77, x + .42, .21))
        room["obstacles"] = obstacles + _room_walls(rid, hw, door)
        # Glass hides nothing; only a solid back wall does.
        room["occluders"] = [dict(_rect(-hw, -2.575, hw, -2.425), height=_RECEPTION_HEIGHT if rid == "lobby" else 2.4)] if rid in _SOLID_BACK else []
        rooms.append(room)

    # Corridor graph: 16 junctions (row-major, north to south, west to east), then one junction per aisle between neighbouring zones on each corridor the aisle joins, then one node per room doorway in rooms order. Four east-west corridors cross the floor: behind the north row, on either side of the core and along the south edge. The walkways at the east and west edges join them all; the corridors beside the core join only the two that pass it; each aisle in the north row joins the corridor behind it to the one in front, and each aisle in the south row the corridor south of the core to the one along the south edge.
    xs, zs = _GRID_X, _GRID_Z
    if centers:
        xs = [-_EDGE_X, -8.05, 6.7, 27.5]
    nodes = [[x, z] for z in zs for x in xs]
    edges = []
    for zi in range(len(zs)):
        for xi in range(len(xs)):
            i = zi * len(xs) + xi
            if zi + 1 < len(zs) and (xi in (0, len(xs) - 1) or zi == 1):
                edges.append([i, i + len(xs)])
    rows = [[zi * len(xs) + xi for xi in range(len(xs))] for zi in range(len(zs))]
    for north, row in ((True, 0), (False, 2)):
        for x in _aisles(north, zones):
            pair = []
            for zi in (row, row + 1):
                pair.append(len(nodes))
                rows[zi].append(len(nodes))
                nodes.append([x, zs[zi]])
            edges.append(pair)
    if centers:
        # Connect the aisle between verification and testing to both production corridors.
        pair = []
        for zi in (1, 2):
            pair.append(len(nodes))
            rows[zi].append(len(nodes))
            nodes.append([15.5, zs[zi]])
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
    foyer = next(r for r in rooms if r["id"] == "lobby")
    center = next(r["center"][0] for r in rooms if r["id"] == "lounge")
    return _round(
        {
            "version": 1,
            "lifts": [foyer["center"][0] + dx for dx in (-1.42, 1.42)],
            "terrace": _rect(center - 3.4, _SLAB_Z, center + 3.4, _SLAB_Z + 3.9),
            "bounds": {"min": [-_SLAB_X + 0.3, -_SLAB_Z + 0.3], "max": [_SLAB_X - 0.3, _SLAB_Z - 0.3]},
            "props": [dict(_rect(*p["rect"]), kind=p["kind"], yaw=p["yaw"]) for p in _corridor_props()],
            "core": _rect(*_CORE),
            "rooms": rooms,
            "graph": {"nodes": nodes, "edges": edges, "doors": doors},
        }
    )


LAYOUT = _layout()

if "--layout" in sys.argv:
    (out / "office.layout.json").write_text(json.dumps(LAYOUT, indent=1) + "\n")
    (out / "research.layout.json").write_text(json.dumps(_layout(_RD_CENTERS), indent=1) + "\n")
    for name, centers in _DEPARTMENTS.items():
        (out / f"{name}.layout.json").write_text(json.dumps(_layout(centers, name), indent=1) + "\n")
    sys.exit(0)

tmp = tempfile.TemporaryDirectory()
root = Path(tmp.name)
palette = {
    "ink": "192140",
    "yldm_navy": "132B43",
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
}
# Surface finishes (roughness, metallic). Keep enough diffuse colour for the terrace in shadow.
_CAMPUS_FINISH = {
    "gold": (.26, .46), "brass": (.34, .53), "bronze": (.42, .47),
    "steel": (.39, .38), "ice": (.18, .08), "jade": (.25, .12),
    "pine": (.35, .08), "teal": (.32, .10), "stone": (.47, 0),
    "bark": (.55, 0), "snow": (.38, 0), "wine": (.88, 0),
    "ink": (.42, .12), "indigo": (.52, .04), "vellum": (.84, 0),
}
_OFFICE_FINISH = {
    "steel": (0.4, 0.8),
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
    if finish is _OFFICE_FINISH:
        for mat, color, rough, metal in (
            ("walnut", "865139", .52, 0), ("oak", "be885c", .48, 0),
            ("champagne", "e7bf88", .29, .64), ("graphite", "273644", .38, .42),
            ("nickel", "a5acb2", .32, .50), ("silver", "d1d6d9", .26, .47),
            ("pewter", "77838e", .38, .47), ("porcelain", "faf6eb", .24, .03),
            ("ash", "d3cec2", .58, 0), ("linen", "e9e4db", .68, 0),
        ):
            _material(mat, color, roughness=rough, metallic=metal)
    for room in LAYOUT["rooms"]:
        _glow("sign_" + room["accent"], palette[room["accent"]], 0.6)


_write_materials({})

objects = []
# Set while the office models build: their furniture-scale boxes get bevelled edges.
_office = False
_FLAT = {"screen", "lamp", "glass"}


def _bevel(color, w, h, d):
    # A box at least 5 cm thick and at most 2.5 m long is furniture: round its edges 1-2 cm. Thin plates (boards, carpets, inlays, sign faces), walls, floors and glowing or glass faces stay sharp, where a bevel adds triangles nobody sees.
    if not _office:
        # Soften lacquer, cast metal and wood. Keep fine lettering, tick marks and joint lines sharp.
        edge = min(w, h, d)
        if edge < .035 or max(w, h, d) < .16:
            return 0
        return round(min(.035, .21 * edge), 4)
    if color in _FLAT or color.startswith("sign_"):
        return 0
    thin, long = min(w, h, d), max(w, h, d)
    if thin < 0.05 or long > 2.5:
        return 0
    return round(min(0.02, thin * 0.2), 4)


# Office walls are cut away when they face the camera. Each wall or exterior facade goes into a group named {wall,facade}.<side>.<height in cm>.<n>, which officescene.go lowers to a wainscot when the wall's outward normal (n, s, w or e: world -Z, +Z, -X, +X) turns toward the camera; decor.<side>.<height>.<n> holds what hangs on that wall (boards, clocks, lifts), which goes down with it and hides once it is low.
_into = None
_walls = 0


@contextmanager
def _wall(side, height, decor=False, *, facade=False):
    global _into, _walls
    kind = "facade" if facade else "decor" if decor else "wall"
    node = {"id": f"{kind}.{side}.{round(height * 100)}.{_walls}", "x": 0, "y": 0, "posZ": 0, "rotX": 0, "rotY": 0, "children": []}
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


# The generated props export() lifted out of each office model, by model name: (file, packed model, x, y, z, yaw, scale) in the model's frame.
_scene_props = {}


def _lift_props(nodes, frame=(0.0, 0.0, 0.0, 0.0)):
    # Take the generated props out of a room's node tree and return where they stand in the room's frame. frame is the parent group's position and yaw; the office's groups only turn about Y, which a tilted group holding a generated prop would break, so that is refused.
    fx, fy, fz, fyaw = frame
    c, s = math.cos(fyaw), math.sin(fyaw)
    lifted, keep = [], []
    for n in nodes:
        x, y, z, ry = n.get("x", 0), n.get("y", 0), n.get("posZ", 0), n.get("rotY", 0)
        at = (fx + x * c + z * s, fy + y, fz - x * s + z * c, fyaw + ry)
        if "_scene" in n:
            lifted.append((n["_scene"], root / n["model"], *at, n.get("scaleX", 1)))
            continue
        if "children" in n:
            inner = _lift_props(n["children"], at)
            if inner and (n.get("rotX") or n.get("rotZ")):
                sys.exit(f"build.py: group {n['id']} is tilted and holds generated props")
            lifted += inner
        keep.append(n)
    nodes[:] = keep
    return lifted


def _num(v):
    v = round(v, 4)
    return "0" if v == 0 else repr(v).removesuffix(".0")


def _write_scene_props():
    # Write each generated prop the office uses as models/prop_<name>.glb and place every lifted prop in office.scene.yaml as a child of its model's object: office_floor's or room_<id>'s. Only the prop_ lines are rewritten; everything else in the scene file is left as it is.
    for props in _scene_props.values():
        for file, packed, *_ in props:
            (out / f"prop_{file}.glb").write_bytes(packed.read_bytes())
    path = out.parent / "office.scene.yaml"
    lines = [l for l in path.read_text().splitlines() if not l.lstrip().startswith("- {id: prop_")]
    for model, props in _scene_props.items():
        if not props:
            continue
        obj = "office_floor" if model == "office_floor" else "room_" + model.removeprefix("office_")
        tag = model.removeprefix("office_")
        start = lines.index(f"      - id: {obj}")
        at = next(i for i in range(start + 1, len(lines)) if lines[i] == "        children:")
        rows = []
        for k, (file, _, x, y, z, yaw, scale) in enumerate(props):
            fields = [f"id: prop_{tag}_{k}", f"model: models/prop_{file}.glb"]
            for key, v in (("x", x), ('"y"', y), ("posZ", z), ("rotY", yaw)):
                if round(v, 4) != 0:
                    fields.append(f"{key}: {_num(v)}")
            if scale != 1:
                fields += [f"scale{a}: {_num(scale)}" for a in "XYZ"]
            rows.append("          - {" + ", ".join(fields) + "}")
        lines[at + 1 : at + 1] = rows
    path.write_text("\n".join(lines) + "\n")


def export(name, *, inventory=False):
    if skyport_only and (inventory or name in {"petal", "shadow"}):
        objects.clear()
        return
    if _office:
        _scene_props[name] = _lift_props(objects)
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
    # Bound gallery textures at export while preserving the alpha channel of character sheets.
    texture = []
    if name in ("office_lobby", "office_marketing", "office_design", "office_lounge"):
        texture = ["-texture-format", "jpeg", "-max-texture", "1024"]
    subprocess.run(["kiln", "export", str(scene), *texture, "-o", str(dest)], check=True)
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
        _place("plant", x, 0, z, scale=scale)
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
# Chairs, monitors, desks, plants, sofas, beanbags, board frames, racks, coolers, bookcases and lift doors are kiln CAD models (props/*.cad.yaml, exported by props/build_props.sh). Most of them, and the meeting table, the arcade cabinet and the vending machine, are placed from generated textured models instead (props/ai, see _AI_PROPS); the CAD files stay as the reference for their footprints. A CAD prop is placed as a model node, so kiln export bakes it into the room and shares one mesh between its repeats there. A generated prop is not baked: each room repeating the same textured mesh would embed it, texture and all, once per room, and the GPU would hold a copy per room. export() lifts it out of the room instead, and office.scene.yaml places models/prop_<name>.glb as a child of the room's object (_lift_props, _write_scene_props), so the engine loads each generated prop once for the whole floor.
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


def _pack_prop(src, dst, drop):
    # kiln cad drops material names and turns every pattern copy into its own mesh. Merge the prop into one mesh per material, named and finished like build.py's own material of that colour, so the room merges it with its other parts and the engine draws it in a few batches. A status strip keeps a mesh of its own, so officescene.go's statusStrips finds it by height. Each mesh node sits at the centre of its bounds.
    doc, blob = _glb_read(src)
    groups = {}
    for node in doc["nodes"]:
        leaf = node.get("name", "").rsplit(".", 1)[-1]
        if "mesh" not in node or leaf in drop:
            continue
        for prim in doc["meshes"][node["mesh"]]["primitives"]:
            key = (_palette_name(doc["materials"][prim["material"]]), leaf == "strip")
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
        packed["meshes"].append({"primitives": [prim]})
        packed["nodes"].append({"name": "strip" if strip else name, "mesh": len(packed["meshes"]) - 1, "translation": mid})
        packed["scenes"][0]["nodes"].append(len(packed["nodes"]) - 1)
    packed["materials"] = [_gltf_material(name) for name in names]
    packed["buffers"] = [{"byteLength": len(data)}]
    _glb_write(dst, packed, bytes(data))


_props = root / "props"
_packed = {}
# Props placed from the generated furniture in props/ai (written by props_ai.py, committed) instead of their kiln CAD export. Each reads the file of its own name; the four-unit rack reuses the rack. The desk, the tablet monitor, the frames of every board but the kanban and the lounge's tall empty shelf stay CAD.
_AI_PROPS = {"chair", "monitor", "monitor_dual", "monitor_dual_bare", "monitor_lobby", "plant", "sofa", "sofa_long", "beanbag_jade", "beanbag_gold", "beanbag_rose", "kanban", "rack", "rack4", "cooler", "shelf_books", "lift_door", "lift_door_l", "round_table", "arcade", "vending"}
_AI_FILE = {"rack4": "rack", "kanban": "board"}


def _ai_prop(name, dst):
    # A generated prop keeps its own textured material. Its glowing parts carry placeholder materials named screen and lamp; give them build.py's own, so officescene.go lights and dims them like every other screen.
    doc, blob = _glb_read(out / "props" / "ai" / (_AI_FILE.get(name, name) + ".glb"))
    for i, m in enumerate(doc["materials"]):
        if m["name"] in ("screen", "lamp"):
            doc["materials"][i] = _gltf_material(m["name"])
    _glb_write(dst, doc, blob)


def _prop(name, source=None, drop=(), cad=False):
    # The packed model of a prop, exported from props/ on first use, as a path relative to the scene files beside it (kiln takes no absolute model paths). source names the exported file when the prop is a variant of it with parts dropped. cad picks the CAD model of a prop that is otherwise generated.
    if name in _AI_PROPS and not cad:
        if name not in _packed:
            _packed[name] = root / (name + ".prop.glb")
            _ai_prop(name, _packed[name])
        return _packed[name].name
    if not _props.exists():
        _props.mkdir()
        subprocess.run(["sh", str(out / "props" / "build_props.sh"), str(_props)], check=True)
    key = name + ".cad" if name in _AI_PROPS else name
    if key not in _packed:
        _packed[key] = root / (key + ".prop.glb")
        _pack_prop(_props / ((source or name) + ".glb"), _packed[key], drop)
    return str(_packed[key].relative_to(root))


def _merge_materials(path):
    # kiln export keeps each embedded model's materials apart, suffixing repeated names (steel.material.yaml.001). Every prop material is a copy of build.py's own, so fold each back into the first of its name: the office lookups in officescene.go match exact names, and fewer materials draw in fewer batches.
    doc, blob = _glb_read(path)
    keep, index = [], {}
    remap = []
    for m in doc.get("materials", []):
        name = re.sub(r"(\.\d{3})+$", "", m.get("name", ""))
        if name not in index:
            index[name] = len(keep)
            keep.append(dict(m, name=name))
        remap.append(index[name])
    for mesh in doc.get("meshes", []):
        for prim in mesh["primitives"]:
            if "material" in prim:
                prim["material"] = remap[prim["material"]]
    doc["materials"] = keep
    if path.stem == "office_floor":
        # The district uses millimetre precision and has no individually addressable parts.
        for node in doc["nodes"]:
            if node.get("name", "").startswith("scenery_"):
                del node["name"]
                for key in ("translation", "scale"):
                    if key in node:
                        node[key] = [round(v, 3) for v in node[key]]
        # Keep texture coordinates for glazing and brushed finishes. Rebuild the static streams, including any embedded images.
        images = doc.setdefault("images", [])
        textures = doc.setdefault("textures", [])
        finishes = {}
        for file, names in (("glazing", ("skyglass", "bayglass", "fogglass")), ("brushed", ("nickel",))):
            for name in names:
                finishes[name + ".material.yaml"] = len(textures)
            textures.append({"source": len(images)})
            texture = (root / (file + ".png")).read_bytes()
            images.append({"mimeType": "image/png", "bufferView": len(doc["bufferViews"])})
            doc["bufferViews"].append({"buffer": 0, "byteOffset": len(blob), "byteLength": len(texture)})
            blob += texture + bytes(-len(texture) % 4)
        accessors, views, remap = [], [], {}
        for mesh in doc["meshes"]:
            for prim in mesh["primitives"]:
                attrs = prim["attributes"]
                mat = keep[prim["material"]]
                if mat["name"] in finishes:
                    mat["pbrMetallicRoughness"]["baseColorTexture"] = {"index": finishes[mat["name"]]}
                elif not any("Texture" in key for source in (mat, mat["pbrMetallicRoughness"]) for key in source):
                    attrs.pop("TEXCOORD_0", None)
                for fields, key in [(prim, "indices"), *((attrs, k) for k in attrs)]:
                    old = fields[key]
                    if old not in remap:
                        acc = doc["accessors"][old]
                        remap[old] = len(accessors)
                        accessors.append(dict(acc, bufferView=len(views)))
                        views.append(doc["bufferViews"][acc["bufferView"]])
                    fields[key] = remap[old]
        for image in images:
            if "bufferView" in image:
                views.append(doc["bufferViews"][image["bufferView"]])
                image["bufferView"] = len(views) - 1
        doc["accessors"], doc["bufferViews"] = accessors, views
    if path.stem in ("office_floor", "office_lobby"):
        # Kiln repeats identical normals, indices and embedded prop buffers. Share bytes without changing accessor layouts.
        packed, offsets = bytearray(), {}
        for view in doc["bufferViews"]:
            start = view.get("byteOffset", 0)
            data = blob[start:start + view["byteLength"]]
            if data not in offsets:
                offsets[data] = len(packed)
                packed.extend(data)
                packed.extend(bytes(-len(packed) % 4))
            view["byteOffset"] = offsets[data]
        blob = bytes(packed)
        doc["buffers"][0]["byteLength"] = len(blob)
    _glb_write(path, doc, blob)


def _walled(parent=None):
    # Whether a part placed now lands inside a wall or decor group: _wall names its group wall.* or decor.*, and every node under it takes its id as a prefix.
    group = parent or _into
    return group is not None and group["id"].startswith(("wall.", "decor."))


def _place(name, x, y, z, ry=0, scale=1, parent=None, **pack):
    # A prop's model placed with its origin at (x, y, z), turned ry, scaled uniformly.
    # A prop inside a wall or decor group (_wall) keeps its CAD model and is baked into the room: officescene.go lowers and hides that group as a whole when the wall faces the camera, so a generated prop lifted out of it would be left standing, and baking the generated one would embed its texture in every room that hangs it.
    walled = _walled(parent)
    node = {"id": f"part{len(objects)}", "model": _prop(name, cad=walled, **pack), "x": x, "y": y, "posZ": z, "rotY": ry}
    if _office and name in _AI_PROPS and not walled:
        # export() lifts it out of the room into office.scene.yaml (see the hero props note above).
        node["_scene"] = _AI_FILE.get(name, name)
    if scale != 1:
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
    for s in (-1, 1):
        part("champagne", x, y+s*(h/2-.033), z+.013, w-.106, .014, .026)
        for t in (-1, 1):
            part("nickel", x+s*(w/2-.052), y+t*.076, z+.017, .032, .019, .032, "cylinder", rx=math.pi/2)
    for j in range(3):
        part("ink", x-w/2+.175+j*.047, y, z+.023, .021, .124, .008, rz=-.28)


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
    box("steel", xa, 0, za - 0.01, xb, 0.08, zb + 0.01)
    box("steel", xa, h - 0.06, za - 0.01, xb, h, zb + 0.01)
    # Paired safety bands sit on both faces of the glass, inside the mullions.
    for y, thickness in ((1.03, .028), (1.09, .009)):
        for side in (-1, 1):
            if along_x:
                part("champagne", (xa + xb) / 2, y, z0 + side * .041, xb - xa, thickness, .002)
            else:
                part("champagne", x0 + side * .041, y, (za + zb) / 2, .002, thickness, zb - za)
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
        height = room["occluders"][0]["height"]
        with _wall("n", height):
            box("steel", -hw, 0, -2.575, hw, height, -2.425)
            box("ink", -hw + 0.07, 0, -2.585, hw - 0.07, 0.5, -2.415)
            box("snow", -hw + 0.1, 0.55, -2.425, hw - 0.1, height - .1, -2.405)
            for y in (.084, .48, height - .073):
                part("champagne", 0, y, -2.409, 2 * hw - .16, .019, .017)
            for side in (-1, 1):
                for j in range(5):
                    part("oak", side * (hw - .13 - j * .071), .293, -2.406, .044, .326, .021)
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
            # An open zone: a low oak cabinet along the back edge under a glass screen that the department's boards hang on, so the floor beyond shows through.
            _open_back(hw)
        # The zone's name stands on a low totem at its front edge, under the 2D sign.
        sx = room["sign"][0]
        box("steel", sx - 0.6, 0, 2.47, sx + 0.6, 0.42, 2.55)
        sign_plate(sx, 0.24, room["sign"][2], 1.2, 0.32, room["accent"])
    carpet(2 * hw - 0.2, 4.8, room["carpet"])
    # A stepped border and an enamel threshold run flush with the carpet. The pattern stays inside the room even on the narrow glass bays.
    mid = sum(door) / 2
    for s in (-1, 1):
        part(room["accent"], s * (hw - .156), .013, 0, .029, .002, 4.69)
        part(room["accent"], 0, .013, s * 2.345, 2*hw - .31, .002, .029)
        for t in (-1, 1):
            for j in range(3):
                part("champagne", s*(hw-.32), .014, t*(1.71-.07*j), .056-.01*j, .002, .056-.01*j, ry=math.pi/4)
                part(room["accent"], s*(hw-.78-.07*j), .014, t*2.18, .048-.008*j, .002, .048-.008*j, ry=math.pi/4)
        part("champagne", mid+s*.369, .016, 2.286, .48, .003, .024)
    for i, (material, width) in enumerate((("brass", .224), (room["accent"], .17), ("champagne", .076))):
        part(material, mid, .017 + i*.002, 2.286, width, .002, width, ry=math.pi/4)
    # A brass inlay borders the zone's carpet.
    for s in (-1, 1):
        # Inlaid corner keys follow the rug when a room moves to another storey.
        for t in (-1, 1):
            x, z = s * (hw - .32), t * 2.18
            part("champagne", x, .014, z, .118, .003, .118, ry=math.pi / 4)
            part(room["accent"], x, .016, z, .078, .002, .078, ry=math.pi / 4)
            part("champagne", x - s * .23, .014, z, .30, .003, .014)
            part("champagne", x, .014, z - t * .23, .014, .003, .30)
        box("brass", -hw + 0.08, 0, s * 2.42 - 0.02, hw - 0.08, 0.014, s * 2.42 + 0.02)
        box("brass", s * (hw - 0.08) - 0.02, 0, -2.42, s * (hw - 0.08) + 0.02, 0.014, 2.42)


def _open_back(hw):
    with _wall("n", 2.32):
        _open_back_parts(hw)


def _open_back_parts(hw):
    box("vellum", -hw, 0, -2.575, hw, 0.9, -2.425)
    box("brass", -hw - 0.02, 0.9, -2.595, hw + 0.02, 0.94, -2.405)
    doors = max(2, round(2 * hw / 1.5))
    for k in range(doors):
        x = -hw + (k + 0.5) * 2 * hw / doors
        width = 2 * hw / doors
        part("graphite", x, .45, -2.423, width - .046, .78, .014)
        for side in (-1, 1):
            part("oak", x + side * width / 4, .45, -2.411, width / 2 - .039, .752, .019)
            part("champagne", x + side * .065, .60, -2.387, .022, .175, .034, bevel=.006)
    box("glass", -hw + 0.02, 0.94, -2.52, hw - 0.02, 2.32, -2.48)
    panes = max(2, round(2 * hw / 2))
    for k in range(panes + 1):
        x = -hw + k * 2 * hw / panes
        box("steel", x - 0.03, 0.94, -2.53, x + 0.03, 2.4, -2.47)
    box("steel", -hw - 0.03, 2.32, -2.53, hw + 0.03, 2.4, -2.47)


def desk_station(x, z, yaw=0, kind="single"):
    # Desk centre at (x, z). The seated user is on local -Z facing +Z; the desk's modesty panel on +Z faces the camera and hides the sitter's legs. A monitor (props/ai/monitor*.glb; the tablet is props/monitor.cad.yaml) stands with its base on the 0.72 desk top and its screen toward the sitter, so its status strip on the back faces the camera.
    g = group(x, 0, z, ry=yaw)
    _place("desk", 0, 0, 0, parent=g)
    if kind == "dual":
        # Two 0.52 x 0.32 screens angled in; only the right one carries a status strip.
        _place("monitor_dual_bare", -0.29, 0.72, -0.17, ry=math.pi - 0.3, parent=g, source="monitor_dual", drop=("strip",))
        _place("monitor_dual", 0.29, 0.72, -0.17, ry=math.pi + 0.3, parent=g)
    elif kind == "tablet":
        # Leaned back 0.5 rad on a 0.06 post.
        _place("monitor_tablet", 0, 0.72, -0.15, ry=math.pi, parent=g)
    else:
        _place("monitor", 0, 0.72, -0.2, ry=math.pi, parent=g)
    part("ink", 0, 0.73, -0.3, 0.42, 0.02, 0.11, parent=g)
    if kind == "headset":
        part("ink", -0.42, 0.79, 0.05, 0.03, 0.14, 0.03, parent=g)
        part("ink", -0.42, 0.87, 0.05, 0.24, 0.03, 0.04, parent=g)
        for s in (-1, 1):
            oval("ink", -0.42 + s * 0.11, 0.81, 0.05, 0.06, 0.1, 0.08, parent=g)
    else:
        part("snow", 0.45, 0.77, -0.05, 0.08, 0.1, 0.08, "cylinder", parent=g)


def chair(x, z, yaw=0):
    # Seat top at 0.45 facing local +Z; the back rises only 0.30 above the seat so a cape clears it (props/ai/chair.glb, sized after props/chair.cad.yaml).
    _place("chair", x, 0, z, ry=yaw)


def rack(x, z, units=3, yaw=0):
    # A server cabinet facing local +Z. The layout asks for 3 or 4 units; both place props/ai/rack.glb, whose generated front has its own units.
    _place({3: "rack", 4: "rack4"}[units], x, 0, z, ry=yaw)


def sofa(x, z, yaw, length=1.8):
    # Seat faces local +Z with its cushion top at 0.45; the front lip rises to 0.55 to screen the sitter's thighs. 1.8 or 2.2 long (props/ai/sofa.glb and sofa_long.glb).
    _place({1.8: "sofa", 2.2: "sofa_long"}[length], x, 0, z, ry=yaw)


def round_table(x, z):
    # The meeting table, 2.0 across at 0.72 with a 2.04 rim, on a steel pedestal (props/ai/round_table.glb).
    _place("round_table", x, 0, z)

def reception_counter():
    # A rounded stone shell on a recessed plinth, with a narrow illuminated reveal.
    def capsule(color, y, height, inset):
        diameter = _COUNTER_DEPTH - 2 * inset
        span = _COUNTER_WIDTH - _COUNTER_DEPTH
        part(color, 0, y, _COUNTER_Z, span, height, diameter, bevel=0)
        for side in (-1, 1):
            part(color, side * span / 2, y, _COUNTER_Z, diameter, height, diameter, "cylinder")

    capsule("yldm_navy", .087, .146, .09)
    capsule("lamp", .165, .016, .064)
    capsule("graphite", .46, .574, .024)
    capsule("champagne", .757, .020, .024)
    capsule("yldm_navy", .80, .066, .052)
    capsule("porcelain", .866, .068, 0)
    # Wrap the fluting around both ends of the counter with a narrow recessed toe kick.
    r = _COUNTER_DEPTH / 2 - .018
    half = (_COUNTER_WIDTH - _COUNTER_DEPTH) / 2
    for i in range(-18, 19):
        part("oak", i * half / 18, .46, _COUNTER_Z + r, .055, .558, .024, bevel=0)
    for side in (-1, 1):
        for n in range(1, 15):
            angle = n * math.pi / 18
            part("oak", side * (half + r * math.sin(angle)), .46, _COUNTER_Z + r * math.cos(angle), .055, .558, .024, ry=side * angle, bevel=0)
    # A leather writing blotter with an inset seam, station monitor and keyboard.
    for mat, y, width, depth in (("walnut", .902, 1.08, .52), ("champagne", .904, 1.062, .502), ("graphite", .906, 1.052, .492)):
        part(mat, -.58, y, -.23, width, .002, depth)
    _place("monitor_lobby", -.68, .908, -.30, ry=math.pi - .46)
    part("ink", -.37, .918, -.405, .38, .02, .125, ry=-.18)
    # A spun metal service bell with separate base, striker and thumb cap.
    for mat, h, diameter, thick in (("ink", .91, .194, .02), ("champagne", .924, .18, .009), ("walnut", .933, .161, .012), ("champagne", 1.016, .019, .052), ("champagne", 1.045, .05, .012)):
        part(mat, .31, h, .076, diameter, thick, diameter, "cylinder")
    oval("champagne", .31, .946, .076, .146, .135, .146)
    # Stitched guest book, foil rule, page block, spine and ribbon.
    book = group(1.074, .9, -.048, ry=.14)
    for mat, y, w, h, d in (("yldm_navy", .005, .445, .01, .316), ("vellum", .030, .43, .04, .30), ("yldm_navy", .055, .445, .01, .316)):
        part(mat, 0, y, 0, w, h, d, parent=book)
    part("yldm_navy", -.218, .03, 0, .014, .06, .316, parent=book)
    part("champagne", -.18, .061, 0, .004, .002, .314, parent=book)
    part("jade", .12, .046, .172, .022, .002, .068, parent=book)
    part("champagne", .02, .062, 0, .125, .004, .032, parent=book)
    # Glazed bud vase with a spray of individual leaves.
    x, z = -1.34, -.145
    oval("pine", x, 1.022, z, .246, .269, .246)
    for mat, y, width, height in (("champagne", .913, .126, .026), ("pine", 1.157, .092, .102), ("champagne", 1.206, .104, .012), ("ink", 1.213, .082, .003)):
        part(mat, x, y, z, width, height, width, "cylinder")
    for i in range(7):
        angle = (i * 2.4) % math.tau
        lean = .32 + .17 * (i % 4)
        length = .27 + .063 * (i % 3)
        stem = group(x, 1.18, z, ry=angle, rx=lean)
        part("moss", 0, length / 2, 0, .005, length, .005, parent=stem)
        oval("leaf" if i % 3 == 0 else "moss", 0, length, .018, .087, .213, .026, rx=.48, parent=stem)
        oval("sage", 0, length * .58, -.034, .064, .132, .02, rx=-.98, parent=stem)


def framed_print(name, x, y, z, height, *, reverse=False, mat="cloud"):
    # Each print belongs to the same decor node as its wall. Turn the whole frame for the corridor face.
    if name not in _packed:
        prints = root / "prints"
        prints.mkdir(exist_ok=True)
        subprocess.run([blender, "--background", "--factory-startup", "-t", "2", "--python-exit-code", "1", "--python", str(out / "props" / "build_prints.py"), "--", str(prints)], check=True)
        for model in prints.glob("*.glb"):
            _packed[model.stem] = model
    frame = group(x, y, z, ry=math.pi if reverse else 0)
    width = height * (1.5 if name == "harbor" else 5 / 7 if name.startswith("party-") else 0.5)
    part("ink", 0, 0, .027, width + .084, height + .084, .054, parent=frame)
    part("brass", 0, 0, .056, width + .044, height + .044, .008, parent=frame)
    part(mat, 0, 0, .064, width + .024, height + .024, .008, parent=frame)
    _place(name, 0, 0, .071, scale=height, parent=frame)
    for s in (-1, 1):
        part("champagne", 0, s*(height/2+.032), .062, width+.076, .012, .028, parent=frame)
        part("champagne", s*(width/2+.032), 0, .062, .012, height+.076, .028, parent=frame)
        for t in (-1, 1):
            part("brass", s*(width/2+.027), t*(height/2+.027), .076, .039, .039, .009, rz=math.pi/4, parent=frame)
            part("ink", s*(width/2+.027), t*(height/2+.027), .082, .021, .021, .005, rz=math.pi/4, parent=frame)


def yldm_sign(x, y, z, width):
    # Embed the sign in each wall's decor group so camera cutaways hide it with the backing.
    if "yldm" not in _packed:
        model = root / "yldm.glb"
        subprocess.run([blender, "--background", "--factory-startup", "-t", "2", "--python-exit-code", "1", "--python", str(out / "props" / "build_yldm.py"), "--", str(model)], check=True)
        _packed["yldm"] = model
    _place("yldm", x, y, z, scale=width)


def lift_door(x, z):
    # A 1.0 x 2.1 lift on the wall face at z with a floor indicator above and a call button on its outer side (props/ai/lift_door.glb, mirrored as lift_door_l.glb).
    _place("lift_door" if x > 0 else "lift_door_l", x, 0, z)


def clock(x, y, z):
    part("ink", x, y, z + 0.015, 0.46, 0.03, 0.46, "cylinder", rx=math.pi / 2)
    part("snow", x, y, z + 0.035, 0.4, 0.01, 0.4, "cylinder", rx=math.pi / 2)
    for i in range(12):
        a = i * math.tau / 12
        part("brass" if i % 3 == 0 else "ink", x+.171*math.sin(a), y+.171*math.cos(a), z+.043, .012, .036 if i%3 == 0 else .019, .005, rz=-a)
    oval("gold", x, y, z+.054, .038, .038, .018)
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
            part(cols[i], x + u, y + v + 0.06, z + 0.025, w / 3 - 0.32, h / 4 - 0.02, 0.01, rz=tilt)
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
    if kind == "kanban" and (round(w, 2), round(h, 2)) == (2.6, 1.1) and not _walled():
        # A free-standing 2.6 m kanban is one generated model with its notes painted on (props/ai/board.glb). One hung in a wall group keeps the CAD frame and notes below (see _place).
        _place("kanban", x, y, z)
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
                    item(notes[(c + k) % 4], u, h / 2 - 0.33 - (k // 2) * 0.34, 0.3, 0.26, rz=0.06 * (-1) ** (k + c))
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
        for u in (-0.72, -0.34, 0.34, 0.72):
            item("ink", u * w / 2.2, 0.1, 0.3, 0.42)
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
                item("vellum", u, h / 2 - 0.32 - row * 0.26, w / 3 - 0.25, 0.2)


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
    oval("brass", x, .95, z+.133, .159, .159, .041)
    oval("ice", x, 0.95, z + 0.135, 0.12, 0.12, 0.06)
    for y, d in ((.58, .289), (.626, .301), (1.114, .237)):
        part("brass", x, y, z, d, .015, d, "cylinder")
    for i in range(12):
        a = i * math.tau / 12
        part("champagne", x+.233*math.sin(a), .293, z+.233*math.cos(a), .016, .007, .067, ry=a)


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
    for i in range(16):
        a = i * math.tau / 16
        part("nickel", x+.504*math.sin(a), y+.504*math.cos(a), z+.127, .042, .018, .042, "cylinder", rx=math.pi/2)
        part("brass", x+.31*math.sin(a), y+.31*math.cos(a), z+.181, .128, .025, .046, rz=-a)
    for s in (-1, 1):
        part("graphite", x-.514, y+s*.24, z+.114, .11, .183, .111, "cylinder")


def shield(x, y, z):
    part("blue", x, y + 0.06, z + 0.02, 0.42, 0.3, 0.04)
    part("blue", x, y - 0.1, z + 0.02, 0.3, 0.3, 0.04, rz=math.pi / 4)
    part("gold", x, y, z + 0.045, 0.07, 0.4, 0.01)


_DESK_KIND = {
    "product": "single",
    "design": "tablet",
    "engineering": "dual",
    "launch": "single",
    "data": "dual",
    "marketing": "single",
    "support": "headset",
    "ops": "dual",
    "security": "single",
}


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
        for x in (1.0, 2.1, 3.2):
            part("ink", x, 1.6, _WALL + 0.02, 0.8, 0.55, 0.04)
            part("screen", x, 1.62, _WALL + 0.045, 0.5, 0.12, 0.01)
    elif rid == "marketing":
        for x, hero in ((-1.96, "ken"), (-1.18, "mira"), (-.40, "luna")):
            framed_print("guide-" + hero, x, 1.63, -2.47, 1.20)
        framed_print("harbor", 1.22, 1.63, -2.47, .98)
    elif rid == "launch":
        board(-1.2, 1.5, _WALL, 2.2, 1.0, "countdown")
    elif rid == "security":
        board(-1.2, 1.5, _WALL, 2.4, 1.1, "cctv")
        vault(0.95, 1.4, _WALL)
        shield(2.45, 1.95, _WALL)
    else:
        kind = {"product": "kanban", "design": "swatch", "engineering": "status", "support": "ticket", "ops": "screens"}[rid]
        board(-1.2, 1.5, _WALL, 2.6, 1.1, kind)
    if rid == "design":
        for x, hero in ((.65, "maker"), (1.57, "scout")):
            framed_print("party-" + hero, x, 1.64, -2.47, 1.10)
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


def _desk_room(room):
    # The bench: each desk sits 0.35 m from the planter on its sitter's side, facing them.
    # Scene prop IDs follow physical rows even when staffing fills the aisle side first.
    for s in sorted(room["seats"], key=lambda seat: seat["pos"][1]):
        x, z = s["pos"]
        toward = 1 if z < _POD_Z else -1
        desk_station(x, _POD_Z - toward * 0.35, yaw=0 if toward > 0 else math.pi, kind=_DESK_KIND[room["id"]])
        chair(x, z, s["yaw"])
    # A planter runs down the middle of the bench, between the two pairs of screens.
    box("bark", -1.3, 0.72, _POD_Z - 0.06, 1.3, 0.86, _POD_Z + 0.06)
    part("champagne", 0, .85, _POD_Z, 2.61, .016, .136)
    part("walnut", 0, .862, _POD_Z, 2.56, .009, .102)
    for k in range(11):
        x = (k - 5) * .224
        for j, color in enumerate(("moss", "leaf", "sage", "moss2", "lime")):
            angle = (j - 2) * .51 + math.sin(k * 1.7) * .22
            reach = .082 + .021 * math.sin(k + 2 * j)
            oval(color, x + reach * math.sin(angle), .86 + reach * math.cos(angle), _POD_Z + .026 * (-1) ** j, .053, reach * 2.35, .034, rz=-angle)
    _theme(room["id"], room["half"][0])


def _meeting_room(room):
    round_table(0, -0.6)
    # The four assignable seats plus the chair at +120 degrees, by the door, that always stays empty.
    for s in room["seats"]:
        chair(s["pos"][0], s["pos"][1], s["yaw"])
    a = math.radians(120)
    x, z = 1.5 * math.sin(a), -0.6 - 1.5 * math.cos(a)
    chair(x, z, math.atan2(-x, -0.6 - z))
    with _wall("n", 2.4, decor=True):
        board(-1.2, 1.5, _WALL, 2.6, 1.1, "whiteboard")
        part("ink", 1.55, 1.55, _WALL + 0.02, 1.5, 0.9, 0.04)
        part("screen", 1.55, 1.55, _WALL + 0.043, 1.4, 0.8, 0.006)
        part("graphite", 1.55, 2.047, _WALL+.062, .265, .107, .118)
        for color, offset, width in (("nickel", .12, .086), ("ink", .132, .061), ("ice", .138, .033)):
            part(color, 1.55, 2.047, _WALL+offset, width, .013, width, "cylinder", rx=math.pi/2)
        for side in (-1, 1):
            for j in range(9):
                part("nickel", 1.55+side*(.11+j*.05), 1.126, _WALL+.047, .023, .025, .015)


def _lounge_room(room):
    for s in (-1, 1):
        sofa(s * 1.6, -0.55, -s * math.pi / 2, length=2.2)
    part("bark", 0, 0.4, -0.6, 0.9, 0.05, 0.6)
    for s in (-1, 1):
        part("bark", s * 0.38, 0.19, -0.6, 0.05, 0.38, 0.5)
    part("snow", 0.15, 0.475, -0.55, 0.08, 0.1, 0.08, "cylinder")
    for i, color in enumerate(("pine", "brass")):
        book = group(-.207, .443 + .036*i, -.608, ry=.13-i*.37)
        part(color, 0, 0, 0, .205, .035, .275, parent=book)
        part("snow", .008, 0, .003, .196, .024, .274, parent=book)
        part("champagne", -.061, .018, 0, .008, .003, .273, parent=book)
    # Coffee bar along the back wall under a low arched window.
    box("bark", -1.2, 0, -2.42, 1.2, 0.95, -1.92)
    box("brass", -1.22, 0.95, -2.44, 1.22, 0.99, -1.9)
    part("steel", -0.6, 1.24, -2.25, 0.4, 0.5, 0.32)
    part("ink", -0.6, 1.12, -2.06, 0.12, 0.06, 0.1)
    for k in range(3):
        part("snow", 0.2 + k * 0.25, 1.05, -2.1, 0.1, 0.12, 0.1, "cylinder")
    with _wall("n", 2.32, decor=True):
        for x, hero in ((-1.69, "pilot"), (1.69, "mira")):
            framed_print("party-" + hero, x, 1.63, -2.47, 1.10, mat="vellum")
        part("ice", 0, 1.825, _WALL + 0.01, 2.2, 0.55, 0.02)
        part("ice", 0, 2.1, _WALL + 0.008, 2.2, 0.016, 0.5, "cylinder", rx=math.pi / 2)
        part("brass", 0, 1.95, _WALL + 0.03, 0.05, 0.8, 0.02)
        part("brass", 0, 2.1, _WALL + 0.03, 2.2, 0.04, 0.02)
        part("brass", 0, 1.55, _WALL + 0.03, 2.3, 0.05, 0.06)
    for s in (-1, 1):
        plant(s * 2.55, -2.1)


def _lobby_room(room):
    recep = room["seats"][0]
    chair(recep["pos"][0], recep["pos"][1], recep["yaw"])
    reception_counter()
    with _wall("n", _RECEPTION_HEIGHT, decor=True):
        # A continuous navy backdrop with a floating central panel and two recessed art bays.
        part("yldm_navy", 0, 1.5, _WALL + .016, 6.6, 3, .032)
        part("lamp", 0, 1.62, _WALL + .048, 3.96, 2.52, .024)
        part("yldm_navy", 0, 1.62, _WALL + .095, 3.92, 2.48, .075)
        # Brushed reveals and a recessed timber grille below the raised logo.
        for side in (-1, 1):
            part("champagne", side * 1.947, 1.62, _WALL + .14, .014, 2.48, .012)
            part("lamp", side * 1.994, 1.62, _WALL + .107, .018, 2.48, .025)
        for i in range(12):
            part("walnut", 0, .43 + .058 * i, _WALL + .14, 3.89, .039, .026)
        part("champagne", 0, 1.115, _WALL + .15, 3.89, .012, .044)
        part("lamp", 0, 2.85, _WALL + .134, 3.88, .012, .026)
        yldm_sign(0, 2.17, _WALL + .151, 3.04)
        for s, hero in ((-1, "ken"), (1, "luna")):
            x = s * 2.62
            part("bronze", x, 1.50, _WALL + .046, 1.24, 2.96, .026)
            part("ink", x, 1.55, _WALL + .068, 1.16, 2.62, .024)
            framed_print("guide-" + hero, x, 1.59, _WALL + .081, 1.93)
            part("lamp", x, 2.68, _WALL + .14, .95, .026, .10)
            part("brass", x, 2.73, _WALL + .14, 1.05, .074, .16)
        part("steel", 0, .15, _WALL + .105, 6.6, .30, .15)
        part("brass", 0, .307, _WALL + .105, 6.6, .014, .15)
        # The back of reception faces the main cross-corridor.
        cast = [("maker", "apricot"), ("luna", "lilac"), ("pilot", "ice"), ("mira", "blush2"), ("ken", "vellum"), ("scout", "mint")]
        part("yldm_navy", 0, 1.50, -2.60, 6.54, 2.96, .046)
        for i, (hero, tint) in enumerate(cast):
            x = (2.5 - i) * 1.055
            framed_print("party-" + hero, x, 1.40, -2.625, 1.30, reverse=True, mat=tint)
            part("brass", x, .57, -2.64, .32, .018, .02)
            part(tint, x, .57, -2.66, .086, .086, .021, rz=math.pi / 4)
        part("lamp", 0, 2.34, -2.65, 6.24, .026, .055)
    sofa(-2.8, 1.4, math.pi / 2)
    plant(2.55, 1.95)
    plant(-2.87, -1.36)


# ---- Front-of-room and corridor props ----
# Each sits inside its rect in LAYOUT (_FRONT, _FRONT_PLANT or the floor's props), so the collision and the model agree.
def beanbag(x, z, color):
    # A jade, gold or rose sack, its backrest toward -Z (props/ai/beanbag_<colour>.glb).
    _place("beanbag_" + color, x, 0, z)


def shelf(x0, x1, z, books=True):
    # A bookcase between x0 and x1, its open front facing +Z from z: the data room's 1.2 x 0.9 x 0.45 case filled with books, or the lounge's empty 0.35 x 1.1 x 0.35 one.
    # The filled case is one generated model (props/ai/shelf_books.glb); the empty one stays CAD.
    _place("shelf_books" if books else "shelf_tall", (x0 + x1) / 2, 0, z)


def mobile_board(x0, x1, z, kind):
    # A wheeled whiteboard facing +Z, its face spanning x0..x1.
    w = x1 - x0
    xc = (x0 + x1) / 2
    for s in (-1, 1):
        box("steel", xc + s * (w / 2 - 0.03) - 0.025, 0.08, z - 0.025, xc + s * (w / 2 - 0.03) + 0.025, 1.6, z + 0.025)
        part("ink", xc + s * (w / 2 - 0.03), 0.04, z, 0.08, 0.08, 0.3)
    board(xc, 1.1, z + 0.03, w - 0.08, 0.8, kind)


def high_table(x, z, r=0.32):
    part("vellum", x, 1.02, z, 2 * r, 0.04, 2 * r, "cylinder")
    part("steel", x, 0.5, z, 0.06, 1.0, 0.06, "cylinder")
    part("steel", x, 0.02, z, 0.45, 0.04, 0.45, "cylinder")


def drafting_table(x, z):
    g = group(x, 0, z)
    for sx in (-1, 1):
        for sz in (-1, 1):
            part("steel", sx * 0.55, 0.42, sz * 0.32, 0.04, 0.84, 0.04, parent=g)
    t = group(0, 0.86, 0, rx=0.35, parent=g)
    part("vellum", 0, 0, 0, 1.24, 0.04, 0.78, parent=t)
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
    part("brass", x, 0.98, z, 0.5, 0.5, 0.03, "cylinder", rx=math.pi / 2, rz=0.4)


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
    part("lamp", x, 1.45, z, 0.46, 0.46, 0.04, "cylinder", rx=math.pi / 2)
    part("ink", x, 1.45, z - 0.01, 0.3, 0.3, 0.05, "cylinder", rx=math.pi / 2)


def camera_tripod(x, z, yaw):
    g = group(x, 0, z, ry=yaw)
    for a in (0, math.tau / 3, 2 * math.tau / 3):
        part("ink", 0.16 * math.sin(a), 0.5, 0.16 * math.cos(a), 0.03, 1.0, 0.03, rx=0.3 * math.cos(a), rz=-0.3 * math.sin(a), parent=g)
    part("ink", 0, 1.07, 0, 0.22, 0.15, 0.3, parent=g)
    part("steel", 0, 1.07, 0.19, 0.1, 0.1, 0.1, "cylinder", rx=math.pi / 2, parent=g)


def cooler(x, z):
    # A water cooler, its taps on +Z (props/ai/cooler.glb).
    _place("cooler", x, 0, z)


def printer(x, z):
    box("steel", x - 0.4, 0, z - 0.25, x + 0.4, 0.6, z + 0.25)
    box("snow", x - 0.32, 0.6, z - 0.22, x + 0.32, 0.88, z + 0.2)
    box("ink", x - 0.25, 0.8, z + 0.2, x + 0.25, 0.83, z + 0.24)
    box("snow", x - 0.18, 0.885, z - 0.15, x + 0.18, 0.895, z + 0.1)
    part("jade", x + 0.24, 0.86, z + 0.21, 0.04, 0.03, 0.01)


def tool_cart(x, z):
    for y in (0.15, 0.5, 0.85):
        box("red", x - 0.42, y - 0.03, z - 0.27, x + 0.42, y + 0.03, z + 0.27)
    for sx in (-1, 1):
        for sz in (-1, 1):
            part("steel", x + sx * 0.4, 0.45, z + sz * 0.25, 0.03, 0.9, 0.03)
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
    part("brass", x + 0.06, 0.45, z + 0.25, 0.12, 0.12, 0.03, "cylinder", rx=math.pi / 2)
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
    part("bark", x, 0.55, z, 0.5, 0.04, 0.5, "cylinder")
    part("bark", x, 0.27, z, 0.06, 0.54, 0.06, "cylinder")
    part("ice", x - 0.05, 0.68, z, 0.12, 0.22, 0.12, "cylinder")
    for dx in (0.12, 0.15):
        part("snow", x + dx, 0.6, z + (0.1 if dx < 0.13 else -0.08), 0.07, 0.08, 0.07, "cylinder")


def arcade(x, z, yaw):
    # A 0.6 x 0.73 x 1.6 cabinet, its screen on local +Z (props/ai/arcade.glb).
    _place("arcade", x, 0, z, ry=yaw)

def bench(x, z, yaw, length=1.4):
    # A slatted bench facing local +Z with its back rest behind.
    g = group(x, 0, z, ry=yaw)
    part("bark", 0, 0.43, 0.04, length, 0.06, 0.36, parent=g)
    for s in (-1, 1):
        part("ink", s * (length / 2 - 0.1), 0.2, 0.04, 0.06, 0.4, 0.3, parent=g)
    part("bark", 0, 0.68, -0.17, length, 0.32, 0.06, parent=g)


def vending(x, z, yaw):
    # A drinks machine 0.9 wide, its glass front on local +Z (props/ai/vending.glb).
    _place("vending", x, 0, z, ry=yaw)

def core(x0, z0, x1, z1):
    # Keep the executive desktop and decision tray inside the original footprint.
    box("slate", x0, 0, z0, x1, 0.014, 0.5)
    with _wall("n", 2.08):
        box("yldm_navy", x0, 0, z0, x1, 2.05, z0 + 0.12)
    for x in (x0, x1):
        box("brass", x, 0, z0, x + 0.06, 2.08, z0 + 0.15)
        box("glass", x, 0, z0 + 0.15, x + 0.05, 1.12, z1)
    with _wall("n", 2.08, decor=True):
        yldm_sign(-2.82, 1.48, z0 + 0.13, 1.82)
        for x in (x0+.12, x1-.12):
            for k in range(4):
                part("vellum", x+(.11*k if x < -2.82 else -.11*k), 1.025, z0+.14, .069, 2.05, .045)
        part("lamp", (x0+x1)/2, 1.995, z0+.145, x1-x0-1.13, .023, .035)
    chair(-2.8, -1.68, 0)
    part("bark", -2.8, .765, -.905, 2.62, .09, .79)
    part("brass", -2.8, .814, -.905, 2.62, .009, .79)
    part("pine", -2.8, .82, -.905, 2.605, .013, .775)
    part("steel", -2.8, .843, -1.02, .31, .023, .16)
    part("steel", -2.8, .952, -1.02, .055, .22, .054)
    part("ink", -2.8, 1.213, -1.02, .744, .411, .042)
    part("sea", -2.8, 1.213, -1.044, .705, .371, .009)
    for x in (-3.826, -1.774):
        part("ink", x, 0.041, -0.901, 0.421, 0.082, 0.642)
        part("stone", x, 0.431, -0.901, 0.449, 0.71, 0.674)
    part("pine", -2.8, 0.475, -0.596, 1.638, 0.519, 0.045)
    _place("plant", -3.749, 0.82, -0.826, scale=0.31)
    for k in range(3):
        part(("ink", "snow", "moss")[k], -2.0, 0.837 + k * 0.034, -0.928, 0.431, 0.034, 0.337, ry=0.06 * k)
    plant(-4.1, -2, 1.05)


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
                part("stone", x-.101, cy-.037, z1+.042, .23, .021, .009)
    part("teal", 1.82, 0.014, 0, 4.05, 0.015, 2.66, "cylinder")
    part("mint", 1.82, 0.023, 0, 3.9, 0.015, 2.51, "cylinder")




def coffee_bar(x0, z0, x1, z1):
    # A coffee bar along the core's south face, its counter toward the corridor.
    box("bark", x0, 0, z0, x1, 1.0, z1)
    box("brass", x0 - 0.02, 1.0, z0, x1 + 0.02, 1.04, z1 + 0.03)
    part("steel", x0 + 0.6, 1.3, (z0 + z1) / 2, 0.45, 0.5, 0.34)
    for k in range(4):
        part("snow", x0 + 1.05 + k * 0.18, 1.1, (z0 + z1) / 2, 0.1, 0.12, 0.1, "cylinder")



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
        part("gold", -1.75, 0.06, 2.12, 0.14, 0.12, 0.16)
        oval("gold", -1.75, 0.16, 2.14, 0.12, 0.12, 0.12)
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
        elif p["kind"] == "plant":
            plant(x, z, 0.95)
        elif p["kind"] == "bench":
            bench(x, z, yaw, length=max(x1 - x0, z1 - z0))
        elif p["kind"] == "cooler":
            cooler(x, z)
        elif p["kind"] == "vending":
            vending(x, z, yaw)
        elif p["kind"] == "bar":
            _atrium(x0, z0, x1, z1)




def _beacon(x, z):
    # Three tapered trusses joined at shared ring nodes. Each brace runs exactly between two joints.
    def joint(leg, level):
        angle = leg * math.tau / 3
        r = 3.35 - level * .32
        return x + r * math.sin(angle), -12 + level * 2, z + r * math.cos(angle)

    def beam(a, b, size, color):
        dx, dy, dz = (q - p for p, q in zip(a, b))
        length = math.dist(a, b)
        center = [(p + q) / 2 for p, q in zip(a, b)]
        part(color, *center, size, length + .035, size, rx=math.acos(dy / length), ry=math.atan2(dx, dz), bevel=0)

    for leg in range(3):
        for level in range(8):
            color = "maple" if level // 2 % 2 else "mist"
            a, b = joint(leg, level), joint(leg + 1, level)
            c, d = joint(leg, level + 1), joint(leg + 1, level + 1)
            beam(a, c, .23, color)
            beam(a, b, .13, color)
            beam(a, d, .095, color)
            beam(b, c, .095, color)
        beam(joint(leg, 7), (x + 2.4 * math.sin(leg * math.tau / 3), 4, z + 2.4 * math.cos(leg * math.tau / 3)), .15, "maple")
    for y, diameter, height, color in (
        (-4, 4.7, .24, "mist"), (-3.8, 4.4, .18, "maple"),
        (3.89, 4.9, .26, "tower"), (4.07, 5.5, .14, "sunlit"),
        (4.63, 5, 1, "window"), (5.16, 5.65, .14, "mist"),
        (5.28, 5.4, .12, "maple"), (5.46, 3.7, .25, "roof"),
        (6.73, 1.1, 2.3, "mist"), (7.92, 2, .16, "maple"),
        (8.24, 1.7, .5, "window"), (8.56, 2, .14, "sunlit"),
    ):
        part(color, x, y, z, diameter, height, diameter, "cylinder")
    for i in range(24):
        theta = i * math.tau / 24
        part("roof", x + 2.5 * math.sin(theta), 4.63, z + 2.5 * math.cos(theta), .065, 1, .085, ry=theta, bevel=0)
    for i in range(7):
        diameter = .47 - .058 * i
        part("maple" if i % 2 == 0 else "mist", x, 8.88 + .5 * i, z, diameter, .51, diameter, "cylinder")


def _skyport_below(sx, sz):
    # Keep the foreground below the slab. The skyline sits beyond the orbit, with lighter silhouettes behind it.
    for name, color, fill in (
        ("avenue", "35465e", "24324a"), ("tower", "526885", "283751"),
        ("roof", "bac8d3", "514f62"), ("terrace", "78b995", "204e43"),
        ("mist", "f3e4ce", "645553"), ("harbor", "35879e", "154366"),
        ("pineyard", "288a78", "135040"), ("maple", "ff9974", "783531"),
        ("window", "285577", "173e61"), ("haze", "99b8d5", "57769b"),
        ("sunlit", "ffd694", "c48143"), ("pearl", "c4d9e5", "8398bb"),
    ):
        _material(name, color, emissive="#" + fill)
    _material("curtain", "9cd5ec", roughness=0.12, opacity=0.24)
    _material("frit", "e2faff", roughness=0.22, opacity=0.48)
    street = _STREET_Y
    part("harbor", 0, street - 0.15, 0, 280, 0.3, 280, "cylinder")
    box("avenue", -sx, street, -sz, sx, -0.2, sz)
    subprocess.run([blender, "--background", "--factory-startup", "-t", "2", "--python-exit-code", "1", "--python", str(out / "props" / "build_garden.py"), "--", str(root)], check=True)
    _material("fogglass", "eff6ff", roughness=.52, emissive="#8fa7bf")
    _material("skyglass", "e4f1ff", roughness=.32, emissive="#354864")
    _material("bayglass", "b6dae2", roughness=.32, emissive="#26455c")
    rng = random.Random(73)
    for sign in (-1, 1):
        for across, edge, half in ((True, sz, sx), (False, sx, sz)):
            def block(color, along, depth, y, width, length, height):
                offset = sign * (edge + depth)
                x, z, w, d = (along, offset, width, length) if across else (offset, along, length, width)
                part(color, x, y + height / 2, z, w, height, d, bevel=0)

            # Elevated transit line with twin guide strips, crossing above the avenues.
            rail = -5.2 if across else -5.8
            # Leave a service gap between the southern tracks and the full-height lift shaft.
            track = _LIFT_DEPTH + .62 + .85 if across and sign > 0 else 2.6
            block("avenue", 0, track, rail, 106, 1.7, 0.34)
            for d in (track - .64, track + .64):
                block("tint", 0, d, rail + 0.34, 106, 0.08, 0.05)
            for i in range(-5, 6):
                block("tower", i * 9, track, street, 0.64, 1, rail - street)
            for i in (-1, 1):
                x = i * rng.uniform(7, 16)
                for car in (-1, 0, 1):
                    mid = x + car * 3.1
                    block("mist", mid, track, rail + .34, 3, .94, .85)
                    block("window", mid, track, rail + .64, 3.02, .97, .37)
                    block("maple", mid, track, rail + .5, 3.02, .98, .1)
                    block("roof", mid, track, rail + 1.19, 2.4, .69, .1)

            skyline = random.Random(801 + sign + 7 * across)
            for band in (0, 1):
                spacing = 8 + band * 3
                span = half + (58 if across else 40)
                for i in range(-int(span / spacing), int(span / spacing) + 1):
                    x = i * spacing + band * 3
                    depth = 44 + 17 * band + skyline.uniform(-3, 3)
                    top = skyline.uniform(-4, 8) + band * 2 + (5 if i % 5 == 0 else 0)
                    width = spacing * skyline.uniform(.4, .79)
                    face = "fogglass" if band else "haze"
                    block(face, x, depth, street, width, 6, top - street)
                    if band:
                        block("pearl", x, depth, top, width + .16, 6.16, .24)
                    else:
                        glazing = "skyglass" if i % 3 else "bayglass"
                        block(glazing, x, depth, street, width + .08, 6.08, top - street - .32)
                        for side in (-1, 1):
                            block("pearl", x + side * (width / 2 - .08), depth - 3.05, street, .16, .16, top - street)
                        if i % 2:
                            block("roof", x + width * .24, depth - 3.07, street, .32, .16, top - street + .25)
                        block("pearl", x, depth, top, width + .2, 6.2, .16)
                        if i % 3 == 0:
                            block("roof", x, depth, top, width * .65, 4, 1.5)
                            block("mist", x, depth, top + 1.5, .16, .16, 2.6)

            # The waterfront beacon marks the terrace side. Keep the tripod clear of the camera orbit.
            if across and sign > 0:
                _beacon(16, edge + 33)

            # Stepped offices, planted terraces and round observation towers share a quieter palette at distance.
            for row in range(2):
                reach = half + (24 if across else 0)
                count = round(2 * reach / (8 + row * 2))
                step = 2 * reach / count
                for i in range(count):
                    x = (i + 0.5) * step - reach
                    depth = 9.6 + row * 10 + rng.uniform(-0.5, 0.5)
                    width, length = step - rng.uniform(0.8, 2.1), rng.uniform(5, 7)
                    roof = rng.uniform(-6.8, -3.5) if not row else rng.uniform(-3.5, -.9)
                    style = (i + row + sign) % 4
                    if style in (1, 2):
                        roof = min(roof, -2.15)
                    face = "haze" if row else ("mist" if i % 3 else "roof")
                    if style == 0:
                        cx, cz = (x, sign * (edge + depth)) if across else (sign * (edge + depth), x)
                        radius = min(width, length)
                        part(face, cx, (street + roof) / 2, cz, radius, roof - street, radius, "cylinder")
                        for y, size, color in ((-0.68, 1.01, "window"), (0, 1.05, "roof"), (0.24, 0.7, "terrace")):
                            part(color, cx, roof + y, cz, radius * size, 0.25, radius * size, "cylinder")
                        for level in (2, 3.5):
                            part("window", cx, roof - level, cz, radius * 1.01, .72, radius * 1.01, "cylinder")
                        part("roof", cx, roof + .45, cz, radius * .42, .22, radius * .42, "cylinder")
                        part("harbor", cx, roof + .58, cz, radius * .38, .06, radius * .38, "cylinder")
                        for j in range(12):
                            theta = j * math.tau / 12
                            part("tower", cx + math.sin(theta) * radius * .46, roof + .36, cz + math.cos(theta) * radius * .46, .055, .48, .055, bevel=0)
                            theta = (j + .5) * math.tau / 12
                            part("mist", cx + math.sin(theta) * radius * .444, roof + .60, cz + math.cos(theta) * radius * .444, radius * .242, .055, .07, ry=theta, bevel=0)
                        if not row:
                            for j in range(16):
                                angle = j * math.tau / 16
                                ux, uz = math.sin(angle), math.cos(angle)
                                part("roof", cx + ux * radius * .505, roof - 2, cz + uz * radius * .505, .082, 4, .12, ry=angle, bevel=0)
                            for y in (-1.3, -2.76, .095):
                                part("mist", cx, roof + y, cz, radius * 1.045, .095, radius * 1.045, "cylinder")
                            for y, diameter, height, mat in ((.20, .94, .24, "window"), (.34, .96, .055, "mist"), (.39, .76, .06, "terrace")):
                                part(mat, cx, roof + y, cz, radius * diameter, height, radius * diameter, "cylinder")
                        continue
                    block(face, x, depth, street, width, length, roof - street)
                    block("mist", x, depth, roof, width + 0.16, length + 0.16, 0.18)
                    for k in range(3):
                        block("tower" if row else "window", x, depth - length / 2, roof - 1.08 - k * 1.48, width - .36, .08, .89)
                    front = depth - length / 2
                    bays = 8 if not row else 5
                    pitch = (width - .36) / bays
                    for post in range(1, bays):
                        block("mist" if post % 2 else "roof", x + (post - bays / 2) * pitch, front - .05, roof - 4.2, .065, .12, 4.2)
                    for k in (-1, 1):
                        block("roof", x, depth + k * (length / 2 - .06), roof + .18, width, .11, .24)
                        block("roof", x + k * (width / 2 - .06), depth, roof + .18, .11, length, .24)
                    if not row:
                        for floor in range(3):
                            sill = roof - 1.08 - floor * 1.48
                            block("tower", x, front - .09, sill - .11, width + .08, .26, .11)
                            block("roof", x, front - .07, sill + .64, width - .3, .065, .045)
                            bay = (i * 3 + floor * 5) % bays
                            block("sunlit" if floor == 1 else "harbor", x + (bay + .5 - bays / 2) * pitch, front - .05, sill, pitch - .07, .012, .89)
                    # Wrap the glazing around the return visible from the centre of the office.
                    side = x + math.copysign(width / 2, -x)
                    block("window", side, depth, roof - 4.12, .065, length - .28, 3.94)
                    for y in (-1.5, -2.98):
                        block("roof", side, depth, roof + y, .18, length, .5)
                    for n in (-1, 0, 1):
                        block("mist", side, depth + n * length * .25, roof - 4.12, .15, .08, 4)
                    if style == 1:
                        block("terrace", x, depth, roof + 0.18, width - 0.5, length - 0.5, 0.12)
                        block("roof", x, depth, roof + 0.30, 0.65, length - 0.5, 0.04)
                        for k in (-1, 1):
                            block("mist", x + k * .47, depth, roof + .30, .09, length - .5, .09)
                        for n in range(-2, 3):
                            block("tower", x + n * width * .23, front + .11, roof + .41, .054, .054, .4)
                        block("tower", x, front + .11, roof + .81, width - .34, .065, .055)
                        for k in (-1, 1):
                            for n in (-1, 1):
                                px, pz = x + k * width * .25, depth + n * 1.24
                                cx, cz = (px, sign * (edge + pz)) if across else (sign * (edge + pz), px)
                                tree = "cherry" if n == k == 1 else "zelkova"
                                scale = .72 + .09 * ((i + k + n) % 3)
                                objects.append(dict(id=f"grove{len(objects)}", model=tree + ".glb", x=cx, y=roof + .3, posZ=cz, rotY=(i + k + n) % math.tau, scaleX=scale, scaleY=scale, scaleZ=scale))
                    elif style == 2:
                        block(face, x - 0.4, depth, roof + 0.18, width * 0.72, length * 0.68, 1.4)
                        block("mist", x - 0.4, depth, roof + 1.58, width * 0.74, length * 0.7, 0.12)
                        block("window", x - .4, depth - length * .34, roof + .52, width * .66, .07, .84)
                        for k in (-1, 0, 1):
                            block("mist", x - .4 + k * width * .17, depth - length * .34 - .05, roof + .5, .085, .1, .9)
                        if not row:
                            for k in (-1, 1):
                                block("tower", x - .4 + k * .82, depth, roof + 1.7, 1.36, 1.38, .24)
                                block("roof", x - .4 + k * .82, depth, roof + 1.94, 1.16, 1.18, .1)
                    else:
                        for k in (-1, 0, 1):
                            block("window", x + k * 1.25, depth, roof + .18, 1, length * .65, .23)
                        for k in (-1, 0, 1):
                            block("roof", x, depth + length * .16 * k, roof + .41, 3.5, .06, .04)


def _terrace():
    # Cantilever the deck above the skyrail, with a continuous glass guard and capped posts on all exposed edges.
    x0, z0 = LAYOUT["terrace"]["min"]
    x1, z1 = LAYOUT["terrace"]["max"]
    box("steel", x0, -0.38, z0, x1, -0.06, z1)
    box("brass", x0, -0.14, z0, x1, -0.08, z1 + 0.012)
    for i in range(18):
        z = z0 + i * (z1 - z0) / 18
        box("vellum" if i % 3 else "stone", x0, -0.06, z, x1, 0, z + (z1 - z0) / 18 - 0.008)
    for x in (x0 + 0.05, x1 - 0.05):
        box("curtain", x - 0.016, 0.08, z0, x + 0.016, 1.12, z1 - 0.05)
        for low, high, finish in ((0, 0.12, "steel"), (1.12, 1.20, "brass")):
            box(finish, x - 0.05, low, z0, x + 0.05, high, z1)
        for z in (z0 + 0.05, (z0 + z1) / 2, z1 - 0.05):
            part("steel", x, 0.56, z, 0.10, 1.12, 0.10)
            part("lamp", x, 1.23, z, 0.11, 0.06, 0.11)
    box("curtain", x0 + 0.05, 0.08, z1 - 0.066, x1 - 0.05, 1.12, z1 - 0.034)
    box("steel", x0, 0, z1 - 0.1, x1, 0.12, z1)
    box("brass", x0, 1.12, z1 - 0.1, x1, 1.20, z1)
    for i in range(1, 4):
        part("steel", x0 + (x1 - x0) * i / 4, 0.56, z1 - 0.05, 0.07, 1.12, 0.08)


def _lift_shaft(left, right, edge):
    # The fixed shaft belongs to the podium, outside the camera's moving facade group.
    back = edge + _LIFT_DEPTH
    with furnishing("liftShaft"):
        box("steel", left, _STREET_Y, edge, right, 0, back)
        for x in LAYOUT["lifts"]:
            box("yldm_navy", x - 1.22, _STREET_Y, back, x + 1.22, -.28, back + .035)
        for y in (-8, -4, -.24):
            box("shade", left - .065, y, edge, right + .065, y + .18, back + .08)
        for x in (left + .06, (left + right) / 2, right - .06):
            box("stone", x - .09, _STREET_Y, back - .02, x + .09, 0, back + .12)
        for x in (left, right):
            box("steel", x - .04, _STREET_Y, back - .24, x + .04, 0, back + .08)


def _lift_bank(panel, left, right):
    mid = (left + right) / 2
    # Solid shaft returns stop behind the sliding track. The landing cladding starts in front of it.
    panel("yldm_navy", left, right, 0, _CEILING_Y, -_LIFT_DEPTH, -1.8)
    panel("stone", left, right, 0, .014, -1.8, .16)
    panel("stone", left, right, 2.28, _CEILING_Y, -1.8, .08)
    panel("graphite", left, right, 2.21, _CEILING_Y, .06, .14)
    panel("lamp", left, right, 3.49, 3.515, .14, .184)
    panel("stone", left, right, 3.515, _CEILING_Y, .14, .25)
    for i, x in enumerate(LAYOUT["lifts"]):
        low, high = (left, mid) if i == 0 else (mid, right)
        for a, b in ((low, x - .855), (x + .855, high)):
            panel("stone", a, b, 0, 2.28, -1.8, -.065)
        for a, b in ((low, x - .55), (x + .55, high)):
            panel("graphite", a, b, 0, 2.21, .06, .14)
            panel("pewter", a, b, 0, .095, .14, .17)
        panel("linen", x - .597, x + .597, 2.26, 3.49, .14, .185)
        # Flush stainless reveals and a continuous threshold with a single guide channel.
        panel("nickel", x - .60, x + .60, 2.21, 2.26, .05, .192)
        panel("nickel", x - .55, x + .55, .014, .025, -.12, .22)
        panel("graphite", x - .55, x + .55, .025, .026, -.016, .006)
        panel("lamp", x - .70, x + .70, 2.265, 2.28, -1.62, -.26)
        panel("ash", x - .83, x + .83, .015, 2.28, -1.8, -1.76)
        panel("nickel", x - .76, x + .76, .91, .95, -1.72, -1.675)
        for sign, leaf in ((-1, "Left"), (1, "Right")):
            panel("nickel", x + sign * .55, x + sign * .60, .014, 2.21, .05, .192)
            panel("steel", x + sign * .825, x + sign * .855, 0, 2.28, -1.8, -.065)
            panel("nickel", x + sign * .55, x + sign * .825, .014, 2.21, -.115, -.065)
            panel("lamp", x + sign * .73, x + sign * .76, .14, 2.25, -1.76, -1.75)
            panel("nickel", x + sign * .65, x + sign * .70, .88, .98, -1.76, -1.71)
            with furnishing(f"lift{i}{leaf}"):
                panel("slate", x + sign * .004, x + sign * .57, .03, 2.23, -.05, .02)
                panel("nickel", x + sign * .004, x + sign * .57, .03, 2.23, .02, .034)
        panel("ink", x - .205, x + .205, 2.38, 2.59, .185, .194)
        # Viewed from the lobby, +X points left. The hall call follows the available direction.
        for floor, direction in ((1, 1), (2, -1)):
            with furnishing(f"lift{i}Floor{floor}"):
                for side in (-1, 1):
                    part("lamp", x + .077 + side * .026, 2.485, _SLAB_Z - .197, .083, .017, .005, rz=-direction * side * .76)
                    if i == 0:
                        part("lamp", mid + side * .013, 1.1, _SLAB_Z - .222, .041, .009, .004, rz=-direction * side * .76)
                c = x - .06
                if floor == 1:
                    panel("lamp", c - .01, c + .008, 2.422, 2.548, .194, .199)
                    panel("lamp", c - .039, c + .038, 2.422, 2.438, .194, .199)
                    part("lamp", c + .015, 2.532, _SLAB_Z - .197, .048, .017, .005, rz=-.61)
                else:
                    for y in (2.422, 2.477, 2.532):
                        panel("lamp", c - .043, c + .043, y, y + .016, .194, .199)
                    panel("lamp", c - .043, c - .026, 2.493, 2.532, .194, .199)
                    panel("lamp", c + .026, c + .043, 2.438, 2.477, .194, .199)
    x0, x1 = LAYOUT["lifts"]
    for a, b in ((left, x0 - .60), (x0 + .60, x1 - .60), (x1 + .60, right)):
        panel("linen", a + .003, b - .003, .10, 3.49, .14, .185)
    for x in (left + .055, right - .055):
        panel("bronze", x - .055, x + .055, 0, _CEILING_Y, .14, .20)
        panel("lamp", x - .009, x + .009, .10, 3.49, .20, .205)
    panel("nickel", mid - .083, mid + .083, .96, 1.30, .185, .202)
    for mat, size, depth in (("graphite", .105, .207), ("pewter", .085, .215)):
        part(mat, mid, 1.1, _SLAB_Z - depth, size, .01, size, "cylinder", rx=math.pi / 2)


def compass(x, z):
    # The divisions line up with the brass strips in both corridors.
    for i, (color, diameter) in enumerate((("brass", .97), ("pine", .92), ("gold", .735), ("pine", .704))):
        part(color, x, .009 + .002 * i, z, diameter, .004, diameter, "cylinder")
    for i in range(32):
        a = i * math.tau / 32
        u, v = math.sin(a), math.cos(a)
        major = i % 4 == 0
        part("gold" if major else "champagne", x + .41 * u, .015, z + .41 * v,
             .028 if major else .012, .003, .068 if major else .035, ry=a)
        if major:
            r = .259 if i % 8 == 0 else .218
            part("gold", x + r * u, .018, z + r * v, .065, .003, .065, ry=a + math.pi / 4)
            part("champagne", x + r * u / 2, .018, z + r * v / 2, .019, .003, r, ry=a)
    for color, y, diameter in (("brass", .020, .25), ("jade", .023, .186), ("gold", .026, .08)):
        part(color, x, y, z, diameter, .003, diameter, ry=math.pi / 4)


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
    row_x = max(abs(r["center"][0]) + r["half"][0] for r in LAYOUT["rooms"])
    box("tile", -sx, -0.2, -sz, sx, 0, sz)
    start = len(objects)
    _skyport_below(sx, sz)
    for node in objects[start:]:
        node["id"] = "scenery_" + node["id"]
    _terrace()
    # Centre each stone walkway on the navigation grid.
    inset = _PERIMETER / 2
    for s in (-1, 1):
        box("stone", -sx, 0, s * zs[-1] - inset, sx, 0.008, s * zs[-1] + inset)
        box("stone", s * xs[-1] - inset, 0, -(zs[-1] - inset), s * xs[-1] + inset, 0.008, zs[-1] - inset)
    # Oak floor in the corridor ring around the core, brass centre lines along it, inlaid compass roses at its corners.
    box("vellum", -ring_x, 0, -ring_z, ring_x, 0.004, ring_z)
    for x in (xs[1], xs[2]):
        box("brass", x - 0.025, 0, zs[1], x + 0.025, 0.007, zs[2])
    for z in (zs[1], zs[2]):
        box("brass", -row_x, 0, z - 0.025, row_x, 0.007, z + 0.025)
        for x in (xs[1], xs[2]):
            compass(x, z)
    # Corner columns.
    h = _CEILING_Y
    for cx in (-1, 1):
        for cz in (-1, 1):
            part("snow", cx * (bx1 + 0.1), h / 2, cz * (bz1 + 0.1), 0.44, h, 0.44)
            part("brass", cx * (bx1 + 0.1), h - 0.04, cz * (bz1 + 0.1), 0.52, 0.08, 0.52)
    # One cutaway group per facade. Depth is measured inward from the slab edge.
    lobby = next(r for r in LAYOUT["rooms"] if r["id"] == "lobby")
    lounge = next(r for r in LAYOUT["rooms"] if r["id"] == "lounge")
    g0, g1 = (lounge["center"][0] + x for x in lounge["door"])
    bank0, bank1 = (lobby["center"][0] + s * 4.4 for s in (-1, 1))
    _lift_shaft(bank0, bank1, sz)
    # Flush stone landing with a continuous clear route across the lift doors.
    mid = lobby["center"][0]
    box("tile", mid - 4.4, .008, sz - _PERIMETER, mid + 4.4, .012, sz - .16)
    for s in (-1, 1):
        x = mid + s * 4.15
        box("brass", x - .014, .012, sz - _PERIMETER, x + .014, .015, sz - .17)
    for j in range(-3, 4):
        x = mid + j * 1.18
        box("shade", x - .005, .012, sz - _PERIMETER, x + .005, .013, sz - .16)
    for j in range(1, 6):
        z = sz - j * 1.18
        box("shade", mid - 4.15, .012, z - .005, mid + 4.15, .013, z + .005)
    glass_top = h - 0.26
    for side, length, edge in (("n", sx, -sz), ("s", sx, sz), ("w", sz, -sx), ("e", sz, sx)):
        def panel(material, a, b, low, high, outer=0, inner=0.15):
            direction = 1 if edge < 0 else -1
            d0, d1 = edge + direction * outer, edge + direction * inner
            if side in ("n", "s"):
                box(material, a, low, d0, b, high, d1)
            else:
                box(material, d0, low, a, d1, high, b)

        # A structural lift bank must never inherit the glazing's cutaway scale.
        if side == "s":
            with furnishing("liftBank"):
                _lift_bank(panel, bank0, bank1)
        with _wall(side, h, facade=True):
            spans = ((-length, bank0), (bank1, g0), (g1, length)) if side == "s" else ((-length, length),)
            # Recessed ceiling edge, oak fascia and a continuous warm cove above the glazing.
            headers = ((-length, length),)
            if side == "s":
                # Keep the sightline through the terrace roof clear even from the oblique follow camera.
                left = bank1
                right = g1 + 2 * (length - g1) / round((length - g1) / 3)
                headers = ((-length, bank0), (right, length))
                panel("curtain", left, right, glass_top, h - 0.04, 0.065, 0.085)
                panel("curtain", left, right, h - 0.04, h, -0.56, 0.30)
                panel("steel", left, right, h - 0.06, h - 0.01, 0.25, 0.30)
            for a, b in headers:
                panel("steel", a, b, glass_top, h - 0.16, -0.06, 0.22)
                panel("stone", a, b, h - 0.16, h, -0.56, 0.30)
                panel("bronze", a, b, h - 0.18, h, 0.30, 0.35)
                panel("lamp", a, b, h - 0.20, h - 0.17, 0.22, 0.31)
            for a, b in spans:
                panel("stone", a, b, 0, 0.19)
                panel("steel", a, b, 0.19, 0.25, -0.01, 0.18)
                panel("curtain", a, b, 0.25, glass_top, 0.065, 0.085)
                panel("frit", a, b, 0.98, 1.05, 0.09, 0.10)
                panel("brass", a, b, 1.06, 1.09, 0.10, 0.13)
                bays = max(1, round((b - a) / 3))
                for k in range(1, bays):
                    x = a + k * (b - a) / bays
                    top = h - 0.04 if side == "s" and left <= x <= right else glass_top
                    panel("steel", x - 0.035, x + 0.035, 0.25, top, 0.015, 0.15)
                    panel("nickel", x - .021, x + .021, .25, top, .15, .17)
                    panel("graphite", x - .052, x + .052, .25, .36, .035, .19)
            if side == "s":
                mid = (g0 + g1) / 2
                panel("curtain", g0, g1, 2.35, glass_top, 0.065, 0.085)
                panel("steel", g0, g1, 2.30, 2.35, -0.08, 0.12)
                panel("lamp", g0, g1, 2.31, 2.34, 0.12, 0.13)
                for x in (g0, g1):
                    panel("steel", x - 0.04, x + 0.04, 0, h - 0.04)
                # Both leaves slide outside the fixed glass, in the same cutaway group as their header.
                for sign, name in ((-1, "terraceLeft"), (1, "terraceRight")):
                    with furnishing(name):
                        panel("curtain", mid, mid + sign * (g1 - mid), 0.02, 2.30, -0.06, -0.03)
                        panel("steel", mid, mid + sign * 0.04, 0.02, 2.30, -0.08, -0.01)
                        grip = mid + sign * 0.15
                        panel("brass", grip - 0.025, grip + 0.025, 0.84, 1.36, -0.09, 0.01)
    box("brass", g0, 0, sz - 0.14, g1, 0.02, sz - 0.01)
    _corridor_props_model()


def _office_ceiling():
    # A separate non-shadowing canopy keeps the office lighting identical between views.
    sx, sz, h = _SLAB_X, _SLAB_Z, _CEILING_Y
    box("stone", -sx, h, -sz, sx, h + 0.10, sz)
    for z in range(-18, 19, 3):
        box("tile", -sx, h - 0.02, z - 0.02, sx, h, z + 0.02)
    for x in range(-26, 27, 4):
        box("tile", x - 0.02, h - 0.02, -sz, x + 0.02, h, sz)
    for z in (-16.5, -10.5, -4.5, 1.5, 7.5, 13.5, 16.5):
        for x in range(-24, 25, 4):
            box("steel", x - 1.17, h - 0.045, z - 0.11, x + 1.17, h - 0.01, z + 0.11)
            box("lamp", x - 1.14, h - 0.06, z - 0.083, x + 1.14, h - 0.045, z + 0.083)
            for side in (-1, 1):
                part("nickel", x, h - .048, z + side * .098, 2.36, .028, .022)
                part("graphite", x + side * 1.156, h - .055, z, .033, .032, .215)
                part("champagne", x + side * 1.103, h - .061, z, .024, .009, .193)
            for k in range(-4, 5):
                part("steel", x + k * .241, h - .063, z, .012, .011, .169)
    # Recessed air returns sit in the centre of alternate coffers.
    for z in (-13.5, -7.5, -1.5, 4.5, 10.5):
        for x in range(-22, 23, 8):
            part("nickel", x, h-.018, z, 1.38, .036, .58)
            part("graphite", x, h-.037, z, 1.31, .012, .51)
            for k in range(-3, 4):
                part("tile", x, h-.047, z+k*.068, 1.288, .019, .039, rx=.37)


def build_office():
    global _office
    _write_materials(_OFFICE_FINISH)
    _office = True
    _office_floor()
    export("office_floor")
    _office_ceiling()
    export("office_ceiling")
    for room in LAYOUT["rooms"]:
        room_shell(room)
        {"desk": _desk_room, "meeting": _meeting_room, "lounge": _lounge_room, "lobby": _lobby_room}[room["kind"]](room)
        _front(room["id"], room["half"][0], room["kind"])
        export("office_" + room["id"])
    _write_scene_props()
    # Keep the standalone vending model current even on floors without a vending station.
    _ai_prop("vending", out / "prop_vending.glb")
    _office = False


if "--office" in sys.argv:
    build_office()
    sys.exit(0)

_write_materials(_CAMPUS_FINISH)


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
# Paired lobes with a cupped tip and a pale vein.
for s in (-1, 1):
    oval("rose" if s == 1 else "pink", .006, .002, s * .011, .075, .012, .032, rx=-s * .24, ry=-s * .18, rz=.13)
oval("blush2", -.016, 0, 0, .056, .016, .022)
for s in (-1, 1):
    for i in range(3):
        oval("blush2", -.014 + i * .011, .008 + i * .001, s * .01, .026, .002, .0018, ry=-s * .59, rz=.12)
export("petal")


def inlay(x, y, z, w, h):
    # Recessed enamel with paired corner lozenges.
    for s in (-1, 1):
        part("brass", x + s * w / 2, y, z, 0.046, h, 0.06)
        part("gold", x + s * (w / 2 - .049), y, z + .018, .011, h - .18, .014)
        part("gold", x, y + s * (h / 2 - .049), z + .018, w - .18, .011, .014)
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
    oval("jade", x, y, z + .086, radius * .40, radius * .40, .075)
    oval("ice", x - radius * .05, y + radius * .07, z + .117, radius * .13, radius * .10, .016)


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
    x, y = i % 3 * .95 - .94, 1.6 + i // 3 * .71
    for j in range(4):
        part("gold" if j <= i % 4 else "ink", x-.16+.103*j, y-.18, .158, .084, .024, .012)
    oval("jade" if i < 3 else "rose", x+.224, y-.18, .157, .063, .063, .027)
for s in (-1, 1):
    part("brass", s*1.64, .53, 0, .151, .82, .15, "cylinder")
    for y in (.18, .877):
        part("gold", s*1.64, y, 0, .204, .036, .204, "cylinder")
part("brass", 0, .42, 0, 3.28, .047, .063)
export("product")
for sign in [-1, 1]:
    part("steel", sign * 1.94, 1.6, 0, 0.9, 3.2, 0.84)
    for k in range(10):
        part("ink", sign * 1.94, 0.24 + k * 0.301, 0.421, 0.78, 0.24, 0.025)
        x, y = sign * 1.94, .24 + k * .301
        for i in range(9):
            part("steel", x - .29 + .048 * i, y, .441, .021, .123, .02, rz=-.19)
        for i in range(3):
            part("gold" if (k + i) % 7 == 0 else "jade", x + .17 + i * .059, y, .445, .041, .066, .018)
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
    y = 2.48 - k*.164
    part("slate", -1.277, y, .11, .102, .046, .023)
    oval("gold" if k == 3 else "jade", 1.22, y, .116, .066, .066, .024)
for s in (-1, 1):
    for i in range(2):
        part("brass", s*1.94+(.413 if i else -.413), 1.6, .425, .024, 3.11, .039)
    for j in range(3):
        part("steel", s*(1.59+j*.277), .29, 0, .057, .58, .49)
    part("brass", s*1.94, 3.21, 0, .975, .056, .88)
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
for i in range(10):
    a = math.tau * i / 10
    oval("gold", .375 * math.sin(a), 2.58 + .375 * math.cos(a), .81, .046, .046, .051)
oval("snow", -.126, 2.72, .88, .076, .17, .034, rz=-.61)
for i in range(36):
    a = i*math.tau/36
    u, v = math.sin(a), math.cos(a)
    part("gold" if i % 3 == 0 else "pine", 1.405*u, .454, 1.405*v, .046, .013, .204 if i%3 == 0 else .086, ry=a)
    part("brass", 1.7*u, .192, 1.7*v, .161, .154, .019, ry=a)
for s in (-1, 1):
    oval("gold", .764*s, 1.166, .287, .233, .233, .048)
    oval("ink", .764*s, 1.166, .312, .166, .166, .028)
    for j in range(4):
        part("steel", s*(.422+.019*j), 1.696+j*.083, .632, .17, .032, .05, ry=s*.595)
part("pine", 0, 1.426, .74, .284, .18, .037)
for j in range(3):
    part("ice", (j-1)*.071, 1.426, .763, .039, .087, .018)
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
    # A pair of landscape studies. Keep every paint layer parallel to the tilted canvas.
    art = group(x, 1.58, .4, rx=-.08)
    oval("sea" if sign < 0 else "rose", sign * .17, .22, .025, .40, .40, .012, parent=art)
    for j, color in enumerate(("blue", "pine", "jade")):
        part(color, sign * (j - 1) * .245, -.10 - j * .08, .034 + .005 * j, .366, .366, .004, rz=math.pi / 4, parent=art)
    part("gold", 0, -.375, .05, .95, .016, .006, parent=art)
    part("bark", x, .947, .49, 1.23, .059, .276)
    part("gold", x, 2.185, .406, .227, .125, .105)
    for j, pigment in enumerate(("rose", "jade", "blue", "gold")):
        u = x-.435+j*.133
        part("steel", u, 1.029, .557, .104, .115, .104, "cylinder")
        part(pigment, u, 1.092, .557, .11, .029, .11, "cylinder")
for i in range(15):
    x, y = -1.32 + i%5*.66, 1.42 + i//5*.52
    part("vellum", x, y-.144, .118, .5, .096, .012)
    for j in range(3):
        part("ink", x-.178+j*.069, y-.144, .128, .042, .025, .011)
    oval("brass", x+.179, y-.144, .128, .048, .048, .014)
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
for i in range(12):
    x, y = -1.5 + i % 6 * .6, 2.36 - i // 6 * .62
    oval("brass", x, y + .14, .04, .066, .066, .042)
    for j in range(2):
        part("ink", x - .022 * j, y - .075 * j, .036, .23 - .045 * j, .018, .012)
for k in range(5):
    a = math.pi * (.1+.2*k)
    place = group(.713*math.cos(a), .822, 1.6-.713*math.sin(a), ry=a-math.pi/2)
    part("indigo", 0, .011, 0, .317, .021, .232, parent=place)
    part("snow", 0, .025, 0, .296, .009, .214, parent=place)
    for j in range(4):
        height = .047+.021*((j+k)%4)
        part("sea" if k%2 else "rose", -.095+j*.048, .032, -.056+height/2, .028, .005, height, parent=place)
    part("gold", .108, .037, 0, .015, .017, .166, parent=place)
for c, d, y in (("ink", .39, .842), ("brass", .32, .87), ("teal", .24, .882)):
    part(c, 0, y, 1.6, d, .032, d, "cylinder")
for i in range(12):
    a = i*math.tau/12
    part("brass", .316*math.sin(a), 2.466, 1.6+.316*math.cos(a), .021, .131, .032, ry=a)
export("meeting")

# Lounge: sofa, coffee bar and plants under an arched window.
part("ice", 0, 2.3, -0.1, 2.6, 2.2, 0.06)
for i in range(19):
    a = math.pi * (i / 18 - 0.5)
    part("brass", 1.3 * math.sin(a), 3.4 + 1.3 * math.cos(a), -0.06, 0.24, 0.07, 0.07, rz=-a)
# Fill the rounded fanlight to the spring line and divide it with radial glazing bars.
for i in range(32):
    x = (i - 15.5) * .08
    h = math.sqrt(1.3**2 - x*x)
    part("ice", x, 3.4 + h / 2, -.1, .08, h, .06, bevel=0)
for i in range(-3, 4):
    a = i * math.pi / 8
    part("brass", .65 * math.sin(a), 3.4 + .65 * math.cos(a), -.036, .036, 1.3, .032, rz=-a)
part("brass", 0, 3.4, -.04, 2.6, .05, .05)
oval("gold", 0, 3.4, .003, .16, .16, .055)
for x in [-1.3, 0, 1.3]:
    part("brass", x, 2.3, -0.04, 0.06, 2.2, 0.05)
part("brass", 0, 2.3, -0.04, 2.6, 0.06, 0.05)
part("plum", 0, 0.32, 1.1, 2.6, 0.36, 0.95)
part("plum", 0, 0.82, 0.7, 2.6, 0.7, 0.24)
for sign in [-1, 1]:
    part("wine", sign * 1.38, 0.5, 1.1, 0.24, 0.62, 0.98)
for k in range(3):
    part("pink", -.825 + k * .825, .59, 1.20, .818, .215, .78, bevel=.088)
    part("rose", -.825 + k * .825, .584, 1.584, .743, .015, .022)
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
for i in range(3):
    oval("gold", (i-1)*.8, .92, .952, .068, .068, .031)
    part("bark", 2.4+i*.22, 1.277, .86, .093, .006, .093, "cylinder")
for i in range(2):
    part("gold", 2.65, .495+.46*i, .951, .306, .032, .055)
    part("wine", -.22, .402+i*.037, 2.14, .292, .034, .311, ry=.19*i)
    part("snow", -.214, .402+i*.037, 2.146, .288, .021, .31, ry=.19*i)
part("bark", .2, .502, 2.15, .111, .009, .111, "cylinder")
for x in (2.389, 2.498, 2.607):
    oval("gold", x, 1.573, .636, .059, .059, .036)
export("lounge")

# Reception: a curved front desk below the company crest.
part("stone", 0, 2.2, -0.1, 4.4, 2.6, 0.12)
finial(0, 2.75, 0.02, 0.62)
for i in range(24):
    a = i * math.tau / 24
    part("brass", .64 * math.sin(a), 2.75 + .64 * math.cos(a), -.024, .029, .11 if i % 3 == 0 else .05, .034, rz=-a)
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
for k in range(9):
    a = math.pi * (k/8-.5)*.7
    panel = group(1.7*math.sin(a), 0, 1.4-1.7*math.cos(a)*.45, ry=-a)
    for j in range(5):
        part("brass" if j == 2 else "bronze", (j-2)*.072, .502, .154, .031, .717, .018, parent=panel)
    for y in (.088, .925):
        part("gold", 0, y, .151, .616, .023, .017, parent=panel)
for s in (-1, 1):
    for k in range(6):
        part("gold", s*1.75, 1.36+k*.333, .018, .124, .124, .031, rz=math.pi/4)
for y, d in ((1.056, .319), (1.095, .259), (1.276, .096)):
    part("brass", .6, y, .8, d, .042, d, "cylinder")
export("lobby")

def keyboard(x, z, accent):
    part("ink", x, .766, z, .507, .031, .174)
    for row in range(4):
        for col in range(12):
            if row == 3 and 3 <= col <= 8:
                continue
            part(accent if col == 11 else "slate", x+(col-5.5)*.041, .789, z+(row-1.5)*.039, .035, .016, .032)
    part("steel", x, .789, z+.059, .239, .016, .032)
    oval("steel", x+.341, .777, z, .083, .057, .124)
    oval(accent, x+.341, .806, z-.016, .012, .011, .031)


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
    x = sign * 1.3
    part("pine", x, 1.05, 1.03, .62, .36, .01)
    part("steel", x, .802, 1, .056, .116, .075)
    part("steel", x, .757, 1, .35, .014, .215)
    for j in range(11):
        h = .065 + .19 * (.5 + .5 * math.sin(j * .83 + sign))
        part("gold" if j == 8 else "ice", x + (j - 5) * .05, .91 + h / 2, 1.04, .03, h, .006)
    keyboard(x, 1.383, "jade")
    part("steel", x, .041, 1.2, 1.02, .082, .514)
for i in range(6):
    y = 1.233 + i*.287
    part("steel", 0, y, -.018, 4.043, .009, .012)
    for s in (-1, 1):
        part("ice", s*2.032, y, -.011, .068, .023, .012)
for i, c in enumerate(("sea", "jade", "gold")):
    part(c, -1.761 + i*.627, 2.99, .011, .129, .119, .023)
    part("snow", -1.528 + i*.627, 2.99, .011, .24, .039, .023)
export("data")

# Marketing: campaign posters, a display stand and a brass megaphone.
for i, c in enumerate(["rose", "gold", "sea", "plum"]):
    x = -2.1 + i * 1.4
    part("snow", x, 2.3, -0.08, 1.1, 1.5, 0.04, rz=0.04 * (-1) ** i)
    part(c, x, 2.45, -0.05, 0.9, 0.8, 0.02, rz=0.04 * (-1) ** i)
    oval("vellum", x - .15, 2.59, -.032, .28, .28, .017)
    for j in range(3):
        part("pine" if j == 1 else "indigo", x + .205 * (j - 1), 2.25, -.016 + j * .009, .34, .34, .008, rz=math.pi / 4)
    part("ink", x, 1.85, -0.05, 0.7, 0.08, 0.02)
    part("ink", x, 1.72, -0.05, 0.5, 0.06, 0.02)
part("steel", 0, 0.42, 1.3, 1.2, 0.84, 1.2, "cylinder")
part("gold", 0, 0.86, 1.3, 1.26, 0.05, 1.26, "cylinder")
part("vellum", -0.2, 1.1, 1.3, 0.3, 0.44, 0.3)
part("rose", 0.25, 1.02, 1.25, 0.24, 0.28, 0.24, "cylinder")
part("brass", 2.4, 0.6, 1.1, 0.08, 1.2, 0.08)
part("brass", 2.4, 1.3, 1.25, 0.36, 0.2, 0.36, "cylinder", rx=1.2)
part("gold", 2.4, 1.38, 1.5, 0.6, 0.06, 0.6, "cylinder", rx=1.2)
for i in range(20):
    a = i*math.tau/20
    part("brass", .60*math.sin(a), .42, 1.3+.60*math.cos(a), .032, .703, .026, ry=a)
for i in range(4):
    x = -2.1+i*1.4
    part("brass", x, 3.123, -.077, .393, .094, .094)
    for s in (-1, 1):
        part("brass", x+s*.443, 3.029, -.056, .043, .262, .043, rz=s*.61)
part("wine", -.2, 1.15, 1.3, .31, .077, .309)
for y, d in ((1.074, .229), (1.178, .188)):
    part("gold", .25, y, 1.25, d, .039, d, "cylinder")
part("ink", 2.4, 1.396, 1.541, .512, .037, .512, "cylinder", rx=1.2)
oval("gold", 2.4, 1.413, 1.575, .193, .193, .095)
export("marketing")

# Support: headset stations facing a ticket board.
part("steel", 0, 2.2, -0.1, 4.4, 2, 0.1)
part("snow", 0, 2.2, -0.04, 4.2, 1.82, 0.03)
for col, c in enumerate(["red", "gold", "jade"]):
    part(c, -1.4 + col * 1.4, 3.0, -0.01, 1.2, 0.14, 0.02)
    for row in range(3 - col % 2):
        x, y = -1.4 + col * 1.4, 2.6 - row * .4
        part("vellum", x, y, -.01, 1, .3, .02)
        oval(c, x - .36, y, .008, .13, .13, .015)
        part("steel", x + .09, y + .044, .008, .57, .025, .01)
        part("slate", x + .01, y - .044, .008, .41, .025, .01)
for k in range(3):
    x = -1.8 + k * 1.8
    part("bark", x, 0.72, 1.2, 1.3, 0.06, 0.66)
    part("steel", x, 0.36, 1.2, 0.08, 0.72, 0.5)
    part("ink", x, 1.0, 1.0, 0.56, 0.36, 0.04)
    part("steel", x, .802, 1, .05, .11, .062)
    for j in range(13):
        part("jade", x + (j - 6) * .036, 1, 1.024, .019, .035 + .19 * abs(math.sin(2.3 * j + k)), .008)
    for s in [-1, 1]:
        oval("ink", x + 0.45 + s * 0.12, 0.84, 1.3, 0.08, 0.1, 0.08)
    for j in range(11):
        a = j * math.pi / 10
        part("ink", x + .45 + .12 * math.cos(a), .86 + .12 * math.sin(a), 1.3, .029, .043, .044, rz=a)
    keyboard(x-.124, 1.368, ("red", "gold", "jade")[k])
    part("steel", x, .037, 1.2, .884, .074, .491)
    for s in (-1, 1):
        oval("brass", x+.45+s*.12, .84, 1.337, .052, .078, .027)
    part("ink", x+.367, .825, 1.376, .156, .016, .017, rz=-.21)
    oval("gold", x+.289, .84, 1.376, .042, .027, .029)
    for j in range(5):
        part("ink", -1.8+k*1.4+j*.20, 3, .008, .13, .034, .021)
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
part("steel", 0, .82, 1.3, .71, .13, .31)
for i in range(9):
    part("ink", (i - 4) * .07, .891, 1.3, .016, .012, .19)
    part("gold" if i % 3 == 0 else "ice", (i - 4) * .07, .904, 1.3 + .055 * math.sin(i), .042, .021, .036)
for s in (-1, 1):
    for j in range(2):
        x = s*(1.7+.75*j)
        for k in range(8):
            y = .3 + k*.24
            for u in range(7):
                part("ink", x-.217+u*.048, y, .576, .021, .088, .016, rz=-.31)
            part("ice", x+.127, y, .578, .029, .055, .021)
        part("brass", x, 2.202, .20, .681, .031, .713)
    for k in range(4):
        part("ink", s*.683, .766, 1.231+.061*k, .282, .026, .041)
        part("jade", s*.741, .781, 1.231+.061*k, .102, .009, .027)
for i in range(15):
    dy = .3*(math.sin((i+1)*.8)-math.sin(i*.8))
    part("ice", -.84+.12*i, 2+.3*math.sin(i*.8)+dy/2, .035, math.hypot(.12, dy), .014, .01, rz=math.atan2(dy, .12))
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
for i in range(24):
    a = math.tau * i / 24
    part("brass", .974 * math.sin(a), 1.7 + .974 * math.cos(a), .166, .069, .032, .069, "cylinder", rx=math.pi / 2)
for i in range(36):
    a = i*math.tau/36
    part("ink", .81*math.sin(a), 1.7+.81*math.cos(a), .211, .021, .131 if i%3 == 0 else .061, .018, rz=-a)
    part("brass", .724*math.sin(a), 1.7+.724*math.cos(a), .253, .132, .058, .066, rz=-a)
for s in (-1, 1):
    part("brass", -.973, 1.7+s*.518, .164, .164, .338, .164, "cylinder")
    x = 2.5*s
    for k in range(3):
        y = .4+.6*k
        part("ink", x-.072, y, .636, .309, .084, .027)
        part("brass", x-.072, y, .658, .25, .034, .025)
        for j in range(4):
            part("steel", x-.164+j*.076, y+.151, .624, .049, .019, .016)
export("security")
# Accumulate opacity gradually towards the feet. Hold the same footprint and keep every layer inside the original vertical clearance.
for i in range(32):
    t = i / 31
    shade = f"penumbra{i}"
    _material(shade, "282542", opacity=.003 + .018 * math.sin(math.pi * t)**2)
    part(shade, 0, .003 + .005 * t, 0, 1.02 - .81 * t, .0001, .66 - .528 * t, "cylinder")
export("shadow")


# Campus destinations. The rear of each set is at local Z=0, facing the plaza.
# Keep the central aisle clear for the player and three visiting employees.
def pillar(x, z, c="snow", height=4.6):
    part(c, x, height / 2, z, 0.36, height, 0.36, "cylinder")
    for y in [0.19, height - 0.19]:
        part("brass", x, y, z, 0.51, 0.16, 0.51, "cylinder")
        for dy in [-0.127, 0.127]:
            part("gold", x, y + dy, z, 0.416, 0.048, 0.416, "cylinder")
    for i in range(8):
        angle = math.tau * i / 8
        part("brass", x + .18 * math.sin(angle), height / 2, z + .18 * math.cos(angle), .026, height - .54, .022, ry=angle)
        # Splayed leaves under the entablature and matching enamel studs at the base.
        u, v = math.sin(angle), math.cos(angle)
        oval("gold", x + .211 * u, height - .415, z + .211 * v, .103, .298, .052, rx=.31, ry=angle)
        oval("jade", x + .255 * u, .19, z + .255 * v, .074, .097, .047, ry=angle)
    for y, diameter in ((.048, .565), (height - .057, .59), (height - .137, .536)):
        part("brass", x, y, z, diameter, .062, diameter, "cylinder")
        part("gold", x, y + .035, z, diameter + .014, .014, diameter + .014, "cylinder")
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
    for s in (-1, 1):
        oval("gold", x + s * .79, 4.96, z, .132, .132, .132)
        part("brass", x + s * .54, 4.935, z + .082, .094, .19, .182)
        for j in range(3):
            part("gold", x + s * (.65 - .053 * j), 2.57 - .053 * j, z + .16, .023, .23, .023, "cylinder")
    part(color, x, 3.76, z + 0.15, 1.31, 2.37, 0.043)
    part(color, x, 2.59, z + 0.15, 0.923, 0.923, 0.04, rz=0.785)
    for side in [-1, 1]:
        part("gold", x + side * 0.58, 3.76, z + 0.18, 0.034, 2.3, 0.024)
        part("gold", x + side * .326, 2.291, z + .18, .911, .039, .024, rz=side * math.pi / 4)
        for j in range(5):
            part("snow", x + side * .505, 3.04 + j * .34, z + .18, .051, .051, .018, rz=math.pi / 4)
    for s in (-1, 1):
        for i in range(3):
            part("gold", x, 3.71 + s * (.59 + .129 * i), z + .184, .142 - .032 * i, .142 - .032 * i, .017, rz=math.pi / 4)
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
for bay in range(-1, 2):
    x = bay * 2.3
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
            y = h - .22 - k * .24
            part("pine", x, y, .289, .394, .15, .028)
            part("jade", x - .039, y, .309, .226, .061, .017)
            oval("gold" if (i+k)%3 == 0 else "snow", x + .137, y, .314, .052, .052, .033)
        for k in range(3):
            part("brass", x, .24 + k * .103, .289, .32, .035, .032)
for i in range(60):
    a = i * math.tau / 60
    part("gold" if i % 5 == 0 else "snow", 1.302 * math.sin(a), 2.48 + 1.302 * math.cos(a), .12,
         .042 if i % 5 == 0 else .019, .163 if i % 5 == 0 else .076, .025, rz=-a)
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
    a = i * math.tau / 12 - math.pi
    part("brass", -7.6 * math.sin(a), 0.03, -7.6 * math.cos(a), 0.07, 0.012, 6.6, ry=a)
    part("gold", -12.1 * math.sin(a), 0.032, -12.1 * math.cos(a), 0.36, 0.014, 0.36, ry=a + math.pi / 4)
    for r in (4.4, 11.9):
        x, z = -r * math.sin(a), -r * math.cos(a)
        for j, (c, w) in enumerate((("brass", .68), ("pine", .55), ("gold", .34), ("jade", .226))):
            part(c, x, .041 + .005*j, z, w, .005, w, ry=a + math.pi/4)
    for s in (-1, 1):
        part("gold", -7.92*math.sin(a) + s*.117*math.cos(a), .032, -7.92*math.cos(a) - s*.117*math.sin(a), .023, .008, 6.37, ry=a)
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
    rail = group(17.18 * math.sin(a), 0, 17.18 * math.cos(a), ry=a)
    for y, h, c in ((1.02, .08, "brass"), (.927, .024, "gold"), (.172, .036, "brass")):
        part(c, 0, y, 0, 3.04, h, .104, parent=rail)
    for x in (-.75, 0, .75):
        part("brass", x, .546, 0, .033, .758, .05, parent=rail)
        part("gold", x, .546, 0, .2, .2, .075, rz=math.pi/4, parent=rail)
        part("pine", x, .546, 0, .14, .14, .092, rz=math.pi/4, parent=rail)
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
        "0.52,1.27,3.35" if person == "pilot" else "0.68,1.27,3.35",
        "-look-at",
        "-0.16,0.94,0" if person == "pilot" else "0,0.94,0",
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
    for side in (-1, 1):
        part("brass", x + side * .38, 0, .176, .014, .88, .014)
        for end in (-1, 1):
            part("gold", x + side * .38, .43 * end, .204, .093, .093, .027, rz=math.pi / 4)
    part("wine", x + .24, -.534, .044, .118, .30, .023)
    for y in [-0.43, 0.43]:
        part("gold", x, y, 0.178, 0.92, 0.042, 0.036)
    part("gold", x, 0, 0.183, 0.35, 0.35, 0.046, rz=math.pi / 4)
    part("ice", x, 0, 0.224, 0.22, 0.22, 0.056, rz=math.pi / 4)
    for y in (-.354, -.264, .264, .354):
        part("bronze", x-.46, y, 0, .112, .034, .374)
        part("brass", x+.43, y, 0, .015, .021, .21)
    for side in (-1, 1):
        part("gold", x, side*.347, .18, .389, .014, .013)
        part("brass", x+side*.277, 0, .19, .088, .088, .018, rz=math.pi/4)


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
for s in (-1, 1):
    part("wine", s*.091, -.21, .128, .117, .331, .039, rz=s*.27)
    for j in range(5):
        part("red", s*.72, -.33+.164*j, .102, .064, .092, .014, rz=-.39)
oval("wine", 0, 0, .293, .112, .112, .029)
export("pane-chat", inventory=True)

# A glass computer terminal on brass feet.
part("gold", 0, 0, 0, 1.52, 1.04, 0.23)
part("ink", 0, 0, 0.12, 1.41, 0.93, 0.08)
for sign in [-1, 1]:
    part("jade", -0.31, sign * 0.12, 0.18, 0.36, 0.085, 0.05, rz=-sign * 0.72)
    part("steel", sign * 0.42, -0.57, 0, 0.26, 0.17, 0.15)
part("ice", 0.20, -0.19, 0.18, 0.52, 0.09, 0.05)
part("steel", 0, .363, .17, 1.352, .148, .021)
for j, color in enumerate(("rose", "gold", "jade")):
    oval(color, -.567+.12*j, .36, .187, .071, .071, .028)
for j in range(5):
    part("brass", .236+.079*j, .362, .187, .033, .075, .021, rz=-.31)
export("pane-terminal", inventory=True)

# A forked branch token, the world globe and a sealed script.
for x, y, c in [(-0.38, -0.5, "gold"), (-0.38, 0.5, "jade"), (0.38, 0.5, "rose")]:
    oval("gold", x, y, 0, 0.5, 0.5, 0.42)
    oval(c, x, y, 0.1, 0.34, 0.34, 0.31)
    oval("snow", x-.049, y+.057, .238, .076, .054, .031)
    for i in range(8):
        a = math.tau*i/8
        oval("brass", x+.197*math.cos(a), y+.197*math.sin(a), .131, .043, .043, .029)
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
        rz=(a + math.pi / 2) % math.tau,
    )
    part("ice", 0.59 * math.cos(a), 0, 0.59 * math.sin(a), 0.06, 0.04, 0.13, ry=-a)
    part("ice", 0, 0.59 * math.cos(a), 0.59 * math.sin(a), 0.04, 0.06, 0.13, rx=a)
part("gold", 0, -0.71, 0, 0.13, 0.18, 0.12)
part("steel", 0, -0.82, 0, 0.72, 0.08, 0.26)
for sign in (-1, 1):
    for i in range(48):
        a = i*math.tau/48
        part("jade", .512*math.cos(a), sign*.29, .512*math.sin(a), .024, .023, .073, ry=-a)
    oval("gold", .681*sign, 0, 0, .129, .129, .139)
part("gold", 0, -.871, 0, .818, .035, .316)
export("pane-browser", inventory=True)

part("stone", 0, 0, 0, 0.93, 1.05, 0.23)
for sign in [-1, 1]:
    oval("gold", 0, sign * 0.5, 0, 1.32, 0.22, 0.26)
    part("red", sign * 0.24, 0, 0.14, 0.095, 0.95, 0.07)
for i in range(3):
    part("teal", 0, i * 0.16 - 0.16, 0.14, 0.26, 0.06, 0.04)
for s in (-1, 1):
    for t in (-1, 1):
        part("bronze", .592*s, .50*t, 0, .135, .067, .135, "cylinder", rz=math.pi/2)
        oval("jade", .643*s, .50*t, 0, .086, .095, .095)
    part("brass", .327*s, 0, .123, .021, .861, .027)
oval("red", .232, -.241, .189, .25, .25, .073)
part("gold", .232, -.241, .236, .118, .118, .026, rz=math.pi/4)
export("pane-scripts", inventory=True)

oval("snow", 0, 0, 0, 1.52, 1.18, 0.25)
for i, c in enumerate(["red", "gold", "jade", "blue", "purple"]):
    a = i * math.pi / 4
    oval(c, 0.52 * math.cos(a), 0.42 * math.sin(a), 0.16, 0.26, 0.23, 0.14)
part("teal", 0.15, -0.18, 0.24, 1.42, 0.088, 0.1, rz=0.7)
oval("plum", 0.71, 0.31, 0.24, 0.37, 0.17, 0.17, rz=0.7)
for j in range(3):
    part("gold", .484+j*.037, .103+j*.031, .244, .036, .15, .151, rz=.7)
for i in range(5):
    a = i*math.pi/4
    oval("snow", .52*math.cos(a)-.046, .42*math.sin(a)+.031, .224, .062, .041, .017)
oval("ink", -.411, -.22, .122, .183, .142, .038)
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
for s in (-1, 1):
    for y in (-.319, .068, .339):
        oval("bronze", .52*s, y, .447, .068, .068, .043)
    part("brass", s*.208, .561, 0, .076, .219, .132, bevel=.028)
part("bark", 0, .636, 0, .484, .091, .132, bevel=.036)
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
for i in range(5):
    y = -.342+i*.091
    oval("gold", -.234, y, math.sqrt(.56**2-.234**2-(y+.128)**2), .123 if i%2 == 0 else .067, .024, .04)
for y in (.316, .396):
    part("brass", 0, y, 0, .528, .039, .528, "cylinder")
part("red", .244, .228, .307, .184, .259, .044, rz=.22)
part("gold", .244, .228, .334, .093, .093, .017, rz=math.pi/4)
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
for i in range(48):
    a = i*math.tau/48
    part("brass", .469*math.sin(a), .469*math.cos(a), .195, .066, .017, .032, rz=-a)
for i in range(4):
    a = i*math.pi/2+.39
    part("gold", -.39*math.sin(a), .39*math.cos(a), .258, .074, .074, .05, rz=.39)
    oval("snow", -.278*math.sin(a), .278*math.cos(a), .275, .044, .044, .039)
export("astrolabe", inventory=True)

# Gallery panels embed the party renders produced above.
if not skyport_only:
    build_office()
