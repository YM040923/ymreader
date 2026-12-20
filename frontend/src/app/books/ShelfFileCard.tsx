import { useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { Copy, Folder, X } from "lucide-react";
import { fetchComicLocation } from "@/api/works";
import { useToast } from "@/components/Toast";
import NSFWCoverGuard from "@/components/NSFWCoverGuard";
import { usePrivacyMode } from "@/hooks/usePrivacyMode";
import { isNSFW } from "@/lib/nsfw";
import { apiPath } from "@/lib/base-path";
import { formatFileSize } from "@/lib/comic-utils";
import { buildFileLocationPath, unitFormat } from "@/lib/work-model";
import type { ComicLocation } from "@/types/work";
import { shelfFilePath, type ShelfFile } from "./shelf-model";

function LocationDialog({ file, canManage, close }: {
  file: ShelfFile; canManage: boolean; close: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [location, setLocation] = useState<ComicLocation>();
  const [failed, setFailed] = useState(false);
  const router = useRouter();
  const toast = useToast();
  useEffect(() => {
    let cancelled = false;
    dialog.current?.showModal();
    fetchComicLocation(file.id)
      .then(data => { if (!cancelled) setLocation(data); })
      .catch(() => { if (!cancelled) setFailed(true); });
    return () => { cancelled = true; };
  }, [file.id]);

  const copy = async (value: string) => {
    try {
      await navigator.clipboard.writeText(value);
    } catch {
      // 局域网 HTTP 下剪贴板 API 可能不可用，选区必须在模态框内。
      const field = document.createElement("textarea");
      field.value = value;
      field.style.position = "fixed";
      field.style.opacity = "0";
      dialog.current?.appendChild(field);
      try {
        field.select();
        if (!document.execCommand("copy")) throw new Error();
      } catch {
        toast.warning("复制失败，请长按路径手动复制");
        return;
      } finally { field.remove(); }
    }
    toast.success("路径已复制");
  };
  const pathRow = (label: string, path: string) => (
    <div className="mt-3 flex items-center gap-2 rounded-lg bg-background p-3">
      <div className="min-w-0 flex-1"><p className="text-xs text-muted">{label}</p>
        <p className="mt-1 select-text break-all text-sm">{path}</p>
      </div>
      <button type="button" className="shrink-0 p-2 text-muted hover:text-accent" title={`复制${label}`} onClick={() => copy(path)}><Copy className="h-4 w-4" /></button>
    </div>
  );
  return (
    <dialog ref={dialog} onCancel={close} aria-label="文件位置" className="m-auto w-[92vw] max-w-lg rounded-2xl bg-card p-5 text-foreground backdrop:bg-black/50">
      <div className="flex items-center justify-between"><h3 className="font-medium">文件位置</h3>
        <button title="关闭" onClick={close} className="p-2 text-muted hover:text-foreground"><X className="h-4 w-4" /></button>
      </div>
      {!location ? <p className="text-sm text-muted">{failed ? "无法获取文件位置" : "加载中…"}</p> : <>
        {pathRow("相对路径", location.relativePath)}
        {canManage && location.libraryId === file.libraryId && location.absolutePath && pathRow("绝对路径", location.absolutePath)}
        <div className="mt-4 flex flex-wrap items-center justify-end gap-3 text-sm">
          {!location.exists && <span className="mr-auto text-muted">文件不存在</span>}
          {location.canDownload && location.exists && !location.isFolder && (
            <a download href={apiPath(`/api/comics/${encodeURIComponent(location.comicId)}/download`)} className="text-accent">下载</a>
          )}
          <button className="library-primary" onClick={() => router.push(buildFileLocationPath(location))}>打开所在目录</button>
        </div>
      </>}
    </dialog>
  );
}

export default function ShelfFileCard({ file, focused, canManage, viewMode }: {
  file: ShelfFile; focused: boolean; canManage: boolean; viewMode: "grid" | "list";
}) {
  const [editionId, setEditionId] = useState(file.id);
  const [showLocation, setShowLocation] = useState(false);
  const card = useRef<HTMLElement>(null);
  const router = useRouter();
  const list = viewMode === "list";
  const editions = file.editions || [];
  const selected = editionId === file.id ? file : editions.find(item => item.id === editionId) ?? file;
  const open = () => router.push(shelfFilePath(selected));
  useEffect(() => {
    if (focused) card.current?.scrollIntoView({ block: "center" });
  }, [focused]);

  const { enabled, blurNSFW } = usePrivacyMode();
  const started = !!selected.lastReadAt || selected.lastReadPage > 0;
  const measure = selected.type === "novel" ? "章" : "页";
  return (
    <article ref={card} className={`library-book-card ${list ? "library-book-row" : ""} ${focused ? "library-selected" : ""}`}>
      <div className="library-book-cover">
        <NSFWCoverGuard key={selected.id} src={apiPath(selected.coverUrl || `/api/comics/${encodeURIComponent(selected.id)}/thumbnail`)}
          alt={selected.title} isNSFW={isNSFW({ title: selected.title, filename: selected.relativePath })}
          blurEnabled={enabled && blurNSFW} fill unoptimized className="object-contain" />
        <button type="button" onClick={open} aria-label={`${selected.type === "novel" ? "阅读" : "详情"} ${selected.title}`} className="absolute inset-0" />
      </div>
      <div className="library-book-copy">
        <div className="library-book-heading">
          <h3 className="library-book-title"><button type="button" onClick={open} title={selected.title}>{selected.title}</button></h3>
          <button type="button" title="查看位置" aria-label={`查看位置 ${selected.title}`} onClick={() => setShowLocation(true)} className="library-book-action"><Folder size={17} /></button>
        </div>
        <p className="library-book-meta truncate" dir="auto" title={selected.relativePath}>{selected.relativePath}</p>
        <p className="library-book-facts">
          {selected.libraryId.startsWith("d115_") && <span className="library-source">115 网盘</span>}
          {selected.pageCount > 0 && <span>{selected.pageCount} {measure}</span>}
          <span className={started ? "library-progress" : ""}>{started ? `第 ${Math.max(0, selected.lastReadPage || 0) + 1} ${measure}` : "未读"}</span>
        </p>
        <div className="library-book-extra">
          <span>{unitFormat(selected)}</span>
          <span>{formatFileSize(selected.fileSize)}</span>
          {editions.length > 1 && (
            <select aria-label="选择阅读版本" value={selected.id} onChange={e => setEditionId(e.target.value)} className="library-edition">
              {editions.map(item => <option key={item.id} value={item.id}>{unitFormat(item)} · {item.relativePath}</option>)}
            </select>
          )}
        </div>
      </div>
      {showLocation && <LocationDialog file={selected} canManage={canManage && file.libraryId === selected.libraryId} close={() => setShowLocation(false)} />}
    </article>
  );
}
