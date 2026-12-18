export type ShelfMode = "works" | "files";
export type CatalogView = "files" | "editions";

export interface ShelfFile {
  id: string;
  libraryId: string;
  title: string;
  relativePath: string;
  format: string;
  type: "comic" | "novel";
  fileSize: number;
  pageCount: number;
  lastReadPage: number;
  lastReadAt?: string | null;
  coverUrl: string;
  workId?: string;
  unitId?: string;
  editions?: ShelfFile[];
}

export interface ShelfPosition {
  browse: boolean;
  directory: string;
  page: number;
  directoryPage: number;
}

export function shelfKey(base: string, account: string, ids: string[], mode: ShelfMode) {
  return `books:${JSON.stringify([base, account, [...ids].sort(), mode])}`;
}

export function shelfSource(mode: ShelfMode, ids: string[], libraries: { id: string; type: string }[]) {
  const library = ids.length === 1 ? libraries.find(l => l.id === ids[0])
    : !ids.length && libraries.length === 1 ? libraries[0] : undefined;
  const view: CatalogView | undefined = mode === "files" ? "files" : library?.type === "novel" ? "editions" : undefined;
  return { libraryId: library?.id, view };
}

export function positivePage(value: unknown) {
  if (typeof value !== "number" && typeof value !== "string") return 1;
  const n = Number(value);
  return Number.isSafeInteger(n) && n > 0 ? n : 1;
}

export function restorePosition(params: URLSearchParams, saved: Partial<ShelfPosition>, single: boolean): ShelfPosition {
  const linked = params.has("dir") || params.has("focus");
  const filter = params.has("tag") || params.has("tags") || params.has("search");
  const browse = single && (linked || (!params.has("view") && !filter && saved.browse === true));
  return {
    browse,
    directory: !browse ? "" : linked ? params.get("dir") || "" : typeof saved.directory === "string" ? saved.directory : "",
    page: positivePage(params.has("page") || linked || filter || params.has("view") ? params.get("page") : saved.page),
    directoryPage: !browse ? 1 : positivePage(linked ? params.get("dirPage") : saved.directoryPage),
  };
}

export function resolvedDirectory(requested: string, result: { parent: string; page: number; totalPages: number }) {
  const directory = result.parent ?? requested;
  return {
    directory,
    changed: directory !== requested,
    page: Math.min(positivePage(result.page), positivePage(result.totalPages)),
  };
}

export function catalogQuery(view: CatalogView, options: {
  page: number; pageSize: number; libraryIds?: string[]; directory?: string;
  search?: string; sortBy?: string; sortOrder?: string;
}, focus?: string) {
  const params = new URLSearchParams({
    view, page: String(focus ? 1 : options.page), pageSize: String(options.pageSize),
    sortBy: options.sortBy || "title", sortOrder: options.sortOrder || "asc",
  });
  if (options.libraryIds?.length) params.set("libraryIds", options.libraryIds.join(","));
  if (options.directory !== undefined) params.set("dir", options.directory);
  if (focus) params.set("focus", focus);
  else if (options.search) params.set("search", options.search);
  return params.toString();
}

export function shelfFilePath(file: ShelfFile) {
  const id = encodeURIComponent(file.id);
  if (file.type === "novel") return `/novel/${id}`;
  if (!file.workId) return `/comic/${id}`;
  const detail = `/work/${encodeURIComponent(file.workId)}`;
  if (!file.unitId) return detail;
  return `${detail}?${new URLSearchParams({ comicId: file.id, unitId: file.unitId })}`;
}

export function fileBadge(work?: { fileCount?: number; formats?: string[] }) {
  const count = work?.fileCount;
  const formats = [...new Set((work?.formats || []).map(value => value.toUpperCase()).filter(Boolean))];
  return [count && count > 1 ? `${count} 个文件` : "", formats.length > 1 ? formats.join(" / ") : ""].filter(Boolean).join(" · ");
}
