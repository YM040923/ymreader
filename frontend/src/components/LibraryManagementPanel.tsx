"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle, Check, Cloud, Copy, Database, Edit, FolderOpen, Layers, MoreHorizontal,
  Plus, RefreshCw, Save, ScanLine, Search, ShieldAlert, ToggleLeft, ToggleRight, Trash2, X,
  ArrowUp, ArrowDown, GripVertical, BookOpen, Files, FilePlus2, LockKeyhole, Globe, LibraryBig,
} from "lucide-react";
import { useAuth } from "@/lib/auth-context";
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import {
  fetchLibraries, createLibrary, updateLibrary, deleteLibrary, previewLibraryOwnership,
  reconcileLibraryOwnership, scanLibrary, reorderLibraries,
  type Library as LibraryType, type LibraryOwnershipPreview,
} from "@/api/libraries";
import { Drive115Panel, Drive115SyncControls, useDrive115 } from "@/components/Drive115Panel";
import { FolderBrowser } from "@/components/FolderBrowser";
import { LibraryLayoutDialog } from "@/components/LibraryLayoutDialog";
import { invalidateWorksCache } from "@/hooks/useWorks";
import { useScraperStore } from "@/hooks/useScraperStore";
import { useSiteSettings } from "@/hooks/useSiteSettings";
import { startLibraryScrape } from "@/lib/stores/scraper-batch-actions";
import "./LibraryManagementPanel.css";

const typeNames = { comic: "漫画", novel: "小说", mixed: "混合" };
const isDrive115 = (library: LibraryType) => library.id.startsWith("d115_");
const pathsOf = (library: LibraryType) => library.rootPaths?.length ? library.rootPaths : [library.rootPath];
type Notify = (msg: string, isError?: boolean) => void;

function LibraryEditor({ library, onClose, onSaved }: {
  library?: LibraryType;
  onClose: () => void;
  onSaved: (created?: LibraryType, autoScan?: boolean) => void;
}) {
  const cloud = library && isDrive115(library);
  const [name, setName] = useState(library?.name ?? "");
  const [type, setType] = useState<LibraryType["type"]>(library?.type ?? "comic");
  const [defaultAccess, setDefaultAccess] = useState<LibraryType["defaultAccess"]>(library?.defaultAccess ?? "private");
  const [scanEnabled, setScanEnabled] = useState(library?.scanEnabled ?? true);
  const [enabled, setEnabled] = useState(library?.enabled ?? true);
  const [paths, setPaths] = useState<string[]>(library && !cloud ? pathsOf(library) : []);
  const [browseOpen, setBrowseOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  async function save() {
    const rootPaths = paths.filter(path => path.trim());
    if (!name.trim() || (!cloud && !rootPaths.length)) {
      setError(cloud ? "名称不能为空" : "名称和路径不能为空");
      return;
    }
    if (saving) return;
    setSaving(true);
    setError("");
    try {
      const basic = { name: name.trim(), defaultAccess, enabled };
      if (library) {
        await updateLibrary(library.id, cloud ? basic : { ...basic, type, rootPaths, scanEnabled });
        onSaved();
      } else {
        const created = await createLibrary({ name: name.trim(), defaultAccess, type, rootPaths, scanEnabled });
        onSaved(created, scanEnabled);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存书库失败");
    } finally {
      setSaving(false);
    }
  }

  return (
    <>
      <form className="ym-lib-editor" onSubmit={e => { e.preventDefault(); void save(); }}>
        <header>
          <h3>{library ? "编辑书库" : "创建本地书库"}</h3>
          <button type="button" aria-label="关闭编辑" disabled={saving} onClick={onClose}><X /></button>
        </header>
        {cloud && <p>115 网盘 · 只读漫画库，文件夹固定，仅支持手动同步。</p>}
        <fieldset disabled={saving}>
          <label>书库名称<input required value={name} onChange={e => setName(e.target.value)} placeholder="例如：家庭漫画" /></label>
          {!cloud && (
            <label>书库类型
              <select value={type} onChange={e => setType(e.target.value as LibraryType["type"])}>
                <option value="comic">漫画</option><option value="novel">小说</option><option value="mixed">混合</option>
              </select>
            </label>
          )}
          <label>默认可见性
            <select value={defaultAccess} onChange={e => setDefaultAccess(e.target.value as LibraryType["defaultAccess"])}>
              <option value="private">私密 — 仅授权用户可查看</option>
              <option value="public">公开 — 所有登录用户可查看</option>
            </select>
            <small>{defaultAccess === "public" ? "无需单独勾选用户权限" : "请为用户单独授权或通过权限组授权"}</small>
          </label>
          <div className="ym-lib-tools">
            {library && <label><input type="checkbox" checked={enabled} onChange={e => setEnabled(e.target.checked)} />启用书库</label>}
            {!cloud && <label><input type="checkbox" checked={scanEnabled} onChange={e => setScanEnabled(e.target.checked)} />{library ? "自动扫描" : "创建后自动扫描"}</label>}
          </div>
          {!cloud && (
            <div className="ym-lib-paths">
              根目录路径
              {paths.map((path, index) => (
                <div key={index}>
                  <input aria-label={`根目录 ${index + 1}`} value={path} placeholder="例如：/mnt/comics 或 D:\Comics"
                    onChange={e => setPaths(paths.map((p, i) => i === index ? e.target.value : p))} />
                  <button type="button" aria-label={`移除路径 ${index + 1}`} onClick={() => setPaths(paths.filter((_, i) => i !== index))}><X /></button>
                </div>
              ))}
              <div className="ym-lib-tools">
                <button type="button" onClick={() => setBrowseOpen(true)}><FolderOpen />浏览添加</button>
                <button type="button" onClick={() => setPaths([...paths, ""])}><Plus />手动添加</button>
              </div>
            </div>
          )}
        </fieldset>
        {error && <p role="alert">{error}</p>}
        <div className="ym-lib-tools">
          <button className="ym-lib-action" type="submit" disabled={saving}><Save />{saving ? "保存中…" : library ? "保存修改" : "创建书库"}</button>
          <button type="button" disabled={saving} onClick={onClose}>取消</button>
        </div>
      </form>
      {!cloud && browseOpen && (
        <FolderBrowser open={browseOpen} onClose={() => setBrowseOpen(false)} onSelect={path => {
          setPaths(prev => {
            const emptyIndex = prev.findIndex(p => !p.trim());
            return emptyIndex < 0 ? [...prev, path] : prev.map((p, i) => i === emptyIndex ? path : p);
          });
        }} />
      )}
    </>
  );
}

function OwnershipWarnings({ preview, notify, onChanged }: {
  preview: LibraryOwnershipPreview; notify: Notify; onChanged: () => void;
}) {
  const [reconciling, setReconciling] = useState(false);
  const [rootOwnerSelections, setRootOwnerSelections] = useState<Record<string, string>>({});
  const rootConflictGroups = useMemo(() => {
    const grouped = new Map<string, Map<string, string>>();
    for (const conflict of preview.rootConflicts || []) {
      const options = grouped.get(conflict.path) || new Map<string, string>();
      options.set(conflict.libraryId, conflict.libraryName);
      options.set(conflict.otherLibraryId, conflict.otherLibraryName);
      grouped.set(conflict.path, options);
    }
    return Array.from(grouped, ([path, options]) => ({ path, options: Array.from(options) }));
  }, [preview]);

  async function handleReconcileOwnership() {
    const owners: Record<string, string> = {};
    for (const { path, options } of rootConflictGroups) {
      if (!options.some(([id]) => id === rootOwnerSelections[path])) {
        notify("请先为每个重复根目录选择保留的书库", true);
        return;
      }
      owners[path] = rootOwnerSelections[path];
    }
    const conflicts = rootConflictGroups.length > 0;
    if (!preview.canReconcile && !conflicts) return;
    if (!window.confirm(conflicts
      ? "将按所选书库归属合并重复目录中的记录。完成后仍需修改其他书库的重复路径，原始文件不会被删除。是否继续？"
      : `将修复 ${preview.issueCount} 个归属问题，并合并 ${preview.duplicateRows} 条重复记录。原始文件不会被删除，是否继续？`)) return;
    try {
      setReconciling(true);
      const result = await reconcileLibraryOwnership(owners);
      notify(conflicts ? `记录合并完成，请继续修改重复书库路径；本次处理 ${result.reconciled} 项`
        : `归属修复完成：处理 ${result.reconciled} 项，合并 ${result.mergedRows} 条重复记录`);
      onChanged();
    } catch (err) {
      notify(err instanceof Error ? err.message : "归属修复失败", true);
    } finally {
      setReconciling(false);
    }
  }

  return (
    <aside className="ym-lib-warning">
      {rootConflictGroups.length > 0 && (
        <>
          <p><ShieldAlert /> 检测到重复书库根目录，相关目录已暂停扫描</p>
          {rootConflictGroups.map(({ path, options }) => (
            <label key={path}>{path}
              <select value={rootOwnerSelections[path] || ""} onChange={e => setRootOwnerSelections({ ...rootOwnerSelections, [path]: e.target.value })}>
                <option value="">选择保留书库</option>
                {options.map(([id, name]) => <option key={id} value={id}>{name}</option>)}
              </select>
            </label>
          ))}
          <button disabled={reconciling} onClick={handleReconcileOwnership}>{reconciling ? "合并中…" : "按所选书库合并记录"}</button>
        </>
      )}
      {preview.issueCount > 0 && (
        <div className="ym-lib-tools">
          <p><AlertTriangle /> 发现 {preview.issueCount} 个文件归属问题，其中 {preview.duplicateRows} 条为同一物理文件的重复记录。</p>
          <button onClick={handleReconcileOwnership} disabled={!preview.canReconcile || reconciling || !!rootConflictGroups.length}>
            {reconciling ? "修复中…" : "修复归属"}
          </button>
        </div>
      )}
    </aside>
  );
}

function LibraryStats({ library: lib }: { library: LibraryType }) {
  const items = [
    { icon: BookOpen, label: lib.type === "novel" ? "内容数" : "作品数", count: lib.type === "novel" ? lib.comicCount : lib.workCount ?? lib.comicCount },
    ...(lib.type === "novel" ? [] : [{ icon: Layers, label: "章节/卷数", count: lib.unitCount ?? lib.comicCount }]),
    { icon: Files, label: "文件数", count: lib.fileCount ?? lib.lastScanTotal },
    { icon: FilePlus2, label: "上次新增", count: lib.lastScanAdded },
  ];
  return <dl className="ym-lib-counts">{items.map(({ icon: Icon, label, count }) => (
    <div key={label}><dt><Icon aria-hidden="true" />{label}</dt><dd>{(count ?? 0).toLocaleString("zh-CN")}</dd></div>
  ))}</dl>;
}

function RemoveDialog({ library, onClose, onRemoved }: {
  library: LibraryType; onClose: () => void; onRemoved: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState("");
  const cloud = isDrive115(library);
  useEffect(() => { dialog.current?.showModal(); }, []);

  async function remove() {
    setDeleting(true);
    try {
      await deleteLibrary(library.id);
      onRemoved();
    } catch (err) {
      setError(err instanceof Error ? err.message : "移除失败");
      setDeleting(false);
    }
  }

  return (
    <dialog ref={dialog} className="ym-lib-dialog" aria-labelledby="ym-lib-remove-title"
      onCancel={e => { e.preventDefault(); if (!deleting) onClose(); }}
      onClick={e => { if (!deleting && e.target === e.currentTarget) onClose(); }}>
      <div className="ym-lib-sheet">
        <h3 id="ym-lib-remove-title">{cloud ? "移除书库索引？" : "删除书库？"}</h3>
        <p>即将从管理中心移除「{library.name}」。</p>
        <p>{cloud ? "仅移除此书库的本机索引，不会删除 115 网盘中的源文件。" : "仅移除书库记录，不会删除本地文件。"}</p>
        {error && <p role="alert">{error}</p>}
        <div className="ym-lib-tools">
          <button disabled={deleting} onClick={onClose}>取消</button>
          <button className="ym-lib-action" disabled={deleting} onClick={remove}><Trash2 />{cloud ? "确认移除" : "确认删除"}</button>
        </div>
      </div>
    </dialog>
  );
}

export function LibraryManagementPanel() {
  const { user } = useAuth();
  if (user?.role !== "admin") return <p className="text-muted">需要管理员权限</p>;
  return <AdminLibraries />;
}

function AdminLibraries() {
  const router = useRouter();
  const { batchRunning, currentProgress, folderScrapeRunning } = useScraperStore();
  const { scraperEnabled } = useSiteSettings();
  const [libraries, setLibraries] = useState<LibraryType[]>([]);
  const [loading, setLoading] = useState(true);
  const [notice, setNotice] = useState<{ text: string; error: boolean }>();
  const [searchQuery, setSearchQuery] = useState("");
  const [showCreateForm, setShowCreateForm] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [scanningId, setScanningId] = useState<string | null>(null);
  const [layoutTarget, setLayoutTarget] = useState<LibraryType | null>(null);
  const [deletingTarget, setDeletingTarget] = useState<LibraryType | null>(null);
  const [openMenuId, setOpenMenuId] = useState<string | null>(null);
  const [ownershipPreview, setOwnershipPreview] = useState<LibraryOwnershipPreview | null>(null);
  const listVersion = useRef(0);
  const previewVersion = useRef(0);

  const showMessage = useCallback((text: string, error = false) => setNotice({ text, error }), []);
  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(undefined), 4000);
    return () => window.clearTimeout(timer);
  }, [notice]);

  const fetchLibraryList = useCallback(async () => {
    const version = ++listVersion.current;
    try {
      setLoading(true);
      const data = await fetchLibraries();
      if (version === listVersion.current) setLibraries(data);
    } catch {
      if (version === listVersion.current) showMessage("获取书库列表失败", true);
    } finally {
      if (version === listVersion.current) setLoading(false);
    }
  }, [showMessage]);

  const fetchOwnershipPreview = useCallback(async () => {
    const version = ++previewVersion.current;
    try {
      const preview = await previewLibraryOwnership();
      if (version === previewVersion.current) setOwnershipPreview(preview);
    } catch {
      if (version === previewVersion.current) setOwnershipPreview(null);
    }
  }, []);

  const refreshLibraries = useCallback(() => {
    void fetchLibraryList();
    void fetchOwnershipPreview();
  }, [fetchLibraryList, fetchOwnershipPreview]);
  const drive = useDrive115(() => {
    invalidateWorksCache();
    refreshLibraries();
  });
  useEffect(refreshLibraries, [refreshLibraries]);

  useEffect(() => {
    if (!openMenuId) return;
    const close = () => setOpenMenuId(null);
    const escape = (e: KeyboardEvent) => { if (e.key === "Escape") close(); };
    window.addEventListener("click", close);
    window.addEventListener("keydown", escape);
    return () => {
      window.removeEventListener("click", close);
      window.removeEventListener("keydown", escape);
    };
  }, [openMenuId]);

  const driveFolders = useMemo(() => new Map(drive.status?.libraries.map(item => [item.libraryId, item])), [drive.status]);
  const filteredLibraries = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    if (!q) return libraries;
    return libraries.filter(item => {
      const sources = isDrive115(item) ? ["115 网盘", driveFolders.get(item.id)?.folderName] : pathsOf(item);
      return [item.name, item.type, typeNames[item.type], ...sources].some(value => value?.toLowerCase().includes(q));
    });
  }, [libraries, searchQuery, driveFolders]);

  const [savingOrder, setSavingOrder] = useState(false);
  const [drag, setDrag] = useState<{ from: string; to: string } | null>(null);
  const canSort = !loading && !savingOrder && !searchQuery.trim() && !editingId && libraries.length > 1;

  async function moveLibrary(from: string, to: string) {
    if (!canSort || from === to) return;
    const source = libraries.findIndex(lib => lib.id === from);
    const target = libraries.findIndex(lib => lib.id === to);
    if (source < 0 || target < 0) return;
    const ordered = [...libraries];
    ordered.splice(target, 0, ...ordered.splice(source, 1));
    setLibraries(ordered);
    setSavingOrder(true);
    setOpenMenuId(null);
    try {
      await reorderLibraries(ordered.map(lib => lib.id));
      await fetchLibraryList();
    } catch (err) {
      setLibraries(libraries);
      showMessage(err instanceof Error ? err.message : "排序失败", true);
      await fetchLibraryList();
    } finally {
      setSavingOrder(false);
    }
  }

  function dropTarget(e: React.PointerEvent<HTMLButtonElement>) {
    const item = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>("[data-library-id]");
    return item?.dataset.libraryId || "";
  }

  const handleScan = async (lib: LibraryType) => {
    if (isDrive115(lib) || scanningId !== null || batchRunning) return;
    try {
      setScanningId(lib.id);
      const result = await scanLibrary(lib.id);
      showMessage(`扫描完成，新增 ${result.added} 个内容，清理 ${result.removed} 个旧记录`);
      refreshLibraries();
    } catch (err) {
      showMessage(err instanceof Error ? `扫描失败: ${err.message}` : "扫描失败", true);
    } finally {
      setScanningId(null);
    }
  };

  const scrapeBlocked = (library: LibraryType) => {
    if (!scraperEnabled) return "站点未启用内容刮削";
    if (scanningId !== null || batchRunning || folderScrapeRunning) return "已有任务进行中";
    if (isDrive115(library)) {
      const task = drive.tasks[library.id];
      const folder = driveFolders.get(library.id);
      if (!library.enabled || library.canManage === false) return "书库已禁用或无管理权限";
      if (task?.pending || task?.progress?.running) return "请等待同步完成";
      if (!folder || folder.needsSync || (!library.lastScanAt && folder.needsSync !== false)) return "请先完成首次同步";
    }
    return "";
  };

  const handleScrape = (library: LibraryType, coverOnly = false) => {
    if (library.type === "novel" || scrapeBlocked(library)) return;
    if (coverOnly) {
      if (!window.confirm(`仅补「${library.name}」的在线封面？\n按书名查找，保留手选、锁定和已有在线封面，不改文字或标签。`)) return;
    } else if (isDrive115(library) && !window.confirm(`一键刮削「${library.name}」？\n将向在线数据源发送书名，补齐缺失资料和在线封面，保留手选和锁定内容。不读取 115 原件。`)) return;
    showMessage(`「${library.name}」${coverOnly ? "正在补在线封面" : "正在刮削"}`);
    void startLibraryScrape(library.id, library.name, coverOnly)
      .then(result => {
        if (result) {
          if (result.success || result.partial) invalidateWorksCache();
          const summary = [`成功 ${result.success}`, result.partial && `部分完成 ${result.partial}`, result.skipped && `跳过 ${result.skipped}`, `失败 ${result.failed}`].filter(Boolean).join('，');
          const action = coverOnly ? "在线封面" : "刮削";
          showMessage(result.total ? `「${library.name}」${action}完成：${summary}` : coverOnly ? "本书库没有需要补的在线封面" : "本书库没有需要刮削的可用作品", !!result.partial || result.failed > 0);
        }
        return fetchLibraryList();
      })
      .catch(err => showMessage(err instanceof Error ? `刮削失败: ${err.message}` : "刮削失败", true));
  };

  const toggleEnabled = async (lib: LibraryType) => {
    try {
      await updateLibrary(lib.id, { enabled: !lib.enabled });
      showMessage(lib.enabled ? "书库已禁用" : "书库已启用");
      refreshLibraries();
    } catch (err) {
      showMessage(err instanceof Error ? err.message : "更新失败", true);
    }
  };

  const copyPaths = async (lib: LibraryType) => {
    try {
      await navigator.clipboard.writeText(pathsOf(lib).join("\n"));
      showMessage("已复制书库路径");
    } catch {
      showMessage("复制失败，请手动复制书库路径", true);
    }
  };

  const content = libraries.reduce((sum, item) => sum + (item.comicCount ?? 0), 0);
  const automatic = libraries.filter(lib => !isDrive115(lib) && lib.scanEnabled).length;
  const alerts = libraries.filter(lib => {
    if (!lib.enabled) return true;
    if (!isDrive115(lib)) return !lib.lastScanAt;
    const progress = drive.tasks[lib.id]?.progress;
    return (driveFolders.get(lib.id)?.needsSync && !progress?.complete)
      || progress?.paused || progress?.limited || progress?.failed || progress?.error;
  }).length;

  return (
    <>
      <section className="ym-lib" aria-label="书库管理">
        <header className="ym-lib-masthead" id="local">
          <div>
            <h2>书库管理</h2>
            <div className="ym-lib-summary">
              <span><LibraryBig />{libraries.length} 个书库</span><span><BookOpen />{content} 项内容</span>
              <span><ScanLine />自动扫描 {automatic}</span>{alerts > 0 && <span><AlertTriangle />待关注 {alerts}</span>}
            </div>
          </div>
          <div className="ym-lib-tools">
            <button type="button" disabled={loading} onClick={() => { refreshLibraries(); void drive.refresh(); }}><RefreshCw />刷新</button>
            <button type="button" className="ym-lib-action" aria-expanded={showCreateForm} onClick={() => setShowCreateForm(!showCreateForm)}>
              <Plus />创建本地书库
            </button>
          </div>
        </header>
        {notice && <div role={notice.error ? "alert" : "status"} className="ym-lib-notice">{notice.error ? <AlertTriangle /> : <Check />}{notice.text}</div>}
        {showCreateForm && (
          <LibraryEditor onClose={() => setShowCreateForm(false)} onSaved={(created, autoScan) => {
            setShowCreateForm(false);
            setSearchQuery("");
            refreshLibraries();
            if (autoScan && created?.id && (scanningId !== null || batchRunning)) {
              showMessage("书库已创建。当前有任务运行，请稍后手动扫描。");
              return;
            }
            showMessage("书库创建成功");
            if (autoScan && created?.id) void handleScan(created);
          }} />
        )}
        <div id="drive"><Drive115Panel drive={drive} onCreated={() => {
          setSearchQuery("");
          drive.libraryChanged();
          showMessage("私密漫画库已创建。请在书库下方点击「手动同步」。");
        }} /></div>
        <div className="ys-actions my-3">
          <Link href="/settings?tab=scan-rules">扫描与整理</Link>
          <Link href="/settings?tab=scraper">{scraperEnabled ? '全站刮削规则' : '刮削已关闭，前往启用'}</Link>
          <Link href="/settings?tab=users&highlight=users">按用户授权</Link>
          <Link href="/settings?tab=user-groups">按权限组授权</Link>
        </div>
        {ownershipPreview && (ownershipPreview.rootConflicts.length > 0 || ownershipPreview.issueCount > 0) && (
          <OwnershipWarnings preview={ownershipPreview} notify={showMessage} onChanged={refreshLibraries} />
        )}
        <div className="ym-lib-index" id="collections">
          <h3>{savingOrder ? "正在保存顺序…" : searchQuery.trim() ? `找到 ${filteredLibraries.length} 个书库` : "我的书库"}</h3>
          <label><Search /><input type="search" value={searchQuery} aria-label="搜索书库" placeholder="搜索书库名称、类型、路径" onChange={e => setSearchQuery(e.target.value)} /></label>
        </div>
        {filteredLibraries.length === 0 && (
          <div className="ym-lib-empty">
            {loading ? "正在读取书库…" : searchQuery.trim() ? (
              <>没有匹配的书库。<button onClick={() => setSearchQuery("")}>清除搜索</button></>
            ) : "还没有书库。可以创建本地书库，或从 115 网盘选择文件夹。"}
          </div>
        )}
        <div className="ym-lib-grid">
        {filteredLibraries.map((lib, index) => {
          const cloud = isDrive115(lib);
          const folder = driveFolders.get(lib.id);
          const task = drive.tasks[lib.id];
          const syncing = !!(task?.pending || task?.progress?.running);
          const scrapeRunning = batchRunning && currentProgress?.libraryId === lib.id;
          const scanIcon = scanningId === lib.id ? <RefreshCw className="animate-spin" /> : <ScanLine />;
          const blocked = scrapeBlocked(lib);
          const actions = <>
            {lib.type !== "novel" && <button disabled={!!blocked} title={blocked || undefined} onClick={() => handleScrape(lib)}>
              {scrapeRunning ? <RefreshCw className="animate-spin" /> : <Database />}
              {scrapeRunning ? `刮削中 ${currentProgress.current}/${currentProgress.total}` : cloud ? "一键刮削" : "立即刮削"}
            </button>}
            <button disabled={scrapeRunning} aria-expanded={editingId === lib.id} onClick={() => setEditingId(editingId === lib.id ? null : lib.id)}><Edit />编辑</button>
          </>;
          return (
            <article key={lib.id} className="ym-lib-entry" data-library-id={lib.id} data-menu-open={openMenuId === lib.id}
              data-dragging={drag?.from === lib.id} data-target={drag?.to === lib.id && drag.from !== lib.id}>
              <div className="ym-lib-line">
                {libraries.length > 1 && <button type="button" className="ym-lib-grip" disabled={!canSort}
                  aria-label={`调整${lib.name}顺序`} title={canSort ? "拖动排序，或用方向键移动" : "退出搜索或编辑后排序"}
                  onPointerDown={e => {
                    if (!e.isPrimary || e.button !== 0 || !canSort) return;
                    e.currentTarget.setPointerCapture(e.pointerId);
                    setOpenMenuId(null);
                    setDrag({ from: lib.id, to: lib.id });
                  }}
                  onPointerMove={e => {
                    if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
                    const scroll = e.currentTarget.closest('main');
                    if (scroll && (e.clientY < scroll.getBoundingClientRect().top + 48 || e.clientY > window.innerHeight - 64)) {
                      scroll.scrollBy(0, e.clientY > window.innerHeight - 64 ? 22 : -22);
                    }
                    const to = dropTarget(e);
                    setDrag(current => current && current.to !== to ? { ...current, to } : current);
                  }}
                  onPointerUp={e => {
                    if (drag?.from !== lib.id || !e.currentTarget.hasPointerCapture(e.pointerId)) return;
                    setDrag(null);
                    void moveLibrary(lib.id, dropTarget(e));
                  }}
                  onLostPointerCapture={() => setDrag(null)}
                  onKeyDown={e => {
                    if (e.key === "Escape") { setDrag(null); return; }
                    const delta = ["ArrowRight", "ArrowDown"].includes(e.key) ? 1 : ["ArrowLeft", "ArrowUp"].includes(e.key) ? -1 : 0;
                    if (!delta) return;
                    e.preventDefault();
                    const target = libraries[index + delta];
                    if (target) void moveLibrary(lib.id, target.id);
                  }}><GripVertical /></button>}
                <div className="ym-lib-title">
                  <h3>{lib.name}</h3>
                  <div className="ym-lib-tags">
                    <span>{typeNames[lib.type] || lib.type}</span>
                    <span>{lib.defaultAccess === "public" ? <><Globe />公开</> : <><LockKeyhole />私密</>}</span>
                    {!lib.enabled && <span className="ym-lib-stamp">已禁用</span>}
                  </div>
                </div>
                <button type="button" aria-label={`${lib.name} 更多操作`} aria-expanded={openMenuId === lib.id} onClick={e => {
                  e.stopPropagation();
                  setOpenMenuId(prev => prev === lib.id ? null : lib.id);
                }}><MoreHorizontal /></button>
                {openMenuId === lib.id && (
                  <div className="ym-lib-menu" onClick={() => setOpenMenuId(null)}>
                    {lib.type !== "novel" && <button aria-haspopup="dialog" disabled={lib.canManage === false || syncing} onClick={() => setLayoutTarget(lib)}><Layers />{cloud ? "文件夹归组" : "作品层级与归组"}</button>}
                    {lib.type !== 'novel' && lib.canManage !== false && <button disabled={!!blocked || !lib.enabled} title={blocked || undefined} onClick={() => handleScrape(lib, true)}><BookOpen />仅补在线封面</button>}
                    {lib.type !== 'novel' && lib.canManage !== false && <button onClick={() => router.push(`/settings?tab=scraper&highlight=sources&libraryId=${encodeURIComponent(lib.id)}`)}><Database />本库刮削源</button>}
                    {canSort && index > 0 && <button onClick={() => moveLibrary(lib.id, libraries[index - 1].id)}><ArrowUp />上移</button>}
                    {canSort && index < libraries.length - 1 && <button onClick={() => moveLibrary(lib.id, libraries[index + 1].id)}><ArrowDown />下移</button>}
                    {!cloud && lib.type === "novel" && <button aria-haspopup="dialog" onClick={() => setLayoutTarget(lib)}><Layers />作品层级与版本</button>}
                    {!cloud && <button onClick={() => copyPaths(lib)}><Copy />复制路径</button>}
                    <button disabled={scrapeRunning} onClick={() => toggleEnabled(lib)}>{lib.enabled ? <ToggleLeft /> : <ToggleRight />}{lib.enabled ? "禁用书库" : "启用书库"}</button>
                    <button className="ym-lib-link" disabled={syncing || scrapeRunning} onClick={() => setDeletingTarget(lib)}><Trash2 />{cloud ? "移除书库索引" : "删除书库"}</button>
                  </div>
                )}
              </div>
              <div className="ym-lib-body">
                <div className="ym-lib-meta">
                  {cloud ? (
                    <p><Cloud aria-hidden="true" /><span>115 网盘 · 只读{folder?.folderName && ` / ${folder.folderName}`}</span></p>
                  ) : (
                    <>
                      {pathsOf(lib).map((path, i) => <p key={i}><FolderOpen aria-hidden="true" /><span>{path}</span></p>)}
                      <p className="ym-lib-scan-time">{lib.scanEnabled ? "自动扫描" : "手动扫描"} · {lib.lastScanAt ? `上次扫描 ${new Date(lib.lastScanAt).toLocaleString("zh-CN")}` : "未扫描"}</p>
                    </>
                  )}
                </div>
                <LibraryStats library={lib} />
                {cloud && !scrapeRunning ? (
                  <Drive115SyncControls drive={drive} id={lib.id} needsSync={folder?.needsSync}>{actions}</Drive115SyncControls>
                ) : (
                  <div className="ym-lib-tools ym-lib-actions">
                    {!cloud && <button className="ym-lib-action" onClick={() => handleScan(lib)} disabled={scanningId !== null || batchRunning}>{scanIcon}立即扫描</button>}
                    {actions}
                  </div>
                )}
              </div>
              {editingId === lib.id && (
                <LibraryEditor library={lib} onClose={() => setEditingId(null)} onSaved={() => {
                  setEditingId(null);
                  showMessage("书库更新成功");
                  refreshLibraries();
                }} />
              )}
            </article>
          );
        })}
        </div>
        {deletingTarget && (
          <RemoveDialog library={deletingTarget} onClose={() => setDeletingTarget(null)} onRemoved={() => {
            setDeletingTarget(null);
            showMessage("书库已从管理中心移除");
            if (isDrive115(deletingTarget)) drive.libraryChanged();
            else refreshLibraries();
          }} />
        )}
      </section>
      {layoutTarget && (
        <LibraryLayoutDialog key={layoutTarget.id} library={layoutTarget} onClose={() => setLayoutTarget(null)} onApplied={restored => {
          invalidateWorksCache();
          setLayoutTarget(null);
          showMessage(restored ? "已恢复书库快照" : layoutTarget.type === "novel" ? "已应用作品层级与版本规则" : "已应用书库归组设置");
          refreshLibraries();
        }} />
      )}
    </>
  );
}
