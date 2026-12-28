import "./style.css";
import { api, photoUrl, thumbnailUrl, type Analysis, type Library, type Photo, type Position, type Source } from "./api";
import { setupDetail, showDetail } from "./detail";
import { all, el, make, run } from "./dom";
import { REVIEW, VERDICT } from "./labels";
import { placeMap, recordMap } from "./maps";

type Mode = "map" | "number" | "none";
type View = "analyze" | "records";

const MAX_MB = 10;
let library: Library = { samples: [], photos: [], skipped: [] };
let records: Analysis[] = [];
let view: View = "analyze";
let selected: Analysis | undefined;

// 「解析する」画面で選んでいる内容
let source: Source = "samples";
let photo: Photo | undefined;
let mode: Mode = "map";
let position: Position | null = null;
let fromPhoto = false;
let result: Analysis | undefined;

const latitude = el<HTMLInputElement>("#latitude");
const longitude = el<HTMLInputElement>("#longitude");

const picker = placeMap("place-map", (p) => {
  position = p;
  latitude.value = String(p.latitude);
  longitude.value = String(p.longitude);
  placeChanged();
});
const overview = recordMap("record-map", (r) => selectRecord(r));

/* ---------- 解析する画面 ---------- */

function step(id: string, number: number, done: boolean): void {
  const badge = el(id);
  badge.textContent = done ? "✓" : String(number);
  badge.classList.toggle("done", done);
}

function renderGallery(): void {
  const photos = library[source];
  all("[data-source]").forEach((b) =>
    b.setAttribute("aria-pressed", String(b.dataset.source === source)));
  el("#own-tools").hidden = source !== "photos";
  el("#gallery").replaceChildren(
    ...photos.map((p) => {
      const button = make("button", "", "card");
      button.type = "button";
      button.setAttribute("aria-pressed", String(p.source === photo?.source && p.name === photo.name));
      const image = make("img");
      image.src = thumbnailUrl(p);
      image.alt = "";
      image.loading = "lazy";
      button.append(image, make("span", p.name, "name"),
        make("span", p.analyses ? "解析済み" : "未解析", p.analyses ? "tag done" : "tag"));
      button.onclick = () => choosePhoto(p);
      const li = make("li");
      li.append(button);
      return li;
    }),
  );
  if (!photos.length) {
    el("#gallery").append(make("li", source === "photos"
      ? "まだ写真がありません。「写真を追加」から入れてください。" : "見本の写真がありません。", "empty"));
  }
  el("#skipped").textContent = source === "photos" && library.skipped.length
    ? `使えないファイルがあります（JPEG・PNG以外、または10MB超）：${library.skipped.join("、")}` : "";
}

function renderSteps(): void {
  step("#no-photo", 1, !!photo);
  step("#no-place", 2, !!photo && (mode === "none" || !!position));
  step("#no-run", 3, !!result);

  el("#chosen").hidden = !photo;
  if (photo) {
    const image = el<HTMLImageElement>("#chosen-image");
    const url = photoUrl(photo);
    if (image.getAttribute("src") !== url) image.src = url;
    image.alt = `選んだ写真 ${photo.name}`;
    el("#chosen-name").textContent = `選んだ写真：${photo.name}`;
    el("#delete-photo").hidden = photo.source !== "photos";
  }

  all("[data-mode]").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.mode === mode)));
  el("#numbers").hidden = mode !== "number";
  el("#place-map").hidden = mode === "none";
  el("#from-photo").hidden = !fromPhoto || mode === "none";
  el("#place-hint").textContent = {
    map: position ? "場所を選びました。地図を押し直すと変更できます。" : "地図を押して、撮影した場所を選びます。",
    number: "緯度と経度の両方を入れると、地図に印が出ます。",
    none: "写真だけを解析します。地図に印は付かず、履歴に残ります。",
  }[mode];

  el("#run").textContent = mode === "none" ? "写真だけを解析する" : "解析して、地図に印を付ける";
  el("#run").hidden = !!result;
  el("#after").hidden = !result;
}

function clearResult(): void {
  result = undefined;
  if (view === "analyze") showDetail(undefined);
}

function placeChanged(): void {
  fromPhoto = false;
  clearResult();
  el("#place-error").textContent = "";
  picker.show(position);
  renderSteps();
}

function setPlace(p: Position | null): void {
  position = p;
  latitude.value = p ? String(p.latitude) : "";
  longitude.value = p ? String(p.longitude) : "";
  picker.show(p, true);
}

/** 写真を替えたら、前の写真の場所を引き継がない。 */
function choosePhoto(p: Photo | undefined): void {
  photo = p;
  clearResult();
  const known = p && p.latitude !== null && p.longitude !== null
    ? { latitude: p.latitude, longitude: p.longitude } : null;
  fromPhoto = !!known;
  if (known && mode === "none") mode = "map";
  setPlace(known);
  el("#photo-error").textContent = el("#place-error").textContent = "";
  renderGallery();
  renderSteps();
  picker.resize();
  if (known) picker.show(known, true);
}

async function reloadPhotos(): Promise<void> {
  library = await api.photos();
  if (photo && !library[photo.source].some((p) => p.name === photo?.name)) choosePhoto(undefined);
  renderGallery();
}

all("[data-source]").forEach((button) =>
  button.addEventListener("click", () => {
    source = button.dataset.source as Source;
    renderGallery();
  }));

all("[data-mode]").forEach((button) =>
  button.addEventListener("click", () => {
    mode = button.dataset.mode as Mode;
    el("#place-error").textContent = "";
    clearResult();
    renderSteps();
    picker.resize();
    if (mode !== "none") picker.show(position, true);
  }));

function readNumber(input: HTMLInputElement, limit: number): number | null {
  const text = input.value.trim();
  const value = Number(text);
  return text && Number.isFinite(value) && Math.abs(value) <= limit ? value : null;
}

[latitude, longitude].forEach((input) =>
  input.addEventListener("input", () => {
    const lat = readNumber(latitude, 90);
    const lng = readNumber(longitude, 180);
    position = lat === null || lng === null ? null : { latitude: lat, longitude: lng };
    placeChanged();
    if (position) picker.show(position, true);
  }));

el<HTMLInputElement>("#add").addEventListener("change", (event) => {
  const input = event.target as HTMLInputElement;
  const files = [...(input.files ?? [])];
  input.value = "";
  if (!files.length) return;
  void run("写真を追加しています…", async () => {
    const added: Photo[] = [];
    const failed: string[] = [];
    for (const file of files) {
      try {
        if (file.size > MAX_MB * 1024 * 1024) throw new Error(`${MAX_MB}MBを超えています。`);
        added.push(await api.addPhoto(file));
      } catch (error) {
        failed.push(`${file.name}（${error instanceof Error ? error.message : "失敗"}）`);
      }
    }
    await reloadPhotos();
    const last = added.at(-1);
    if (last) choosePhoto(library.photos.find((p) => p.name === last.name));
    if (failed.length) {
      throw new Error(`${added.length}枚を追加しました。追加できなかった写真：${failed.join("、")}`);
    }
    return `${added.length}枚を追加しました。`;
  });
});

el("#reload").addEventListener("click", () =>
  void run("読み直しています…", async () => {
    await reloadPhotos();
    return `自分の写真は${library.photos.length}枚です。`;
  }));

el("#delete-photo").addEventListener("click", () => {
  const target = photo;
  if (!target) return;
  const note = target.analyses ? `この写真の記録${target.analyses}件も消えます。` : "";
  if (!confirm(`「${target.name}」をPCのフォルダーから削除しますか？ ${note}元には戻せません。`)) return;
  void run("削除しています…", async () => {
    const { deleted_analyses } = await api.removePhoto(target);
    choosePhoto(undefined);
    await Promise.all([reloadPhotos(), reloadRecords()]);
    return `写真を削除しました（記録${deleted_analyses}件も削除）。`;
  });
});

el("#run").addEventListener("click", () => {
  el("#photo-error").textContent = photo ? "" : "先に写真を選んでください。";
  const placed = mode === "none" || !!position;
  el("#place-error").textContent = placed ? ""
    : mode === "map" ? "地図を押して場所を選ぶか、「場所なし」を選んでください。"
      : "緯度（-90〜90）と経度（-180〜180）を数字で入れてください。";
  if (!photo || !placed) {
    el(photo ? "#place-error" : "#photo-error").scrollIntoView({ block: "center" });
    return;
  }
  const target = photo;
  void run("解析しています…", async () => {
    const record = await api.analyze(target, mode === "none" ? null : position);
    result = record;
    records.unshift(record);
    target.analyses += 1;
    el("#done").textContent = record.latitude === null
      ? "解析しました。場所なしで履歴に残しました。"
      : "解析しました。この場所に印を付け、履歴に残しました。";
    renderCount();
    renderGallery();
    renderSteps();
    showDetail(record);
    return "";
  }).then((ok) => ok && el("#after").scrollIntoView({ block: "start" }));
});

el("#next").addEventListener("click", () => {
  choosePhoto(undefined);
  el("#analyze").scrollIntoView();
});

el("#see-records").addEventListener("click", () => {
  const target = result;
  show("records");
  if (target) selectRecord(target);
});

/* ---------- 記録を見る画面 ---------- */

const renderCount = () => (el("#count").textContent = `（${records.length}）`);

function renderRecords(): void {
  overview.show(records, selected?.id);
  el("#history").replaceChildren(
    ...records.map((r) => {
      const button = make("button", "", "row");
      button.type = "button";
      button.setAttribute("aria-current", String(r.id === selected?.id));
      const time = new Date(r.created_at).toLocaleString("ja-JP", { dateStyle: "short", timeStyle: "short" });
      button.append(make("i", "", `dot ${r.verdict}`), make("span", r.file_name, "name"),
        make("small", `${time}　${VERDICT[r.verdict]}・${REVIEW[r.review]}${r.latitude === null ? "・場所なし" : ""}`));
      button.onclick = () => selectRecord(r);
      const li = make("li");
      li.append(button);
      return li;
    }),
  );
  if (!records.length) el("#history").append(make("li", "まだ記録はありません。", "empty"));
}

function selectRecord(record: Analysis): void {
  selected = record;
  renderRecords();
  overview.center(record);
  showDetail(record);
  el("#detail").scrollIntoView({ block: "nearest" });
}

async function reloadRecords(): Promise<void> {
  records = await api.list();
  if (selected && !records.some((r) => r.id === selected?.id)) selected = undefined;
  renderCount();
  if (view === "records") renderRecords();
}

function show(next: View): void {
  view = next;
  el("#analyze").hidden = view !== "analyze";
  el("#records").hidden = view !== "records";
  all("[data-view]").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.view === view)));
  el("#message").textContent = "";
  if (view === "records") {
    overview.resize();
    renderRecords();
    overview.fit(records);
    showDetail(selected);
  } else {
    picker.resize();
    renderSteps();
    showDetail(result);
  }
  scrollTo(0, 0);
}

all("[data-view]").forEach((b) => b.addEventListener("click", () => show(b.dataset.view as View)));

setupDetail(
  (updated) => {
    records = records.map((r) => (r.id === updated.id ? updated : r));
    if (selected?.id === updated.id) selected = updated;
    if (result?.id === updated.id) result = updated;
    showDetail(updated);
    if (view === "records") renderRecords();
  },
  (removed) => {
    records = records.filter((r) => r.id !== removed.id);
    if (selected?.id === removed.id) selected = undefined;
    if (result?.id === removed.id) result = undefined;
    showDetail(undefined);
    renderCount();
    renderSteps();
    if (view === "records") renderRecords();
    void api.photos().then((latest) => { library = latest; renderGallery(); }).catch(() => undefined);
  },
);

show("analyze");
renderGallery();
void run("読み込んでいます…", async () => {
  const [health] = await Promise.all([api.health(), reloadPhotos(), reloadRecords()]);
  el("#model").textContent = `使用モデル：${health.model_version}`;
  return "";
});
