"""The app icon: two pages, the front one with a folded corner. Drawn for Cross
Copy Paste; everything that shows it is made or checked from here.

    python3 scripts/icon.py          writes the SVGs and PNGs
    python3 scripts/icon.py paths    prints its shapes, for the drawing code

Also drawn by hand from these shapes, on the same 512-unit grid: Android's
drawables, webui's logo.ts and not-found.ts, the site's hero.go and icons.go,
Apple's Theme.swift and AppDelegate.swift, and Windows' icon.rs (which takes the
numbers below as they are). Needs Pillow for the PNGs."""
import math, os, sys

ORANGE, YELLOW, INK = "#FEA001", "#FEE27B", "#383838"
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

# As drawn: left, top, width, height, corner radius, tilt in degrees.
BACK = (20, 96, 300, 392, 62, -9)
FRONT = (168, 30, 316, 404, 62, 6)
FOLD = 104  # the front page's folded corner
FOLD_RADIUS = 0.42 * FOLD
LINE = 34  # how thick the lines are
BACK_LINES = [(86, 200, 262), (86, 200, 352)]  # from x, to x, at y
FRONT_LINES = [(238, 412, 226), (238, 350, 316)]


def rotate(p, degrees, c):
    a = math.radians(degrees)
    x, y = p[0] - c[0], p[1] - c[1]
    return c[0] + x * math.cos(a) - y * math.sin(a), c[1] + x * math.sin(a) + y * math.cos(a)


def centre(page):
    return page[0] + page[2] / 2, page[1] + page[3] / 2


def page_path(x, y, w, h, r, cut=0):
    """A path: ("M" or "L", point), or ("A", radius, point) for a quarter turn clockwise."""
    x2, y2 = x + w, y + h
    p = [("M", (x + r, y))]
    p += [("L", (x2 - cut, y)), ("L", (x2, y + cut))] if cut else [("L", (x2 - r, y)), ("A", r, (x2, y + r))]
    p += [("L", (x2, y2 - r)), ("A", r, (x2 - r, y2)), ("L", (x + r, y2)), ("A", r, (x, y2 - r))]
    return p + [("L", (x, y + r)), ("A", r, (x + r, y))]


def fold_path(x2, y, cut, r):
    return [("M", (x2 - cut, y)), ("L", (x2, y + cut)), ("L", (x2 - cut + r, y + cut)), ("A", r, (x2 - cut, y + cut - r))]


def transform(path, f, scale=1):
    return [("A", q[1] * scale, f(q[2])) if q[0] == "A" else (q[0], f(q[1])) for q in path]


def points(path, step=24):
    """The path's outline, as points."""
    out, last = [], None
    for q in path:
        end = q[-1]
        if q[0] == "A":
            r = q[1]
            mx, my = (last[0] + end[0]) / 2, (last[1] + end[1]) / 2
            dx, dy = end[0] - last[0], end[1] - last[1]
            n = math.hypot(dx, dy)
            h = math.sqrt(max(0, r * r - n * n / 4))
            cx, cy = mx - dy / n * h, my + dx / n * h
            a0, a1 = math.atan2(last[1] - cy, last[0] - cx), math.atan2(end[1] - cy, end[0] - cx)
            a1 += 2 * math.pi if a1 < a0 else 0
            out += [(cx + r * math.cos(a0 + (a1 - a0) * t / step), cy + r * math.sin(a0 + (a1 - a0) * t / step)) for t in range(1, step)]
        out.append(end)
        last = end
    return out


def build():
    """The shapes, scaled to fill the 512 grid: [(kind, colour, path)], the line's thickness, and how they were moved."""
    tilt = lambda page: lambda p: rotate(p, page[5], centre(page))
    line = lambda l: [("M", (l[0], l[2])), ("L", (l[1], l[2]))]
    b, f = tilt(BACK), tilt(FRONT)
    shapes = [("fill", ORANGE, transform(page_path(*BACK[:5]), b))]
    shapes += [("line", INK, transform(line(l), b)) for l in BACK_LINES]
    shapes += [("fill", YELLOW, transform(page_path(*FRONT[:5], cut=FOLD), f))]
    shapes += [("fill", ORANGE, transform(fold_path(FRONT[0] + FRONT[2], FRONT[1], FOLD, FOLD_RADIUS), f))]
    shapes += [("line", INK, transform(line(l), f)) for l in FRONT_LINES]
    pts = [p for kind, _, path in shapes if kind == "fill" for p in points(path)]
    x0, x1 = min(p[0] for p in pts), max(p[0] for p in pts)
    y0, y1 = min(p[1] for p in pts), max(p[1] for p in pts)
    s = 512 / max(x1 - x0, y1 - y0)
    ox, oy = (512 - (x1 - x0) * s) / 2 - x0 * s, (512 - (y1 - y0) * s) / 2 - y0 * s
    move = lambda p: (p[0] * s + ox, p[1] * s + oy)
    return [(k, c, transform(p, move, s)) for k, c, p in shapes], LINE * s, (s, ox, oy)


def n(v):
    return f"{v:.1f}".rstrip("0").rstrip(".")


def svg_path(path, close=True):
    out = ""
    for q in path:
        out += f"A{n(q[1])} {n(q[1])} 0 0 1 {n(q[2][0])} {n(q[2][1])}" if q[0] == "A" else f"{q[0]}{n(q[1][0])} {n(q[1][1])}"
    return out + ("Z" if close else "")


def svg_body(shapes, width):
    out = ""
    for kind, colour, path in shapes:
        if kind == "fill":
            out += f'<path fill="{colour}" d="{svg_path(path)}"/>'
        else:
            out += f'<path d="{svg_path(path, False)}" fill="none" stroke="{colour}" stroke-linecap="round" stroke-width="{n(width)}"/>'
    return out


def picture(size):
    """The icon as a Pillow image with a transparent background."""
    from PIL import Image, ImageDraw

    shapes, width, _ = build()
    big = size * 8 if size <= 256 else size * 4
    k = big / 512
    im = Image.new("RGBA", (big, big), (0, 0, 0, 0))
    draw = ImageDraw.Draw(im)
    rgb = lambda c: tuple(int(c[i : i + 2], 16) for i in (1, 3, 5)) + (255,)
    for kind, colour, path in shapes:
        if kind == "fill":
            draw.polygon([(x * k, y * k) for x, y in points(path, 60)], fill=rgb(colour))
        else:
            (x0, y0), (x1, y1) = path[0][1], path[1][1]
            draw.line([(x0 * k, y0 * k), (x1 * k, y1 * k)], fill=rgb(colour), width=round(width * k))
            r = width * k / 2
            for x, y in ((x0, y0), (x1, y1)):
                draw.ellipse([x * k - r, y * k - r, x * k + r, y * k + r], fill=rgb(colour))
    # Average premultiplied, so that the edges don't darken.
    return im.convert("RGBa").resize((size, size), Image.BOX if size <= 256 else Image.LANCZOS).convert("RGBA")


def on_tile(tile, logo_at, logo_size):
    """Puts the icon on an app tile (dark, shaded from top to bottom), over whatever icon it had."""
    from PIL import Image

    im = Image.open(tile).convert("RGBA")
    px = im.load()
    for y in range(logo_at - 4, logo_at + logo_size + 4):
        row = px[logo_at - 20, y]
        for x in range(logo_at - 4, logo_at + logo_size + 4):
            px[x, y] = row
    logo = picture(logo_size)
    im.alpha_composite(logo, (logo_at, logo_at))
    return im


def main():
    shapes, width, (s, ox, oy) = build()
    if sys.argv[1:] == ["paths"]:
        print(svg_body(shapes, width).replace("/>", "/>\n"))
        print(f"scale {s:.5f}, moved by {ox:.3f}, {oy:.3f}; lines {width:.2f}")
        return
    from PIL import Image

    at = lambda *p: os.path.join(ROOT, *p)
    svg = f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">{svg_body(shapes, width)}</svg>\n'
    for p in ("server/internal/site/static/favicon.svg", "webui/public/favicon.svg"):
        open(at(p), "w").write(svg)
    for p, size in {"assets/icon-64.png": 64, "assets/icon-256.png": 256, "assets/icon-512.png": 512, "server/internal/mail/logo.png": 64,
                    "server/internal/site/static/apple-touch-icon.png": 256, "webui/public/apple-touch-icon.png": 256}.items():
        picture(size).save(at(p), optimize=True)
    ios = "clients/apple/App/Assets.xcassets/AppIcon.appiconset/AppIcon.png"
    on_tile(at(ios), 196, 633).convert("RGB").save(at(ios), optimize=True)
    mac = at("clients/apple/Mac/Assets.xcassets/AppIcon.appiconset")
    full = on_tile(os.path.join(mac, "icon_512x512@2x.png"), 258, 509)
    for size in (16, 32, 128, 256, 512):
        for k, name in ((1, f"icon_{size}x{size}.png"), (2, f"icon_{size}x{size}@2x.png")):
            full.convert("RGBa").resize((size * k, size * k), Image.LANCZOS).convert("RGBA").save(os.path.join(mac, name), optimize=True)


if __name__ == "__main__":
    main()
