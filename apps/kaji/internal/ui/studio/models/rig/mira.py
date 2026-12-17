"""Mira's rig config for rig.py: Blender -b -P rig.py -- mira <path>/mira-ai.glb mira.glb. Coordinates are game space (+Y up, +Z forward, metres)."""

import numpy as np

# The generated mesh this config was tuned on. rig.py refuses any other file, so a regenerated source needs its record updated here and its weights checked again.
SOURCE = {
    "file": "mira-ai.glb",
    "bytes": 6565560,
    "sha256": "8a4ef98c0b8d7c9b53f227e09277e62fa7a02f254d6580f5edbf0dc377e71df9",
    "about": "one textured mesh of 21,359 triangles (as Blender imports it), about 1.11 m tall, generated with Hunyuan 3D (image to 3D) from the Mira concept turnaround (front, left and back views)",
    "where": "screenshots/kaji/studio-anime-cast/concept/mira-ai.glb on the developer machine, then the shared data disk",
}

TOP, SOLE = 1.889, 0.004  # top of the hair and bottom of the soles of cast.py's mira.glb

# Joint pivots in game space and their parents, as cast.py places the rigid parts. coat is the root that carries the body.
JOINTS = {
    "coat": ((0, 0, 0), None),
    "legL": ((-0.094, 0.948, 0), "coat"),
    "bootL": ((-0.094, 0.514, 0.019), "legL"),
    "legR": ((0.094, 0.948, 0), "coat"),
    "bootR": ((0.094, 0.514, 0.019), "legR"),
    "armL": ((-0.166, 1.417, 0), "coat"),
    "cuffL": ((-0.22, 1.156, 0), "armL"),
    "armR": ((0.166, 1.417, 0), "coat"),
    "cuffR": ((0.22, 1.156, 0), "armR"),
    "head": ((0, 1.54, 0), "coat"),  # cast.py pivots at 1.62, the bottom of its head; this face has its chin at 1.565, so the head turns on the neck inside the collar
    "mantle": ((0, 1.46, -0.087), "coat"),
    "sashL": ((0, 1.076, 0), "coat"),
    "sashR": ((0, 1.076, 0), "coat"),
}

# Bone heat bones: (head, tail) along the body part each joint moves; a None head starts the bone at the joint's pivot.
BONES = {
    "coat": ((0, 0.95, 0), (0, 1.5, 0)),  # the torso: hips to neck
    "legL": (None, JOINTS["bootL"][0]),
    "bootL": (None, (-0.094, 0.07, 0.03)),
    "legR": (None, JOINTS["bootR"][0]),
    "bootR": (None, (0.094, 0.07, 0.03)),
    "armL": (None, JOINTS["cuffL"][0]),
    "cuffL": (None, (-0.33, 0.86, 0.02)),
    "armR": (None, JOINTS["cuffR"][0]),
    "cuffR": (None, (0.33, 0.86, 0.02)),
    "head": ((0, 1.56, 0), (0, 1.86, 0)),
    "mantle": ((0, 1.42, -0.16), (0.06, 0.35, -0.42)),
    "sashL": ((-0.21, 1.03, 0.04), (-0.25, 0.48, 0.05)),
    "sashR": ((0.21, 1.03, 0.04), (0.25, 0.48, 0.05)),
}

# bind(): bone heat in one solve over the whole mesh; 1,276 vertices it misses take their neighbours' weights.
HEAT = "whole"

# fit(): the soles are everything below feet; the thighs that centre the body on Z are the band thighs, within thigh_x of the centre line and in front of thigh_z.
FIT = {"feet": 0.06, "thighs": (0.56, 0.68), "thigh_x": 0.17, "thigh_z": -0.2}

# straighten(): the generated pose flares the forearms about 25 degrees out from the elbows; each turns this many radians inward about its cuff pivot.
FOREARM_TURN = 0.3

# straighten(): the generated feet already stand under the hip pivots, so the legs stay as generated.
LEG_TUCK = 0.0

# settle(): below top the loose layers are drawn in, fully by bottom. Sideways only past arms from the centre line and behind the band behind (z from, z to), by pull; backward only behind -back, by fold.
SETTLE = {"top": 1.3, "bottom": 0.85, "arms": 0.24, "pull": 0.6, "behind": (-0.04, -0.14), "back": 0.17, "fold": 0.45}


def layers(L):
    """Bone heat gives the limbs and torso. It cannot tell layered cloth and hair apart on one fused surface, so the layers are reassigned from the texture colour and their position: the cape follows mantle, the long hair follows head and blends into the cape below the shoulders, the sash flaps follow their thigh, the gloves their forearm, and every small loose part (jewellery, tassels, buttons) copies the nearest body vertex (rig.py does that for every vertex left out of fixed)."""
    W, J, x, y, z, r, g, b, col, main, vote, smoothstep = L.W, L.J, L.x, L.y, L.z, L.r, L.g, L.b, L.col, L.main, L.vote, L.smoothstep
    hairy = (r > 0.38) & (r > 1.8 * g) & (b < 0.45)
    dark = col.max(1) < 0.3
    gold = (r > 0.62) & (g > 0.42) & (r - b > 0.22)
    # Long hair: red surface above the collar, behind the back, or hanging outside the arms.
    hair = vote(main & hairy & ((y > 1.53) | ((z < -0.1) & (y > 0.9)) | ((np.abs(x) > 0.28) & (y > 0.95))), main & (y > 0.9))
    legs = (np.abs(x) < 0.2) & (z > -0.17) & (y < 0.75)
    cape = vote(main & ~hair & ~legs & (dark | gold) & ((z < -0.13) | (np.abs(x) > 0.28)) & (y < 1.47), main & ~hair & ~legs & (y < 1.47), 3)
    # Heat leaks the head, cape and sash bones across the fused surface. Take them off the body and give them back by layer.
    for k in ("head", "mantle", "sashL", "sashR"):
        W[main, J["coat"]] += W[main, J[k]]
        W[main, J[k]] = 0
    attach = smoothstep(1.37, 1.47, y)
    W[cape] = 0
    W[cape, J["coat"]] = attach[cape]
    W[cape, J["mantle"]] = 1 - attach[cape]
    # Below the seat the cape shares in both thighs. Seated (both thighs pitched forward, the mantle back) its lower half folds in under the chair instead of standing out behind it to the floor as one plank; walking, the thighs swing opposite ways and their shares cancel.
    seat = 0.6 * smoothstep(0.95, 0.55, y)
    for i in cape.nonzero()[0]:
        W[i] *= 1 - seat[i]
        W[i, J["legL"]] += seat[i] / 2
        W[i, J["legR"]] += seat[i] / 2
    # The face and neck ease into the head above the collar. The collar takes a third of the head's turn, so it follows the chin instead of staying behind as a separate ring.
    neck = main & ~hair & ((y > 1.54) | ((y > 1.46) & (np.hypot(x, z - 0.045) < 0.1)))
    k = 0.35 * smoothstep(1.46, 1.54, y[neck]) + 0.65 * smoothstep(1.54, 1.6, y[neck])
    W[neck] *= (1 - k)[:, None]
    W[neck, J["head"]] += k
    # Long hair rides the head at the scalp and settles onto the cape and shoulders lower down.
    lower = hair & (y < 1.52)
    follow = 0.35 + 0.65 * smoothstep(0.95, 1.52, y)
    rest = np.where(z < -0.08, J["mantle"], J["coat"])
    W[hair] = 0
    W[hair, J["head"]] = 1
    W[lower, J["head"]] = follow[lower]
    W[lower, rest[lower]] = 1 - follow[lower]
    # The capelet rides the torso; only its rim over the shoulders goes partly with the arms.
    cap = main & ~hair & (y > 1.32)
    for side, sign in (("L", -1), ("R", 1)):
        arm = J["arm" + side]
        limit = 0.5 * smoothstep(0.12, 0.28, sign * x[cap])
        extra = np.maximum(W[cap, arm] - limit, 0)
        W[cap, arm] -= extra
        W[cap, J["coat"]] += extra
    # The skirt's front lifts with the thighs so a seated pose drapes it over the lap instead of the thighs passing through it. Inside the skirt, within 10 cm of a thigh's axis, heat already gave the legs.
    thigh = np.minimum(np.hypot(x + 0.094, z), np.hypot(x - 0.094, z))
    sleeve = W[:, [J[k] for k in ("armL", "armR", "cuffL", "cuffR")]].sum(1) > 0.2
    skirt = main & ~hair & ~cape & ~sleeve & (y > 0.68) & (y < 1.02) & (np.abs(x) < 0.32) & (thigh > 0.1)
    lift = 0.65 * smoothstep(1.0, 0.74, y) * smoothstep(-0.12, 0.08, z)
    left = smoothstep(0.06, -0.06, x)
    for i in skirt.nonzero()[0]:
        W[i] *= 1 - lift[i]
        W[i, J["legL"]] += lift[i] * left[i]
        W[i, J["legR"]] += lift[i] * (1 - left[i])
    # Loose parts: the sash flaps and gloves are posed whole; the rest copy the body.
    fixed = main.copy()
    for lab, size in zip(L.labels, L.sizes):
        part = L.comp == lab
        if part[main].any() or size < 20:
            continue
        cx, side = x[part].mean(), "L" if x[part].mean() < 0 else "R"
        lo, hi = y[part].min(), y[part].max()
        if 0.1 < abs(cx) < 0.3 and lo < 0.7 and hi > 1.0:
            # A sash flap hangs from the belt to the knee in front of its thigh, so below the hip it rides the thigh and above it stays on the belt, folding at the hip: seated it lies on the lap and ends at the knee. On the sash joint it turned whole about the waist (pose.go seated pitches the sash like the thigh) and stuck out 14 cm past and above the knee like a board.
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
    # The face down to the collar: everything off the hair above the chin, and the skin under it down to the collar's top, so the unlit face meets the lit body at the collar's colour edge rather than under the jaw.
    skin = (r > 0.6) & (g > 0.33) & (r - b < 0.42) & (g - b < 0.2)  # lit or painted-shadow skin, not the red collar or its gold rim
    face = main & (((y > 1.56) & ~hair) | vote(skin & (y > 1.48), main & (y > 1.48)))
    print(f"rig.py: hair {hair.sum()}, cape {cape.sum()}, face {face.sum()}, skirt {skirt.sum()}, loose parts {(~main).sum()} of {L.n} vertices")
    # smooth: where rig.py's smoothing pass may blend (the hair keeps its layer weights). settle: what settle() draws in toward the body.
    return {"cape": cape, "face": face, "fixed": fixed, "smooth": main & ~hair, "settle": cape | (hair & (y < 1.4))}
