"""Draws the installer's welcome-page sidebar (164x314, 24-bit BMP) from the
app icon. Re-run after changing assets/icon-512.png:
    python3 scripts/make-installer-art.py
Needs Pillow and a TrueType font (Ubuntu or DejaVu)."""
import os, sys
from PIL import Image, ImageDraw, ImageFilter, ImageFont

root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
W, H = 164, 314
img = Image.new("RGB", (W, H))
top, bottom = (0x2C, 0x27, 0x21), (0x14, 0x11, 0x0D)
draw = ImageDraw.Draw(img)
for y in range(H):
    t = y / (H - 1)
    draw.line([(0, y), (W, y)], fill=tuple(round(a + (b - a) * t) for a, b in zip(top, bottom)))

glow = Image.new("RGBA", (W, H), (0, 0, 0, 0))
ImageDraw.Draw(glow).ellipse((10, 20, 154, 164), fill=(0xFE, 0xA0, 0x01, 70))
img.paste(glow.filter(ImageFilter.GaussianBlur(28)), (0, 0), glow.filter(ImageFilter.GaussianBlur(28)))

icon = Image.open(os.path.join(root, "assets", "icon-512.png")).convert("RGBA").resize((88, 88), Image.LANCZOS)
img.paste(icon, ((W - 88) // 2, 48), icon)

def font(names, size):
    for n in names:
        for d in ("/usr/share/fonts/truetype/ubuntu", "/usr/share/fonts/truetype/dejavu"):
            p = os.path.join(d, n)
            if os.path.exists(p):
                return ImageFont.truetype(p, size)
    return ImageFont.load_default()

d = ImageDraw.Draw(img)
for text, f, y, color in [
    ("Cross Copy Paste", font(["Ubuntu-B.ttf", "DejaVuSans-Bold.ttf"], 17), 156, (0xF8, 0xF2, 0xE7)),
    ("Your clipboard,", font(["Ubuntu-R.ttf", "DejaVuSans.ttf"], 12), 184, (0xC9, 0xBE, 0xAC)),
    ("on every device", font(["Ubuntu-R.ttf", "DejaVuSans.ttf"], 12), 200, (0xC9, 0xBE, 0xAC)),
]:
    w = d.textlength(text, font=f)
    d.text(((W - w) / 2, y), text, font=f, fill=color)

out = os.path.join(root, "clients", "windows", "installer", "sidebar.bmp")
img.save(out)
print("wrote", out)
