"""RDD2022の日本の画像（約1GB、CC BY-SA 4.0）を取得して展開する。"""

import sys
import zipfile
from pathlib import Path

import requests

URL = ("https://bigdatacup.s3.ap-northeast-1.amazonaws.com/2022/CRDDC2022/RDD2022/"
       "Country_Specific_Data_CRDDC2022/RDD2022_Japan.zip")
ROOT = Path("/data/RDD2022")


def main():
    ROOT.mkdir(parents=True, exist_ok=True)
    archive = ROOT / "RDD2022_Japan.zip"
    if not archive.exists():
        partial = archive.with_suffix(".part")
        with requests.get(URL, stream=True, timeout=60) as r:
            r.raise_for_status()
            total, done, shown = int(r.headers.get("Content-Length", 0)), 0, -1
            with open(partial, "wb") as f:
                for chunk in r.iter_content(1 << 20):
                    f.write(chunk)
                    done += len(chunk)
                    if total and done * 10 // total > shown:
                        shown = done * 10 // total
                        print(f"{shown * 10}%", flush=True)
        if total and done != total:
            sys.exit("途中で切れました。もう一度実行してください")
        partial.rename(archive)
    with zipfile.ZipFile(archive) as z:
        z.extractall(ROOT)
    found = sorted(ROOT.glob("**/train/annotations/xmls"))
    if not found:
        sys.exit("展開しましたが、想定した train/annotations/xmls がありません")
    print("学習時の --data に指定する場所:", found[0].parents[2])


if __name__ == "__main__":
    main()
