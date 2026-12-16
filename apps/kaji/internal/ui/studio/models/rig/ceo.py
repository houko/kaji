"""The CEO's rig config for rig.py: Blender -b -P rig.py -- ceo <path>/ceo-ai.glb ceo.glb. Coordinates are game space (+Y up, +Z forward, metres).

The joints and height come from cast.py's rigid ceo.glb, the layer rules from Mira's (models/rig/mira.py), reworked for the CEO: silver hair as pale as the skin highlights, a black cape with a gold edge hanging from behind his left shoulder, a teal coat skirt from the belt to the calves, a shoulder plate with a ribbon blowing out from under it, and gloves, legs and skirt as pieces separate from the upper body."""

import numpy as np

# The generated mesh this config is for. rig.py refuses any other file, so a regenerated source needs its record updated here.
SOURCE = {
    "file": "ceo-ai.glb",
    "bytes": 7328620,
    "sha256": "55235e1eb94377da6ee403a3ba3eace3fb5dd5637f16cd8384a263749c2de040",
    "about": "one textured mesh of 21,275 triangles in the GLB, about 1.07 m tall, generated with Hunyuan 3D (hy-3d-polygen-image-3.0, textured by hy-3d-texture-3.6) from the CEO concept turnaround (front, left and back views)",
    "where": "screenshots/kaji/studio-anime-cast/assets/ceo/ceo-ai.glb on the developer machine, then the shared data disk",
}

TOP, SOLE = 1.900, 0.004  # top and bottom of cast.py's ceo.glb: the tip of the cowlick over the crown, which the generated hair has too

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

# Bone heat bones: (head, tail) along the body part each joint moves; a None head starts the bone at the joint's pivot. Mira's, with the forearms moved out with the shoulder. The sash joints end up carrying no weight; their bones only keep heat off the coat skirt.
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

# bind(): bone heat in one solve leaves 872 vertices unweighted (the legs under the coat skirt among them), so each connected part is bound on its own.
HEAT = "parts"

# fit(): the soles are everything below feet; the thighs that centre the body on Z are the band thighs, within thigh_x of the centre line and in front of thigh_z. cast.py's legs are the same for the whole cast.
FIT = {"feet": 0.06, "thighs": (0.56, 0.68), "thigh_x": 0.17, "thigh_z": -0.2}

# straighten(): the generated arms already hang the hands about 8 degrees out from the elbows, as Mira's do once straightened, so the forearms stay as they are.
FOREARM_TURN = 0.0

# The generated stance plants the feet about 9 cm further out than cast.py's, which stands them under the hip pivots. rig.py's straighten() shears each leg inward below its hip pivot this much per metre of drop, so the soles land where the rigid model's do.
LEG_TUCK = 0.099


# settle(): below top the loose layers are drawn in, fully by bottom. Sideways only past arms from the centre line and behind the band behind (z from, z to), by pull; backward only behind -back, by fold. Mira's, with arms moved out with the shoulder.
SETTLE = {"top": 1.3, "bottom": 0.85, "arms": SHOULDER + 0.074, "pull": 0.6, "behind": (-0.04, -0.14), "back": 0.17, "fold": 0.45}

CAPE_TOP = 1.38  # the cape eases from the torso into mantle below this


def layers(L):
    """Bone heat gives the limbs and torso; the layers it cannot tell apart are reassigned from the texture colour and position. On this mesh the legs, the gloves, the teal coat skirt, the shoulder plate and the ribbon are separate pieces from the upper body, which carries the head, the arms and the cape. The cape follows mantle and folds under the seat with the thighs, the hair follows head, the coat skirt hangs from the belt and follows the thighs in front and the cape behind, the gloves follow their forearm, and every small loose piece moves whole with the body vertex nearest its centre."""
    W, J, x, y, z, r, g, b, col, main, vote, smoothstep = L.W, L.J, L.x, L.y, L.z, L.r, L.g, L.b, L.col, L.main, L.vote, L.smoothstep
    gold = (r > 0.55) & (g > 0.4) & (r - b > 0.2)
    # Silver hair: bright and grey, where the skin is warm (r - b above 0.1).
    hair = vote(main & (col.mean(1) > 0.4) & (col.max(1) - col.min(1) < 0.08) & (y > 1.5), main & (y > 1.45))
    # The cape hangs from behind the left shoulder: near black (the navy jacket is bluer) or its gold edge, behind the back.
    black = (col.max(1) < 0.12) | gold
    cape = vote(main & ~hair & black & (z < -0.11) & (y < 1.4), main & ~hair & (z < -0.1) & (y < 1.42), 3)
    # The vote drops a few edge vertices of the thin sheet; well behind the back nothing else is that dark.
    cape |= main & ~hair & black & (z < -0.12) & (y < 1.37)
    # Heat leaks the head, cape and sash bones across the fused surface. Take them off the body and give them back by layer.
    for k in ("head", "mantle", "sashL", "sashR"):
        W[main, J["coat"]] += W[main, J[k]]
        W[main, J[k]] = 0
    attach = smoothstep(CAPE_TOP - 0.15, CAPE_TOP, y)
    W[cape] = 0
    W[cape, J["coat"]] = attach[cape]
    W[cape, J["mantle"]] = 1 - attach[cape]
    # Below the seat the cape shares in both thighs, so seated it folds in under the chair; walking, the thighs' shares cancel.
    seat = 0.6 * smoothstep(0.95, 0.55, y)
    for i in cape.nonzero()[0]:
        W[i] *= 1 - seat[i]
        W[i, J["legL"]] += seat[i] / 2
        W[i, J["legR"]] += seat[i] / 2
    # The face and neck ease into the head above the collar; the collar takes a third of the head's turn.
    neck = main & ~hair & ((y > 1.54) | ((y > 1.46) & (np.hypot(x, z - 0.045) < 0.1)))
    k = 0.35 * smoothstep(1.46, 1.54, y[neck]) + 0.65 * smoothstep(1.54, 1.6, y[neck])
    W[neck] *= (1 - k)[:, None]
    W[neck, J["head"]] += k
    W[hair] = 0
    W[hair, J["head"]] = 1
    # The shoulders ride the torso; only the rim over them goes partly with the arms.
    cap = main & ~hair & ~cape & (y > 1.32)
    for side, sign in (("L", -1), ("R", 1)):
        arm = J["arm" + side]
        limit = 0.5 * smoothstep(SHOULDER - 0.046, SHOULDER + 0.114, sign * x[cap])
        extra = np.maximum(W[cap, arm] - limit, 0)
        W[cap, arm] -= extra
        W[cap, J["coat"]] += extra
    # The jacket's hem: the front lifts with the thighs so a seated pose drapes it over the lap. Within 10 cm of a thigh's axis heat already gave the legs.
    limb = W[:, [J[k] for k in ("armL", "armR", "cuffL", "cuffR")]].sum(1)
    thigh = np.minimum(np.hypot(x + 0.094, z), np.hypot(x - 0.094, z))
    skirt = main & ~hair & ~cape & (limb < 0.2) & (y > 0.68) & (y < 1.02) & (np.abs(x) < SHOULDER + 0.11) & (thigh > 0.1)
    lift = 0.65 * smoothstep(1.0, 0.74, y) * smoothstep(-0.12, 0.08, z)
    left = smoothstep(0.06, -0.06, x)
    for i in skirt.nonzero()[0]:
        W[i] *= 1 - lift[i]
        W[i, J["legL"]] += lift[i] * left[i]
        W[i, J["legR"]] += lift[i] * (1 - left[i])
    # The separate pieces.
    fixed = main.copy()
    tails = np.zeros(L.n, bool)
    for lab, size in zip(L.labels, L.sizes):
        part = L.comp == lab
        if part[main].any() or size < 20:
            continue
        cx, side = x[part].mean(), "L" if x[part].mean() < 0 else "R"
        lo, hi = y[part].min(), y[part].max()
        if lo < 0.05:
            # The legs from the shorts down keep heat's legs and boots; what heat leaked to the sash and cape goes to the thigh of that side and to the torso.
            leg = np.where(x[part] < 0, J["legL"], J["legR"])
            w = W[part]
            idx = np.arange(len(leg))
            w[idx, leg] += w[:, J["sashL"]] + w[:, J["sashR"]]
            w[:, J["coat"]] += w[:, J["mantle"]] + w[:, J["head"]]
            w[:, [J["sashL"], J["sashR"], J["mantle"], J["head"]]] = 0
            W[part] = w
        elif lo < 0.45 and hi > 1.05 and size > 100:
            # The teal coat skirt, from the belt to the calves: it hangs from the belt, and below it the front panels ride their thigh like the hem (seated they lie along the lap) while the back panel follows the cape. Seated, the front panels rise 70 % of the thigh's turn and fall away beside the lap.
            tails |= part
            p = part.nonzero()[0]
            belt = smoothstep(0.93, 1.06, y[p])
            front = smoothstep(-0.16, -0.02, z[p])
            ride = 0.7 * smoothstep(1.02, 0.72, y[p])
            st = 0.6 * smoothstep(0.95, 0.55, y[p])
            lf = smoothstep(0.06, -0.06, x[p])
            low = 1 - belt
            W[p] = 0
            W[p, J["coat"]] = belt + low * front * (1 - ride)
            W[p, J["legL"]] = low * (front * ride * lf + (1 - front) * st / 2)
            W[p, J["legR"]] = low * (front * ride * (1 - lf) + (1 - front) * st / 2)
            W[p, J["mantle"]] = low * (1 - front) * (1 - st)
        elif abs(cx) > 0.2 and lo > 0.7 and hi < 1.25 and hi - lo > 0.15:
            # A glove from the wrist down rides its forearm.
            W[part] = 0
            W[part, J["cuff" + side]] = 1
        elif abs(cx) > 0.2 and lo > 1.25:
            # The shoulder plate sits on the joint: half with the arm, half with the torso.
            W[part] = 0
            W[part, J["arm" + side]] = 0.5
            W[part, J["coat"]] = 0.5
        elif abs(cx) > 0.3 and hi > 1.15:
            # The ribbon blowing out from under the shoulder plate rides the torso.
            W[part] = 0
            W[part, J["coat"]] = 1
        else:
            continue
        fixed |= part
    # Every other loose piece (the pendants on the skirt's hem, the boot straps, jewellery, buttons) moves whole with the body vertex nearest its centre; copied vertex by vertex, a pendant between the skirt and a leg tore in two.
    P = np.stack([x, y, z], 1)
    body = fixed.nonzero()[0]
    for lab in np.unique(L.comp[~fixed]):
        part = L.comp == lab
        W[part] = W[body[np.linalg.norm(P[body] - P[part].mean(0), axis=1).argmin()]]
        fixed |= part
    # The face down to the collar: everything off the hair above the chin, and the skin under it down to the collar's top, plus the eyes, brows and mouth, which are loose pieces in front of the face.
    skin = (r > 0.6) & (g > 0.33) & (r - b > 0.1) & (r - b < 0.42) & (g - b < 0.2)
    face = main & (((y > 1.56) & ~hair) | vote(skin & (y > 1.48), main & (y > 1.48)))
    for lab, size in zip(L.labels, L.sizes):
        part = L.comp == lab
        if not part[main].any() and size < 200 and y[part].min() > 1.56 and y[part].max() < 1.78 and np.abs(x[part]).max() < 0.1 and z[part].min() > 0.05:
            face |= part
    print(f"rig.py: hair {hair.sum()}, cape {cape.sum()}, coat skirt {tails.sum()}, face {face.sum()}, hem {skirt.sum()}, loose parts {(~main).sum()} of {L.n} vertices")
    # The coat skirt is a thin one-sided sheet like the cape: seated, its front panels turn their inner side to the camera, so it shares the cape's double-sided material.
    return {"cape": cape | tails, "face": face, "fixed": fixed, "smooth": main & ~hair, "settle": cape | tails}
