import type { NovelBookmark, TextHighlight } from "./text-reader-types";

export const clampPositionRatio = (value: unknown): number => {
  const ratio = typeof value === "number" && Number.isFinite(value) ? value : 0;
  return Math.min(1, Math.max(0, ratio));
};

export function normalizeNovelHighlights(value: unknown): TextHighlight[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((item, index) => {
    if (!item || typeof item.text !== "string" || !item.text.trim()) return [];
    const chapterIndex = Number(item.chapterIndex);
    if (!Number.isInteger(chapterIndex) || chapterIndex < 0) return [];
    const timestamp = Number(item.timestamp);
    return [{
      id: typeof item.id === "string" && item.id.trim() ? item.id.trim() : `legacy-hl-${chapterIndex}-${timestamp || 0}-${index}`,
      chapterIndex,
      text: item.text,
      note: typeof item.note === "string" ? item.note : undefined,
      color: typeof item.color === "string" ? item.color : "#fbbf24",
      timestamp: Number.isFinite(timestamp) && timestamp > 0 ? timestamp : Date.now(),
    }];
  });
}

export async function loadLegacyMarks<T>(
  key: string,
  normalize: (raw: unknown) => T[],
  backup: (key: string, fallback: unknown) => Promise<unknown>,
  fallbackIfEmpty = false,
): Promise<T[]> {
  try {
    const stored = localStorage.getItem(key);
    if (stored !== null) {
      const items = normalize(JSON.parse(stored));
      if (items.length || !fallbackIfEmpty) return items;
    }
  } catch { /* 本地不可用或 JSON 损坏时读取旧备份 */ }
  return normalize(await backup(key, []));
}

const createBookmarkID = (): string => {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `bookmark-${crypto.randomUUID()}`;
  }
  return `bookmark-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
};

export function normalizeNovelBookmarks(value: unknown): NovelBookmark[] {
  if (!Array.isArray(value)) return [];

  return value.flatMap((item, index) => {
    if (!item || typeof item !== "object") return [];
    const raw = item as Record<string, unknown>;
    const chapterIndex = Number(raw.chapterIndex);
    if (!Number.isInteger(chapterIndex) || chapterIndex < 0) return [];

    const timestamp = Number(raw.timestamp);
    const normalizedTimestamp = Number.isFinite(timestamp) && timestamp > 0 ? timestamp : Date.now();
    const updatedAt = Number(raw.updatedAt);
    return [{
      id: typeof raw.id === "string" && raw.id.trim()
        ? raw.id.trim()
        : `legacy-${chapterIndex}-${normalizedTimestamp}-${index}`,
      chapterIndex,
      chapterTitle: typeof raw.chapterTitle === "string" && raw.chapterTitle.trim()
        ? raw.chapterTitle.trim()
        : `Chapter ${chapterIndex + 1}`,
      name: typeof raw.name === "string" ? raw.name.trim().slice(0, 80) : "",
      note: typeof raw.note === "string" ? raw.note.trim().slice(0, 500) : "",
      positionRatio: clampPositionRatio(raw.positionRatio),
      timestamp: normalizedTimestamp,
      updatedAt: Number.isFinite(updatedAt) && updatedAt > 0 ? updatedAt : normalizedTimestamp,
    }];
  });
}

export function createNovelBookmark(
  chapterIndex: number,
  chapterTitle: string,
  positionRatio: number,
): NovelBookmark {
  const now = Date.now();
  return {
    id: createBookmarkID(),
    chapterIndex,
    chapterTitle: chapterTitle.trim() || `Chapter ${chapterIndex + 1}`,
    name: "",
    note: "",
    positionRatio: clampPositionRatio(positionRatio),
    timestamp: now,
    updatedAt: now,
  };
}

export function sortNovelBookmarks(bookmarks: NovelBookmark[]): NovelBookmark[] {
  return [...bookmarks].sort((a, b) =>
    a.chapterIndex - b.chapterIndex ||
    a.positionRatio - b.positionRatio ||
    a.timestamp - b.timestamp,
  );
}
