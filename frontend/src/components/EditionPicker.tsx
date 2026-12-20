"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { useLocation } from "react-router-dom";
import { fetchComicEditions } from "@/api/works";
import { formatFileSize } from "@/lib/comic-utils";
import { buildEditionReaderPath, getUnitEditions, unitFormat, unitProgress } from "@/lib/work-model";
import type { ComicEdition, Work, WorkUnit } from "@/types/work";

export function UnitEditions({ unit, work, currentId, onOpen, dark = false }: {
  unit: WorkUnit;
  work: Work;
  currentId?: string;
  onOpen: (edition: WorkUnit, page: number) => void;
  dark?: boolean;
}) {
  const editions = getUnitEditions(unit);
  if (editions.length < 2) return null;
  return (
    <div className={`flex flex-wrap gap-1.5 ${dark ? "px-2 pb-2" : "p-2 pt-0"}`}>
      {editions.map((edition, index) => {
        const { page, started } = unitProgress(edition, work);
        const current = edition.id === currentId;
        const label = current && dark ? "当前" : started ? `续读 ${page - edition.startPage + 1}` : "阅读";
        return (
          <button key={edition.id} type="button" title={edition.relativePath || edition.title}
            disabled={dark && current} onClick={() => onOpen(edition, page)}
            className={`flex flex-wrap items-center gap-1 rounded-lg border px-2 py-1.5 text-xs transition-colors ${
              current ? "border-accent/40 bg-accent/10 text-accent" : dark
                ? "border-white/10 text-white/75 hover:bg-white/10"
                : "border-border/60 text-muted hover:border-accent/50 hover:text-accent"
            }`}>
            <span className="font-semibold">版本 {index + 1} · {unitFormat(edition)}</span>
            <span>{edition.fileSize && edition.fileSize > 0 ? formatFileSize(edition.fileSize) : "大小未知"}</span>
            {(edition.copies ?? 1) > 1 && <span>{edition.copies} 份相同文件已折叠</span>}
            <span>{edition.pageCount || "?"} 页</span>
            <span>{label}</span>
          </button>
        );
      })}
    </div>
  );
}

// Remount for each physical file; related results (including other libraries) are read-only.
export function RelatedEditions({ comicId, beforeOpen, libraries }: {
  comicId: string;
  beforeOpen?: () => Promise<void>;
  libraries?: { id: string; name: string }[];
}) {
  const router = useRouter();
  const { state } = useLocation();
  const [items, setItems] = useState<ComicEdition[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [switching, setSwitching] = useState(false);
  const load = async () => {
    setLoading(true);
    setError("");
    try {
      setItems(await fetchComicEditions(comicId));
    } catch {
      setError("版本加载失败，请重试");
    } finally {
      setLoading(false);
    }
  };
  const open = async (edition: ComicEdition) => {
    if (switching || edition.id === comicId) return;
    setSwitching(true);
    if (beforeOpen) await beforeOpen();
    const path = buildEditionReaderPath(edition);
    if (beforeOpen) router.replace(path, state?.fromWorkDetail === edition.workId ? state : undefined);
    else router.push(path);
  };
  const mode = { bound: "手动绑定", separate: "已排除", auto: "自动" };
  return (
    <div className={`my-3 space-y-2 text-xs ${beforeOpen ? "text-white/70" : "text-muted"}`}>
      {items === null ? (
        <button type="button" disabled={loading} onClick={load} className="rounded-lg border border-current/20 px-3 py-2 hover:text-accent">
          {loading ? "加载中…" : error || "查看相关版本（含其他书库）"}
        </button>
      ) : (
        <>
          <p>相关版本 · 各自保存进度</p>
          {items.map((edition, index) => {
            const current = edition.id === comicId;
            const measure = edition.type === "novel" ? "章" : "页";
            const library = libraries?.find((entry) => entry.id === edition.libraryId)?.name || edition.libraryId;
            const started = edition.lastReadAt || edition.lastReadPage > 0;
            return (
              <button key={edition.id} type="button" disabled={switching || current} onClick={() => open(edition)}
                className="block w-full rounded-lg border border-current/20 p-2 text-left enabled:hover:text-accent">
                <span className="block break-all">
                  {items.length > 1 && `版本 ${index + 1} · `}{unitFormat(edition)} · {edition.fileSize > 0 ? formatFileSize(edition.fileSize) : "大小未知"} · {edition.pageCount || "?"} {measure} · {current ? "当前文件" : started ? `续读第 ${edition.lastReadPage + 1} ${measure}` : "开始阅读"}
                </span>
                <span className="mt-1 block break-all opacity-80">{library} · {edition.relativePath || edition.title}{edition.editionMode ? ` · ${mode[edition.editionMode]}` : ""}</span>
              </button>
            );
          })}
          {!items.some((entry) => entry.id !== comicId) && <p>暂无其他可读版本</p>}
        </>
      )}
    </div>
  );
}
