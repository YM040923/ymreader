"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { X } from "lucide-react";
import { fetchComicLocation, updateWorkEditions } from "@/api/works";
import { invalidateWorksCache } from "@/hooks/useWorks";
import { apiPath } from "@/lib/base-path";
import { apiClient } from "@/lib/apiClient";
import { formatFileSize } from "@/lib/comic-utils";
import { useDialogA11y } from "@/lib/dialog-a11y";
import { useTranslation } from "@/lib/i18n";
import { buildFileLocationPath, editionSelectionError, getWorkFiles, unitFormat } from "@/lib/work-model";
import type { ComicLocation, EditionAction, Work } from "@/types/work";
import { RelatedEditions } from "./EditionPicker";
import { Pagination } from "./Pagination";
import { useToast } from "./Toast";

const button = "rounded-lg border border-border/60 px-3 py-2 text-xs hover:border-accent/50 hover:text-accent disabled:opacity-40";
const actions = { bind: "设为同卷版本", split: "取消绑定并排除聚合", auto: "恢复自动聚合" };

type FileProps = { canManage: boolean; libraries: { id: string; name: string }[] };

function FileLocation({ comicId, canManage, libraries }: FileProps & { comicId: string }) {
  const toast = useToast();
  const [location, setLocation] = useState<ComicLocation | null>(null);
  const [failed, setFailed] = useState(false);
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    let cancelled = false;
    setFailed(false);
    fetchComicLocation(comicId).then((result) => {
      if (!cancelled) setLocation(result);
    }).catch(() => { if (!cancelled) setFailed(true); });
    return () => { cancelled = true; };
  }, [comicId, retry]);

  const copy = async (path: string) => {
    try {
      if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(path);
      else {
        // LAN deployments over HTTP may not expose the clipboard API.
        const input = document.createElement("textarea");
        input.value = path;
        input.style.position = "fixed";
        input.style.opacity = "0";
        document.body.appendChild(input);
        try {
          input.select();
          if (!document.execCommand("copy")) throw new Error();
        } finally {
          input.remove();
        }
      }
      toast.success("路径已复制");
    } catch {
      toast.warning("复制失败，请手动选择路径复制");
    }
  };
  return (
    <div className="rounded-xl bg-background/70 px-3 py-2 text-xs">
      {!location && (failed ? <button className={button} onClick={() => setRetry((n) => n + 1)}>位置加载失败，重试</button> : "正在查询位置…")}
      {location && (
        <>
          <p className="select-text break-all py-1">相对路径：{location.relativePath}</p>
          {canManage && location.absolutePath && <p className="select-text break-all py-1">绝对路径：{location.absolutePath}</p>}
          {!location.exists && <p className="text-amber-500">原文件不存在</p>}
          <div className="mt-2 flex flex-wrap gap-2">
            <button className={button} onClick={() => copy(location.relativePath)}>复制路径</button>
            {canManage && location.absolutePath && <button className={button} onClick={() => copy(location.absolutePath!)}>复制绝对路径</button>}
            <Link className={button} href={buildFileLocationPath(location)}>定位到目录</Link>
            {location.exists && !location.isFolder && location.canDownload && (
              <a className={button} href={apiPath(`/api/comics/${encodeURIComponent(comicId)}/download`)} download>下载原件</a>
            )}
          </div>
        </>
      )}
      <RelatedEditions comicId={comicId} libraries={libraries} />
    </div>
  );
}

export function WorkFilesDialog({ work, canManage, libraries, onClose, onUpdated }: FileProps & {
  work: Work;
  onClose: () => void;
  onUpdated: (workRemoved?: boolean) => Promise<void>;
}) {
  const t = useTranslation();
  const toast = useToast();
  const files = useMemo(() => getWorkFiles(work), [work]);
  const [page, setPage] = useState(1);
  const [size, setSize] = useState(20);
  const [query, setQuery] = useState("");
  const [expanded, setExpanded] = useState("");
  const [selected, setSelected] = useState(new Set<string>());
  const [pending, setPending] = useState<EditionAction | "remove" | null>(null);
  const [review, setReview] = useState<"records" | "disk" | null>(null);
  const reviewed = useMemo(() => files.filter(({ unit }) => selected.has(unit.comicId)), [files, selected]);
  const versionGroups = useMemo(() => {
    const groups = new Map<string, string[]>();
    for (const volume of work.units) {
      if (!volume.editions || volume.editions.length < 2) continue;
      const ids = volume.editions.map(edition => edition.comicId);
      for (const id of ids) groups.set(id, ids);
    }
    return groups;
  }, [work]);
  const removable = reviewed.length === selected.size && selected.size > 0 && selected.size <= 500 &&
    reviewed.every(({ unit, whole }) => whole && unit.relativePath && !/[\\/]$/.test(unit.relativePath));
  const [error, setError] = useState("");
  const matches = useMemo(() => {
    const term = query.trim().toLowerCase();
    return term ? files.filter(({ unit }) => `${unit.relativePath || unit.title} ${unitFormat(unit)}`.toLowerCase().includes(term)) : files;
  }, [files, query]);
  const close = () => {
    if (pending) return;
    if (review) setReview(null);
    else onClose();
  };
  const remove = async () => {
    if (!canManage || !removable || !review || pending) return;
    const deleteFiles = review === "disk";
    const targets = reviewed.map(({ unit }) => ({ comicId: unit.comicId, unitId: unit.id, relativePath: unit.relativePath! }));
    const dirs = new Set(targets.map(file => file.relativePath.replace(/\\/g, "/").split("/").slice(0, -1).join("/") || "根目录"));
    const expanded = deleteFiles && dirs.size > 1;
    if (expanded && !window.confirm(`即将从 ${dirs.size} 个目录永久删除选中的 ${targets.length} 个原文件，确认继续？\n${[...dirs].join("\n")}`)) return;
    setPending("remove");
    setError("");
    try {
      const result = await apiClient.post<{ success: boolean; deletedCount: number; workRemoved: boolean }>(
        `/api/works/${encodeURIComponent(work.id)}/remove-files`,
        { files: targets, deleteFiles, confirmExpandedDelete: expanded }, { timeout: 120000 },
      );
      if (!result.success || result.deletedCount !== targets.length) throw new Error("未能确认全部处理结果，请核对文件");
      invalidateWorksCache();
      toast.success(deleteFiles ? `已删除 ${result.deletedCount} 个源文件` : `已移除 ${result.deletedCount} 条记录，原件已保留`);
      await onUpdated(result.workRemoved);
    } catch (reason) {
      invalidateWorksCache();
      toast.error(typeof reason === "object" && reason && "message" in reason ? String(reason.message) : "未能确认处理结果，请刷新核对");
      await onUpdated();
    } finally {
      setPending(null);
    }
  };
  useDialogA11y(true, "work-files", close);
  const select = (id: string) => {
    const next = new Set(selected);
    if (!next.delete(id)) next.add(id);
    setSelected(next);
    setError("");
  };
  const apply = async (action: EditionAction) => {
    if (!canManage || pending || editionSelectionError(files, selected, action)) return;
    if (!window.confirm(`对已选的 ${selected.size} 个文件执行「${actions[action]}」？\n仅更改版本关系，不拆分作品。`)) return;
    setPending(action);
    setError("");
    try {
      await updateWorkEditions(work, action, selected);
      invalidateWorksCache();
      setSelected(new Set());
      toast.success(`已更新 ${selected.size} 个文件的版本设置`);
      await onUpdated();
    } catch (reason) {
      setError(typeof reason === "object" && reason && "message" in reason ? String(reason.message) : "版本设置失败，请重试");
    } finally {
      setPending(null);
    }
  };
  const bindError = editionSelectionError(files, selected, "bind");
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-3 sm:p-6">
      <div className="absolute inset-0 bg-black/60 backdrop-blur-sm animate-backdrop-in" onClick={close} />
      <section id="work-files" role="dialog" aria-modal="true" aria-labelledby="work-files-title"
        className="relative flex max-h-[90dvh] w-full max-w-3xl flex-col overflow-hidden rounded-2xl border border-border bg-card p-4 text-foreground shadow-2xl animate-modal-in sm:p-5">
        <div className="flex items-center justify-between gap-3">
          <h2 id="work-files-title" className="text-base font-semibold">作品文件 · {files.length}</h2>
          <button type="button" disabled={!!pending} onClick={close} title="关闭" className="rounded-lg p-1.5 text-muted hover:bg-background"><X className="h-4 w-4" /></button>
        </div>
        {review && canManage ? <>
          <h3 className="mt-4 text-sm font-semibold">{review === "disk" ? "永久删除源文件" : "仅从库移除"} · {reviewed.length} 个文件</h3>
          <p className="my-2 text-sm text-muted">
            {reviewed.length === files.length && "已选中全部文件，整部作品将从书库移除。"}
            {review === "disk" ? "同时删除服务器磁盘原件，无法撤销。" : "保留服务器原件，后续扫描会跳过这些文件。"}
            所选文件的阅读记录也会移除。
          </p>
          <ul className="min-h-0 space-y-1 overflow-auto break-all text-sm">
            {reviewed.map(({ unit }) => <li key={unit.comicId}>{unit.relativePath}</li>)}
          </ul>
          <div className="mt-4 flex justify-end gap-2">
            <button type="button" className={button} disabled={!!pending} onClick={close}>取消</button>
            <button type="button" disabled={!!pending || !removable} className={`${button} text-red-500`} onClick={remove}>
              {pending ? "正在处理…" : review === "disk" ? "确认永久删除" : "确认仅移除"}
            </button>
          </div>
        </> : <>
        <input value={query} onChange={(event) => { setQuery(event.target.value); setPage(1); setExpanded(""); }}
          placeholder="搜索文件路径或格式" aria-label="搜索文件路径或格式" className="my-3 w-full shrink-0 rounded-lg border border-border bg-background px-3 py-2 text-sm focus:border-accent" />
        {canManage && <div className="mb-2 max-h-[32dvh] space-y-2 overflow-y-auto text-xs text-muted">
          <p>仅可选择同一作品的整本文件。绑定同卷需不同格式，拆分作品请用「更多 → 拆分单元」。</p>
          {selected.size > 0 && <div className="flex flex-wrap items-center gap-2">
            <button disabled={!!pending} className="text-accent" onClick={() => { setSelected(new Set()); setError(""); }}>已选 {selected.size} · 清空</button>
            {(["bind", "split", "auto"] as const).map((action) => (
              <button key={action} type="button" className={button} disabled={!!pending || (action === "bind" && !!bindError)} onClick={() => apply(action)}>
                {pending === action ? "保存中…" : actions[action]}
              </button>
            ))}
            <button type="button" className={button} disabled={!!pending || !removable} onClick={() => setReview("records")}>仅从库移除</button>
            <button type="button" className={`${button} text-red-500`} disabled={!!pending || !removable} onClick={() => setReview("disk")}>从磁盘删除</button>
          </div>}
          {selected.size > 500 && <p>一次最多移除 500 个文件，请分批选择。</p>}
          {selected.size > 0 && !removable && selected.size <= 500 && <p>只能移除具有完整路径的独立文件，不能删除目录或包内单话。</p>}
          {selected.size > 1 && bindError && <p>{bindError}</p>}
          {error && <p role="alert" className="text-rose-400">{error}</p>}
        </div>}
        <div key={`${page}:${size}:${query}`} className="min-h-0 divide-y divide-border/50 overflow-y-auto overscroll-contain">
          {matches.slice((page - 1) * size, page * size).map(({ unit, whole, unitCount }) => {
            const id = unit.comicId;
            const path = unit.relativePath || unit.title;
            const group = versionGroups.get(id);
            const allSelected = group?.every(key => selected.has(key));
            return (
              <div key={id} className="py-2">
                <div className="flex items-center gap-3">
                  {canManage && <input type="checkbox" aria-label={`选择 ${path}`} disabled={!whole || !!pending} checked={selected.has(id)} onChange={() => select(id)} className="h-4 w-4 shrink-0 accent-accent" />}
                  <button type="button" disabled={!!pending} className="flex min-w-0 flex-1 items-center justify-between gap-2 py-1 text-left text-sm hover:text-accent"
                    aria-expanded={expanded === id} onClick={() => setExpanded(expanded === id ? "" : id)}>
                    <span className="min-w-0 break-all">{path}
                      <span className="mt-1 block text-xs text-muted">{unitFormat(unit)}{unit.fileSize != null && ` · ${formatFileSize(unit.fileSize)}`} · {whole ? `${unit.pageCount || "?"} 页` : `包内 ${unitCount} 个单元`}
                        {unit.editionMode === "bound" && " · 已绑定"}
                        {unit.editionMode === "separate" && " · 已排除自动聚合"}
                      </span>
                    </span>
                    <span className="shrink-0 text-xs text-accent">{expanded === id ? "收起" : "文件位置"}</span>
                  </button>
                  {canManage && whole && group && <button type="button" disabled={!!pending}
                    className="shrink-0 py-2 text-xs text-accent" onClick={() => {
                      const next = new Set(selected);
                      for (const key of group) {
                        if (allSelected) next.delete(key);
                        else next.add(key);
                      }
                      setSelected(next);
                      setError("");
                    }}>{allSelected ? "取消同卷全选" : `同卷全选 (${group.length})`}</button>}
                </div>
                {expanded === id && <FileLocation comicId={id} canManage={canManage} libraries={libraries} />}
              </div>
            );
          })}
          {!matches.length && <p className="py-6 text-center text-sm text-muted">未找到文件</p>}
        </div>
        <Pagination currentPage={page} totalItems={matches.length} totalPages={Math.ceil(matches.length / size)} pageSize={size} t={t}
          onPageChange={(next) => { setPage(next); setExpanded(""); }} onPageSizeChange={(next) => { setSize(next); setPage(1); setExpanded(""); }} />
        </>}
      </section>
    </div>
  );
}
