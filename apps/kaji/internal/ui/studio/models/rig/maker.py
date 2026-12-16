"""Maker's rig config for rig.py: Blender -b -P rig.py -- maker <path>/maker-ai.glb maker.glb. Coordinates are game space (+Y up, +Z forward, metres).

The joints and height come from cast.py's rigid maker.glb and the layer rules follow Mira's (models/rig/mira.py), tuned on this mesh: a black beret (a loose part riding the head) over short blond hair, a crimson coat whose flared front tails are loose parts hanging over the hips, dark gloves fused to the sleeves, and a dark one-sided cape fused to the back of the collar and blown out sideways past the +X arm."""

import numpy as np

# The generated mesh this config is for. rig.py refuses any other file, so a regenerated source needs its record updated here.
SOURCE = {
    "file": "maker-ai.glb",
    "bytes": 7502200,
    "sha256": "389aa8739154f4f372ac36532f1c0a5149bb845da33742423fedb3c9201fe99e",
    "about": "one textured mesh of 21,483 triangles in the GLB, about 1.11 m tall, generated with Hunyuan 3D (hy-3d-polygen-image-3.0, textured by hy-3d-texture-3.6) from the Maker concept turnaround (front, left and back views)",
    "where": "screenshots/kaji/studio-anime-cast/assets/maker/maker-ai.glb on the developer machine, then the shared data disk",
}

TOP, SOLE = 1.926, 0.004  # top and bottom of cast.py's maker.glb: the top of the beret, as in this mesh

SHOULDER = 0.208  # cast.py's shoulder for a broad character: the arm pivot's |x|; the cuff pivot is 0.054 further out
ARMS = SHOULDER + 0.114  # |x| past which a layer hangs outside the arms (Mira's 0.28); the cape test uses 0.38 instead, out past the hands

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

# Bone heat bones: (head, tail) along the body part each joint moves; a None head starts the bone at the joint's pivot. Mira's, with the forearms aimed at this mesh's hands (x 0.29 at 0.86) and the sash bones moved into the waist.
BONES = {
    "coat": ((0, 0.95, 0), (0, 1.5, 0)),  # the torso: hips to neck
    "legL": (None, JOINTS["bootL"][0]),
    "bootL": (None, (-0.094, 0.07, 0.03)),
    "legR": (None, JOINTS["bootR"][0]),
    "bootR": (None, (0.094, 0.07, 0.03)),
    "armL": (None, JOINTS["cuffL"][0]),
    "cuffL": (None, (-0.3, 0.86, 0.02)),
    "armR": (None, JOINTS["cuffR"][0]),
    "cuffR": (None, (0.3, 0.86, 0.02)),
    "head": ((0, 1.56, 0), (0, 1.86, 0)),
    "mantle": ((0, 1.42, -0.16), (0.06, 0.35, -0.42)),
    "sashL": ((-0.04, 1.1, 0.02), (-0.04, 0.98, 0.02)),  # inside the waist: the maker has no sash, and bones beside the thighs leaked onto the hands hanging there, which layers() then handed to coat
    "sashR": ((0.04, 1.1, 0.02), (0.04, 0.98, 0.02)),
}

# bind(): bone heat in one solve, as Mira's; it binds this mesh. "parts" binds each connected part on its own if the enclosed layers come out unweighted.
HEAT = "whole"

# fit(): the soles are everything below feet; the thighs that centre the body on Z are the band thighs, within thigh_x of the centre line and in front of thigh_z. cast.py's legs are the same for the whole cast.
FIT = {"feet": 0.06, "thighs": (0.56, 0.68), "thigh_x": 0.17, "thigh_z": -0.2}

# straighten(): radians each forearm turns inward about its cuff pivot. The forearms flare only about 8 degrees out from the elbows (Mira's 25), so they turn less than her 0.3.
FOREARM_TURN = 0.1

# straighten(): the generated feet already stand under the hip pivots, so the legs stay as generated.
LEG_TUCK = 0.0

# settle(): below top the loose layers are drawn in, fully by bottom. Sideways only past arms from the centre line and behind the band behind (z from, z to), by pull; backward only behind -back, by fold. Mira's, arms moved out with the shoulder, and folded twice as close (0.9 against her 0.45): the cape then hangs just behind the coat, so seated its tail drops behind the chair instead of trailing out from it (see the thigh share in layers()).
SETTLE = {"top": 1.3, "bottom": 0.85, "arms": SHOULDER + 0.074, "pull": 0.6, "behind": (-0.04, -0.14), "back": 0.17, "fold": 0.9}



def layers(L):
    """Mira's rules on the maker's colours: the cape follows mantle and shares in the thighs below the seat, the hair and face follow head, the coat's front tails ride their thigh below the belt (Mira's sash flap rule), and every other loose part (the beret, earrings, buttons, pocket flaps) copies the nearest body vertex. The fused gloves keep bone heat's forearm weights."""
    W, J, x, y, z, r, g, b, col, main, vote, smoothstep = L.W, L.J, L.x, L.y, L.z, L.r, L.g, L.b, L.col, L.main, L.vote, L.smoothstep
    # The blond hair runs from (105, 71, 55) in shadow to (221, 174, 117) lit with blue under 0.82 of green; skin, lit or in painted shadow, has blue at 0.87 to 0.96 of green, and eyes and lips are redder than 1.9 times green.
    hairy = (r > 0.3) & (g > 0.2) & (b < 0.82 * g) & (r > 1.15 * g) & (r < 1.9 * g)
    dark = col.max(1) < 0.3
    crimson = (r > 2.6 * g) & (r > 0.15)  # the coat, whose shadows are as dark as the cape
    hands = (W[:, [J[k] for k in ("armL", "armR", "cuffL", "cuffR")]].sum(1) > 0.3) & (z > -0.1)  # the dark gloves beside the cape
    gold = (r > 0.62) & (g > 0.42) & (r - b > 0.22)
    # The short hair reaches the nape at 1.54 and stays above the collar.
    hair = vote(main & hairy & (y > 1.5), main & (y > 1.45))
    legs = (np.abs(x) < 0.2) & (z > -0.17) & (y < 0.75)
    # The cape: everything behind the coat's back (z -0.12 at most) or out past the hands that is not the crimson coat. Its gold trim is too dull for a colour test, and the cape is so thin that the decimation leaves it few vertices.
    cape = vote(main & ~hair & ~legs & ~hands & ~crimson & ((z < -0.12) | (np.abs(x) > 0.38)) & (y < 1.47), main & ~hair & ~legs & ~hands & (y < 1.47), 3)
    # Heat leaks the head, cape and sash bones across the fused surface. Take them off the body and give them back by layer.
    for k in ("head", "mantle", "sashL", "sashR"):
        W[main, J["coat"]] += W[main, J[k]]
        W[main, J[k]] = 0
    attach = smoothstep(1.37, 1.47, y)
    W[cape] = 0
    W[cape, J["coat"]] = attach[cape]
    W[cape, J["mantle"]] = 1 - attach[cape]
    # Below the seat the cape shares in both thighs, so seated it folds in under the chair; walking, the thighs' shares cancel. The broad cast sits with the thighs level (pose.go seated), and this cape hangs longer than Mira's. With the cape folded close (SETTLE), half the thighs' turn brings the tail in under the seat and down behind the chair legs; at 0.7 it ran forward under the seat to the boots as a stiff panel seen from the office camera, and at 1.0 it sticks out past the knees.
    seat = 0.5 * smoothstep(0.95, 0.55, y)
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
            # A sash flap or coat tail from the belt toward the knee rides its thigh below the hip and the belt above it.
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
    # The face down to the collar: everything off the hair above the chin, the neck above the collar's gold rim at 1.545, and the skin under it down to the collar's top.
    skin = (r > 0.6) & (g > 0.33) & (r - b < 0.42) & (g - b < 0.2)  # Mira's skin range; the lit blond hair falls inside it, so the face leaves the hair out
    face = main & ~hair & ((y > 1.56) | (~crimson & ~gold & (y > 1.545)) | vote(skin & (y > 1.48), main & (y > 1.48)))
    print(f"rig.py: hair {hair.sum()}, cape {cape.sum()}, face {face.sum()}, skirt {skirt.sum()}, loose parts {(~main).sum()} of {L.n} vertices")
    return {"cape": cape, "face": face, "fixed": fixed, "smooth": main & ~hair, "settle": cape | (hair & (y < 1.4))}
