import { apiPath } from "@/lib/base-path";
import { getState, notify } from "./scraper-core";
import type { LibraryItem, MetadataStats } from "./scraper-types";

// 列表和统计可分别刷新。旧请求即使已进入 JSON 解析，也不能覆盖新数据或关闭新请求的 loading。
let statsRequest: AbortController | undefined;
let libraryRequest: AbortController | undefined;
let searchTimer: ReturnType<typeof setTimeout> | undefined;

function isCount(value: number) {
  return Number.isSafeInteger(value) && value >= 0;
}

export async function loadStats() {
  statsRequest?.abort();
  const request = statsRequest = new AbortController();
  getState().statsLoading = true;
  notify();
  try {
    const res = await fetch(apiPath("/api/metadata/stats"), { signal: request.signal, cache: "no-store" });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const data: MetadataStats = await res.json();
    if (![data.total, data.withMetadata, data.missing].every(isCount)) throw new Error("统计数据不完整");
    if (request.signal.aborted) return;
    const state = getState();
    state.stats = data;
    state.statsError = undefined;
  } catch {
    if (!request.signal.aborted) getState().statsError = "统计刷新失败";
  } finally {
    if (!request.signal.aborted) {
      statsRequest = undefined;
      getState().statsLoading = false;
      notify();
    }
  }
}

export function scheduleLibrarySearch() {
  // 打字到真正发出请求的间隙也不能展示旧查询的返回值。
  libraryRequest?.abort();
  clearTimeout(searchTimer);
  searchTimer = setTimeout(loadLibrary, 300);
  getState().libraryLoading = true;
  notify();
}

export async function loadLibrary(): Promise<void> {
  clearTimeout(searchTimer);
  libraryRequest?.abort();
  const request = libraryRequest = new AbortController();
  const state = getState();
  const params = new URLSearchParams({
    page: String(state.libraryPage),
    pageSize: String(state.libraryPageSize),
    metaFilter: state.libraryMetaFilter,
    sortBy: state.librarySortBy,
    sortOrder: state.librarySortOrder,
  });
  if (state.librarySearch) params.set("search", state.librarySearch);
  if (state.libraryContentType) params.set("contentType", state.libraryContentType);
  state.libraryLoading = true;
  notify();
  try {
    const res = await fetch(apiPath(`/api/metadata/library?${params}`), { signal: request.signal, cache: "no-store" });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const data: { items: LibraryItem[]; total: number; totalPages: number } = await res.json();
    if (request.signal.aborted) return;
    if (!Array.isArray(data.items) || !isCount(data.total) || !isCount(data.totalPages)) {
      throw new Error("列表数据不完整");
    }
    const current = getState();
    const lastPage = Math.max(1, data.totalPages);
    // 补齐后「缺失」列表可能整页消失，回到新的末页，不改变搜索和排序。
    if (current.libraryPage > lastPage) {
      current.libraryPage = lastPage;
      return loadLibrary();
    }
    current.libraryItems = data.items.map(item => ({ ...item, entityType: item.entityType ?? "comic" }));
    current.libraryTotal = data.total;
    current.libraryTotalPages = lastPage;
    current.libraryError = undefined;
    if (!current.libraryItems.some(item => item.id === current.focusedItemId)) current.focusedItemId = null;
  } catch {
    if (!request.signal.aborted) getState().libraryError = "书库列表刷新失败";
  } finally {
    if (!request.signal.aborted) {
      libraryRequest = undefined;
      getState().libraryLoading = false;
      notify();
    }
  }
}
