"""Ken's rig config for rig.py: Blender -b -P rig.py -- ken <path>/ken-ai.glb ken.glb. Coordinates are game space (+Y up, +Z forward, metres).

The joints and height come from cast.py's rigid ken.glb, the layer rules from Mira's (models/rig/mira.py), reworked for Ken: a short hair cut, a high orange scarf whose tails blow out to his left at shoulder height, a black cape with a gold edge hanging behind his back only, dark gloves joined to the sleeves, and two orange tabard flaps hanging loose from the belt."""

import numpy as np

# The generated mesh this config is for. rig.py refuses any other file, so a regenerated source needs its record updated here.
SOURCE = {
    "file": "ken-ai.glb",
    "bytes": 7829968,
    "sha256": "bfb84a68e673ea37b78e017bd7e8e8d500a55e0d701f73e74ff11e9498c64396",
    "about": "one textured mesh of 21,286 triangles in the GLB, about 1.09 m tall, generated with Hunyuan 3D (hy-3d-polygen-image-3.0, textured by hy-3d-texture-3.6) from the Ken concept turnaround (front, left and back views)",
    "where": "screenshots/kaji/studio-anime-cast/assets/ken/ken-ai.glb on the developer machine, then the shared data disk",
}

TOP, SOLE = 1.941, 0.004  # top and bottom of cast.py's ken.glb (the tip of its topknot). The generated hair has no topknot, but its spikes reach as high, and scaled to this height the face sits where the rigid model's does (chin at 1.565, 1.575 there)

SHOULDER = 0.208  # cast.py's shoulder for a broad character: the arm pivot's |x|; the cuff pivot is 0.054 further out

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
    "head": ((0, 1.54, 0), "coat"),  # cast.py pivots at 1.62, the bottom of its head; this face has its chin at 1.565, as Mira's does, so the head turns on the neck inside the collar
    "mantle": ((0, 1.46, -0.087), "coat"),
    "sashL": ((0, 1.076, 0), "coat"),
    "sashR": ((0, 1.076, 0), "coat"),
}

# Bone heat bones: (head, tail) along the body part each joint moves; a None head starts the bone at the joint's pivot. Mira's, with the forearms moved out with the shoulder and the sash bones shortened to cast.py's sash length (0.48 of Mira's). The sash joints end up carrying no weight; their bones only keep heat off the tabard.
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
    "sashL": ((-0.21, 1.03, 0.04), (-0.25, 0.766, 0.05)),
    "sashR": ((0.21, 1.03, 0.04), (0.25, 0.766, 0.05)),
}

# bind(): bone heat in one solve fails every bone on this mesh (all vertices unweighted), so each connected part is bound on its own.
HEAT = "parts"

# fit(): the soles are everything below feet; the thighs that centre the body on Z are the band thighs, within thigh_x of the centre line and in front of thigh_z. cast.py's legs are the same for the whole cast.
FIT = {"feet": 0.06, "thighs": (0.56, 0.68), "thigh_x": 0.17, "thigh_z": -0.2}

# straighten(): the generated pose flares the forearms about 37 degrees out from the elbows (the hands' centre about the cuff pivot); each turns this many radians inward, leaving about 8 degrees as Mira's do.
FOREARM_TURN = 0.5

# The generated stance plants the feet about 11 cm further out than cast.py's, which stands them under the hip pivots. rig.py's straighten() shears each leg inward below its hip pivot this much per metre of drop, so the soles land where the rigid model's do.
LEG_TUCK = 0.121


# settle(): below top the loose layers are drawn in, fully by bottom. Sideways only past arms from the centre line and behind the band behind (z from, z to), by pull; backward only behind -back, by fold. Mira's, with arms moved out with the shoulder.
SETTLE = {"top": 1.3, "bottom": 0.85, "arms": SHOULDER + 0.074, "pull": 0.6, "behind": (-0.04, -0.14), "back": 0.17, "fold": 0.45}

# layers(): colours are "rrggbb" sRGB, positions game space.
HAIR = ("2b2242", "4d3e63", "6a5470")  # the generated hair's shadow, middle and light, sampled above 1.8 m
TOL = 0.12  # near() tolerance
CAPE_Z = -0.1  # the cape is everything dark or orange behind this
BELL = 1.18  # the sleeves go over from the upper arm to the forearm below this, fully 8 cm lower
TAIL_X = 0.3  # the scarf tails are what lies past this |x| above the elbows and off the arms


def layers(L):
    """Bone heat gives the limbs and torso; the layers it cannot tell apart on the fused surface are reassigned from the texture colour and position. The cape follows mantle and folds under the seat with the thighs, the hair follows head, the scarf tails ride the torso, the sleeves' bells ride the forearms, the tabard flaps fold at the hip with their thigh, and every small loose piece moves whole with the body vertex nearest its centre."""
    W, J, x, y, z, r, g, b, col, main, vote, smoothstep = L.W, L.J, L.x, L.y, L.z, L.r, L.g, L.b, L.col, L.main, L.vote, L.smoothstep
    dark = col.max(1) < 0.3
    orange = (r > 0.55) & (g > 0.3) & (r - b > 0.3)  # the scarf, tabard and gold trim
    # Heat's arm and forearm share, read before any layer is reassigned: the gloves are as dark as the cape, so the cape test keeps off what heat put on the arms.
    limb = W[:, [J[k] for k in ("armL", "armR", "cuffL", "cuffR")]].sum(1)
    hair = vote(main & L.near(HAIR, TOL) & (y > 1.53), main & (y > 1.45))
    legs = (np.abs(x) < 0.2) & (z > -0.17) & (y < 0.75)
    # The scarf tails blow out past the shoulder, clear of the arm, and ride the torso instead of the arm or the cape behind them.
    tails = main & (y > 1.15) & (np.abs(x) > TAIL_X) & (limb < 0.5)
    # The cape hangs behind the back only, from under the scarf to the calves. Behind the gloves (none reaches back past z -0.11) heat gives its edge to the forearm, so the arm test only applies in front of that.
    behind = (z < CAPE_Z) & ((limb < 0.3) | (z < -0.13))
    cape = vote(main & ~hair & ~legs & ~tails & (dark | orange) & behind & (y < 1.47), main & ~hair & ~legs & ~tails & behind & (y < 1.47), 3)
    # Heat leaks the head, cape and sash bones across the fused surface. Take them off the body and give them back by layer.
    for k in ("head", "mantle", "sashL", "sashR"):
        W[main, J["coat"]] += W[main, J[k]]
        W[main, J[k]] = 0
    attach = smoothstep(1.37, 1.47, y)
    W[cape] = 0
    W[cape, J["coat"]] = attach[cape]
    W[cape, J["mantle"]] = 1 - attach[cape]
    # Below the seat the cape shares in both thighs, so seated it folds in under the chair; walking, the thighs' shares cancel.
    seat = 0.6 * smoothstep(0.95, 0.55, y)
    for i in cape.nonzero()[0]:
        W[i] *= 1 - seat[i]
        W[i, J["legL"]] += seat[i] / 2
        W[i, J["legR"]] += seat[i] / 2
    W[tails] = 0
    W[tails, J["coat"]] = 1
    # The face and neck ease into the head above the collar; the collar takes a third of the head's turn.
    neck = main & ~hair & ((y > 1.54) | ((y > 1.46) & (np.hypot(x, z - 0.045) < 0.1)))
    k = 0.35 * smoothstep(1.46, 1.54, y[neck]) + 0.65 * smoothstep(1.54, 1.6, y[neck])
    W[neck] *= (1 - k)[:, None]
    W[neck, J["head"]] += k
    W[hair] = 0
    W[hair, J["head"]] = 1
    # The scarf over the shoulders rides the torso; only its rim over them goes partly with the arms.
    cap = main & ~hair & ~tails & (y > 1.32)
    for side, sign in (("L", -1), ("R", 1)):
        arm = J["arm" + side]
        limit = 0.5 * smoothstep(SHOULDER - 0.046, SHOULDER + 0.114, sign * x[cap])
        extra = np.maximum(W[cap, arm] - limit, 0)
        W[cap, arm] -= extra
        W[cap, J["coat"]] += extra
    # The bell of each sleeve hangs from the elbow around the top of the glove, wide of the arm bones, and heat gave it to the upper arm: raised, the forearm slid out of it. Below the elbow the sleeve goes over to the forearm.
    for side, sign in (("L", -1), ("R", 1)):
        arm, cuff = J["arm" + side], J["cuff" + side]
        both = W[:, arm] + W[:, cuff]
        bell = main & (sign * x > SHOULDER) & (both > 0.5) & (y < BELL)
        share = np.maximum(W[bell, cuff] / both[bell], smoothstep(BELL, BELL - 0.08, y[bell]))
        W[bell, cuff] = both[bell] * share
        W[bell, arm] = both[bell] * (1 - share)
    # The tunic's skirt: the front lifts with the thighs so a seated pose drapes it over the lap. Within 10 cm of a thigh's axis heat already gave the legs.
    thigh = np.minimum(np.hypot(x + 0.094, z), np.hypot(x - 0.094, z))
    skirt = main & ~hair & ~cape & (limb < 0.2) & (y > 0.68) & (y < 1.02) & (np.abs(x) < SHOULDER + 0.11) & (thigh > 0.1)
    lift = 0.65 * smoothstep(1.0, 0.74, y) * smoothstep(-0.12, 0.08, z)
    left = smoothstep(0.06, -0.06, x)
    for i in skirt.nonzero()[0]:
        W[i] *= 1 - lift[i]
        W[i, J["legL"]] += lift[i] * left[i]
        W[i, J["legR"]] += lift[i] * (1 - left[i])
    # Loose parts: the tabard flaps fold at the hip; the rest copy the body.
    fixed = main.copy()
    for lab, size in zip(L.labels, L.sizes):
        part = L.comp == lab
        if part[main].any() or size < 20:
            continue
        cx, side = x[part].mean(), "L" if x[part].mean() < 0 else "R"
        lo, hi = y[part].min(), y[part].max()
        if 0.1 < abs(cx) < 0.3 and lo < 0.85 and hi > 1.05:
            # A tabard flap from the belt to mid-thigh rides its thigh below the hip and the belt above it, so seated it lies on the lap.
            belt = smoothstep(0.93, 1.03, y[part])
            W[part] = 0
            W[part, J["leg" + side]] = 1 - belt
            W[part, J["coat"]] = belt
        else:
            continue
        fixed |= part
    # Every other loose piece (the brooch, belt studs, earrings, eyes) moves whole with the body vertex nearest its centre, so a piece between two layers does not tear in two.
    P = np.stack([x, y, z], 1)
    body = fixed.nonzero()[0]
    for lab in np.unique(L.comp[~fixed]):
        part = L.comp == lab
        W[part] = W[body[np.linalg.norm(P[body] - P[part].mean(0), axis=1).argmin()]]
        fixed |= part
    # The face down to the collar: everything off the hair above the chin, and the skin under it down to the collar's top, plus the eyes, brows and mouth, which are loose pieces in front of the face (the earrings beside it stay lit).
    skin = (r > 0.6) & (g > 0.33) & (r - b > 0.1) & (r - b < 0.42) & (g - b < 0.2)
    face = main & (((y > 1.56) & ~hair) | vote(skin & (y > 1.48), main & (y > 1.48)))
    for lab, size in zip(L.labels, L.sizes):
        part = L.comp == lab
        if not part[main].any() and size < 200 and y[part].min() > 1.56 and y[part].max() < 1.78 and np.abs(x[part]).max() < 0.1 and z[part].min() > 0.05:
            face |= part
    print(f"rig.py: hair {hair.sum()}, cape {cape.sum()}, scarf tails {tails.sum()}, face {face.sum()}, skirt {skirt.sum()}, loose parts {(~main).sum()} of {L.n} vertices")
    return {"cape": cape, "face": face, "fixed": fixed, "smooth": main & ~hair & ~tails, "settle": cape}
