#!/usr/bin/env python3
"""Steam / SteamGridDB artwork for fps-bridge, in the pixel style of assets/logo.svg.

Writes SVGs to the output folder; render them with rsvg-convert.
Usage: make_art.py <logo.svg> <out dir>
"""
import random
import re
import sys

logo_path, out = sys.argv[1], sys.argv[2]

# The emblem: the logo's coloured pixels, without its frame and panel.
FRAME = {"#17171a", "#5a5a62", "#4a4a52", "#0a0a0c", "#101012", "#25252a"}
EMBLEM = []
for m in re.finditer(r'<rect x="(\d+)" y="(\d+)" width="1" height="1" fill="(#[0-9a-fA-F]+)"/>', open(logo_path).read()):
    x, y, c = int(m[1]), int(m[2]), m[3].lower()
    if c in FRAME:
        continue
    if c == "#111":
        c = "#1a1416"
    EMBLEM.append((x, y, c))
EX0 = min(x for x, _, _ in EMBLEM)
EY0 = min(y for _, y, _ in EMBLEM)
EW = max(x for x, _, _ in EMBLEM) - EX0 + 1
EH = max(y for _, y, _ in EMBLEM) - EY0 + 1

# A 5x7 pixel font for the title.
FONT = {
    "F": ["11111", "10000", "10000", "11110", "10000", "10000", "10000"],
    "P": ["11110", "10001", "10001", "11110", "10000", "10000", "10000"],
    "S": ["01111", "10000", "10000", "01110", "00001", "00001", "11110"],
    "B": ["11110", "10001", "10001", "11110", "10001", "10001", "11110"],
    "R": ["11110", "10001", "10001", "11110", "10100", "10010", "10001"],
    "I": ["11111", "00100", "00100", "00100", "00100", "00100", "11111"],
    "D": ["11110", "10001", "10001", "10001", "10001", "10001", "11110"],
    "G": ["01111", "10000", "10000", "10111", "10001", "10001", "01111"],
    "E": ["11111", "10000", "10000", "11110", "10000", "10000", "11111"],
    "-": ["00000", "00000", "00000", "11111", "00000", "00000", "00000"],
    " ": ["00000"] * 7,
}
# Title gradient, top to bottom, from the emblem's flames.
TITLE_ROWS = ["#ffe45c", "#ffd23a", "#ffb02e", "#ff8a1f", "#f2601a", "#d8391a", "#b02416"]


def text_width(s, px, gap=1):
    return (len(s) * (5 + gap) - gap) * px


def pixel_text(s, x, y, px, gap=1, shadow=True):
    """SVG for s in the pixel font, top-left at x,y, px per font pixel."""
    parts = []
    o = px * 0.3
    layers = []
    if shadow:
        layers.append(("shadow", px * 0.55, px * 0.55))
        for dx, dy in ((-o, -o), (o, -o), (-o, o), (o, o), (0, -o), (0, o), (-o, 0), (o, 0)):
            layers.append(("outline", dx, dy))
    layers.append(("main", 0, 0))
    for kind, offx, offy in layers:
        off = 0
        cx = x
        for ch in s:
            for row, bits in enumerate(FONT[ch]):
                run = None
                for col, b in enumerate(bits + "0"):
                    if b == "1" and run is None:
                        run = col
                    elif b != "1" and run is not None:
                        fill = {"shadow": "#000", "outline": "#1a0503"}.get(kind) or TITLE_ROWS[row]
                        parts.append(f'<rect x="{cx + run * px + offx:.1f}" y="{y + row * px + offy:.1f}" '
                                     f'width="{(col - run) * px:.1f}" height="{px:.1f}" fill="{fill}"/>')
                        run = None
            cx += (5 + gap) * px
    return "\n".join(parts)


def emblem(x, y, px, glow=True):
    """SVG for the emblem with its top-left at x,y."""
    parts = []
    if glow:
        cx, cy = x + EW * px / 2, y + EH * px / 2
        parts.append(f'<circle cx="{cx:.1f}" cy="{cy:.1f}" r="{EW * px * 0.95:.1f}" fill="url(#glow)"/>')
    # a hard pixel drop shadow
    for ex, ey, c in EMBLEM:
        parts.append(f'<rect x="{x + (ex - EX0) * px + px * 0.35:.1f}" y="{y + (ey - EY0) * px + px * 0.35:.1f}" '
                     f'width="{px:.1f}" height="{px:.1f}" fill="#000" fill-opacity="0.55"/>')
    for ex, ey, c in EMBLEM:
        parts.append(f'<rect x="{x + (ex - EX0) * px:.1f}" y="{y + (ey - EY0) * px:.1f}" '
                     f'width="{px + 0.6:.1f}" height="{px + 0.6:.1f}" fill="{c}"/>')
    return "\n".join(parts)


def defs():
    return """<defs>
<radialGradient id="glow"><stop offset="0" stop-color="#ff6a14" stop-opacity="0.55"/><stop offset="0.45" stop-color="#d8391a" stop-opacity="0.22"/><stop offset="1" stop-color="#b02416" stop-opacity="0"/></radialGradient>
<linearGradient id="sky" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#07070a"/><stop offset="0.55" stop-color="#1a0a0a"/><stop offset="1" stop-color="#3a0d08"/></linearGradient>
<linearGradient id="floorfade" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#ff6a14" stop-opacity="0.0"/><stop offset="1" stop-color="#ff6a14" stop-opacity="0.55"/></linearGradient>
<linearGradient id="horizon" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#ff8a1f" stop-opacity="0"/><stop offset="0.5" stop-color="#ff8a1f" stop-opacity="0.65"/><stop offset="1" stop-color="#ff8a1f" stop-opacity="0"/></linearGradient>
<pattern id="scan" width="4" height="4" patternUnits="userSpaceOnUse"><rect width="4" height="2" fill="#000" fill-opacity="0.18"/></pattern>
</defs>"""


def scene(w, h, horizon, seed, embers=90, scan=True):
    """Dark sky, a glowing horizon and a perspective grid floor (retro, hellish)."""
    rnd = random.Random(seed)
    p = [f'<rect width="{w}" height="{h}" fill="url(#sky)"/>']
    # far "mountains": stepped pixel silhouettes
    step = max(8, w // 120)
    for layer, (col, amp, base) in enumerate((("#1f0b0a", 0.16, 0.0), ("#140707", 0.10, 0.03))):
        y = horizon - h * base
        pts = []
        x = 0
        hgt = rnd.uniform(0.2, 1.0)
        while x <= w:
            hgt = min(1.0, max(0.05, hgt + rnd.uniform(-0.25, 0.25)))
            top = y - hgt * h * amp
            top = round(top / step) * step
            p.append(f'<rect x="{x}" y="{top:.0f}" width="{step}" height="{horizon - top + 1:.0f}" fill="{col}"/>')
            x += step
    # horizon glow
    p.append(f'<rect x="0" y="{horizon - h * 0.06:.0f}" width="{w}" height="{h * 0.12:.0f}" fill="url(#horizon)"/>')
    # floor
    p.append(f'<rect x="0" y="{horizon:.0f}" width="{w}" height="{h - horizon:.0f}" fill="#120606"/>')
    p.append(f'<rect x="0" y="{horizon:.0f}" width="{w}" height="{h - horizon:.0f}" fill="url(#floorfade)" opacity="0.35"/>')
    vx = w / 2
    lw = max(1.5, w / 700)
    for i in range(-24, 25):
        x2 = vx + i * w / 9
        p.append(f'<line x1="{vx:.1f}" y1="{horizon:.1f}" x2="{x2:.1f}" y2="{h:.1f}" stroke="#ff6a14" stroke-opacity="0.45" stroke-width="{lw:.1f}"/>')
    n = 16
    for i in range(1, n + 1):
        y = horizon + (h - horizon) * (i / n) ** 2.1
        p.append(f'<line x1="0" y1="{y:.1f}" x2="{w}" y2="{y:.1f}" stroke="#ff8a1f" stroke-opacity="{0.25 + 0.3 * (y - horizon) / (h - horizon):.2f}" stroke-width="{lw:.1f}"/>')
    # embers: square pixels drifting up
    cols = ["#ffe45c", "#ffb02e", "#ff8a1f", "#ff6a14", "#d8391a"]
    for _ in range(embers):
        s = rnd.choice((2, 3, 3, 4, 5, 6)) * max(1, w // 900)
        ex, ey = rnd.uniform(0, w), rnd.uniform(0, horizon + (h - horizon) * 0.4)
        p.append(f'<rect x="{ex:.0f}" y="{ey:.0f}" width="{s}" height="{s}" fill="{rnd.choice(cols)}" fill-opacity="{rnd.uniform(0.35, 0.95):.2f}"/>')
    if scan:
        p.append(f'<rect width="{w}" height="{h}" fill="url(#scan)"/>')
    # vignette
    p.append(f'<rect width="{w}" height="{h}" fill="none" stroke="#000" stroke-opacity="0.5" stroke-width="{min(w, h) * 0.04:.0f}"/>')
    return "\n".join(p)


def svg(w, h, body, background=True):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" viewBox="0 0 {w} {h}" '
            f'shape-rendering="crispEdges">\n{defs()}\n{body}\n</svg>\n')


def write(name, content):
    with open(f"{out}/{name}.svg", "w") as f:
        f.write(content)


# Vertical grid / library capsule, 600x900: emblem, title in two lines.
w, h = 600, 900
body = scene(w, h, horizon=h * 0.86, seed=1, embers=70)
px = 22
body += emblem((w - EW * px) / 2, 110, px)
tpx = 15
body += pixel_text("FPS", (w - text_width("FPS", tpx)) / 2, 500, tpx)
tpx2 = 12
body += pixel_text("BRIDGE", (w - text_width("BRIDGE", tpx2)) / 2, 640, tpx2)
write("grid_vertical_600x900", svg(w, h, body))

# Horizontal grid / capsule, 920x430: emblem left, title right.
w, h = 920, 430
body = scene(w, h, horizon=h * 0.84, seed=2, embers=60)
px = 17
body += emblem(70, (h * 0.84 - EH * px) / 2, px)
tpx = 11
body += pixel_text("FPS", 380, 75, tpx)
body += pixel_text("BRIDGE", 380, 185, tpx)
write("grid_horizontal_920x430", svg(w, h, body))

# Hero, 1920x620: the scene only, the emblem off-centre (Steam lays the logo over the left).
w, h = 1920, 620
body = scene(w, h, horizon=h * 0.62, seed=3, embers=160)
px = 18
body += emblem(w * 0.72 - EW * px / 2, (h * 0.62 - EH * px) / 2 - 10, px)
write("hero_1920x620", svg(w, h, body))

# Logo, transparent, 1280x400: emblem and title on one line.
w, h = 1280, 400
px = 17
tpx = 13
title = "FPS BRIDGE"
total = EW * px + 50 + text_width(title, tpx)
x0 = (w - total) / 2
body = emblem(x0, (h - EH * px) / 2, px, glow=False)
body += pixel_text(title, x0 + EW * px + 50, (h - 7 * tpx) / 2, tpx)
write("logo_1280x400", svg(w, h, body))

# Icon, 512x512 (rendered also at 256): the emblem on the dark panel, like the app icon.
w = h = 512
body = f'<rect width="{w}" height="{h}" rx="64" fill="#17171a"/><rect x="16" y="16" width="{w - 32}" height="{h - 32}" rx="52" fill="#25252a"/>'
body += f'<circle cx="256" cy="256" r="230" fill="url(#glow)"/>'
px = 32
body += emblem((w - EW * px) / 2, (h - EH * px) / 2, px, glow=False)
write("icon_512", svg(w, h, body))
print("ok", EW, EH)
