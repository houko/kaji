"""Pilot's rig config for rig.py: Blender -b -P rig.py -- pilot <path>/pilot-ai.glb pilot.glb. Coordinates are game space (+Y up, +Z forward, metres).

The pilot's mesh comes in separate pieces: the head with the face and the long teal hair, the coat (torso, sleeves, short skirt, scarf wrap and the cape in one surface), the legs and boots, the beret, the scarf tail blowing out over her left shoulder, the red sash knotted at each hip with a flap hanging from it, and a few dozen small ornaments. layers() sorts the pieces first and gives each its joints. Bone heat in one solve fails every bone on this mesh, so each piece is bound on its own (HEAT "parts")."""

import numpy as np

# The generated mesh this config was tuned on. rig.py refuses any other file, so a regenerated source needs its record updated here and its weights checked again.
SOURCE = {
    "file": "pilot-ai.glb",
    "bytes": 6476140,
    "sha256": "92e7135067a861fb9812dd24a251e261fa542c82b285bf714d4083bccf5a4026",
    "about": "one textured mesh of 21,044 triangles in the GLB, about 1.12 m tall, generated with Hunyuan 3D (hy-3d-polygen-image-3.0, textured by hy-3d-texture-3.6) from the Pilot concept turnaround (front, left and back views)",
    "where": "screenshots/kaji/studio-anime-cast/assets/pilot/pilot-ai.glb on the developer machine, then the shared data disk",
}

TOP, SOLE = 1.9249, 0.004  # cast.py's pilot.glb spans 0.004 to 1.926 (the top of the beret); fit() scales to TOP before the decimation, which lifts the beret about 1.1 mm, so TOP sits that much lower

SHOULDER = 0.166  # cast.py's shoulder for a slender character: the arm pivot's |x|; the cuff pivot is 0.054 further out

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
    "head": ((0, 1.54, 0), "coat"),  # cast.py pivots at 1.62, the bottom of its head; this face has its chin at about 1.56, so the head turns on the neck inside the collar, as Mira's does
    "mantle": ((0, 1.46, -0.087), "coat"),
    "sashL": ((0, 1.076, 0), "coat"),
    "sashR": ((0, 1.076, 0), "coat"),
}

# Bone heat bones: (head, tail) along the body part each joint moves; a None head starts the bone at the joint's pivot. layers() gives the sash joints nothing: the flaps ride the thighs.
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
    "sashL": ((-0.21, 1.03, 0.04), (-0.25, 0.480, 0.05)),
    "sashR": ((0.21, 1.03, 0.04), (0.25, 0.480, 0.05)),
}

# bind(): bone heat in one solve fails every bone on this mesh (all vertices unweighted), so each connected piece is bound on its own.
HEAT = "parts"

# fit(): the soles are everything below feet; the thighs that centre the body on Z are the band thighs, within thigh_x of the centre line and in front of thigh_z. cast.py's legs are the same for the whole cast.
FIT = {"feet": 0.06, "thighs": (0.56, 0.68), "thigh_x": 0.17, "thigh_z": -0.2}

# straighten(): the generated pose flares the forearms about 22 degrees out from the elbows; each turns this many radians inward about its cuff pivot.
FOREARM_TURN = 0.3

# straighten(): the generated feet already stand under the hip pivots, so the legs stay as generated.
LEG_TUCK = 0.0

# settle(): below top the loose layers are drawn in, fully by bottom. Sideways only past arms from the centre line and behind the band behind (z from, z to), by pull; backward only behind -back, by fold. The cape blows out to her left side to 0.64 m and 0.6 m behind.
SETTLE = {"top": 1.3, "bottom": 0.85, "arms": SHOULDER + 0.074, "pull": 0.5, "behind": (-0.04, -0.14), "back": 0.35, "fold": 0.4}

SKIRT = (0.82, 1.02)  # the coat's short skirt, hem to waist


def layers(L):
    """Sort the pieces by size and place: the head piece and the beret follow head, the long hair easing onto the cape and shoulders below the collar; the coat keeps bone heat for the torso and sleeves, its cape follows mantle (attached at the shoulders, sharing in both thighs below the seat), its skirt lifts with the thighs in front and folds under the chair behind, and its collar takes part of the head's turn; the scarf tail rides the torso and sways with mantle toward its tip; the sash knots ride the torso and their flaps the thighs; the legs keep bone heat; every small ornament copies the nearest weighted vertex (rig.py does that for every vertex left out of fixed)."""
    W, J, x, y, z, r, g, b, col, vote, smoothstep = L.W, L.J, L.x, L.y, L.z, L.r, L.g, L.b, L.col, L.vote, L.smoothstep
    n = L.n
    pieces = {}
    small = np.zeros(n, bool)
    for lab, size in zip(L.labels, L.sizes):
        part = L.comp == lab
        lo, hi = y[part].min(), y[part].max()
        cx = x[part].mean()
        if size > 600 and hi > 1.8:
            key = "head"
        elif size > 600:
            key = "coat"
        elif size > 300:
            key = "legs"
        elif size > 100 and lo > 1.7:
            key = "beret"
        elif size > 80 and x[part].min() > 0.15 and lo > 1.1:
            key = "scarf"
        elif size > 60 and 0.9 < lo and hi < 1.2:
            key = "knot"
        elif size > 20 and 0.1 < abs(cx) < 0.35 and lo < 0.7 and hi > 0.95:
            key = "flap" + ("L" if cx < 0 else "R")
        elif lo > 1.55:
            key = "headbits"  # eyes, hair clip and earrings
        else:
            small |= part
            continue
        pieces[key] = pieces.get(key, np.zeros(n, bool)) | part
    want = {"head", "coat", "legs", "beret", "scarf", "knot", "flapL", "flapR", "headbits"}
    if set(pieces) != want:
        raise SystemExit(f"pilot.py: found pieces {sorted(pieces)}, want {sorted(want)}")
    head, coat = pieces["head"], pieces["coat"]
    # The face: what in the head piece is not teal hair, below the hairline. The hair is teal, its darkest strands still greener than red; the eyes, lashes and mouth are not.
    teal = (g - r > 0.04) & (b > r)
    face = vote(head & ~teal & (y > 1.53) & (y < 1.8), head & (y > 1.5) & (y < 1.82))
    hair = head & ~face
    # Heat leaks the head and sash bones onto the coat and the legs; mantle stays only where layers below give it.
    body = coat | pieces["legs"]
    for k in ("head", "mantle", "sashL", "sashR"):
        W[body, J["coat"]] += W[body, J[k]]
        W[body, J[k]] = 0
    # The cape: the warm brown, red-lined and gilt part of the coat behind the back (its top lies flat on the shoulder blades) or out past the left arm, and all of the coat below the skirt. The coat and the skirt are navy.
    armw = W[:, [J[k] for k in ("armL", "armR", "cuffL", "cuffR")]].sum(1)
    warm = r >= b
    cape = coat & (y < 1.52) & (armw < 0.5) & warm & ((z < -0.09) | (x > 0.36))
    cape = vote(cape | (coat & (y < SKIRT[0])), coat & (y < 1.52) & (armw < 0.5), 3) | (coat & (y < SKIRT[0]))
    top = y[cape].max()
    attach = smoothstep(top - 0.14, top - 0.02, y)
    # Seated, the cape below the seat folds in under the chair, over a longer drop than Mira's 0.95 to 0.55 because the decimated cape has few rows there and the shorter fold bent it at one row. Only behind the hips: the corner that wraps round her left side to the front would swing forward with the thighs into a spike beside the knee.
    seat = 0.6 * smoothstep(1.05, 0.45, y) * smoothstep(-0.05, -0.25, z)
    W[cape] = 0
    W[cape, J["coat"]] = attach[cape]
    W[cape, J["mantle"]] = ((1 - attach) * (1 - seat))[cape]
    W[cape, J["legL"]] = ((1 - attach) * seat / 2)[cape]
    W[cape, J["legR"]] = ((1 - attach) * seat / 2)[cape]
    # The skirt lifts with the thighs in front, fully so the blend does not sink it into them, and behind shares in both thighs by 0.6, so seated it folds in under the chair; walking, the thighs' shares cancel. The change runs over the whole flank so the sides do not tear.
    skirt = coat & ~cape & (armw < 0.3) & (y > SKIRT[0]) & (y < SKIRT[1])
    left = smoothstep(0.06, -0.06, x)
    front = smoothstep(-0.2, 0.08, z)
    legs = smoothstep(SKIRT[1], SKIRT[0] + 0.06, y) * (0.6 + 0.4 * front)
    own, both = legs * front, legs * (1 - front)
    W[skirt] = 0
    W[skirt, J["coat"]] = (1 - legs)[skirt]
    W[skirt, J["legL"]] = (own * left + both / 2)[skirt]
    W[skirt, J["legR"]] = (own * (1 - left) + both / 2)[skirt]
    # The collar and scarf wrap take a third of the head's turn, so they follow the chin instead of standing still around the neck.
    collar = coat & (np.hypot(x, z - 0.04) < 0.11) & (y > 1.48)
    k = 0.35 * smoothstep(1.48, 1.58, y[collar])
    W[collar] *= (1 - k)[:, None]
    W[collar, J["head"]] += k
    # The head piece and the beret ride the head; the long hair eases onto the shoulders and the cape below the collar.
    follow = 0.35 + 0.65 * smoothstep(0.95, 1.52, y)
    rest = np.where(z < -0.08, J["mantle"], J["coat"])
    for part in (head, pieces["beret"], pieces["headbits"]):
        W[part] = 0
        W[part, J["head"]] = 1
    lower = hair & (y < 1.52)
    W[lower, J["head"]] = follow[lower]
    W[lower, rest[lower]] = 1 - follow[lower]
    # The scarf tail rides the torso at the shoulder and sways with mantle toward its tip.
    s = pieces["scarf"]
    tip = 0.5 * smoothstep(0.25, 0.6, x)
    W[s] = 0
    W[s, J["coat"]] = 1 - tip[s]
    W[s, J["mantle"]] = tip[s]
    # The knots sit on the hips, on the torso. Each flap hangs from its knot to the knee beside the thigh: below the hip it rides the thigh, above it the torso, folding at the hip, so seated it lies along the thigh and ends at the knee. On the sash joint (pose.go pitches it like the thigh when seated, about the waist) it would stand out past the knee.
    W[pieces["knot"]] = 0
    W[pieces["knot"], J["coat"]] = 1
    for side in ("L", "R"):
        f = pieces["flap" + side]
        belt = smoothstep(0.93, 1.03, y[f])
        W[f] = 0
        W[f, J["leg" + side]] = 1 - belt
        W[f, J["coat"]] = belt
    # The badges and buttons on the chest stay on the torso. Copying the nearest weighted vertex gave the ones beside the lapels the sleeve's weights, and a raised arm pulled them off the chest.
    fixed = ~small
    for lab in np.unique(L.comp[small]):
        part = L.comp == lab
        if abs(x[part].mean()) < 0.2 and 1.0 < y[part].mean() < 1.5:
            W[part] = 0
            W[part, J["coat"]] = 1
            fixed |= part
    # The face is unlit, with the eyes in front of it.
    face_mat = face | (pieces["headbits"] & (z > 0.03) & (np.abs(x) < 0.1) & (y < 1.76))
    print(f"rig.py: hair {hair.sum()}, cape {cape.sum()}, face {face_mat.sum()}, skirt {skirt.sum()}, small parts {small.sum()} of {n} vertices")
    # cape: the double-sided material, for the skirt too, whose inside faces the camera wherever it lifts over the lap. smooth: where rig.py's smoothing pass may blend (one-ring only, so never across pieces). settle: what settle() draws in toward the body, the long hair with the cape so it stays in front of it.
    return {"cape": cape | skirt, "face": face_mat, "fixed": fixed, "smooth": body, "settle": cape | (hair & (y < 1.4))}
