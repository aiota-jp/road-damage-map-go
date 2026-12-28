import L from "leaflet";
import "leaflet/dist/leaflet.css";
import type { Analysis, Position } from "./api";
import { VERDICT } from "./labels";

const TOKYO: L.LatLngTuple = [35.6812, 139.7671];

function create(id: string): L.Map {
  const map = L.map(id).setView(TOKYO, 13);
  const tiles = L.tileLayer("https://cyberjapandata.gsi.go.jp/xyz/pale/{z}/{x}/{y}.png", {
    maxZoom: 18,
    attribution:
      '<a href="https://maps.gsi.go.jp/development/ichiran.html" target="_blank" rel="noopener">地理院タイル</a>',
  }).addTo(map);
  // 一時的な通信の失敗で、地図の一部が灰色のまま残らないようにする
  tiles.on("tileerror", ({ tile }: L.TileErrorEvent) => {
    const image = tile as HTMLImageElement;
    const tried = Number(image.dataset.tried ?? 0);
    if (tried >= 3) return;
    image.dataset.tried = String(tried + 1);
    setTimeout(() => (image.src = image.src), 1500 * (tried + 1));
  });
  return map;
}

const icon = (kind: string) =>
  L.divIcon({ className: `pin ${kind}`, iconSize: [22, 22], iconAnchor: [11, 11] });

/** 場所を1つだけ選ぶ地図。 */
export function placeMap(id: string, onPick: (p: Position) => void) {
  const map = create(id);
  let marker: L.Marker | undefined;
  map.on("click", (event: L.LeafletMouseEvent) => {
    const point = event.latlng.wrap();
    onPick({ latitude: +point.lat.toFixed(6), longitude: +point.lng.toFixed(6) });
  });
  return {
    show(position: Position | null, center = false): void {
      marker?.remove();
      marker = undefined;
      if (!position) return;
      const point: L.LatLngTuple = [position.latitude, position.longitude];
      marker = L.marker(point, { icon: icon("picked"), interactive: false, keyboard: false }).addTo(map);
      if (center) map.setView(point, Math.max(map.getZoom(), 15));
    },
    resize: () => map.invalidateSize(),
  };
}

/** 記録をすべて表示する地図。 */
export function recordMap(id: string, onSelect: (r: Analysis) => void) {
  const map = create(id);
  const layer = L.layerGroup().addTo(map);
  return {
    show(records: Analysis[], selectedId?: number): void {
      layer.clearLayers();
      for (const r of records) {
        if (r.latitude === null || r.longitude === null) continue;
        const label = `${r.file_name}　${VERDICT[r.verdict]}`;
        L.marker([r.latitude, r.longitude], {
          icon: icon(`${r.verdict}${r.id === selectedId ? " selected" : ""}`),
          title: label,
          alt: label,
          zIndexOffset: r.id === selectedId ? 1000 : 0,
        }).on("click", () => onSelect(r)).addTo(layer);
      }
    },
    /** 印がすべて入る範囲に合わせる。 */
    fit(records: Analysis[]): void {
      const points = records.flatMap((r) =>
        r.latitude === null || r.longitude === null
          ? [] : [[r.latitude, r.longitude] as L.LatLngTuple]);
      if (points.length) map.fitBounds(L.latLngBounds(points), { padding: [40, 40], maxZoom: 15 });
    },
    center(r: Analysis): void {
      if (r.latitude !== null && r.longitude !== null) map.panTo([r.latitude, r.longitude]);
    },
    resize: () => map.invalidateSize(),
  };
}
