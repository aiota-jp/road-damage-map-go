/** 選んだ記録の写真・検出枠・確認・質問。 */

import { api, type Analysis } from "./api";
import { all, el, make, run } from "./dom";
import { DETECT_THRESHOLD, REVIEW, VERDICT, percent } from "./labels";

const canvas = el<HTMLCanvasElement>("#picture");
const askForm = el<HTMLFormElement>("#ask");
let current: Analysis | undefined;

function draw(record: Analysis, bitmap: ImageBitmap): void {
  canvas.width = bitmap.width;
  canvas.height = bitmap.height;
  const g = canvas.getContext("2d")!;
  g.drawImage(bitmap, 0, 0);
  // 表示用の写真は縮小されていることがあるので、枠の位置も合わせる
  const sx = bitmap.width / record.width;
  const sy = bitmap.height / record.height;
  const unit = Math.max(bitmap.width / 400, 1);
  g.lineWidth = 2.5 * unit;
  g.font = `bold ${13 * unit}px sans-serif`;
  g.textBaseline = "top";
  for (const { box, name, score } of record.detections) {
    const [x0, y0, x1, y1] = [box[0] * sx, box[1] * sy, box[2] * sx, box[3] * sy];
    const label = `${name} ${percent(score)}`;
    g.strokeStyle = g.fillStyle = score >= DETECT_THRESHOLD ? "#c2410c" : "#a16207";
    g.strokeRect(x0, y0, x1 - x0, y1 - y0);
    const width = g.measureText(label).width + 8 * unit;
    const x = Math.max(0, Math.min(x0, bitmap.width - width));
    const y = Math.max(0, y0 - 18 * unit);
    g.fillRect(x, y, width, 18 * unit);
    g.fillStyle = "#fff";
    g.fillText(label, x + 4 * unit, y + 2 * unit);
  }
  const found = record.detections.map((d) => `${d.name} ${percent(d.score)}`).join("、");
  canvas.setAttribute("aria-label", `${record.file_name}。${found || "候補なし"}`);
  canvas.hidden = false;
}

async function showPicture(record: Analysis): Promise<void> {
  canvas.hidden = true;
  const note = el("#no-picture");
  if (record.photo_name === null) {
    note.textContent = "この記録は、写真を残す前の版で解析したため、写真がありません。";
    return;
  }
  note.textContent = "写真を読み込んでいます…";
  let text = "";
  try {
    const bitmap = await api.picture(record.id);
    if (current?.id !== record.id) return;
    draw(record, bitmap);
  } catch (error) {
    text = error instanceof Error ? error.message : "写真を表示できません。";
  }
  if (current?.id === record.id) note.textContent = text;
}

export function showDetail(record: Analysis | undefined): void {
  const changed = record?.id !== current?.id;
  current = record;
  el("#detail").hidden = !record;
  if (!record) return;
  el("#verdict").textContent = `${VERDICT[record.verdict]}（確認状況：${REVIEW[record.review]}）`;
  el("#detections").replaceChildren(
    ...record.detections.map((d) => make("li", `${d.name}（${d.code}）　確信度 ${percent(d.score)}`)),
  );
  el("#place").textContent =
    `${record.file_name}　／　` +
    (record.latitude === null ? "場所なし" : `緯度 ${record.latitude}、経度 ${record.longitude}`);
  all("[data-review]").forEach((b) =>
    b.setAttribute("aria-pressed", String(b.dataset.review === record.review)));
  if (!changed) return;
  el("#answers").replaceChildren();
  askForm.reset();
  void showPicture(record);
}

export function setupDetail(onUpdate: (r: Analysis) => void, onRemove: (r: Analysis) => void): void {
  all("[data-review]").forEach((button) =>
    button.addEventListener("click", () => {
      const target = current;
      if (!target) return;
      void run("保存しています…", async () => {
        onUpdate(await api.review(target.id, button.dataset.review as Analysis["review"]));
        return "確認結果を保存しました。";
      });
    }));

  el("#delete-record").addEventListener("click", () => {
    const target = current;
    if (!target || !confirm("この記録を削除しますか？ 写真は残ります。")) return;
    void run("削除しています…", async () => {
      await api.remove(target.id);
      onRemove(target);
      return "記録を削除しました。";
    });
  });

  askForm.addEventListener("submit", (event) => {
    event.preventDefault();
    const target = current;
    if (!target) return;
    const question = String(new FormData(askForm).get("question"));
    void run("回答を作成しています…", async () => {
      const { answer } = await api.ask(target.id, question);
      el("#answers").append(make("p", question, "question"), make("p", answer));
      askForm.reset();
      return "";
    });
  });
}
