"""損傷検出モデルの作成・読込・推論。"""

from pathlib import Path

import torch
from PIL import Image
from torchvision.models import MobileNet_V3_Large_Weights
from torchvision.models.detection import ssdlite320_mobilenet_v3_large
from torchvision.transforms.functional import pil_to_tensor

from .labels import CODES, NAMES

# これ以上なら「検出」、CANDIDATE以上DETECT未満なら「判定できない（要確認）」
DETECT_THRESHOLD = 0.5
CANDIDATE_THRESHOLD = 0.3


def build_model() -> torch.nn.Module:
    return ssdlite320_mobilenet_v3_large(
        weights=None, weights_backbone=None, num_classes=len(CODES)
    )


def load_pretrained_backbone(model: torch.nn.Module, state: dict | None = None) -> int:
    """画像分類で学習済みの重みを、特徴を取り出す前半13層に写す（転移学習）。

    後半は軽量化のため層の大きさが異なるので、道路画像で一から学習する。
    """
    if state is None:
        state = MobileNet_V3_Large_Weights.IMAGENET1K_V2.get_state_dict(check_hash=True)
    target = model.backbone.features[0]
    front = {
        key.removeprefix("features."): value
        for key, value in state.items()
        if key.startswith("features.") and int(key.split(".")[1]) < 13
    }
    result = target.load_state_dict(front, strict=False)
    if result.unexpected_keys or any(int(k.split(".")[0]) < 13 for k in result.missing_keys):
        raise RuntimeError("学習済みの重みとモデルの構造が合いません")
    return len(front)


def to_tensor(image: Image.Image) -> torch.Tensor:
    return pil_to_tensor(image.convert("RGB")).float() / 255


class Detector:
    def __init__(self, weights_path: str | Path):
        saved = torch.load(weights_path, map_location="cpu", weights_only=True)
        self.version: str = saved["version"]
        self.model = build_model()
        self.model.load_state_dict(saved["state_dict"])
        self.model.eval()

    @torch.inference_mode()
    def detect(self, image: Image.Image) -> list[dict]:
        output = self.model([to_tensor(image)])[0]
        results = []
        for box, label, score in zip(output["boxes"], output["labels"], output["scores"]):
            if score < CANDIDATE_THRESHOLD:
                continue
            code = CODES[int(label)]
            results.append(
                {
                    "code": code,
                    "name": NAMES[code],
                    "score": round(float(score), 3),
                    "box": [round(float(v), 1) for v in box],
                }
            )
        return results


def judge(detections: list[dict]) -> str:
    """画像全体の判定。確信度が中途半端なものは人に回す。"""
    if any(d["score"] >= DETECT_THRESHOLD for d in detections):
        return "detected"
    return "uncertain" if detections else "not_found"
