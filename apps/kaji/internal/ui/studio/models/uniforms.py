"""Parametric uniform bodies, facial expressions, interchangeable jackets and articulated shoes."""

import math
import random
from functools import partial

import bpy
from cast_mesh import Piece as CastPiece
from cast_mesh import cast, gleam, gold, ink, pieces, save, skin

# The base cloth and hair use the portrait palette. Metalwork is added in the finishing passes.
Piece = partial(CastPiece, polished=False)

# Artwork landmarks in the 300-unit portrait frame: eye corners (outer, inner, lash crest, lower lid), lip endpoints and lip centre.
portraits = {
    "mira": (
        ((86, 146, 134, 149, 135, 164), (217, 146, 170, 149, 135, 164)),
        (136, 202, 171, 202, 199),
    ),
    "luna": (
        ((87, 144, 137, 151, 140, 164), (219, 143, 174, 151, 139, 163)),
        (141, 208, 173, 207, 210),
    ),
    "scout": (
        ((103, 142, 152, 150, 138, 163), (229, 142, 184, 149, 137, 162)),
        (151, 200, 190, 198, 203),
    ),
    "pilot": (
        ((87, 140, 136, 148, 134, 160), (217, 140, 168, 148, 134, 160)),
        (135, 198, 171, 198, 202),
    ),
    "maker": (
        ((94, 125, 138, 131, 122, 140), (214, 125, 170, 131, 122, 140)),
        (133, 194, 182, 190, 193),
    ),
    "ken": (
        ((94, 138, 137, 145, 136, 156), (212, 138, 165, 145, 136, 156)),
        (137, 212, 174, 212, 211),
    ),
}


def portrait(h, name, rows, uv):
    # Evaluate the cheek and jaw in portrait coordinates, including the original wrap at the temples.
    face = Piece("expressionFace", h.pivot, h)
    eyes, lips = portraits[name]
    left, ly, right, ry, mid = lips
    center = (left + right) / 2
    radius = (right - left) / 2
    bands = [300 * (1 - line[8][1]) for line in uv]

    def point(x, y, depth=0):
        i = next((j for j in range(1, len(bands)) if bands[j] <= y), len(bands) - 1)
        mix = (y - bands[i - 1]) / (bands[i] - bands[i - 1])

        def lerp(a, b):
            return a + (b - a) * mix

        width = lerp(rows[i - 1][-1][0], rows[i][-1][0])
        middle = lerp(rows[i - 1][8][2], rows[i][8][2])
        edge = lerp(rows[i - 1][0][2], rows[i][0][2])
        r = lerp(uv[i - 1][-1][0], uv[i][-1][0])
        c = uv[0][8][0]
        t = (x / 300 - c) / (r - c)
        return (
            width * t,
            lerp(rows[i - 1][8][1], rows[i][8][1]),
            middle + (edge - middle) * abs(t) ** 2.8 + depth + .006 * math.exp(-((t/.14)**2 + ((y-175)/10)**2)),
        )

    def curve(t):
        return mid + (ry - ly) * t / 2 + ((ry + ly) / 2 - mid) * t * t

    # Track each target on the same vertex indices. The jaw rotates down and back, the cheeks lift the lip corners, and the eyelids glide over the eyes.
    def surface(x, y, lid=None, lip=0):
        depth = lid[0] if lid else 0
        pos = point(x, y, depth)
        t = (x - center) / radius
        fall = max(0, 1 - abs(t) ** 2)
        distance = y - curve(max(-1, min(1, t)))
        local = max(0, 1 - abs(distance) / 19)
        jaw = max(0, min(1, distance / 25))
        rim = lip * fall * local
        down = 0.009 * jaw + 0.015 * rim - 0.002 * fall * local
        smile = math.sin(min(abs(t), 2) * math.pi * 0.5) ** 2 * max(
            0, 1 - abs(distance) / 22
        )
        eye = eyes[0 if x < center else 1]
        brow = max(0, 1 - abs(y - (eye[4] - 8)) / 12) * max(
            0, 1 - abs(abs(x - center) - 22) / 29
        )
        eye_dist = y - (eye[4] + eye[5]) / 2
        pupil = max(0, 1 - abs(eye_dist) / 11) * max(
            0, min(1, (22 - abs(x - (eye[0] + eye[2]) / 2)) / 10)
        )
        if lid:
            brow = pupil = 0
        face.shapes["Blink"].append(point(x, lid[1], lid[2]) if lid else pos)
        face.shapes["Speak"].append((pos[0], pos[1] - down, pos[2] - down * 0.33))
        face.shapes["Smile"].append(
            (
                pos[0] + 0.004 * t * smile,
                pos[1] + 0.007 * smile + 0.004 * brow,
                pos[2] + 0.001 * smile,
            )
        )
        face.shapes["Concern"].append(
            (pos[0], pos[1] + 0.010 * brow - 0.006 * smile, pos[2])
        )
        face.shapes["Glance"].append(
            (pos[0] + 0.003 * pupil, pos[1] + 0.0016 * pupil, pos[2])
        )
        return pos

    face.shapes = {key: [] for key in ("Blink", "Speak", "Smile", "Concern", "Glance")}

    # Use a common lip edge on the upper and lower halves, with an inset oral cavity between them.
    def patch(levels, lip):
        coords, verts = [], []
        for level in levels:
            line, tex = [], []
            for u in range(41):
                t = (u - 20) / 20
                if abs(level - mid) <= 3:
                    level_y = level - mid + curve(max(-1, min(1, t * 2)))
                else:
                    level_y = level
                i = next(
                    (j for j in range(1, len(bands)) if bands[j] <= level_y),
                    len(bands) - 1,
                )
                k = (level_y - bands[i - 1]) / (bands[i] - bands[i - 1])
                half = 300 * (
                    (1 - k) * uv[i - 1][-1][0] + k * uv[i][-1][0] - uv[0][8][0]
                )
                x = 300 * uv[0][8][0] + t * half
                # Keep the common lip boundary aligned to the artwork, rather than the tapered jaw.
                if abs(level - mid) < 10:
                    if abs(t) <= 0.5:
                        x = center + t * 2 * radius
                    else:
                        x = (
                            center
                            + math.copysign(radius, t)
                            + (abs(t) * 2 - 1)
                            * (
                                300 * uv[0][8][0]
                                + math.copysign(half, t)
                                - center
                                - math.copysign(radius, t)
                            )
                        )
                line.append(surface(x, level_y, lip=lip))
                # Mira's portrait is painted with an open smile. Collapse that opening in the resting UVs, so the moving jaw reveals only one mouth.
                sample_y = level_y
                if name == "mira" and lip:
                    open_height = (
                        22 * max(0, 1 - ((x - center) / (radius + 1)) ** 2) ** 0.7
                    )
                    sample_y += open_height * max(0, 1 - (level - mid) / 40)
                tex.append((x / 300, 1 - sample_y / 300))
            verts.append(line)
            coords.append(tex)
        face.grid(name + ".png", verts, uv=coords)

    below = [b for b in bands if b > mid + 8]
    above = [b for b in bands if b < mid - 8]
    for _, _, _, _, crest, base in eyes:
        above.extend([crest - 17, crest - 8, crest, (crest + base) / 2, base])
    patch(below + [mid + 8, mid + 3, mid], 1)
    patch([mid, mid - 3, mid - 8] + sorted(set(above), reverse=True), 0)
    for a, b, color in (
        (1, 0.55, "a64b51"),
        (0.55, 0.08, "612738"),
        (0.08, 0, "fff4d9"),
    ):
        cavity = []
        for f in (a, b):
            line = []
            for j in range(-10, 11):
                t = j / 10
                x = center + t * radius
                y = curve(t)
                pos = surface(x, y, lip=f)
                line.append((pos[0], pos[1] - 0.0001 * f, pos[2] - 0.0004))
            cavity.append(line)
        face.grid(color, cavity)

    if name == "mira":
        # Preserve a tapered lip line along the moving edge of the original open smile.
        contour = []
        for offset in (0.65, -0.65):
            line = []
            for j in range(-10, 11):
                t = j / 10
                x = center + t * radius
                y = curve(t) + offset * (1 - t * t)
                pos = surface(x, y)
                line.append((pos[0], pos[1], pos[2] + 0.0006))
            contour.append(line)
        face.grid("612738", contour)

    for outer, oy, inner, iy, crest, base in eyes:
        # Folded upper lids rest just beneath the painted lash line. Their curved leading edge carries the lash down.
        for rim in (False, True):
            verts, coords = [], []
            for f in (1, 0) if rim else (1, 0.72, 0.36, 0):
                line, tex = [], []
                for j in range(21):
                    t = j / 20
                    x = min(inner, outer) + t * abs(inner - outer)
                    q = t if outer < inner else 1 - t
                    arc = math.sin(math.pi * t) ** 0.66
                    top = oy + (iy - oy) * q + (crest - (oy + iy) / 2) * arc - 1.1
                    stop = base - 4 + 6 * arc
                    closed = (
                        stop + (f - 0.5) * 2.25 * arc if rim else top + (stop - top) * f
                    )
                    depth = 0.0027 if rim else 0.0018 + 0.0012 * math.sin(math.pi * f)
                    line.append(surface(x, top + f * 0.09, (-0.0015, closed, depth)))
                    tex.append((x / 300, 1 - (base + 5) / 300))
                verts.append(line)
                coords.append(tex)
            if rim:
                face.grid("412331", verts)
            else:
                face.grid(name + ".png", verts, uv=coords)


def head(name):
    shadow, light, _, _, jewel, u, v, chin = cast[name]
    h = Piece("head", (0, 1.62, 0))
    extent = 619 if name in ("ceo", "mira", "ken", "luna") else 716
    face_width = {
        "ceo": 132,
        "mira": 138,
        "ken": 131,
        "luna": 144,
        "pilot": 155,
        "scout": 152,
        "maker": 156,
    }[name]
    # A sculpted jaw, cheeks and brow; UVs follow the same eye line as the journal portrait.
    rows, uv = [], []
    for height, w, d, dy, ratio in [
        (1.575, 0.011, 0.084, 1, 0.07),
        (1.594, 0.044, 0.101, 0.84, 0.35),
        (1.632, 0.081, 0.113, 0.51, 0.75),
        (1.67, 0.097, 0.121, 0.2, 0.96),
        (1.693, 0.101, 0.12, 0, 1),
        (1.733, 0.104, 0.123, -0.32, 1.04),
        (1.768, 0.10, 0.117, -0.62, 1.05),
        (1.8, 0.084, 0.084, -0.89, 0.85),
        (1.825, 0.034, 0.047, -1.05, 0.4),
    ]:
        row, tex = [], []
        for i in range(17):
            t = (i - 8) / 8
            row.append(
                (w * t, height, d - (0.016 if height < 1.61 else 0.052) * abs(t) ** 2.8)
            )
            tex.append(
                (
                    (u - 4 + t * ratio * face_width) / extent,
                    1 - (v - 4 + dy * (chin - v)) / extent,
                )
            )
        rows.append(row)
        uv.append(tex)
    if name in portraits:
        portrait(h, name, rows, uv)
    else:
        h.grid(name + ".png", rows, uv=uv)
    h.rings(
        shadow,
        [
            (0, 1.605, -0.028, 0.056, 0.042),
            (0, 1.66, -0.015, 0.113, 0.101),
            (0, 1.726, -0.009, 0.124, 0.122),
            (0, 1.79, 0, 0.12, 0.113),
            (0, 1.846, 0, 0.076, 0.078),
            (0, 1.856, 0, 0.002, 0.002),
        ],
        24,
    )
    long = name in ("mira", "luna", "pilot", "scout")
    rng = random.Random(name)
    for s in (-1, 1):
        h.gem(skin, 0.101 * s, 1.665, 0.039, 0.018, 0.034, 0.019)
        h.gem(gold, 0.108 * s, 1.639, 0.06, 0.006, 0.009, 0.006)
        h.gem(jewel, 0.108 * s, 1.632, 0.06, 0.005, 0.006, 0.005)
        # Swept fringe. Short, asymmetric tips stop above the eye line.
        for j in range(5):
            t = (j + 0.3) / 5
            x = s * (0.013 + 0.108 * t)
            parting = {"mira": -.035, "luna": .045, "maker": -.049, "ken": .033, "ceo": -.02}.get(name, .016)
            end = 1.751 - 0.078 * t**4 + rng.uniform(-0.008, 0.016)
            if name in ("mira", "luna", "pilot"):
                x += s * 0.026
                end += 0.009
            if j == 0 and s == -1:
                end = max(1.727, end - 0.023)
            h.braid(
                light if j % 3 else shadow,
                [
                    (parting, 1.841, 0.006, 0.032, 0.026),
                    (parting + x * 0.22, 1.85, 0.037, 0.043, 0.021),
                    (x * 0.64 + parting * .65, 1.824, 0.078, 0.034, 0.016),
                    (x + parting * .33, 1.783, 0.136 - 0.058 * t * t, 0.022, 0.013),
                    (x + s * 0.018 - parting * .39, end, 0.141 - 0.064 * t * t, 0.0004),
                ],
                8,
            )
        for j in range(3):
            x = s * (0.116 + j * 0.008)
            h.braid(
                light if j % 2 == 0 else shadow,
                [
                    (x * 0.6, 1.807, 0.035, 0.04),
                    (x, 1.74, 0.059, 0.023, 0.037),
                    (x + s * 0.008, 1.636, 0.062, 0.011, 0.02),
                    (
                        x + s * 0.009,
                        1.534 + j * 0.049 if long else 1.61 + j * 0.013,
                        0.094,
                        0.0004,
                    ),
                ],
            )
        if name == "luna" and s == 1:
            moon = []
            for j in range(17):
                a = j * math.pi / 10
                moon.append(
                    (
                        0.127 + 0.038 * math.cos(a),
                        1.756 + 0.044 * math.sin(a),
                        0.103,
                        0.011 * math.sin(j * math.pi / 16) + 0.0002,
                    )
                )
            h.braid(gold, moon)
            h.gem(jewel, 0.134, 1.747, 0.109, 0.008, 0.019, 0.005)
        elif long and s == 1:
            h.gem(gold, 0.119, 1.748, 0.091, 0.011, 0.046, 0.009)
            h.gem(gleam, 0.119, 1.748, 0.091, 0.036, 0.01, 0.009)
            h.gem(jewel, 0.119, 1.748, 0.099, 0.008, 0.012, 0.006)
    locks = Piece("looseHair", (0, 1.77, -0.04), h) if name != "ceo" else h
    for i in range(25):
        a = math.pi / 2 + i * math.pi / 24
        x, z = math.sin(a), math.cos(a)
        reach = rng.uniform(0.012, 0.047)
        end = 1.587 + rng.uniform(-0.064, 0.088)
        if long and name != "scout":
            end = (1.235 if name == "luna" else 1.37) + rng.uniform(-0.036, 0.086)
        length = 1.6 - end
        locks.braid(
            light if i % 4 else shadow,
            [
                (0.024, 1.853, -0.016, 0.022),
                (0.045 * x, 1.86, z * 0.057, 0.036, 0.014),
                (0.103 * x, 1.824, z * 0.107, 0.044, 0.024),
                (0.127 * x, 1.77, z * 0.141, 0.042, 0.027),
                (0.136 * x, 1.72, z * 0.145, 0.034, 0.02),
                (0.134 * x, 1.675, z * 0.14, 0.032, 0.015),
                (
                    0.153 * x
                    + length * 0.13
                    + (0.05 * math.sin(a * 3) if name == "luna" else 0),
                    1.63 - length * 0.6,
                    z * 0.125 - length * 0.23,
                    0.022,
                    0.014,
                ),
                (
                    (0.118 + reach * 0.51) * x + length * 0.29,
                    1.611 - length * 0.82,
                    z * 0.148 - length * 0.29,
                    0.013,
                    0.009,
                ),
                (
                    (0.111 + reach) * x + length * 0.14,
                    end,
                    z * 0.154 - length * 0.27,
                    0.0004,
                ),
            ],
            8,
        )
    if not long:
        for i in range(17):
            a = math.pi * (0.5 + i / 16)
            x, z = math.sin(a), math.cos(a)
            h.braid(
                light,
                [
                    (0.08 * x, 1.816, z * 0.096, 0.017),
                    (0.126 * x, 1.796, 0.146 * z, 0.035, 0.023),
                    (0.151 * x, 1.747, 0.16 * z, 0.024, 0.013),
                    (
                        0.14 * x - 0.018,
                        1.69 + 0.054 * math.sin(i * 2),
                        0.181 * z,
                        0.0004,
                    ),
                ],
            )
    if name == "ken":
        h.gem("c79342", 0, 1.84, -0.09, 0.052, 0.046, 0.063)
        for i in range(9):
            a = math.tau * i / 9
            h.braid(
                light if i % 3 else shadow,
                [
                    (0, 1.82, -0.091, 0.018),
                    (0.04 * math.sin(a), 1.887, -0.14, 0.033),
                    (0.076 * math.sin(a), 1.84, -0.21, 0.032),
                    (0.085 * math.sin(a), 1.676 + 0.04 * math.cos(a), -0.23, 0.0004),
                ],
            )
    if name == "scout":
        for i in range(8):
            a = math.tau * i / 8
            locks.braid(
                light if i % 2 else shadow,
                [
                    (0, 1.807, -0.098, 0.03),
                    (0.05 * math.sin(a), 1.823, -0.213, 0.05),
                    (0.086 * math.sin(a), 1.59, -0.214, 0.039),
                    (0.143, 1.374 + 0.05 * math.sin(a), -0.237, 0.001),
                ],
            )
    if name == "pilot":
        h.rings(
            ink,
            [
                (0, 1.807, 0, 0.147, 0.151),
                (0, 1.845, 0, 0.158, 0.158),
                (0.038, 1.879, -0.01, 0.167, 0.169),
                (0.036, 1.918, -0.01, 0.099, 0.12),
                (0.028, 1.926, 0, 0.001, 0.001),
            ],
            24,
        )
        h.rings(gold, [(0, 1.826, 0, 0.155, 0.158), (0, 1.832, 0, 0.157, 0.16)], 24)
        h.gem(gold, -0.087, 1.85, 0.141, 0.023, 0.042, 0.01)
        h.gem(jewel, -0.087, 1.85, 0.15, 0.012, 0.021, 0.006)
    elif name in ("ceo", "ken", "scout"):
        h.braid(
            light,
            [
                (0, 1.82, 0, 0.024),
                (-0.034, 1.888, 0.01, 0.011),
                (-0.084, 1.9, 0, 0.0002),
            ],
        )

    if name == "ceo":
        return
    # One articulated head supports four workplace silhouettes. The accessories follow the head through typing, greeting and walking.
    specs = Piece("readingFrames", h.pivot, h)
    audio = Piece("studioHeadphones", h.pivot, h)
    bun = Piece("pinnedHair", h.pivot, h)
    for side in (-1, 1):
        specs.seam(
            ink,
            [
                (
                    side * 0.045 + 0.037 * math.cos(a * math.tau / 24),
                    1.695 + 0.029 * math.sin(a * math.tau / 24),
                    0.134,
                )
                for a in range(25)
            ],
            0.003,
        )
        specs.seam(gold, [(side * 0.081, 1.698, 0.134), (side * 0.117, 1.711, 0.015)], 0.003)
        audio.rings(
            "344454",
            [
                (side * 0.152, 1.625, 0, 0.018, 0.022),
                (side * 0.152, 1.64, 0, 0.031, 0.047),
                (side * 0.152, 1.69, 0, 0.035, 0.055),
                (side * 0.152, 1.74, 0, 0.029, 0.044),
                (side * 0.152, 1.748, 0, 0.013, 0.02),
            ],
        )
        audio.seam(
            "adc2c5",
            [
                (side * 0.184, 1.686 + 0.027 * math.cos(i * math.pi / 12), 0.027 * math.sin(i * math.pi / 12))
                for i in range(25)
            ],
            0.0025,
        )
        bun.rings(
            light,
            [
                (side * 0.073, 1.776, -0.108, 0.018, 0.018),
                (side * 0.073, 1.8, -0.12, 0.056, 0.058),
                (side * 0.073, 1.84, -0.128, 0.063, 0.061),
                (side * 0.073, 1.879, -0.125, 0.045, 0.046),
                (side * 0.073, 1.896, -0.118, 0.003, 0.003),
            ],
        )
        bun.seam(gold, [(side * 0.127, 1.823, -0.091), (side * 0.121, 1.845, -0.083)], 0.004)
    specs.seam(ink, [(-0.011, 1.704, 0.134), (0.011, 1.704, 0.134)], 0.003)
    audio.seam(
        ink,
        [
            (0.158 * math.cos(i * math.pi / 22), 1.697 + 0.213 * math.sin(i * math.pi / 22), -0.014)
            for i in range(23)
        ],
        0.009,
    )
    audio.seam(ink, [(-0.165, 1.67, 0.028), (-0.124, 1.61, 0.138), (-0.039, 1.61, 0.151)], 0.003)


# Tailored layers share the same body block. The base shirt never needs to hide an earlier costume.
def coat(name):
    palette = {
        # Suit, lining, shirt, neckwear, trousers.
        "ceo": ("273447", "465771", "fff9ee", "277d7a", "252d40"),
        "mira": ("9c4751", "c77369", "fff4df", "3b5162", "493441"),
        "ken": ("344667", "52698c", "f8f5ed", "b06b36", "2c3449"),
        "luna": ("62547c", "9186ac", "faf3ff", "3a686e", "383347"),
        "pilot": ("315964", "527881", "eef4f3", "913f53", "26394b"),
        "scout": ("386459", "638475", "fff4de", "b56c42", "303f41"),
        "maker": ("765043", "a3755b", "fcf1dc", "345067", "3a3541"),
    }
    cloth, facing, shirt, tie, pants = palette[name]
    slim = name in ("luna", "mira", "scout", "pilot")
    shoulder = {
        "scout": 0.168,
        "mira": 0.174,
        "luna": 0.165,
        "pilot": 0.18,
        "ken": 0.193,
        "maker": 0.20,
        "ceo": 0.203,
    }[name]
    casual = name in ("scout", "maker", "ken", "pilot")
    rolled = name in ("scout", "maker")
    sleeve = shirt if name == "scout" else cloth
    if name == "ken":
        shirt = "b4c6d2"
    elif name == "pilot":
        shirt = "263544"
    brass, sole, shoe = "c6a373", "272433", "513b39" if name in ("maker", "scout", "mira") else "313344"
    t = Piece("coat")
    t.rings(skin, [(0, 1.435, 0, 0.064, 0.062), (0, 1.55, 0.004, 0.053, 0.055), (0, 1.625, 0, 0.049, 0.057)])
    t.rings(pants, [(0, 0.885, 0, 0.123, 0.072), (0, 0.956, 0, 0.168, 0.098), (0, 1.074, 0, 0.138, 0.093)])
    t.rings(
        shirt,
        [
            (0, 1.01, 0, 0.14, 0.091),
            (0, 1.2, 0, 0.134, 0.094),
            (0, 1.34, 0, 0.164, 0.112),
            (0, 1.432, 0, shoulder, 0.095),
            (0, 1.48, 0, 0.081, 0.074),
            (0, 1.516, 0, 0.071, 0.067),
            (0, 1.521, 0, 0.056, 0.056),
        ],
        24,
    )
    if name in ("ken", "maker"):
        t.rings(shoe, [(0, 1.042, 0, 0.156, 0.102), (0, 1.079, 0, 0.15, 0.102), (0, 1.082, 0, 0.14, 0.095)], 24)
        t.grid(brass, [[(-0.027, y, 0.104), (0.027, y, 0.104)] for y in (1.048, 1.072)])
        for y, z in ((1.14, 0.098), (1.23, 0.102), (1.31, 0.111), (1.395, 0.108)):
            t.gem(facing, 0, y, z, 0.0045, 0.0045, 0.0045, 8)
    # The fronts open into a V. Each lapel follows the actual chest contour.
    for style in range(1 if name == "ceo" else 4):
        shell, lapel = [(cloth, facing), ("435e65", "62818a"), ("75495c", "9b6576"), ("405577", "647da2")][
            style
        ]
        jacket = Piece("dressPin" if style == 0 else "officeJacket" + str(style - 1))
        opening = [0.04, 0.25, 0.39, 0.12][style]
        hem = {"maker": 0.965, "scout": 1.046, "luna": 0.976, "pilot": 1.034, "ken": 1.018}.get(name, 1.002)
        if name == "maker":
            opening = 0.31
        if name == "pilot":
            opening = 0.0
        layers = [
            (hem if style != 2 else 1.055, 0.182, 0.119, 0.06),
            (1.071, 0.169, 0.11, 0.0),
            (1.175, 0.149 if slim else 0.157, 0.108, opening * 0.26),
            (1.246, 0.164, 0.117, opening),
            (1.352, shoulder + 0.002, 0.13, 0.36 + opening),
            (1.435, shoulder + 0.015, 0.116, 0.43 + opening),
            (1.467, shoulder - 0.023, 0.101, 0.55),
            (1.49, 0.082, 0.077, 0.72),
            (1.50, 0.064, 0.065, 0.92),
        ]
        if name in ("ken", "pilot", "maker"):
            # Work jackets have an open placket, a raised collar and a straighter cut.
            gap = {"ken": 0.38, "pilot": 0.04, "maker": 0.5}[name]
            layers = [
                (y, max(w, 0.177) if y < 1.35 else w, d, gap if y < 1.465 else gap + 0.18)
                for y, w, d, a in layers
            ]
        elif name == "luna":
            layers = [(y, w * (1.1 if y < 1.07 else 0.98), d, a) for y, w, d, a in layers]

        def surface(y, width, depth, a):
            return width * math.sin(a), y, depth * math.cos(a)

        jacket.grid(
            shell,
            [[surface(y, w, d, a + (math.tau - 2 * a) * j / 32) for j in range(33)] for y, w, d, a in layers],
        )
        for side in (-1, 1):
            rows = []
            for (y, w, d, a), breadth in zip(layers[2:], (0.012, 0.18, 0.36, 0.44, 0.28, 0.34, 0.16)):
                rows.append(
                    [
                        surface(y, w + 0.004, d + 0.005, side * (a + (0.054 if casual else breadth) * j / 4))
                        for j in range(5)
                    ]
                )
            jacket.grid(lapel, rows, flip=side < 0)
            jacket.seam(lapel, [(side * 0.062, 1.12, 0.104), (side * 0.121, 1.133, 0.08)], 0.003)
        if name == "ceo":
            for side in (-1, 1):
                for y in (1.07, 1.145, 1.22):
                    jacket.gem(brass, side * 0.052, y, 0.107, 0.008, 0.008, 0.004, 10)
        elif name == "luna":
            jacket.rings("44395e", [(0, 1.089, 0, 0.174, 0.114), (0, 1.131, 0, 0.169, 0.114)], 32)
            jacket.gem(brass, -0.056, 1.11, 0.11, 0.02, 0.018, 0.006, 8)
        elif name == "scout":
            jacket.rings(lapel, [(0, 1.034, 0, 0.181, 0.12), (0, 1.076, 0, 0.175, 0.116)], 32)
        elif name in ("ken", "maker", "pilot"):
            for side in (-1, 1):
                jacket.seam(
                    lapel,
                    [(side * w * math.sin(a), y, d * math.cos(a) + 0.003) for y, w, d, a in layers],
                    0.004,
                )
            if name == "pilot":
                jacket.rings(
                    shell,
                    [(0, 1.448, 0, 0.114, 0.101), (0, 1.518, 0, 0.095, 0.085), (0, 1.525, 0, 0.075, 0.071)],
                    24,
                )
                jacket.rings(lapel, [(0, 1.016, 0, 0.176, 0.117), (0, 1.066, 0, 0.18, 0.122)], 24)
            else:
                # A patch pocket with a pen on the chore coat.
                jacket.grid(
                    lapel, [[(0.086, y, d), (0.154, y, d - 0.027)] for y, d in [(1.252, 0.108), (1.344, 0.122)]]
                )
                jacket.seam(brass, [(0.103, 1.312, 0.119), (0.103, 1.377, 0.118)], 0.006)
        else:
            for y in (1.076, 1.151):
                jacket.gem(brass, 0, y, 0.111, 0.008, 0.008, 0.003, 10)
        if style == 1 or name == "ceo":
            jacket.seam(shirt, [(-0.144, 1.325, 0.086), (-0.102, 1.323, 0.117)], 0.006)
    if name in ("mira", "luna"):
        scarf = Piece("dressShawl")
        scarf.rings(
            tie, [(0, 1.454, 0, 0.094, 0.086), (0, 1.469, 0, 0.1, 0.087), (0, 1.488, 0, 0.087, 0.08)], 24
        )
        for s in (-1, 1):
            scarf.braid(
                tie,
                [
                    (0, 1.471, 0.086, 0.018),
                    (0.032 * s, 1.435, 0.117, 0.025, 0.009),
                    (0.042 * s, 1.373 + 0.032 * s, 0.136, 0.012, 0.003),
                ],
                8,
            )
        scarf.gem(brass, 0, 1.46, 0.105, 0.014, 0.014, 0.006)
    elif name == "ceo":
        t.braid(
            tie,
            [
                (0, 1.478, 0.082, 0.015),
                (0, 1.453, 0.102, 0.021, 0.008),
                (0, 1.43, 0.111, 0.012, 0.007),
                (0, 1.348, 0.12, 0.019, 0.005),
                (0, 1.246, 0.109, 0.021, 0.004),
                (0, 1.228, 0.104, 0.003),
            ],
            10,
        )
    for s, tag in [(-1, "L"), (1, "R")]:
        if name not in ("ken", "pilot"):
            t.braid(
                shirt,
                [
                    (s * 0.053, 1.501, 0.05, 0.018),
                    (s * 0.04, 1.463, 0.084, 0.023, 0.01),
                    (s * 0.033, 1.419, 0.114, 0.002),
                ],
                8,
            )
        # The elbow and wrist are separate, with a small overlap at the bend.
        x = s * shoulder
        arm = Piece("arm" + tag, (x, 1.417, 0))
        elbow = x + s * 0.028
        arm.rings(
            sleeve,
            [
                (x - 0.034 * s, 1.467, 0, 0.003, 0.006),
                (x - 0.024 * s, 1.46, 0, 0.045, 0.064),
                (x - 0.006 * s, 1.444, 0, 0.058, 0.073),
                (x + 0.005 * s, 1.42, 0, 0.063, 0.077),
                (x + 0.019 * s, 1.343, 0, 0.062, 0.068),
                (elbow, 1.225, 0, 0.05, 0.058),
                (elbow, 1.176, 0, 0.056, 0.059),
                (elbow, 1.128, 0, 0.045, 0.045),
                (elbow, 1.113, 0, 0.001, 0.002),
            ],
        )
        fore = Piece("cuff" + tag, (elbow, 1.156, 0), arm)
        if rolled:
            fore.rings(
                skin,
                [
                    (elbow, 1.11, 0.018, 0.047, 0.053),
                    (elbow, 1.035, 0.026, 0.04, 0.044),
                    (elbow, 0.919, 0.056, 0.032, 0.029),
                ],
            )
            fore.rings(
                sleeve,
                [
                    (elbow, 1.202, 0, 0.019, 0.025),
                    (elbow, 1.164, 0, 0.056, 0.062),
                    (elbow, 1.111, 0.012, 0.059, 0.062),
                ],
            )
            fore.rings(
                "dbe3da" if name == "scout" else facing,
                [
                    (elbow, 1.135, 0.01, 0.062, 0.065),
                    (elbow, 1.082, 0.017, 0.062, 0.064),
                    (elbow, 1.078, 0.017, 0.044, 0.046),
                ],
            )
            if s == -1:
                fore.rings(shoe, [(elbow, 0.93, 0.051, 0.036, 0.037), (elbow, 0.958, 0.048, 0.037, 0.04)])
                fore.gem(brass, elbow - 0.033, 0.945, 0.054, 0.009, 0.02, 0.019, 12)
        else:
            fore.rings(
                sleeve,
                [
                    (elbow, 1.204, 0, 0.018, 0.022),
                    (elbow, 1.17, 0, 0.051, 0.055),
                    (elbow, 1.125, 0.008, 0.057, 0.065),
                    (elbow, 1.045, 0.024, 0.05, 0.057),
                    (elbow, 0.956, 0.046, 0.043, 0.049),
                    (elbow, 0.95, 0.046, 0.032, 0.038),
                ],
            )
            fore.rings(
                shirt,
                [
                    (elbow, 0.969, 0.044, 0.039, 0.045),
                    (elbow, 0.925, 0.054, 0.038, 0.042),
                    (elbow, 0.921, 0.054, 0.03, 0.033),
                ],
            )
            fore.gem(brass, elbow + s * 0.038, 0.938, 0.054, 0.005, 0.006, 0.006)
        # Hands rest palm down over the keys when the forearm rotates forward.
        fore.rings(
            skin,
            [
                (elbow, 0.94, 0.052, 0.032, 0.031),
                (elbow, 0.904, 0.057, 0.031, 0.023),
                (elbow, 0.865, 0.068, 0.044, 0.024),
                (elbow, 0.836, 0.074, 0.043, 0.019),
                (elbow, 0.825, 0.074, 0.036, 0.01),
            ],
        )
        for i, length in enumerate((0.065, 0.076, 0.07, 0.054)):
            fx = elbow + s * (i - 1.5) * 0.0205
            fore.braid(
                skin,
                [
                    (fx, 0.85, 0.073, 0.011),
                    (fx, 0.818, 0.078, 0.0105),
                    (fx, 0.839 - length, 0.072, 0.008),
                    (fx, 0.835 - length, 0.069, 0.004),
                ],
                8,
            )
        fore.braid(
            skin,
            [
                (elbow - s * 0.019, 0.89, 0.059, 0.016),
                (elbow - s * 0.049, 0.861, 0.068, 0.015),
                (elbow - s * 0.057, 0.832, 0.071, 0.012),
                (elbow - s * 0.054, 0.823, 0.073, 0.006),
            ],
            8,
        )
        # Short side vents and the back yoke follow the existing cloth joints.
        vent = Piece("sash" + tag, (s * 0.159, 1.092, -0.008))
        vent.braid(
            facing,
            [
                (s * 0.163, 1.088, -0.009, 0.005),
                (s * 0.177, 1.023, -0.008, 0.008),
                (s * 0.181, 1.002, -0.008, 0.003),
            ],
        )
        x = s * 0.094
        leg = Piece("leg" + tag, (x, 0.948, 0))
        leg.rings(
            pants,
            [
                (x, 1.012, 0, 0.052, 0.061),
                (x, 0.965, 0, 0.085, 0.091),
                (x, 0.86, 0, 0.089, 0.092),
                (x, 0.682, 0.012, 0.073, 0.08),
                (x, 0.545, 0.019, 0.065, 0.068),
                (x, 0.486, 0.015, 0.055, 0.056),
                (x, 0.465, 0.015, 0.006, 0.009),
            ],
        )
        boot = Piece("boot" + tag, (x, 0.514, 0.019), leg)
        boot.rings(
            pants,
            [
                (x, 0.571, 0.014, 0.023, 0.025),
                (x, 0.538, 0.014, 0.064, 0.068),
                (x, 0.47, 0.007, 0.065, 0.067),
                (x, 0.354, -0.009, 0.061, 0.071),
                (x, 0.185, 0, 0.054, 0.06),
                (x, 0.133, 0.006, 0.059, 0.068),
                (x, 0.115, 0.005, 0.055, 0.061),
            ],
        )
        foot = Piece("shoe" + tag, (x, 0.10, 0), boot)
        foot.rings(
            shoe,
            [
                (x, 0.026, 0.056, 0.061, 0.134),
                (x, 0.064, 0.058, 0.06, 0.129),
                (x, 0.083, 0.05, 0.056, 0.115),
                (x, 0.111, 0.021, 0.049, 0.078),
                (x, 0.143, 0, 0.044, 0.055),
            ],
            20,
        )
        foot.rings(
            sole,
            [
                (x, 0.004, 0.056, 0.057, 0.128),
                (x, 0.011, 0.056, 0.063, 0.136),
                (x, 0.032, 0.056, 0.063, 0.136),
                (x, 0.036, 0.056, 0.06, 0.131),
            ],
            20,
        )
        for j in range(3):
            foot.seam(
                "92867b",
                [
                    (x - 0.03, 0.088 + j * 0.007, 0.138 - j * 0.016),
                    (x + 0.03, 0.088 + j * 0.007, 0.138 - j * 0.016),
                ],
                0.002,
            )
    back = Piece("mantle", (0, 1.47, -0.103))
    back.grid(
        facing,
        [
            [(x * w, y, z + 0.038 * x * x) for x in (-1, -0.5, 0, 0.5, 1)]
            for y, w, z in [(1.34, 0.16, -0.134), (1.416, 0.193, -0.125), (1.46, 0.15, -0.11)]
        ],
        flip=True,
    )


def build(name, directory):
    head(name)
    coat(name)
    # A waist pivot lets the shoulder line counter-rotate without dragging the planted foot.
    torso = bpy.data.objects.new("torso", None)
    bpy.context.collection.objects.link(torso)
    torso.location.z = 1.045
    for joint in pieces:
        if joint.obj.parent is None and joint.obj.name not in ("legL", "legR"):
            joint.obj.parent = torso
            joint.obj.location.z -= torso.location.z
    save("uniform_" + name, directory)
