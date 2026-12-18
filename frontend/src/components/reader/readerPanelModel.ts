import { isSupplement, volumeCatalog } from "../../lib/reader/workFolio.ts";
import type { WorkUnit } from "@/types/work";

// A projection for the drawer and header only. The reader still moves by physical unit.
export function readerDirectory(units: WorkUnit[]) {
  const volumes = volumeCatalog(units);
  const extras = volumes.length ? units.filter(isSupplement) : [];
  const volumeIndex = new Map(volumes.map((volume, index) => [volume.units[0].comicId, index]));
  return { units, volumes, extras, volumeIndex };
}

export type ReaderDirectoryModel = ReturnType<typeof readerDirectory>;

export function directoryPosition(directory: ReaderDirectoryModel, unitIndex: number) {
  const { units, volumes, extras, volumeIndex } = directory;
  const unit = units[unitIndex];
  if (!unit || !volumes.length) return { current: unitIndex + 1, total: units.length };
  // Extras in a numbered file belong to that file, even though they have their own list.
  const index = volumeIndex.get(unit.comicId);
  if (index !== undefined) return { current: index + 1, total: volumes.length };
  // A standalone appendix has no parent volume. Count actual directory entries instead.
  return { current: volumes.length + extras.indexOf(unit) + 1, total: volumes.length + extras.length };
}

// Page URLs are full-size images, not cheap thumbnails. Never fan out cloud reads.
export function panelPreviewUrl(comicId: string, pages: string[], index: number, current: number) {
  const src = pages[index];
  if (!comicId.startsWith('c115_') || index === current) return src;
  if (!src || !src.split('?')[0].includes(`/api/comics/${encodeURIComponent(comicId)}/page/`)) return;
  return `${src}${src.includes('?') ? '&' : '?'}preview=1`;
}
