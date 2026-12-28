# 道路損傷マップ Go言語版（road-damage-map-go）

道路の写真から損傷の候補を検出し、地図と履歴に残すアプリです。学習はPython（PyTorch、Google Colab）、推論とAPIはGo（ONNX Runtime）で行い、Docker Desktopで動きます。

> 学習・デモ用です。付属のモデルは合成画像だけで学習しており、実際の道路写真は正しく検出できません。道路の安全性も判定できません。ログイン機能がないので、自分のPCだけで使ってください。

Python版は、[road-damage-map](https://github.com/aiota-jp/road-damage-map) にあります。

## 起動

`01_起動と動作検証.bat` を実行し、<http://localhost:8089> を開きます。コマンドで行う場合は、次のとおりです。

```powershell
if (-not (Test-Path .env)) { Copy-Item .env.example .env }
docker compose up -d --build --wait
docker compose run --rm --build test
docker compose exec api verify
```

## 構成

| 場所 | 内容 |
|---|---|
| `api/cmd` | 実行ファイルの入口。`server`（API）と `verify`（動作検証） |
| `api/internal` | APIの受付、写真の管理、検出、保存、説明 |
| `web` | TypeScriptの画面とnginx |
| `db/init.sql` | テーブル定義（初回起動時だけ実行） |
| `train` | 学習とONNXへの変換（Python）。Google Colabで使う |
| `colab` | 学習用のノートブック |
| `models/demo.onnx` | 合成画像だけで学習したデモ用モデル |
| `samples` | 見本の写真（合成画像）。`miss_` で始まる1枚は、デモ用モデルが見逃す例 |
| `photos` | 自分の写真を入れるフォルダー（Gitには登録しない） |

## 外部データの条件

- RDD2022の画像：CC BY-SA 4.0
- 地理院タイル：出典の表示が必要
