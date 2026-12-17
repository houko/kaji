"""Scout's rig config for rig.py: Blender -b -P rig.py -- scout <path>/scout-ai.glb scout.glb. Coordinates are game space (+Y up, +Z forward, metres).

The joints and height come from cast.py's rigid scout.glb and the layer rules follow Mira's (models/rig/mira.py), tuned on this mesh: short red-brown hair (cast.py's ponytail is not in the concept or the mesh), a green tunic flaring to mid-thigh, which the skirt rule lifts with the thighs, gloves that are loose parts, and a dark one-sided cape fused to the back of the collar and blown out sideways past the +X arm."""

import numpy as np

# The generated mesh this config is for. rig.py refuses any other file, so a regenerated source needs its record updated here.
SOURCE = {
    "file": "scout-ai.glb",
    "bytes": 6557384,
    "sha256": "a404458ac937ccd1b4068de2ff626a76022d97ec838f818ad3cb98a3b57f6995",
    "about": "one textured mesh of 21,835 triangles in the GLB, about 1.14 m tall, generated with Hunyuan 3D (hy-3d-polygen-image-3.0, textured by hy-3d-texture-3.6) from the Scout concept turnaround (front, left and back views)",
    "where": "screenshots/kaji/studio-anime-cast/assets/scout/scout-ai.glb on the developer machine, then the shared data disk",
}

TOP, SOLE = 1.907, 0.004  # cast.py's scout.glb spans 0.004 to 1.900, the tip of the cowlick over the crown, which this mesh has too. Decimation shaves 7 mm off the cowlick's thin tip, so fit() scales to 1.907 and the output tops out at 1.900

SHOULDER = 0.166  # cast.py's shoulder for a slender character: the arm pivot's |x|; the cuff pivot is 0.054 further out
ARMS = SHOULDER + 0.114  # |x| past which the cape hangs outside the arms (Mira's 0.28); the green bell sleeves out there are kept off the cape by colour

# Joint pivots in game space and their parents, as cast.py places the rigid parts. coat is the root that carries the body.
JOINTS = {
    "coat": ((0, 0, 0), None),
    "legL": ((-0.094, 0.948, 0), "coat"),
    "bootL": ((-0.094, 0.514, 0.019), "legL"),
    "legR": ((0.094, 0.948, 0), "coat"),
    "bootR": ((0.094, 0.514, 0.019), "legR"),
    "armL": ((-SHOULDER, 1.417, 0), "coat"),
    "cuffL": ((-SHOULDER - 0.054, 1.156, 0), "armL"),
    "armR": ((SHOULDER, 1.417, 0), "coat"),
    "cuffR": ((SHOULDER + 0.054, 1.156, 0), "armR"),
    "head": ((0, 1.54, 0), "coat"),  # cast.py pivots at 1.62, the bottom of its head; this face has its chin at 1.555, so the head turns on the neck inside the collar, as Mira's does
    "mantle": ((0, 1.46, -0.087), "coat"),
    "sashL": ((0, 1.076, 0), "coat"),
    "sashR": ((0, 1.076, 0), "coat"),
}

# Bone heat bones: (head, tail) along the body part each joint moves; a None head starts the bone at the joint's pivot. Mira's, with the forearms moved out with the shoulder and the sash bones shortened to cast.py's sash length (0.54 of Mira's). The mesh has no sash; layers() hands whatever the sash bones take to coat, and the separate gloves keep them off the hands.
BONES = {
    "coat": ((0, 0.95, 0), (0, 1.5, 0)),  # the torso: hips to neck
    "legL": (None, JOINTS["bootL"][0]),
    "bootL": (None, (-0.094, 0.07, 0.03)),
    "legR": (None, JOINTS["bootR"][0]),
    "bootR": (None, (0.094, 0.07, 0.03)),
    "armL": (None, JOINTS["cuffL"][0]),
    "cuffL": (None, (-SHOULDER - 0.164, 0.86, 0.02)),
    "armR": (None, JOINTS["cuffR"][0]),
    "cuffR": (None, (SHOULDER + 0.164, 0.86, 0.02)),
    "head": ((0, 1.56, 0), (0, 1.86, 0)),
    "mantle": ((0, 1.42, -0.16), (0.06, 0.35, -0.42)),
    "sashL": ((-0.21, 1.03, 0.04), (-0.25, 0.733, 0.05)),
    "sashR": ((0.21, 1.03, 0.04), (0.25, 0.733, 0.05)),
}

# bind(): bone heat in one solve, as Mira's; it binds this mesh. "parts" binds each connected part on its own if the enclosed layers come out unweighted.
HEAT = "whole"

# fit(): the soles are everything below feet; the thighs that centre the body on Z are the band thighs, within thigh_x of the centre line and in front of thigh_z. cast.py's legs are the same for the whole cast.
FIT = {"feet": 0.06, "thighs": (0.56, 0.68), "thigh_x": 0.17, "thigh_z": -0.2}

# straighten(): radians each forearm turns inward about its cuff pivot. The forearms flare about 25 degrees out from the elbows, as Mira's do, so they turn as far as hers.
FOREARM_TURN = 0.3

# straighten(): the generated feet already stand under the hip pivots, so the legs stay as generated.
LEG_TUCK = 0.0

# settle(): below top the loose layers are drawn in, fully by bottom. Sideways only past arms from the centre line and behind the band behind (z from, z to), by pull; backward only behind -back, by fold. Mira's, arms moved out with the shoulder.
SETTLE = {"top": 1.3, "bottom": 0.85, "arms": SHOULDER + 0.074, "pull": 0.6, "behind": (-0.04, -0.14), "back": 0.17, "fold": 0.45}



def layers(L):
    """Mira's rules on Scout's colours: the cape follows mantle and shares in the thighs below the seat, the hair and face follow head, the tunic skirt lifts with the thighs, the gloves follow their forearm, and every other loose part (earrings, hairpin, brooches) copies the nearest body vertex."""
    W, J, x, y, z, r, g, b, col, main, vote, smoothstep = L.W, L.J, L.x, L.y, L.z, L.r, L.g, L.b, L.col, L.main, L.vote, L.smoothstep
    # The red-brown hair runs from (101, 36, 30) in shadow to (151, 80, 63) lit: red at least 1.6 times green, blue under green. Lit skin is about 1.2 times green and painted shadow, eyes and lips have blue at or over green.
    hairy = (r > 0.3) & (r > 1.6 * g) & (b < 0.9 * g)
    dark = col.max(1) < 0.3
    green = (g > 1.2 * r) & (g > b)  # the tunic, whose shadows are as dark as the cape
    gold = (r > 0.62) & (g > 0.42) & (r - b > 0.22)
    # The short hair reaches the nape at 1.52 and stays above the collar.
    hair = vote(main & hairy & (y > 1.5), main & (y > 1.45))
    legs = (np.abs(x) < 0.2) & (z > -0.17) & (y < 0.75)
    cape = vote(main & ~hair & ~legs & ~green & ((z < -0.13) | (np.abs(x) > ARMS)) & (y < 1.47), main & ~hair & ~legs & (y < 1.47), 3)
    # Heat leaks the head, cape and sash bones across the fused surface. Take them off the body and give them back by layer.
    for k in ("head", "mantle", "sashL", "sashR"):
        W[main, J["coat"]] += W[main, J[k]]
        W[main, J[k]] = 0
    attach = smoothstep(1.37, 1.47, y)
    W[cape] = 0
    W[cape, J["coat"]] = attach[cape]
    W[cape, J["mantle"]] = 1 - attach[cape]
    # Below the seat the cape shares in both thighs, so seated it folds in under the chair; walking, the thighs' shares cancel. Her cape hangs longer than Mira's, so it takes a larger share than Mira's 0.6, or seated it trails out behind the chair.
    seat = 0.7 * smoothstep(0.95, 0.55, y)
    for i in cape.nonzero()[0]:
        W[i] *= 1 - seat[i]
        W[i, J["legL"]] += seat[i] / 2
        W[i, J["legR"]] += seat[i] / 2
    # The face and neck ease into the head above the collar; the collar takes a third of the head's turn.
    neck = main & ~hair & ((y > 1.54) | ((y > 1.46) & (np.hypot(x, z - 0.045) < 0.1)))
    k = 0.35 * smoothstep(1.46, 1.54, y[neck]) + 0.65 * smoothstep(1.54, 1.6, y[neck])
    W[neck] *= (1 - k)[:, None]
    W[neck, J["head"]] += k
    # Hair rides the head at the scalp; long hair settles onto the cape and shoulders lower down.
    lower = hair & (y < 1.52)
    follow = 0.35 + 0.65 * smoothstep(0.95, 1.52, y)
    rest = np.where(z < -0.08, J["mantle"], J["coat"])
    W[hair] = 0
    W[hair, J["head"]] = 1
    W[lower, J["head"]] = follow[lower]
    W[lower, rest[lower]] = 1 - follow[lower]
    # The shoulders ride the torso; only the rim over them goes partly with the arms.
    cap = main & ~hair & (y > 1.32)
    for side, sign in (("L", -1), ("R", 1)):
        arm = J["arm" + side]
        limit = 0.5 * smoothstep(SHOULDER - 0.046, SHOULDER + 0.114, sign * x[cap])
        extra = np.maximum(W[cap, arm] - limit, 0)
        W[cap, arm] -= extra
        W[cap, J["coat"]] += extra
    # Skirt or coat tails: the front lifts with the thighs so a seated pose drapes it over the lap. Within 10 cm of a thigh's axis heat already gave the legs.
    thigh = np.minimum(np.hypot(x + 0.094, z), np.hypot(x - 0.094, z))
    sleeve = W[:, [J[k] for k in ("armL", "armR", "cuffL", "cuffR")]].sum(1) > 0.2
    skirt = main & ~hair & ~cape & ~sleeve & (y > 0.68) & (y < 1.02) & (np.abs(x) < SHOULDER + 0.154) & (thigh > 0.1)
    lift = 0.65 * smoothstep(1.0, 0.74, y) * smoothstep(-0.12, 0.08, z)
    left = smoothstep(0.06, -0.06, x)
    for i in skirt.nonzero()[0]:
        W[i] *= 1 - lift[i]
        W[i, J["legL"]] += lift[i] * left[i]
        W[i, J["legR"]] += lift[i] * (1 - left[i])
    # Loose parts: sash flaps and gloves are posed whole; the rest copy the body.
    fixed = main.copy()
    for lab, size in zip(L.labels, L.sizes):
        part = L.comp == lab
        if part[main].any() or size < 20:
            continue
        cx, side = x[part].mean(), "L" if x[part].mean() < 0 else "R"
        lo, hi = y[part].min(), y[part].max()
        if 0.1 < abs(cx) < 0.3 and lo < 0.7 and hi > 1.0:
            # A sash flap from the belt toward the knee rides its thigh below the hip and the belt above it.
            belt = smoothstep(0.93, 1.03, y[part])
            W[part] = 0
            W[part, J["leg" + side]] = 1 - belt
            W[part, J["coat"]] = belt
        elif abs(cx) > 0.25 and lo > 0.7 and hi < 1.25 and hi - lo > 0.2:
            # A glove from the elbow down, easing into the upper arm at its cuff.
            blend = 0.5 * smoothstep(1.1, 1.17, y[part])
            W[part] = 0
            W[part, J["cuff" + side]] = 1 - blend
            W[part, J["arm" + side]] = blend
        else:
            continue
        fixed |= part
    # The face down to the collar: everything off the hair above the chin, the neck above the collar's gold rim at 1.545 (its skin is too shaded for the skin test), and the skin under it down to the collar's top.
    skin = (r > 0.6) & (g > 0.33) & (r - b < 0.42) & (g - b < 0.2)  # Mira's skin range
    face = main & ~hair & ((y > 1.56) | (~green & ~gold & (y > 1.545)) | vote(skin & (y > 1.48), main & (y > 1.48)))
    print(f"rig.py: hair {hair.sum()}, cape {cape.sum()}, face {face.sum()}, skirt {skirt.sum()}, loose parts {(~main).sum()} of {L.n} vertices")
    return {"cape": cape, "face": face, "fixed": fixed, "smooth": main & ~hair, "settle": cape | (hair & (y < 1.4))}
