"""Luna's rig config for rig.py: Blender -b -P rig.py -- luna <path>/luna-ai.glb luna.glb. Coordinates are game space (+Y up, +Z forward, metres).

Unlike Mira's mesh, Luna's comes in separate pieces: the hair is the largest, then the dress (bodice, sleeves and the long pleated overskirt in one surface), the face, the capelet, the stockings, each boot, the cape, each glove and a few dozen small ornaments. layers() therefore sorts the pieces first and gives each its joints, instead of carving one fused surface by colour. Bone heat binds each piece on its own (HEAT "parts"), which is what the dress and the stockings keep."""

import numpy as np

# The generated mesh this config was tuned on. rig.py refuses any other file, so a regenerated source needs its record updated here and its weights checked again.
SOURCE = {
    "file": "luna-ai.glb",
    "bytes": 7503648,
    "sha256": "78eab36cac2c4efa588547baaeb40de993ce6e60c72d6e766373310e03a848d2",
    "about": "one textured mesh of 20,328 triangles in the GLB, about 1.11 m tall, generated with Hunyuan 3D (hy-3d-polygen-image-3.0, textured by hy-3d-texture-3.6) from the Luna concept turnaround (front, left and back views)",
    "where": "screenshots/kaji/studio-anime-cast/assets/luna/luna-ai.glb on the developer machine, then the shared data disk",
}

TOP, SOLE = 1.8885, 0.004  # cast.py's luna.glb spans 0.004 to 1.8894 (the top of the hair); fit() scales to TOP before the decimation, which lifts the crown about 0.9 mm, so TOP sits that much lower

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

# Bone heat bones: (head, tail) along the body part each joint moves; a None head starts the bone at the joint's pivot. Luna has no sash flaps: layers() gives the sash joints nothing.
BONES = {
    "coat": ((0, 0.95, 0), (0, 1.5, 0)),  # the torso: hips to neck
    "legL": (None, JOINTS["bootL"][0]),
    "bootL": (None, (-0.094, 0.07, 0.03)),
    "legR": (None, JOINTS["bootR"][0]),
    "bootR": (None, (0.094, 0.07, 0.03)),
    "armL": (None, JOINTS["cuffL"][0]),
    "cuffL": (None, (-SHOULDER - 0.144, 0.9, 0.05)),
    "armR": (None, JOINTS["cuffR"][0]),
    "cuffR": (None, (SHOULDER + 0.144, 0.9, 0.05)),
    "head": ((0, 1.56, 0), (0, 1.86, 0)),
    "mantle": ((0, 1.42, -0.16), (0.06, 0.35, -0.42)),
    "sashL": ((-0.21, 1.03, 0.04), (-0.25, 0.607, 0.05)),
    "sashR": ((0.21, 1.03, 0.04), (0.25, 0.607, 0.05)),
}

# bind(): each connected piece is bound on its own. In one solve the dress takes the forearm bones across its skirt, where the gloves hang beside it.
HEAT = "parts"

# fit(): the soles are everything below feet; the body is centred on Z on the band thighs, within thigh_x of the centre line and in front of thigh_z. On Luna that band is the boots above the ankle: at Mira's thigh band the overskirt surrounds the legs and centred the skirt instead, which left the legs 10 cm behind the hip pivots and the feet 15 cm behind cast.py's. Centred on the boots, the thighs sit 4 cm in front of the pivots and the feet where cast.py's are.
FIT = {"feet": 0.06, "thighs": (0.12, 0.26), "thigh_x": 0.17, "thigh_z": -0.3}

# straighten(): the generated pose flares the forearms about 27 degrees out from the elbows; each turns this many radians inward about its cuff pivot.
FOREARM_TURN = 0.3

# straighten(): the generated feet already stand under the hip pivots, so the legs stay as generated.
LEG_TUCK = 0.0

# settle(): below top the loose layers are drawn in, fully by bottom. Sideways only past arms from the centre line and behind the band behind (z from, z to), by pull; backward only behind -back, by fold. The cape blows out to her left side to 0.7 m and 0.76 m behind.
SETTLE = {"top": 1.3, "bottom": 0.85, "arms": SHOULDER + 0.074, "pull": 0.35, "behind": (0.11, 0.01), "back": 0.3, "fold": 0.4}

WAIST = 1.03  # the dress's skirt is below this; the bodice and sleeves above it


def layers(L):
    """Sort the pieces by size and place: hair and face follow head; the capelet rides the torso, its rim partly with the arms; the dress keeps bone heat for the bodice and sleeves while its skirt is weighted by hand, lifting with the thighs in front and folding under the chair behind; the cape follows mantle, attached at the top, sharing in both thighs below the seat; the gloves follow their forearm; the stockings and boots keep bone heat; every small ornament copies the nearest weighted vertex (rig.py does that for every vertex left out of fixed)."""
    W, J, x, y, z, col, vote, smoothstep = L.W, L.J, L.x, L.y, L.z, L.col, L.vote, L.smoothstep
    n = L.n
    pieces = {}
    small = np.zeros(n, bool)
    for lab, size in zip(L.labels, L.sizes):
        part = L.comp == lab
        lo, hi = y[part].min(), y[part].max()
        cx = x[part].mean()
        if size > 600 and lo > 1.3:
            key = "hair"
        elif size > 600:
            key = "dress"
        elif size > 200 and lo > 1.5:
            key = "face"
        elif size > 200 and lo > 1.2:
            key = "capelet"
        elif z[part].min() < -0.45:
            key = "cape"
        elif size > 150 and lo > 0.3 and hi < 1.1:
            key = "stockings"
        elif size > 100 and hi < 0.5:
            key = "boot"
        elif size > 60 and abs(cx) > 0.25 and lo > 0.7 and hi < 1.25:
            key = "glove" + ("L" if cx < 0 else "R")
        elif lo > 1.55:
            key = "headbits"  # the hair ornament and the eye highlights
        else:
            small |= part
            continue
        pieces[key] = pieces.get(key, np.zeros(n, bool)) | part
    want = {"hair", "dress", "face", "capelet", "cape", "stockings", "boot", "gloveL", "gloveR", "headbits"}
    if set(pieces) != want:
        raise SystemExit(f"luna.py: found pieces {sorted(pieces)}, want {sorted(want)}")
    hair, dress, face, capelet, cape = (pieces[k] for k in ("hair", "dress", "face", "capelet", "cape"))
    body = dress | capelet | pieces["stockings"] | pieces["boot"]
    # Heat leaks the head, cape and sash bones onto the body pieces; the body has none of those.
    for k in ("head", "mantle", "sashL", "sashR"):
        W[body, J["coat"]] += W[body, J[k]]
        W[body, J[k]] = 0
    # Hair rides the head at the scalp and eases onto the shoulders and the cape where it reaches them.
    follow = 0.5 + 0.5 * smoothstep(1.38, 1.56, y)
    rest = np.where(z < 0.07, J["mantle"], J["coat"])
    W[hair] = 0
    W[hair, J["head"]] = follow[hair]
    W[hair, rest[hair]] += 1 - follow[hair]
    head = face | pieces["headbits"]
    W[head] = 0
    W[head, J["head"]] = 1
    # The capelet rides the torso; only its rim over the shoulders goes partly with the arms. Its collar takes a third of the head's turn, so it follows the chin instead of standing still around the neck.
    for side, sign in (("L", -1), ("R", 1)):
        arm = J["arm" + side]
        limit = 0.5 * smoothstep(SHOULDER - 0.046, SHOULDER + 0.114, sign * x[capelet])
        extra = np.maximum(W[capelet, arm] - limit, 0)
        W[capelet, arm] -= extra
        W[capelet, J["coat"]] += extra
    collar = capelet & (np.hypot(x, z - 0.09) < 0.11)
    k = 0.35 * smoothstep(1.5, 1.58, y[collar])
    W[collar] *= (1 - k)[:, None]
    W[collar, J["head"]] += k
    # The skirt: rebuilt from position, since heat hands its flanks to the forearms hanging beside it. In front it lifts with the thigh on its side, so seated it drapes over the lap, and below the knee it rides the shin, so it hangs from the knee instead of standing out past it. Behind and at the sides it shares in both thighs below the seat, so seated it folds in under the chair; walking, the thighs swing opposite ways and their shares cancel.
    skirt = dress & (y < WAIST)
    left = smoothstep(0.06, -0.06, x)
    # The front goes 0.85 with the thighs, the back 0.6. The skirt flares 16 cm in front of the thighs, so fully on them seated it stood up off the lap like a lid over bare thighs; at 0.85 the blend lowers it onto the lap without the thighs coming through. The change from front to back runs over the whole flank, as a short one tore the skirt's sides into strips.
    front = smoothstep(-0.13, 0.21, z)
    legs = smoothstep(1.0, 0.84, y) * (0.6 + 0.25 * front)
    own, both = legs * front, legs * (1 - front)
    knee = 0.9 * smoothstep(0.62, 0.46, y)
    W[skirt] = 0
    W[skirt, J["coat"]] = (1 - legs)[skirt]
    for side, share in (("L", left), ("R", 1 - left)):
        W[skirt, J["leg" + side]] = (own * share * (1 - knee) + both / 2)[skirt]
        W[skirt, J["boot" + side]] = (own * share * knee)[skirt]
    # The cape hangs from under the capelet: on the torso at the top, on mantle below, and below the seat it shares in both thighs like the skirt's back.
    top = y[cape].max()
    attach = smoothstep(top - 0.12, top, y)
    seat = 0.6 * smoothstep(0.95, 0.55, y)
    W[cape] = 0
    W[cape, J["coat"]] = attach[cape]
    W[cape, J["mantle"]] = ((1 - attach) * (1 - seat))[cape]
    W[cape, J["legL"]] = ((1 - attach) * seat / 2)[cape]
    W[cape, J["legR"]] = ((1 - attach) * seat / 2)[cape]
    # A glove from the elbow down, easing into the upper arm at its cuff.
    for side in ("L", "R"):
        g = pieces["glove" + side]
        blend = 0.5 * smoothstep(y[g].max() - 0.05, y[g].max(), y[g])
        W[g] = 0
        W[g, J["cuff" + side]] = 1 - blend
        W[g, J["arm" + side]] = blend
    fixed = ~small
    # The face piece is unlit, with the eye highlights in front of it. Small ornaments elsewhere stay on the body material.
    face_mat = face | (pieces["headbits"] & (z > 0.07) & (np.abs(x) < 0.07))
    print(f"rig.py: hair {hair.sum()}, cape {cape.sum()}, face {face_mat.sum()}, skirt {skirt.sum()}, capelet {capelet.sum()}, small parts {small.sum()} of {n} vertices")
    # cape: the double-sided material, for the skirt too, whose inside faces the camera wherever it lifts over the lap. smooth: where rig.py's smoothing pass may blend (one-ring only, so never across pieces). settle: what settle() draws in toward the body.
    return {"cape": cape | skirt, "face": face_mat, "fixed": fixed, "smooth": body | cape, "settle": cape}
