"""学習したモデル（.pt）を、Goで読めるONNX形式に変換し、結果が変わらないことを確かめる。

例: python scripts/export_onnx.py --model /models/my-demo.pt --out /models/my-demo.onnx
"""

import argparse
import random
import sys
from pathlib import Path

import numpy as np
import onnxruntime
import torch
from torch import nn

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
sys.path.insert(0, str(Path(__file__).resolve().parent))
from app.detector import Detector, to_tensor  # noqa: E402
from make_synthetic import sample  # noqa: E402

SIDE = 320


class ForGo(nn.Module):
    """画像を受け取り、枠の位置（0〜320）と、種類ごとの確信度を返す。

    縮小する処理と、重なった枠をまとめる処理は含めない。どちらもGoで行う。
    """

    def __init__(self, model: nn.Module):
        super().__init__()
        self.backbone, self.head, self.coder = model.backbone, model.head, model.box_coder
        blank = torch.zeros(1, 3, SIDE, SIDE)
        images, _ = model.transform([blank[0]])
        # 候補の枠の位置は、画像の大きさが同じなら変わらないので、先に計算して持たせる
        self.register_buffer("anchors", model.anchor_generator(
            images, list(model.backbone(blank).values()))[0])

    def forward(self, image: torch.Tensor):
        output = self.head(list(self.backbone(image).values()))
        boxes = self.coder.decode_single(output["bbox_regression"][0], self.anchors)
        return boxes.clamp(0, SIDE), output["cls_logits"][0].softmax(-1)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--model", type=Path, required=True)
    p.add_argument("--out", type=Path, required=True)
    args = p.parse_args()

    detector = Detector(args.model)
    with torch.no_grad():
        model = ForGo(detector.model).eval()
    example = torch.zeros(1, 3, SIDE, SIDE)
    torch.onnx.export(model, (example,), str(args.out), dynamo=True, external_data=False,
                      input_names=["image"], output_names=["boxes", "scores"], verbose=False)

    # 変換の前後で、同じ画像に同じ結果を返すか
    session = onnxruntime.InferenceSession(str(args.out), providers=["CPUExecutionProvider"])
    worst = [0.0, 0.0]
    for seed in range(20):
        image, _ = sample(random.Random(80000 + seed), [["D00", "D10", "D20", "D40"][seed % 4]])
        x = (to_tensor(image)[None] - 0.5) / 0.5
        with torch.inference_mode():
            before = model(x)
        after = session.run(None, {"image": x.numpy()})
        for i in range(2):
            worst[i] = max(worst[i], float(np.abs(before[i].numpy() - after[i]).max()))
    print(f"変換の前後の差（20枚の最大）: 枠 {worst[0]:.6f}ピクセル、確信度 {worst[1]:.6f}")
    if worst[0] > 0.1 or worst[1] > 0.001:
        args.out.unlink()
        sys.exit("変換の前後で結果が変わりました。このモデルは使わないでください")
    print(f"保存しました: {args.out}（{args.out.stat().st_size / 1e6:.1f}MB）")


if __name__ == "__main__":
    main()
