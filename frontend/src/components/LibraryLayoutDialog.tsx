"use client";

import { useEffect, useRef, useState } from "react";
import { AlertTriangle, Download, Layers, X } from "lucide-react";
import type { Library } from "@/api/libraries";
import { apiClient, type ApiError } from "@/lib/apiClient";
import { apiPath } from "@/lib/base-path";
import { availableFolders, folderChange, folderMode, inheritedRule, sameChange, type FolderRule, type LayoutChange, type LibraryRules, type Rule } from "@/lib/library-layout";

const scopeLabels = {
  directory: "同目录（默认）",
  library: "同库",
  global: "跨库关联（仅可访问的版本）",
};

const modeLabels = { auto: "自动（跟随上级或书库）", single: "合为一部作品", separate: "每个文件独立成作品" };
type Snapshot = {
  id: string;
  createdAt: string;
  depth: number;
  editionScope: string;
  workCount: number;
  fileCount: number;
};
type Layout = LibraryRules & { snapshots: Snapshot[] };
type PreviewRequest = LayoutChange | { snapshotId: string };
type Preview = LayoutChange & {
  token: string;
  beforeCount: number;
  afterCount: number;
  fileCount: number;
  changedFiles: number;
  conflicts: string[];
  examples: { path: string; before: string; after: string }[];
};

const primary = "rounded-xl bg-accent px-4 py-2 text-white hover:bg-accent-hover disabled:opacity-50";
const secondary = "rounded-xl bg-accent/10 px-3 py-2 text-accent hover:bg-accent/20 disabled:opacity-50";
const selectStyle = "mt-2 block w-full rounded-xl border border-border bg-card px-3 py-2.5 text-foreground focus:border-accent";
const safetyNote = "应用规则或恢复快照不会移动源文件，也不会回滚阅读记录。";
const restoreNote = "恢复会更改书库归组和相关作品资料，不会移动原件或回滚阅读记录。";

function FolderEditor({ layout, query, folder, onSearch, onChange }: {
  layout: Layout;
  query: string;
  folder: FolderRule | null;
  onSearch: (value: string) => void;
  onChange: (value: FolderRule | null) => void;
}) {
  const folders = availableFolders(layout, query);
  const selected = folders.find(item => item.path === folder?.path);
  const inherited = selected && inheritedRule(layout, selected);
  return (
    <div className="space-y-3">
      <label className="block font-medium">搜索文件夹
        <input type="search" className={selectStyle} value={query} placeholder="按文件夹名称搜索" onChange={event => onSearch(event.target.value)} />
      </label>
      {folders.length ? (
        <label className="block font-medium">选择文件夹（{folders.length}）
          <select className={selectStyle} value={selected?.path ?? ""} onChange={event => {
            const item = folders.find(entry => entry.path === event.target.value);
            onChange(item ? { path: item.path, mode: folderMode(layout, item) } : null);
          }}>
            <option value="">请选择已有文件夹</option>
            {folders.map(item => <option key={item.path} value={item.path}>{item.path} · {item.files} 个文件 · {modeLabels[folderMode(layout, item)]}</option>)}
          </select>
        </label>
      ) : <p role="status" className="text-muted">{query.trim() ? "未找到匹配的文件夹。" : "暂无可选子文件夹，根目录不参与归组。"}</p>}
      {selected && folder && <>
        <div className="space-y-1 rounded-xl bg-accent/5 p-3">
          <p className="font-medium">{selected.path} · {selected.files} 个文件</p>
          <p>当前设置：{modeLabels[folderMode(layout, selected)]}</p>
          {inherited && <p>继承「{inherited.path}」：{modeLabels[inherited.mode]}</p>}
          {selected.reason && <p className="text-xs leading-5 text-muted">{selected.reason}</p>}
        </div>
        <label className="block font-medium">归组方式
          <select className={selectStyle} value={folder.mode} onChange={event => onChange({ ...folder, mode: event.target.value as FolderRule["mode"] })}>
            {Object.entries(modeLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
        </label>
      </>}
      <p className="text-xs leading-5 text-muted">规则适用于所选文件夹及其子目录，更具体的规则优先。选“自动”仅清除此处的设置，其他目录的规则不变。</p>
    </div>
  );
}

function describeRule(rule: Pick<Snapshot, "depth" | "editionScope">, novel: boolean) {
  const scope = scopeLabels[rule.editionScope as keyof typeof scopeLabels] ?? rule.editionScope;
  if (novel) return scope;
  return `${rule.depth === 0 ? "自动（原有规则）" : `第 ${rule.depth} 层`} · ${scope}`;
}

function Impact({ preview }: { preview: Preview }) {
  const { beforeCount, afterCount, fileCount, changedFiles, conflicts, examples } = preview;
  const counts = { 原作品数: beforeCount, 新作品数: afterCount, 文件总数: fileCount, 变更文件: changedFiles };
  return (
    <div className="space-y-4">
      <dl className="grid grid-cols-2 gap-3 rounded-2xl bg-accent/5 p-4 tabular-nums sm:grid-cols-4">
        {Object.entries(counts).map(([label, count]) => (
          <div key={label}>
            <dt className="text-xs text-muted">{label}</dt>
            <dd className="mt-1 text-lg font-semibold">{count}</dd>
          </div>
        ))}
      </dl>
      {conflicts?.length ? (
        <div className="rounded-xl border border-amber-500/20 bg-amber-500/10 p-3 text-amber-800 dark:text-amber-300">
          <h4 className="flex items-center gap-2 font-medium"><AlertTriangle className="h-4 w-4" />手动分组 / 合并冲突（{conflicts.length}）</h4>
          <p className="mt-2">暂不能应用。请返回调整规则，或先在作品详情处理以下冲突，再重新预览。</p>
          <ul className="mt-2 list-disc space-y-1 pl-5">
            {conflicts.map((message, i) => <li key={i}>{message}</li>)}
          </ul>
        </div>
      ) : <p className="text-muted">未发现手动分组或合并冲突。</p>}
      <div>
        <h4 className="font-medium">变更明细（示例）</h4>
        {examples?.length ? (
          <ul className="mt-2 divide-y divide-border rounded-xl border border-border px-3">
            {examples.map(({ path, before, after }, i) => (
              <li className="space-y-1 py-3" key={i}>
                <p className="text-xs text-muted">{path}</p>
                <p><span className="text-muted">{before || "未分组"}</span> → <span className="font-medium">{after || "未分组"}</span></p>
              </li>
            ))}
          </ul>
        ) : <p className="mt-1 text-muted">{changedFiles ? "暂无示例。" : "没有文件归属变化。"}</p>}
      </div>
    </div>
  );
}

export function LibraryLayoutDialog({ library, onClose, onApplied, restoreId }: {
  library: Pick<Library, "id" | "name" | "type">;
  restoreId?: string;
  onClose: () => void;
  onApplied: (restored: boolean) => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const novel = library.type === "novel";
  const cloud = library.id.startsWith("d115_");
  const [folderView, setFolderView] = useState(!novel);
  const [query, setQuery] = useState("");
  const [folder, setFolder] = useState<FolderRule | null>(null);
  const url = `/api/admin/libraries/${encodeURIComponent(library.id)}/layout`;
  const [layout, setLayout] = useState<Layout | null>(null);
  const [draft, setDraft] = useState<Rule | null>(null);
  const [review, setReview] = useState<{ request: PreviewRequest; result: Preview } | null>(null);
  const [busy, setBusy] = useState<"loading" | "preview" | "apply" | null>("loading");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    const element = dialog.current!;
    element.showModal();
    return () => element.close();
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setBusy("loading");
    setError("");
    setReview(null);
    setLayout(null);
    apiClient.get<Layout>(url, { signal }).then(async (data) => {
      if (signal.aborted) return;
      if (restoreId) {
        if (!data.snapshots?.some(s => s.id === restoreId)) throw new Error("快照已失效，请刷新列表。");
        const request = { snapshotId: restoreId };
        const result = await apiClient.post<Preview>(`${url}/preview`, request, { signal });
        if (signal.aborted) return;
        if (!result.token || !Array.isArray(result.conflicts)) throw new Error("未能获取有效的恢复预览。");
        setReview({ request, result });
      }
      setLayout(data);
      setDraft({ depth: novel ? 0 : data.depth, editionScope: data.editionScope });
    }).catch((err: ApiError) => {
      if (!signal.aborted) setError(err.message || "读取书库规则失败");
    }).finally(() => {
      if (!signal.aborted) setBusy(null);
    });
    return () => controller.abort();
  }, [url, novel, retry, restoreId]);

  useEffect(() => {
    if (content.current) content.current.scrollTop = 0;
    if (review) content.current?.focus();
  }, [review, error, notice]);

  function editRule(rule?: Rule) {
    setNotice("");
    setError("");
    if (rule) setDraft(rule);
  }

  // 保留产生 token 的原始请求。快照只传 snapshotId，不混入尚未应用的表单值。
  async function preview(request: PreviewRequest, refresh = false) {
    setBusy("preview");
    setReview(null);
    setError("");
    setNotice("");
    try {
      if (refresh) {
        const current = await apiClient.get<Layout>(url);
        setLayout(current);
        if ("snapshotId" in request || request.folder) {
          setDraft({ depth: novel ? 0 : current.depth, editionScope: current.editionScope });
        }
        if (!("snapshotId" in request)) {
          if (request.folder) {
            const updated = folderChange(current, request.folder);
            if (!updated) {
              setNotice("书库已更新，文件夹已移除或设置已生效，请重新核对。");
              return;
            }
            request = updated;
          } else if (sameChange(current, request)) {
            setNotice("书库已更新，当前规则与所选规则相同，无需应用。");
            return;
          }
        }
      }
      const result = await apiClient.post<Preview>(`${url}/preview`, request);
      if (!result.token || !Array.isArray(result.conflicts) || (!("snapshotId" in request) && !sameChange(result, request))) {
        throw new Error("预览与所选规则不符，请重新预览。");
      }
      if (refresh) setNotice("书库数据已变化，已重新预览。请核对最新结果后再次确认。");
      setReview({ request, result });
    } catch (err) {
      const { status, message } = err as ApiError;
      if (status === 409 && !refresh) return await preview(request, true);
      setError(status === 409 ? "书库仍在变化，请稍后重新预览。" : message || "预览失败，请重试。");
    } finally {
      setBusy(null);
    }
  }

  async function apply() {
    if (busy || !layout || !review || review.result.conflicts.length) return;
    const { request, result } = review;
    const restoring = "snapshotId" in request;
    if (!restoring && sameChange(layout, request)) return;
    const change = result.folder ? `\n${result.folder.path} → ${modeLabels[result.folder.mode]}` : "";
    if (!window.confirm(`确认${restoring ? "恢复快照" : "应用规则"}到「${library.name}」？${change}\n作品数 ${result.beforeCount} → ${result.afterCount}，变更 ${result.changedFiles} 个文件。\n${restoring ? restoreNote : safetyNote}`)) return;

    setBusy("apply");
    try {
      const response = await apiClient.post<{ success: boolean }>(`${url}/apply`, { ...request, token: result.token });
      if (!response.success) throw new Error("未能完成操作，请重新预览。");
    } catch (err) {
      const { status, message } = err as ApiError;
      if (status === 409) return preview(request, true);
      setReview(null);
      setNotice("");
      setError(message || "操作失败，请重新预览。");
      setBusy(null);
      return;
    }
    onApplied(restoring);
  }

  const snapshots = [...(layout?.snapshots ?? [])]
    .sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt)).slice(0, 10);
  const snapshotId = review && "snapshotId" in review.request ? review.request.snapshotId : null;
  const snapshot = snapshots.find((s) => s.id === snapshotId);
  const applying = busy === "apply";
  const change = folderView
    ? (layout && folder ? folderChange(layout, folder) : null)
    : (layout && draft && !sameChange(layout, draft) ? draft : null);
  const currentFolder = layout?.folders?.find(item => item.path === review?.result.folder?.path);

  return (
    <dialog
      ref={dialog}
      aria-labelledby="library-layout-title"
      onCancel={(e) => { e.preventDefault(); if (!applying) onClose(); }}
      className="m-auto w-[calc(100%-1.5rem)] max-w-2xl overflow-hidden rounded-2xl border border-border bg-card p-0 text-sm text-foreground shadow-2xl backdrop:bg-black/50 backdrop:backdrop-blur-sm"
    >
      <div className="flex max-h-[90dvh] flex-col">
        <header className={`flex items-center justify-between gap-3 px-4 pt-3 sm:px-6 ${restoreId ? "" : "border-b border-border pb-3"}`}>
          <div className="min-w-0">
            <h3 id="library-layout-title" className="flex items-center gap-2 text-base font-semibold"><Layers className="h-4 w-4 text-accent" />{restoreId ? "恢复书库快照" : novel ? "作品层级与版本" : cloud ? "文件夹归组" : "作品层级与归组"}</h3>
            <p className="mt-1 truncate text-muted" title={library.name}>{library.name}</p>
          </div>
          <button type="button" aria-label="关闭" disabled={applying} onClick={onClose} className="rounded-lg p-2 text-muted hover:bg-card-hover hover:text-foreground"><X className="h-5 w-5" /></button>
        </header>
        <div ref={content} tabIndex={-1} className="min-h-0 space-y-4 overflow-y-auto overscroll-contain p-4 [overflow-wrap:anywhere] sm:p-6">
          {error && <p role="alert" className="rounded-xl bg-rose-500/10 p-3 text-rose-600 dark:text-rose-400">{error}</p>}
          {notice && <p role="status" className="rounded-xl bg-amber-500/10 p-3 text-amber-800 dark:text-amber-300">{notice}</p>}
          {busy === "loading" && <p role="status">{restoreId ? "正在预览恢复影响…" : "正在读取规则和快照…"}</p>}
          {!layout && !busy && <button type="button" className={secondary} onClick={() => setRetry(retry + 1)}>{restoreId ? "重新预览" : "重新读取"}</button>}
          {layout && draft && (
            <>
              <div className="space-y-1">
                {!cloud && <p>{novel ? "当前规则" : "当前整库规则"}：{describeRule(layout, novel)}</p>}
                <p className="text-xs leading-5 text-muted">{snapshotId ? restoreNote : safetyNote}</p>
              </div>
              {busy === "preview" ? <p role="status">正在预览影响…</p> : review ? (
                <>
                  <div className="space-y-1">
                    <h4 className="font-semibold">{snapshotId ? `恢复快照预览 · ${snapshot ? new Date(snapshot.createdAt).toLocaleString("zh-CN") : snapshotId}` : "规则变更预览"}</h4>
                    {review.result.folder ? <>
                      <p className="font-medium">{review.result.folder.path}</p>
                      <p>{currentFolder && `${modeLabels[folderMode(layout, currentFolder)]} → `}{modeLabels[review.result.folder.mode]}</p>
                      <p className="text-xs text-muted">仅修改此处的规则，下级目录中更具体的规则仍然优先。</p>
                    </> : <p>目标规则：{describeRule(review.result, novel)}</p>}
                  </div>
                  <Impact preview={review.result} />
                  <div className={`flex flex-wrap items-center justify-end gap-2 ${restoreId ? "ys-actions" : "border-t border-border pt-4"}`}>
                    <button type="button" className={restoreId ? "ys-secondary" : secondary} disabled={applying} onClick={() => {
                      if (restoreId) return onClose();
                      setReview(null); setNotice("");
                    }}>{restoreId ? "取消" : "返回设置"}</button>
                    <button type="button" className={restoreId ? "ys-primary" : primary} disabled={applying || !!review.result.conflicts.length || (!snapshotId && sameChange(layout, review.result))} onClick={apply}>
                      {applying ? "处理中…" : snapshotId ? "确认恢复快照" : "确认应用规则"}
                    </button>
                  </div>
                </>
              ) : restoreId ? (
                <button type="button" className={secondary} disabled={!!busy} onClick={() => setRetry(n => n + 1)}>重新预览</button>
              ) : (
                <>
                  {!novel && !cloud && <div role="group" aria-label="规则范围" className="flex gap-2">
                    <button type="button" className={folderView ? primary : secondary} aria-pressed={folderView} onClick={() => { setFolderView(true); editRule(); }}>文件夹归组</button>
                    <button type="button" className={folderView ? secondary : primary} aria-pressed={!folderView} onClick={() => { setFolderView(false); editRule(); }}>整库层级与版本</button>
                  </div>}
                  {folderView ? <FolderEditor layout={layout} query={query} folder={folder}
                    onSearch={value => { setQuery(value); setFolder(null); editRule(); }}
                    onChange={value => { setFolder(value); editRule(); }} /> : !cloud && <div className={novel ? "" : "grid gap-4 sm:grid-cols-2"}>
                    {!novel && (
                      <label className="min-w-0 font-medium">作品目录深度
                        <select className={selectStyle} value={draft.depth} onChange={(e) => editRule({ ...draft, depth: Number(e.target.value) })}>
                          <option value={0}>自动（原有规则）</option>
                          {Array.from({ length: 8 }, (_, i) => <option key={i} value={i + 1}>第 {i + 1} 层</option>)}
                        </select>
                        <span className="mt-1 block text-xs font-normal leading-5 text-muted">从书库根目录往下数，例如“作者 / 作品 / 卷”中的作品目录是第 2 层。</span>
                      </label>
                    )}
                    <label className="block min-w-0 font-medium">版本匹配范围
                      <select className={selectStyle} value={draft.editionScope} onChange={(e) => editRule({ ...draft, editionScope: e.target.value as Rule["editionScope"] })}>
                        {Object.entries(scopeLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
                      </select>
                      <span className="mt-1 block text-xs font-normal leading-5 text-muted">跨库时，仅用户有权访问的版本相互关联，不会移动或合并不同书库的作品。</span>
                    </label>
                  </div>}
                  <div className="flex flex-wrap items-center justify-end gap-3">
                    {!change && (!folderView || folder) && <span className="text-xs text-muted">规则未修改</span>}
                    <button type="button" className={primary} disabled={!change} onClick={() => change && preview(change)}>预览影响</button>
                  </div>
                  <section className="border-t border-border pt-4">
                    <h4 className="font-semibold">最近 10 份快照</h4>
                    {!snapshots.length && <p className="mt-2 text-muted">暂无快照</p>}
                    <ul className="divide-y divide-border">
                      {snapshots.map((s) => (
                        <li key={s.id} className="flex flex-wrap items-center justify-between gap-2 py-3">
                          <div className="min-w-0">
                            <time dateTime={s.createdAt}>{new Date(s.createdAt).toLocaleString("zh-CN")}</time>
                            <p className="mt-1 text-xs leading-5 text-muted">{describeRule(s, novel)} · {s.workCount} 部作品 · {s.fileCount} 个文件</p>
                          </div>
                          <div className="flex flex-wrap items-center gap-3">
                            <a download href={apiPath(`${url}/snapshots/${encodeURIComponent(s.id)}`)} className="inline-flex items-center gap-1 py-2 text-muted hover:text-foreground">
                              <Download className="h-4 w-4" />下载 JSON
                            </a>
                            <button type="button" className={secondary} onClick={() => preview({ snapshotId: s.id })}>预览恢复</button>
                          </div>
                        </li>
                      ))}
                    </ul>
                  </section>
                </>
              )}
            </>
          )}
        </div>
      </div>
    </dialog>
  );
}
