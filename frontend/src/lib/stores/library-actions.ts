import { apiPath } from "@/lib/base-path";
/**
 * 刮削状态管理 — 书库管理 Actions
 *
 * 包含：书库列表加载、搜索、筛选、排序、分页、选择、批量编辑等。
 */

import { getState, notify } from "./scraper-core";
import { runScrapeBatch } from "./scraper-batch-actions";
import { loadLibrary, loadStats, scheduleLibrarySearch } from "./scraper-queries";
import type { ActiveTab, MetaFilter, LibrarySortBy, BatchEditNameEntry, LibraryItem } from "./scraper-types";

export { loadLibrary };

/* ── Tab 切换 ── */
export function setActiveTab(tab: ActiveTab) {
  getState().activeTab = tab;
  notify();
}

/* ── 书库管理 Actions ── */

export function setLibrarySearch(search: string) {
  const state = getState();
  state.librarySearch = search;
  state.libraryPage = 1;
  scheduleLibrarySearch();
}

export function setLibraryMetaFilter(filter: MetaFilter) {
  const state = getState();
  state.libraryMetaFilter = filter;
  state.libraryPage = 1;
  void loadLibrary();
}

export function setLibraryContentType(ct: string) {
  const state = getState();
  state.libraryContentType = ct;
  state.libraryPage = 1;
  void loadLibrary();
}

export function setLibraryPage(page: number) {
  getState().libraryPage = page;
  void loadLibrary();
}

export function setLibraryPageSize(size: number) {
  const state = getState();
  state.libraryPageSize = size;
  state.libraryPage = 1;
  void loadLibrary();
}

export function setLibrarySort(sortBy: LibrarySortBy, sortOrder?: "asc" | "desc") {
  const state = getState();
  if (state.librarySortBy === sortBy && !sortOrder) {
    state.librarySortOrder = state.librarySortOrder === "asc" ? "desc" : "asc";
  } else {
    state.librarySortBy = sortBy;
    state.librarySortOrder = sortOrder || (sortBy === "updatedAt" ? "desc" : "asc");
  }
  state.libraryPage = 1;
  try {
    localStorage.setItem("scraper-sortBy", state.librarySortBy);
    localStorage.setItem("scraper-sortOrder", state.librarySortOrder);
  } catch { /* ignore */ }
  void loadLibrary();
}

export function setFocusedItem(id: string | null) {
  getState().focusedItemId = id;
  notify();
}

/* ── 选择 Actions ── */

function updateSelection(items: LibraryItem[], toggle: boolean) {
  const state = getState();
  const next = new Set(state.selectedIds);
  const types = new Map(state.selectedTypes);
  for (const { id, entityType } of items) {
    if (toggle && next.has(id)) {
      next.delete(id);
      types.delete(id);
    } else {
      next.add(id);
      types.set(id, entityType);
    }
  }
  state.selectedIds = next;
  state.selectedTypes = types;
  notify();
}

export function toggleSelectItem(id: string) {
  const item = getState().libraryItems.find(row => row.id === id);
  if (item) updateSelection([item], true);
}

export function selectAllVisible() {
  updateSelection(getState().libraryItems, false);
}

export function deselectAll() {
  getState().selectedIds = new Set();
  getState().selectedTypes = undefined;
  notify();
}

/* ── 批量选中刮削 ── */

export async function startBatchSelected() {
  const state = getState();
  if (state.batchRunning || state.selectedIds.size === 0) return;
  // 跨页、切换漫画/小说后，仍然向服务端传递选中时的实体类型。
  const selectedItems = Array.from(state.selectedIds, id => ({
    id,
    entityType: state.selectedTypes?.get(id) ?? state.libraryItems.find(row => row.id === id)?.entityType,
  }));
  await runScrapeBatch(signal => fetch(apiPath("/api/metadata/batch-selected"), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      targets: selectedItems.map((item) => ({
        id: item.id,
        entityType: item.entityType,
      })),
      comicIds: selectedItems.map((item) => item.id).filter((_, i) => selectedItems[i].entityType === "comic"),
      lang: navigator.language.startsWith("zh") ? "zh" : "en",
      updateTitle: state.updateTitle,
      mode: state.batchMode,
      skipCover: state.skipCover,
    }),
    signal,
  }), { selection: state.selectedIds });
}

export async function clearSelectedMetadata() {
  const state = getState();
  if (state.selectedIds.size === 0) return;
  const selectedItems = state.libraryItems.filter((item) =>
    state.selectedIds.has(item.id),
  );
  if (selectedItems.length === 0) return;
  try {
    const res = await fetch(apiPath("/api/metadata/clear"), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        targets: selectedItems.map((item) => ({
          id: item.id,
          entityType: item.entityType,
        })),
      }),
    });
    if (res.ok) {
      deselectAll();
      loadLibrary();
      loadStats();
    }
  } catch {
    // ignore
  }
}

/* ── 批量编辑模式 Actions ── */

export function enterBatchEditMode() {
  const state = getState();
  if (state.selectedIds.size === 0) return;
  const names = new Map<string, BatchEditNameEntry>();
  for (const item of state.libraryItems) {
    if (state.selectedIds.has(item.id)) {
      names.set(item.id, {
        comicId: item.id,
        filename: item.filename,
        oldTitle: item.title,
        newTitle: item.title,
      });
    }
  }
  state.batchEditMode = true;
  state.batchEditNames = names;
  state.batchEditResults = null;
  state.focusedItemId = null;
  notify();
}

export function exitBatchEditMode() {
  const state = getState();
  state.batchEditMode = false;
  state.batchEditNames = new Map();
  state.batchEditResults = null;
  state.aiRenameLoading = false;
  notify();
}

export function setBatchEditName(comicId: string, newTitle: string) {
  const state = getState();
  const entry = state.batchEditNames.get(comicId);
  if (entry) {
    state.batchEditNames = new Map(state.batchEditNames);
    state.batchEditNames.set(comicId, { ...entry, newTitle });
    notify();
  }
}

export function applyNameToAll(title: string) {
  const state = getState();
  const next = new Map<string, BatchEditNameEntry>();
  for (const [id, entry] of state.batchEditNames) {
    next.set(id, { ...entry, newTitle: title });
  }
  state.batchEditNames = next;
  notify();
}

export function undoBatchEditNames() {
  const state = getState();
  const next = new Map<string, BatchEditNameEntry>();
  for (const [id, entry] of state.batchEditNames) {
    next.set(id, { ...entry, newTitle: entry.oldTitle });
  }
  state.batchEditNames = next;
  state.batchEditResults = null;
  notify();
}

export async function saveBatchRename() {
  const state = getState();
  if (state.batchEditSaving) return;

  const items: { comicId: string; newTitle: string }[] = [];
  for (const [, entry] of state.batchEditNames) {
    if (entry.newTitle.trim() && entry.newTitle.trim() !== entry.oldTitle) {
      items.push({ comicId: entry.comicId, newTitle: entry.newTitle.trim() });
    }
  }

  if (items.length === 0) return;

  state.batchEditSaving = true;
  state.batchEditResults = null;
  notify();

  try {
    const res = await fetch(apiPath("/api/metadata/batch-rename"), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ items }),
    });
    if (res.ok) {
      const data = await res.json();
      const s = getState();
      s.batchEditResults = data.results || [];
      const next = new Map(s.batchEditNames);
      for (const result of data.results || []) {
        if (result.status === "success") {
          const entry = next.get(result.comicId);
          if (entry) {
            next.set(result.comicId, { ...entry, oldTitle: entry.newTitle });
          }
        }
      }
      s.batchEditNames = next;
      loadLibrary();
      loadStats();
    }
  } catch {
    // ignore
  } finally {
    getState().batchEditSaving = false;
    notify();
  }
}

export async function aiRename(prompt: string): Promise<string | null> {
  const state = getState();
  if (state.aiRenameLoading || state.batchEditNames.size === 0) return null;

  state.aiRenameLoading = true;
  notify();

  const items = Array.from(state.batchEditNames.values()).map((e) => ({
    comicId: e.comicId,
    filename: e.filename,
    title: e.oldTitle,
  }));

  const lang = navigator.language.startsWith("zh") ? "zh" : "en";

  try {
    const res = await fetch(apiPath("/api/metadata/ai-rename"), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ items, prompt, lang }),
    });
    if (!res.ok) {
      const errData = await res.json().catch(() => ({ error: "Request failed" }));
      return errData.error || `HTTP ${res.status}`;
    }
    const data = await res.json();
    if (data.results) {
      const s = getState();
      const next = new Map(s.batchEditNames);
      for (const r of data.results) {
        const entry = next.get(r.comicId);
        if (entry && r.newTitle) {
          next.set(r.comicId, { ...entry, newTitle: r.newTitle });
        }
      }
      s.batchEditNames = next;
    }
    return null;
  } catch (err) {
    return (err as Error).message || "Unknown error";
  } finally {
    getState().aiRenameLoading = false;
    notify();
  }
}
