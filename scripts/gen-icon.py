"""Generate Lumen's Go Gopher app icon (PNG + multi-size ICO).

The mark mirrors logo.go: cyan Gopher head, ears, eyes, muzzle and buck teeth on
a dark rounded-square badge so it stays recognizable in the taskbar at 16px.
"""
from pathlib import Path

from PIL import Image, ImageDraw


S = 4096          # supersampled canvas
M = 1024          # final master size

def px(v):
    return int(round(v * S))

def ellipse(d, cx, cy, rx, ry, fill):
    d.ellipse([px(cx - rx), px(cy - ry), px(cx + rx), px(cy + ry)], fill=fill)

def rrect(d, x, y, w, h, r, fill):
    d.rounded_rectangle([px(x), px(y), px(x + w), px(y + h)], radius=px(r), fill=fill)

def main():
    img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)

    # Badge: white rounded square with a soft grey rim, so the Go cyan stays
    # readable on both light and dark taskbars.
    rrect(d, 0.02, 0.02, 0.96, 0.96, 0.22, (255, 255, 255, 255))
    rrect(d, 0.02, 0.02, 0.96, 0.96, 0.22, (205, 213, 224, 255))
    rrect(d, 0.035, 0.035, 0.93, 0.93, 0.21, (255, 255, 255, 255))

    cyan = (0, 173, 216, 255)
    cyan_dark = (0, 137, 170, 255)
    cream = (255, 232, 207, 255)
    dark = (11, 42, 51, 255)
    white = (255, 255, 255, 255)

    # Coordinates in the 0..1 square (same proportions as logo.go).
    ears_y = 0.335
    ellipse(d, 0.305, ears_y, 0.078, 0.078, cyan_dark)
    ellipse(d, 0.695, ears_y, 0.078, 0.078, cyan_dark)
    ellipse(d, 0.500, 0.545, 0.230, 0.205, cyan)
    ellipse(d, 0.500, 0.632, 0.120, 0.083, cream)

    ellipse(d, 0.400, 0.498, 0.063, 0.070, white)
    ellipse(d, 0.600, 0.498, 0.063, 0.070, white)
    ellipse(d, 0.400, 0.505, 0.030, 0.034, dark)
    ellipse(d, 0.600, 0.505, 0.030, 0.034, dark)
    ellipse(d, 0.388, 0.491, 0.010, 0.010, white)
    ellipse(d, 0.588, 0.491, 0.010, 0.010, white)

    ellipse(d, 0.500, 0.598, 0.025, 0.019, dark)
    # Buck teeth.
    rrect(d, 0.481, 0.632, 0.015, 0.042, 0.005, white)
    rrect(d, 0.504, 0.632, 0.015, 0.042, 0.005, white)

    master = img.resize((M, M), Image.LANCZOS)
    assets = Path(__file__).resolve().parent.parent / "internal" / "app" / "assets"
    master.save(assets / "icon.png")


    # ICO: let Pillow downsample the master for each frame.
    master.save(
        str(assets / "icon.ico"),
        format="ICO",
        sizes=[(256, 256), (128, 128), (64, 64), (48, 48), (32, 32), (24, 24), (16, 16)],
    )
    print("icon.png and icon.ico written")

if __name__ == "__main__":
    main()
