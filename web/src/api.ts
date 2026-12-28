export type Source = "samples" | "photos";

export interface Photo {
  source: Source;
  name: string;
  latitude: number | null;
  longitude: number | null;
  analyses: number;
}

export interface Library {
  samples: Photo[];
  photos: Photo[];
  skipped: string[];
}

export interface Detection {
  code: string;
  name: string;
  score: number;
  box: [number, number, number, number];
}

export interface Analysis {
  id: number;
  created_at: string;
  file_name: string;
  width: number;
  height: number;
  latitude: number | null;
  longitude: number | null;
  inference_ms: number;
  verdict: "detected" | "uncertain" | "not_found";
  detections: Detection[];
  review: "unreviewed" | "correct" | "wrong";
  photo_name: string | null;
}

export interface Position {
  latitude: number;
  longitude: number;
}

async function send(path: string, init?: RequestInit): Promise<Response> {
  const response = await fetch(`/api${path}`, init);
  if (!response.ok) {
    const body = await response.json().catch(() => null);
    throw new Error(body?.error ?? `通信に失敗しました（${response.status}）。`);
  }
  return response;
}

const get = async <T>(path: string, init?: RequestInit): Promise<T> =>
  (await send(path, init)).json() as Promise<T>;

const json = (method: string, body: unknown): RequestInit => ({
  method,
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify(body),
});

const photoPath = (p: Pick<Photo, "source" | "name">) =>
  `/photos/${p.source}/${encodeURIComponent(p.name)}`;

export const thumbnailUrl = (p: Photo) => `/api${photoPath(p)}?size=thumbnail`;
export const photoUrl = (p: Photo) => `/api${photoPath(p)}`;

export const api = {
  health: () => get<{ model_version: string }>("/health"),
  photos: () => get<Library>("/photos"),
  addPhoto: (file: File) => {
    const form = new FormData();
    form.append("image", file);
    return get<Photo>("/photos", { method: "POST", body: form });
  },
  removePhoto: (p: Photo) =>
    get<{ deleted_analyses: number }>(photoPath(p), { method: "DELETE" }),
  list: () => get<Analysis[]>("/analyses"),
  analyze: (p: Photo, position: Position | null) =>
    get<Analysis>("/analyses", json("POST", { source: p.source, name: p.name, ...position })),
  picture: async (id: number) =>
    createImageBitmap(await (await send(`/analyses/${id}/photo`)).blob()),
  ask: (id: number, question: string) =>
    get<{ answer: string }>(`/analyses/${id}/ask`, json("POST", { question })),
  review: (id: number, review: Analysis["review"]) =>
    get<Analysis>(`/analyses/${id}`, json("PATCH", { review })),
  remove: async (id: number) => void (await send(`/analyses/${id}`, { method: "DELETE" })),
};
