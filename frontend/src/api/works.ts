import { apiClient } from "@/lib/apiClient";
import type { ApiComic } from "@/hooks/useComicTypes";
import { buildWorkQuery, editionSelectionError, getWorkComicIds, getWorkFiles } from "@/lib/work-model";
import type { ComicEdition, ComicLocation, EditionAction, Work, WorkListResponse, WorkQueryOptions } from "@/types/work";

export async function fetchWorks(options: WorkQueryOptions | string = {}, signal?: AbortSignal): Promise<WorkListResponse> {
  const params: WorkQueryOptions = typeof options === "string" ? { search: options } : options;
  const query = new URLSearchParams(buildWorkQuery(params));
  if (params.cursor) query.set("cursor", params.cursor);
  const response = await apiClient.get<WorkListResponse>(
    `/api/works${query.size ? `?${query}` : ""}`, { signal },
  );
  return {
    ...response,
    works: (response.works || []).map((work) => ({
      ...work,
      units: work.units || [],
    })),
  };
}

export async function scanBookshelf(): Promise<string> {
  const { result } = await apiClient.post<{ result: { added: number; updated?: number; removed: number } }>(
    "/api/sync", undefined, { timeout: 120000 },
  );
  return `扫描完成：新增 ${result.added}，更新 ${result.updated ?? 0}，移除 ${result.removed}`;
}

export async function refreshWorkFiles(id: string) {
  return apiClient.post<{ refreshed: number; updated: number; failed: number }>(
    `/api/works/${encodeURIComponent(id)}/refresh-files`, undefined, { timeout: 120000 },
  );
}

export async function fetchWork(id: string, preferred: { unitId?: string; comicId?: string; recall?: boolean } = {}, signal?: AbortSignal): Promise<Work> {
  const params = new URLSearchParams();
  if (preferred.recall) params.set("recall", "1");
  if (preferred.unitId) params.set("unitId", preferred.unitId);
  else if (preferred.comicId) params.set("comicId", preferred.comicId);
  const query = params.toString();
  const work = await apiClient.get<Work>(
    `/api/works/${encodeURIComponent(id)}${query ? `?${query}` : ""}`, { signal },
  );
  return { ...work, units: work.units || [] };
}

export function fetchWorkComic(comicId: string) {
  return apiClient.get<ApiComic>(`/api/comics/${encodeURIComponent(comicId)}`);
}

export async function fetchWorkComics(work: Work): Promise<ApiComic[]> {
  return Promise.all(getWorkComicIds(work).map(fetchWorkComic));
}

export function fetchComicLocation(comicId: string) {
  return apiClient.get<ComicLocation>(`/api/comics/${encodeURIComponent(comicId)}/location`);
}

export async function fetchComicEditions(comicId: string): Promise<ComicEdition[]> {
  const result = await apiClient.get<{ editions: ComicEdition[] }>(`/api/comics/${encodeURIComponent(comicId)}/editions`);
  return result.editions || [];
}

export async function updateWorkEditions(work: Work, action: EditionAction, selection: Set<string>) {
  const error = editionSelectionError(getWorkFiles(work), selection, action);
  if (error) throw new Error(error);
  const comicIds = [...selection];
  const result = await apiClient.post<{ success: boolean }>(
    `/api/comics/${encodeURIComponent(comicIds[0])}/editions/${action}`, { comicIds },
  );
  if (!result.success) throw new Error("版本设置未保存");
}

export async function batchWorkOperation(
  operation: string,
  works: Work[],
  payload: Record<string, unknown> = {},
): Promise<Record<string, unknown>> {
  if (operation === "delete") {
    const workIds = [...new Set(works.map((work) => work.id))];
    if (!workIds.length) throw new Error("未找到要删除的作品，请刷新书架后重试");
    return apiClient.post<Record<string, unknown>>("/api/works/batch", {
      ...payload,
      action: operation,
      workIds,
    });
  }
  const comicIds = [...new Set(works.flatMap(getWorkComicIds))];
  if (comicIds.length === 0) return {};
  return apiClient.post<Record<string, unknown>>("/api/comics/batch", {
    action: operation,
    comicIds,
    ...payload,
  });
}

export async function reorderWorks(
  works: Work[],
): Promise<void> {
  const seen = new Set<string>();
  const orders: Array<{ id: string; sortOrder: number }> = [];
  works.forEach((work, workIndex) => {
    const ids = getWorkComicIds({
      ...work,
      units: [...work.units].sort((left, right) => left.sortIndex - right.sortIndex),
    });
    ids.forEach((id, unitIndex) => {
      if (seen.has(id)) return;
      seen.add(id);
      orders.push({
        id,
        sortOrder: workIndex * 10_000 + unitIndex,
      });
    });
  });
  if (orders.length === 0) return;
  await apiClient.put("/api/comics/reorder", { orders });
}

export async function fetchAllWorks(
  options: Omit<WorkQueryOptions, "page" | "pageSize" | "cursor"> = {},
): Promise<Work[]> {
  const pageSize = 500;
  let page = 1;
  let cursor: string | undefined;
  let restarted = false;
  const result: Work[] = [];
  while (true) {
    const response = await fetchWorks({ ...options, page, pageSize, cursor });
    // A numbered fallback is fine for a single page, but not for appending
    // to a previous snapshot (which could even have different permissions).
    if (cursor && response.cursorAccepted === false) {
      if (restarted) throw new Error("书架已变更，请刷新后重试");
      restarted = true;
      result.length = 0;
      cursor = undefined;
      page = 1;
      continue;
    }
    result.push(...response.works);
    if (page >= response.totalPages || response.works.length === 0) break;
    cursor = response.nextCursor;
    page += 1;
  }
  return result;
}

export async function mergeWorks(workIds: string[], title?: string): Promise<void> {
  await apiClient.post("/api/works/merge", { workIds, title: title?.trim() || undefined });
}

export async function splitWork(
  workId: string,
  unitIds: string[],
  title?: string,
): Promise<{ workId: string }> {
  return apiClient.post<{ workId: string }>(
    `/api/works/${encodeURIComponent(workId)}/split`,
    { unitIds, title: title?.trim() || undefined },
  );
}

export async function restoreWorkAutoGrouping(workId: string): Promise<void> {
  await apiClient.post(`/api/works/${encodeURIComponent(workId)}/restore-auto`);
}

export async function undoLastWorkOperation(workId: string): Promise<void> {
  await apiClient.post(`/api/works/${encodeURIComponent(workId)}/undo-last`);
}

export interface ChapterTitleBackfillResult {
  workId: string;
  workTitle: string;
  sourceId?: string;
  sourceTitle?: string;
  needed: number;
  matched: number;
  samples?: { unitLabel: string; title: string }[];
  error?: string;
}

/** 按作品名匹配腾讯动漫，回填只有「第12话」没有标题的章节。 */
export async function backfillWorkChapterTitles(workId: string): Promise<ChapterTitleBackfillResult> {
  return apiClient.post<ChapterTitleBackfillResult>(
    `/api/works/${encodeURIComponent(workId)}/backfill-chapter-titles`,
  );
}
