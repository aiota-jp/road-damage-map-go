"""損傷検出モデルの学習と評価（AP50）。

例: python scripts/train.py --data /data/RDD2022/Japan --out /models/japan.pt --limit 1000 --pretrained
"""

import argparse
import random
import sys
import time
from pathlib import Path
from xml.etree import ElementTree as ET

import numpy as np
import torch
from PIL import Image
from torch.utils.data import DataLoader, Dataset
from torchvision.ops import box_iou

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from app.detector import build_model, load_pretrained_backbone, to_tensor  # noqa: E402
from app.labels import CODE_TO_ID, CODES, NAMES  # noqa: E402


class RoadDamage(Dataset):
    def __init__(self, items, augment=False):
        self.items, self.augment = items, augment

    def __len__(self):
        return len(self.items)

    def __getitem__(self, index):
        image_path, boxes, labels = self.items[index]
        with Image.open(image_path) as im:
            image = to_tensor(im)
        boxes = torch.tensor(boxes, dtype=torch.float32).reshape(-1, 4)
        if self.augment:
            image = (image * random.uniform(0.75, 1.25)).clamp(0, 1)
            if random.random() < 0.5:  # 左右反転しても縦ひび・横ひびの区別は変わらない
                image = image.flip(-1)
                boxes[:, [0, 2]] = image.shape[-1] - boxes[:, [2, 0]]
        return image, {"boxes": boxes, "labels": torch.tensor(labels, dtype=torch.int64)}


def load_items(root: Path):
    """RDD2022の train/images と train/annotations/xmls を読む。対象外のコードは無視する。"""
    items = []
    for xml in sorted((root / "train/annotations/xmls").glob("*.xml")):
        image = root / "train/images" / f"{xml.stem}.jpg"
        if not image.exists():
            continue
        boxes, labels = [], []
        for obj in ET.parse(xml).getroot().iter("object"):
            code = obj.findtext("name")
            node = obj.find("bndbox")
            if code not in CODE_TO_ID or node is None:
                continue
            box = [float(node.findtext(k)) for k in ("xmin", "ymin", "xmax", "ymax")]
            if box[2] > box[0] and box[3] > box[1]:
                boxes.append(box)
                labels.append(CODE_TO_ID[code])
        items.append((image, boxes, labels))
    if not items:
        sys.exit(f"学習データが見つかりません: {root}/train/images と train/annotations/xmls を確認してください")
    return items


def collate(batch):
    return tuple(zip(*batch))


@torch.inference_mode()
def evaluate(model, items, iou_threshold=0.5) -> dict[str, float | None]:
    """種類ごとのAP50。正解が1件もない種類はNone。"""
    model.eval()
    found = {i: [] for i in CODE_TO_ID.values()}
    totals = dict.fromkeys(CODE_TO_ID.values(), 0)
    for image, target in RoadDamage(items):
        output = model([image])[0]
        for c in found:
            truth = target["boxes"][target["labels"] == c]
            totals[c] += len(truth)
            mask = output["labels"] == c
            boxes, scores = output["boxes"][mask], output["scores"][mask]
            used = set()
            for box, score in zip(boxes, scores):  # スコアの高い順に並んでいる
                hit = False
                if len(truth):
                    iou, best = box_iou(box[None], truth)[0].max(0)
                    hit = bool(iou >= iou_threshold) and int(best) not in used
                    if hit:
                        used.add(int(best))
                found[c].append((float(score), hit))
    result = {}
    for c, rows in found.items():
        if totals[c] == 0:
            result[CODES[c]] = None
            continue
        hits = np.array([h for _, h in sorted(rows, key=lambda r: -r[0])], dtype=float)
        tp = np.cumsum(hits)
        precision = tp / np.arange(1, len(hits) + 1)
        envelope = np.maximum.accumulate(precision[::-1])[::-1]
        result[CODES[c]] = float((envelope * hits).sum() / totals[c])
    return result


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--data", type=Path, required=True)
    p.add_argument("--out", type=Path, required=True)
    p.add_argument("--epochs", type=int, default=10)
    p.add_argument("--batch", type=int, default=16)
    p.add_argument("--lr", type=float, default=1e-3)
    p.add_argument("--limit", type=int, help="使う画像の最大枚数")
    p.add_argument("--pretrained", action="store_true", help="学習済みの土台を使う（初回に重みを取得）")
    p.add_argument("--workers", type=int, help="画像を並列に読み込む数（省略時はGPUなら4、CPUなら0）")
    p.add_argument("--seed", type=int, default=1)
    args = p.parse_args()

    random.seed(args.seed)
    torch.manual_seed(args.seed)
    items = load_items(args.data)
    random.shuffle(items)
    items = items[: args.limit]
    split = max(1, len(items) // 5)
    valid, train = items[:split], items[split:]
    if len(train) < 2:
        sys.exit("学習に使える画像が少なすぎます")
    batch = min(args.batch, len(train))
    device = "cuda" if torch.cuda.is_available() else "cpu"
    workers = args.workers if args.workers is not None else (4 if device == "cuda" else 0)
    name = f"GPU（{torch.cuda.get_device_name()}）" if device == "cuda" else "CPU"
    print(f"学習{len(train)}枚、検証{len(valid)}枚、実行装置={name}", flush=True)

    loader = DataLoader(RoadDamage(train, augment=True), batch, shuffle=True,
                        drop_last=True, collate_fn=collate, num_workers=workers,
                        persistent_workers=workers > 0)
    model = build_model()
    if args.pretrained:
        load_pretrained_backbone(model)
    model.to(device)
    optimizer = torch.optim.AdamW(model.parameters(), lr=args.lr, weight_decay=1e-4)
    schedule = torch.optim.lr_scheduler.OneCycleLR(
        optimizer, args.lr, total_steps=args.epochs * len(loader))
    training_started = time.time()
    for epoch in range(1, args.epochs + 1):
        model.train()
        started, total = time.time(), 0.0
        for images, targets in loader:
            losses = model([i.to(device) for i in images],
                           [{k: v.to(device) for k, v in t.items()} for t in targets])
            loss = sum(losses.values())
            optimizer.zero_grad()
            loss.backward()
            torch.nn.utils.clip_grad_norm_(model.parameters(), 5)
            optimizer.step()
            schedule.step()
            total += loss.item()
        print(f"epoch {epoch}/{args.epochs} loss={total / len(loader):.3f} "
              f"{time.time() - started:.0f}秒", flush=True)

    minutes, seconds = divmod(round(time.time() - training_started), 60)
    print(f"学習にかかった時間: {minutes}分{seconds}秒")

    model.cpu()
    scores = evaluate(model, valid)
    for code, ap in scores.items():
        print(f"{code} {NAMES[code]} AP50={'正解データなし' if ap is None else f'{ap:.3f}'}")
    known = [v for v in scores.values() if v is not None]
    if known:
        print(f"mAP50={sum(known) / len(known):.3f}")
    args.out.parent.mkdir(parents=True, exist_ok=True)
    torch.save({"version": args.out.stem, "state_dict": model.state_dict()}, args.out)
    print(f"保存しました: {args.out}")


if __name__ == "__main__":
    main()
