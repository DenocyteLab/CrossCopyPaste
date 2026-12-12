"""Draws the Mac disk image's art, in clients/apple/DiskImage: its own icon
(VolumeIcon.svg and .icns: the two pages rising out of a box, as on the
Windows installer, drawn the way Mac icons are), and the window's background
(background.png and @2x: the arrow and the words; Finder draws the icons).
Re-run after changing the icon (scripts/icon.py) or the words:
    python3 scripts/make-dmg-art.py FONT_DIR
FONT_DIR holds Inter-Regular.ttf and Inter-SemiBold.ttf (Inter, under the SIL
Open Font License, from github.com/rsms/inter), only for drawing the words.
Needs rsvg-convert (librsvg).

The background is taller than the window shows, in the same colour, so that
however Finder counts the title bar, the window never shows past its end.
All the words sit at the top, above the icons: Finder's tab, path and status
bars (View menu) are each person's own setting, in every window, and when
they're on they take about 120 points off the bottom of what the window shows.
Where the icons go is in clients/apple/DiskImage/layout.json: the two must
agree."""
import os, struct, subprocess, sys, tempfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import icon  # noqa: E402  the app icon's shapes

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT = os.path.join(ROOT, "clients", "apple", "DiskImage")
W, H = 600, 440  # the window shows 600x380 of it, or 600x288 with all of Finder's bars on
APP_AT, APPLICATIONS_AT = (150, 176), (450, 176)  # the icons' centres (layout.json)


def pages():
    shapes, width, _ = icon.build()
    return icon.svg_body(shapes, width)


def volume_icon():
    """On a 1024 grid: a shadow, the inside of the box, the pages (the app icon,
    on its 512 grid), then the box's front over their lower edge."""
    return (
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024"><defs>'
        '<linearGradient id="front" x1="0" y1="0" x2="0" y2="1">'
        '<stop offset="0" stop-color="#FCD34D"/><stop offset=".55" stop-color="#F5A30B"/><stop offset="1" stop-color="#D97706"/></linearGradient>'
        '<linearGradient id="inside" x1="0" y1="0" x2="0" y2="1">'
        '<stop offset="0" stop-color="#5E2B07"/><stop offset="1" stop-color="#8F440B"/></linearGradient>'
        '<filter id="soft" x="-30%" y="-200%" width="160%" height="500%"><feGaussianBlur stdDeviation="20"/></filter></defs>'
        '<ellipse cx="512" cy="920" rx="344" ry="36" fill="#000000" opacity=".30" filter="url(#soft)"/>'
        '<path d="M248 408H776L864 512H160Z" fill="url(#inside)"/>'
        f'<g transform="translate(320 112) scale(0.75)">{pages()}</g>'
        '<path d="M160 512H864L828 852Q824 900 776 900H248Q200 900 196 852Z" fill="url(#front)"/>'
        '<path d="M164 512H860" stroke="#FFE7A8" stroke-width="12" stroke-linecap="round" opacity=".85"/>'
        "</svg>\n"
    )


def background():
    """The window's picture, on a 600x440 grid: light, since Finder writes the
    icons' names in dark text over a picture, in Dark Mode too."""
    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{H}" viewBox="0 0 {W} {H}"><defs>'
        '<radialGradient id="glow" gradientUnits="userSpaceOnUse" cx="510" cy="0" r="420" gradientTransform="translate(510 0) scale(1 0.619) translate(-510 0)">'
        '<stop offset="0" stop-color="#FEA001" stop-opacity=".16"/><stop offset=".7" stop-color="#FEA001" stop-opacity="0"/></radialGradient>'
        '<radialGradient id="warm" gradientUnits="userSpaceOnUse" cx="0" cy="380" r="360" gradientTransform="translate(0 380) scale(1 0.667) translate(0 -380)">'
        '<stop offset="0" stop-color="#FEE27B" stop-opacity=".22"/><stop offset=".7" stop-color="#FEE27B" stop-opacity="0"/></radialGradient>'
        '<linearGradient id="arrow" gradientUnits="userSpaceOnUse" x1="238" y1="0" x2="356" y2="0">'
        '<stop offset="0" stop-color="#FEA001"/><stop offset="1" stop-color="#F26B0F"/></linearGradient></defs>'
        f'<rect width="{W}" height="{H}" fill="#FBF7F0"/>'
        f'<rect width="{W}" height="{H}" fill="url(#glow)"/><rect width="{W}" height="{H}" fill="url(#warm)"/>'
        '<text x="300" y="50" text-anchor="middle" font-family="Inter" font-weight="600" font-size="17" fill="#2A2117">'
        "Drag Cross Copy Paste onto Applications</text>"
        '<path d="M238 180C270 150 326 150 354 176" fill="none" stroke="url(#arrow)" stroke-width="6" stroke-linecap="round"/>'
        '<path d="M338 178L356 178L352 160" fill="none" stroke="#F26B0F" stroke-width="6" stroke-linecap="round" stroke-linejoin="round"/>'
        '<text x="300" y="76" text-anchor="middle" font-family="Inter" font-size="13" fill="#6B5E4B">'
        "Then open it from Applications. Its icon appears in the menu bar.</text>"
        "</svg>\n"
    )


def render(svg_path, out, width, height, env=None):
    subprocess.run(["rsvg-convert", "-w", str(width), "-h", str(height), "-o", out, svg_path], check=True, env=env)


def icns(pngs):
    """An .icns from PNGs by pixel size: each kind of entry Finder looks for."""
    kinds = [("icp4", 16), ("ic11", 32), ("icp5", 32), ("ic12", 64), ("ic07", 128),
             ("ic13", 256), ("ic08", 256), ("ic14", 512), ("ic09", 512), ("ic10", 1024)]
    body = b""
    for kind, size in kinds:
        data = open(pngs[size], "rb").read()
        body += kind.encode() + struct.pack(">I", len(data) + 8) + data
    return b"icns" + struct.pack(">I", len(body) + 8) + body


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    fonts = os.path.abspath(sys.argv[1])
    for name in ("Inter-Regular.ttf", "Inter-SemiBold.ttf"):
        if not os.path.exists(os.path.join(fonts, name)):
            sys.exit(f"No {name} in {fonts}.")
    os.makedirs(OUT, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        # The icon.
        svg = os.path.join(OUT, "VolumeIcon.svg")
        open(svg, "w").write(volume_icon())
        pngs = {}
        for size in (16, 32, 64, 128, 256, 512, 1024):
            pngs[size] = os.path.join(tmp, f"{size}.png")
            render(svg, pngs[size], size, size)
        open(os.path.join(OUT, "VolumeIcon.icns"), "wb").write(icns(pngs))
        # The background, with Inter and no other font.
        conf = os.path.join(tmp, "fonts.conf")
        open(conf, "w").write(f'<?xml version="1.0"?><fontconfig><dir>{fonts}</dir><cachedir>{tmp}/cache</cachedir></fontconfig>\n')
        env = dict(os.environ, FONTCONFIG_FILE=conf)
        bg = os.path.join(tmp, "background.svg")
        open(bg, "w").write(background())
        render(bg, os.path.join(OUT, "background.png"), W, H, env)
        render(bg, os.path.join(OUT, "background@2x.png"), W * 2, H * 2, env)
    print("wrote", OUT)


if __name__ == "__main__":
    main()
