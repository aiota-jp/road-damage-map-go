"""動作確認用の合成画像を、RDD2022と同じ形（JPEG＋PASCAL VOC XML）で作る。

実際の道路写真ではないので、これで学習したモデルは実写の評価には使えない。
"""

import argparse
import math
import random
from pathlib import Path
from xml.etree import ElementTree as ET

import numpy as np
from PIL import Image, ImageDraw, ImageFilter

SIZE = 320


def road(rng: random.Random) -> Image.Image:
    g = np.random.default_rng(rng.randrange(2**32))
    base = rng.randint(95, 150)
    fine = g.normal(0, 9, (SIZE, SIZE))
    coarse = np.asarray(
        Image.fromarray(g.integers(0, 255, (9, 9), dtype=np.uint8)).resize((SIZE, SIZE), 3)
    )
    gray = np.clip(base + fine + (coarse.astype(float) - 128) * 0.12, 0, 255)
    image = Image.fromarray(gray.astype(np.uint8)).convert("RGB")
    if rng.random() < 0.4:  # 白線は損傷ではないことを学ばせる
        x = rng.randint(10, SIZE - 30)
        ImageDraw.Draw(image).rectangle([x, 0, x + rng.randint(8, 16), SIZE], fill=(215,) * 3)
    return image


def crack(rng, start, angle, length):
    points, (x, y) = [start], start
    for _ in range(int(length / 8)):
        a = angle + rng.uniform(-0.6, 0.6)
        x, y = x + 8 * math.cos(a), y + 8 * math.sin(a)
        points.append((x, y))
    return points


def draw_damage(rng, layer, code):
    draw = ImageDraw.Draw(layer)
    dark = rng.randint(150, 235)
    if code in ("D00", "D10"):
        length, width = rng.randint(120, 230), rng.randint(2, 5)
        along, across = rng.randint(10, SIZE - length - 10), rng.randint(40, SIZE - 40)
        if code == "D00":
            points = crack(rng, (across, along), math.pi / 2, length)
        else:
            points = crack(rng, (along, across), 0, length)
        draw.line(points, fill=dark, width=width, joint="curve")
    elif code == "D20":
        w, h = rng.randint(80, 140), rng.randint(80, 140)
        x0, y0 = rng.randint(8, SIZE - w - 8), rng.randint(8, SIZE - h - 8)
        n = 5
        grid = [[(x0 + w * i / n + rng.uniform(-7, 7), y0 + h * j / n + rng.uniform(-7, 7))
                 for i in range(n + 1)] for j in range(n + 1)]
        for j in range(n + 1):
            for i in range(n + 1):
                if i < n:
                    draw.line([grid[j][i], grid[j][i + 1]], fill=dark, width=2)
                if j < n:
                    draw.line([grid[j][i], grid[j + 1][i]], fill=dark, width=2)
    else:
        rx, ry = rng.randint(22, 50), rng.randint(16, 36)
        cx, cy = rng.randint(rx + 10, SIZE - rx - 10), rng.randint(ry + 10, SIZE - ry - 10)
        shape = [(cx + rx * r * math.cos(t), cy + ry * r * math.sin(t))
                 for t in [k * math.pi / 9 for k in range(18)] for r in [rng.uniform(0.82, 1.08)]]
        draw.polygon(shape, fill=dark)


def overlaps(a, b):
    return a[0] < b[2] and b[0] < a[2] and a[1] < b[3] and b[1] < a[3]


def sample(rng: random.Random, codes: list[str] | None = None):
    image, boxes = road(rng), []
    if codes is None:
        codes = rng.choices(["D00", "D10", "D20", "D40"], k=rng.choice([0, 1, 1, 1, 2, 2]))
    for code in codes:
        for _ in range(20):
            layer = Image.new("L", (SIZE, SIZE))
            draw_damage(rng, layer, code)
            box = layer.getbbox()
            if not any(overlaps(box, b) for _, b in boxes):
                break
        else:
            continue
        image.paste((28, 27, 26), mask=layer.filter(ImageFilter.GaussianBlur(0.7)))
        boxes.append((code, box))
    return image, boxes


def save(image, boxes, root: Path, stem: str) -> None:
    images, xmls = root / "train/images", root / "train/annotations/xmls"
    images.mkdir(parents=True, exist_ok=True)
    xmls.mkdir(parents=True, exist_ok=True)
    image.save(images / f"{stem}.jpg", quality=90)
    tree = ET.Element("annotation")
    ET.SubElement(tree, "filename").text = f"{stem}.jpg"
    for code, box in boxes:
        obj = ET.SubElement(tree, "object")
        ET.SubElement(obj, "name").text = code
        node = ET.SubElement(obj, "bndbox")
        for key, value in zip(("xmin", "ymin", "xmax", "ymax"), box):
            ET.SubElement(node, key).text = str(value)
    ET.ElementTree(tree).write(xmls / f"{stem}.xml", encoding="utf-8")


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--out", type=Path, default=Path("/data/synthetic"))
    p.add_argument("--count", type=int, default=1000)
    p.add_argument("--seed", type=int, default=1)
    args = p.parse_args()
    rng = random.Random(args.seed)
    for i in range(args.count):
        save(*sample(rng), args.out, f"synthetic_{i:05d}")
    print(f"{args.count}枚を {args.out} に作成しました")
