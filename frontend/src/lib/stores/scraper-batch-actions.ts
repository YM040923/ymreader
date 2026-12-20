/** 全库、指定书库和选中项共用同一条可停止的进度流。 */
import { apiPath } from "@/lib/base-path";
import { getState, notify } from "./scraper-core";
import { loadLibrary, loadStats } from "./scraper-queries";
import type { BatchDone, BatchMode, ProgressItem, ScrapeScope } from "./scraper-types";

export { loadStats };

let abortController: AbortController | null = null;

function normalizeProgressItem(data: ProgressItem, libraryId?: string): ProgressItem {
  const state = getState();
  const row = state.libraryItems.find(item => item.id === data.entityId && item.entityType === data.entityType);
  const displayTitle = data.workTitle || data.title || row?.title ||
    state.libraryItems.find((item) => item.id === data.comicId)?.title || data.filename;
  return {
    ...data,
    displayTitle,
    // 不能从上一条进度继承书库：全库任务可能刚从 115 切换到本地。
    libraryId: data.libraryId || libraryId,
    comicId: data.comicId || row?.representativeComicId || "",
    coverUrl: data.coverUrl || row?.coverUrl,
  };
}

interface BatchOptions {
  libraryId?: string;
  libraryTitle?: string;
  selection?: Set<string>;
  folderPath?: string;
}

async function consumeBatchResponse(res: Response, signal: AbortSignal, options: BatchOptions): Promise<BatchDone> {
  if (!res.ok) {
    const data = await res.json().catch(() => null);
    throw new Error(data?.error || data?.message || `HTTP ${res.status}`);
  }
  const reader = res.body?.getReader();
  if (!reader) throw new Error("未收到刮削进度");

  const decoder = new TextDecoder();
  const positions = new Map<string, number>();
  let buffer = "";
  const stopReading = () => { void reader.cancel().catch(() => {}); };
  signal.addEventListener("abort", stopReading, { once: true });
  try {
    while (!signal.aborted) {
      const { done, value } = await reader.read();
      if (signal.aborted) break;
      buffer += decoder.decode(value, { stream: !done });
      const frames = buffer.split(/\r?\n\r?\n/);
      buffer = done ? "" : frames.pop() ?? "";
      for (const frame of frames) {
        if (signal.aborted) break;
        const payload = frame.split(/\r?\n/).filter(line => line.startsWith("data:"))
          .map(line => line.slice(5).trimStart()).join("\n");
        if (!payload) continue;
        let data;
        try {
          data = JSON.parse(payload);
        } catch {
          // 跳过损坏的帧，但继续接收后续作品和最终计数。
          continue;
        }
        const state = getState();
        if (data?.type === "error") throw new Error(data.message || data.error || "刮削请求失败");
        if (data?.type === "complete") {
          if (![data.total, data.success, data.failed].every(Number.isSafeInteger)) throw new Error("刮削统计不完整");
          return data;
        }
        if (data?.type === "start") {
          state.batchTotal = data.total;
          notify();
          continue;
        }
        if (data?.type !== "progress") continue;
        const progress = normalizeProgressItem(data, options.libraryId);
        state.batchTotal = progress.total;
        state.currentProgress = progress;
        if (options.folderPath) {
          state.folderScrapeProgress = {
            current: progress.current, total: progress.total, status: progress.status || "running",
            filename: progress.displayTitle || progress.filename,
          };
        }
        if (["success", "failed", "warning", "skipped"].includes(progress.status || "")) {
          // 假如后端重发终态，保留更新后的原因，不重复计数。Work 和物理文件的 ID 不能混用。
          const id = `${progress.entityType || "item"}:${progress.entityId || progress.comicId || progress.current}`;
          const index = positions.get(id) ?? state.completedItems.length;
          positions.set(id, index);
          const items = state.completedItems.slice();
          items[index] = { ...progress, id };
          state.completedItems = items;
        }
        notify();
      }
      if (done) break;
    }
    throw new Error("进度连接已中断，未收到完成统计");
  } finally {
    signal.removeEventListener("abort", stopReading);
    stopReading();
  }
}

export async function runScrapeBatch(request: (signal: AbortSignal) => Promise<Response>, options: BatchOptions = {}) {
  const state = getState();
  if (state.batchRunning || state.folderScrapeRunning) return;
  const abort = new AbortController();
  abortController = abort;
  const { libraryId, libraryTitle, selection, folderPath } = options;
  const previousItems = state.batchIssue?.previousItems ?? state.completedItems;
  state.batchId = (state.batchId ?? 0) + 1;
  state.batchRunning = true;
  state.batchDone = null;
  state.batchIssue = undefined;
  state.batchTotal = selection?.size;
  state.currentProgress = libraryTitle ? {
    type: "progress", current: 0, total: 0, comicId: "", filename: libraryTitle,
    displayTitle: libraryTitle, libraryId, entityType: "work", step: "search", status: "running",
  } : null;
  state.completedItems = [];
  if (selection) {
    state.activeTab = "scrape";
    state.focusedItemId = null;
  }
  if (folderPath) {
    state.folderScrapeRunning = true;
    state.folderScrapeDone = null;
    state.folderScrapeProgress = null;
  }
  notify();

  try {
    const response = await request(abort.signal);
    const result = await consumeBatchResponse(response, abort.signal, options);
    const current = getState();
    current.batchDone = result;
    if (folderPath) current.folderScrapeDone = result;
    if (selection && current.selectedIds === selection) {
      // 服务端可能忽略已不存在的目标，不能把它们误报为成功。
      const resolved = new Set(current.completedItems.map(item => item.entityId || item.comicId));
      current.selectedIds = new Set([...selection].filter(id => !resolved.has(id)));
      current.selectedTypes = new Map(current.selectedTypes);
      for (const id of resolved) current.selectedTypes.delete(id);
      if (current.selectedIds.size) {
        current.batchIssue = { kind: "error", message: `有 ${current.selectedIds.size} 个选中项未收到结果，已保留选择，请核对书库。` };
      }
    }
    return result;
  } catch (err) {
    // 请求/传输错误不是作品失败；不能用虚构的失败行或全零统计覆盖已有结果。
    const stopped = abort.signal.aborted;
    const current = getState();
    current.batchIssue = stopped
      ? { kind: "stopped", message: "已停止刮削" }
      : { kind: "error", message: err instanceof Error ? err.message : "刮削请求失败" };
    if (!current.completedItems.length && previousItems.length) current.batchIssue.previousItems = previousItems;
    if (libraryId && !stopped) throw err;
  } finally {
    const current = getState();
    abortController = null;
    current.batchRunning = false;
    if (folderPath) current.folderScrapeRunning = false;
    notify();
    // 即使中途停止或连接断开，也可能已有作品写入。只刷新读接口，不重发任务。
    void loadStats();
    void loadLibrary();
  }
}

export function setBatchMode(mode: BatchMode) {
  const state = getState();
  if (state.batchRunning) return;
  state.batchMode = mode;
  notify();
}

export function setScrapeScope(scope: ScrapeScope) {
  const state = getState();
  if (state.batchRunning) return;
  state.scrapeScope = scope;
  notify();
}

export function setUpdateTitle(enabled: boolean) {
  const state = getState();
  if (state.batchRunning) return;
  state.updateTitle = enabled;
  notify();
}

export function setSkipCover(enabled: boolean) {
  const state = getState();
  if (state.batchRunning) return;
  state.skipCover = enabled;
  notify();
}

export async function startBatch() {
  const state = getState();
  const endpoint = state.batchMode === "ai" ? "/api/metadata/ai-batch" : "/api/metadata/batch";
  await runScrapeBatch(signal => fetch(apiPath(endpoint), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      mode: state.scrapeScope,
      lang: navigator.language.startsWith("zh") ? "zh" : "en",
      updateTitle: state.updateTitle,
      skipCover: state.skipCover,
    }),
    signal,
  }));
}

export async function startLibraryScrape(libraryId: string, libraryTitle: string, coverOnly = false) {
  const state = getState();
  if (state.batchRunning || state.folderScrapeRunning) throw new Error("已有刮削任务进行中");
  if (!libraryId.trim() || libraryId.includes(",")) throw new Error("请选择一个书库");
  const cloud = libraryId.startsWith("d115_");
  const lang = navigator.language.startsWith("zh") ? "zh" : "en";
  return runScrapeBatch(signal => fetch(apiPath(`/api/metadata/batch-library/${encodeURIComponent(libraryId)}`), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: coverOnly ? JSON.stringify({ lang, mode: "covers" })
      : cloud ? undefined : JSON.stringify({ lang, mode: state.batchMode, skipCover: state.skipCover }),
    signal,
  }), { libraryId, libraryTitle });
}

export function cancelBatch() {
  // 只由正在处理的请求释放状态，避免旧流的 finally 覆盖下一个任务。
  abortController?.abort();
}
