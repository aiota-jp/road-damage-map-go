"""学習に使っていない合成画像（テストデータ）で、見逃しと誤検出を数える。

例: python scripts/test_model.py --model /models/my-demo.pt
"""

import argparse
import random
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
sys.path.insert(0, str(Path(__file__).resolve().parent))
from app.detector import CANDIDATE_THRESHOLD, DETECT_THRESHOLD, Detector  # noqa: E402
from app.labels import NAMES  # noqa: E402
from make_synthetic import sample  # noqa: E402


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--model", type=Path, default=Path("/models/demo.pt"))
    p.add_argument("--count", type=int, default=100, help="種類ごとの枚数")
    args = p.parse_args()
    if not args.model.is_file():
        sys.exit(f"モデルが見つかりません: {args.model}")
    detector, spent = Detector(args.model), 0.0

    def detect(seed: int, codes: list[str]) -> list[dict]:
        nonlocal spent
        image, _ = sample(random.Random(seed), codes)
        started = time.perf_counter()
        found = detector.detect(image)
        spent += time.perf_counter() - started
        return found

    print(f"モデル: {detector.version}　テストデータ: 種類ごとに{args.count}枚\n")
    print(f"| 種類 | 確信度{DETECT_THRESHOLD}以上 | 確信度{CANDIDATE_THRESHOLD}以上 |")
    print("|---|---|---|")
    for code, name in NAMES.items():
        # 学習データとは別の乱数を使うので、同じ画像は入らない
        scores = [max((d["score"] for d in detect(50000 + i, [code]) if d["code"] == code), default=0)
                  for i in range(args.count)]
        strong = sum(s >= DETECT_THRESHOLD for s in scores)
        print(f"| {name} | {strong}枚 | {sum(s > 0 for s in scores)}枚 |")
    clean = [max((d["score"] for d in detect(60000 + i, [])), default=0) for i in range(args.count)]
    print(f"| 損傷なしでの誤検出 | {sum(s >= DETECT_THRESHOLD for s in clean)}枚 | {sum(s > 0 for s in clean)}枚 |")
    print(f"\n1枚あたりの解析時間: {spent / (args.count * 5) * 1000:.0f}ミリ秒（CPU）")


if __name__ == "__main__":
    main()
