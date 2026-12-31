#!/usr/bin/env python3
"""Generate the layered SVG artwork for the FDE2E Account icon.

All layers are full 1024x1024 canvas files (app-icons skill: every layer at the
full canvas lands at scale 1). Shapes are filled paths only — no strokes, no
filters, no masks — so the OS 26 renderer and Icon Composer draw them the same.

Concept: the official FDE2E five-dot node tree (assets/brand/logo-mark.png) —
one gold root node branching down a stem to a crossbar and four child nodes
(cyan / violet / green / red) — with the gold root node carrying a simple
identity glyph (head + rounded body = the account / person it represents).
The gold hub is "you"; the four children are the apps that hang off the account.

Proportions are re-drawn for an app icon: thicker branches and larger nodes so
the silhouette holds at 32 px and 16 px. The drops end just inside each child
node's top edge so the nodes read as sitting in front of the branches; the stem
starts inside the gold node.

Layer fills (vertical two-stop gradients) and group materials are set by
scripts/build-icon.sh; the SVG carries the sampled official colors as the base.
"""
from pathlib import Path

OUT = Path(__file__).resolve().parent.parent / "assets"

W = H = 1024

# --- geometry (1024 pt canvas) ---
TOP = (512, 300)                 # gold account node (the identity / hub)
TOP_R = 122
CHILD_Y = 744
CHILD_X = (190, 404, 620, 834)   # symmetric around x = 512
CHILD_R = 90
BRANCH = 54                      # branch thickness
CROSSBAR_Y = 560                 # top of the crossbar band
STEM_X = 512
STEM_TOP = 396                   # starts inside the gold node (hidden overlap)
DROP_BOTTOM = CHILD_Y - CHILD_R + 12  # ends just inside the child node top
DROP_Y = CROSSBAR_Y

# Official FDE2E logo dots, sampled from assets/brand/logo-mark.png (sRGB):
# gold (241,184,63), cyan (76,206,248), violet (157,125,243),
# green (97,220,152), red (239,92,73).
NODES = {
    "node-account": ("#F4B63C", TOP, TOP_R),
    "node-cyan": ("#4CCEF8", (CHILD_X[0], CHILD_Y), CHILD_R),
    "node-violet": ("#9D7DF3", (CHILD_X[1], CHILD_Y), CHILD_R),
    "node-green": ("#61DC98", (CHILD_X[2], CHILD_Y), CHILD_R),
    "node-red": ("#EF5C49", (CHILD_X[3], CHILD_Y), CHILD_R),
}


def svg(body: str) -> str:
    return (
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024" width="1024" height="1024">\n'
        + body
        + "</svg>\n"
    )


def circle_svg(cx, cy, r, fill):
    return svg(f'  <circle cx="{cx}" cy="{cy}" r="{r}" fill="{fill}"/>\n')


def rect_svg(x, y, w, h, fill="#FFFFFF"):
    return f'  <rect x="{x}" y="{y}" width="{w}" height="{h}" fill="{fill}"/>\n'


def branches_svg():
    """One unioned glass piece: stem + crossbar + four drops.

    Overlaps are intentional: several paths in one SVG fuse into one piece of
    glass (app-icons layers-and-groups.md), so the joints show no seam. The
    crossbar carries a rounded cap on each end.
    """
    hw = BRANCH // 2
    parts = []
    # crossbar with rounded ends (circle caps at the two outer child axes)
    parts.append(
        rect_svg(
            CHILD_X[0] - hw, CROSSBAR_Y,
            (CHILD_X[-1] - CHILD_X[0]) + BRANCH, BRANCH, fill="#FFFFFF",
        )
    )
    for cx in (CHILD_X[0], CHILD_X[-1]):
        parts.append(
            f'  <circle cx="{cx}" cy="{CROSSBAR_Y + hw}" r="{hw}" fill="#FFFFFF"/>\n'
        )
    # stem (runs from inside the gold node into the crossbar)
    parts.append(rect_svg(STEM_X - hw, STEM_TOP, BRANCH, CROSSBAR_Y + BRANCH - STEM_TOP))
    # drops (run from the crossbar just into each child node)
    for cx in CHILD_X:
        parts.append(rect_svg(cx - hw, DROP_Y, BRANCH, DROP_BOTTOM - DROP_Y))
    return svg("".join(parts))


def identity_svg():
    """The account glyph inside the gold node: a head circle over a rounded
    body. An original geometric person mark (not an SF Symbol): both parts are
    simple filled shapes that stay legible at 32 px and scale evenly in mono."""
    cx, cy = TOP
    return svg(
        f'  <circle cx="{cx}" cy="{cy-38}" r="42" fill="#FFFFFF"/>\n'
        f'  <rect x="{cx-74}" y="{cy+22}" width="148" height="86" rx="42" fill="#FFFFFF"/>\n'
    )


def main():
    OUT.mkdir(parents=True, exist_ok=True)
    for name, (color, (cx, cy), r) in NODES.items():
        (OUT / f"{name}.svg").write_text(circle_svg(cx, cy, r, color))
    (OUT / "branches.svg").write_text(branches_svg())
    (OUT / "identity.svg").write_text(identity_svg())
    print("wrote", sorted(p.name for p in OUT.glob("*.svg")))


if __name__ == "__main__":
    main()
