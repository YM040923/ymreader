"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { ChevronRight, Cloud, Files, Folder, FolderPlus, Images, QrCode, RefreshCw, Square, Unlink, X } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { drive115, type Drive115Folder, type Drive115Status, type Drive115Sync } from "@/api/drive115";

const message = (err: unknown) => err instanceof Error ? err.message : "请求失败，请重试";

// 每次响应结束后再计时，关闭窗口或切换任务时同时撤销等待和请求。
function wait(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    if (signal.aborted) return reject(signal.reason);
    const abort = () => {
      window.clearTimeout(timer);
      reject(signal.reason);
    };
    const timer = window.setTimeout(() => {
      signal.removeEventListener("abort", abort);
      resolve();
    }, ms);
    signal.addEventListener("abort", abort, { once: true });
  });
}

type Task = {
  progress?: Drive115Sync;
  pending?: "start" | "prepare" | "stop";
  error?: string;
};

// 任务挂在书库面板而不是搜索结果行上，筛选和刷新列表不会丢失进度。
export function useDrive115(onLibraryChange: () => void) {
  const [status, setStatus] = useState<Drive115Status>();
  const [error, setError] = useState("");
  const [disconnecting, setDisconnecting] = useState(false);
  const [tasks, setTasks] = useState<Record<string, Task>>({});
  const statusRequest = useRef<AbortController | null>(null);
  const unlinkRequest = useRef<AbortController | null>(null);
  const requests = useRef(new Map<string, AbortController>());

  const refresh = useCallback(async () => {
    if (unlinkRequest.current) return;
    statusRequest.current?.abort();
    const controller = new AbortController();
    statusRequest.current = controller;
    setError("");
    try {
      const data = await drive115.status(controller.signal);
      if (!controller.signal.aborted) {
        setStatus(data);
        for (const [id, progress] of Object.entries(data.tasks ?? {})) {
          if (requests.current.has(id)) continue;
          if (progress.running) void sync(id, "check", progress);
          else setTasks(prev => ({ ...prev, [id]: { progress } }));
        }
      }
    } catch (err) {
      if (!controller.signal.aborted) {
        setStatus(undefined);
        setError(message(err));
      }
    }
  }, []);

  useEffect(() => {
    void refresh();
    const active = requests.current;
    return () => {
      statusRequest.current?.abort();
      unlinkRequest.current?.abort();
      active.forEach(controller => controller.abort());
      active.clear();
    };
  }, [refresh]);

  async function disconnect() {
    if (!window.confirm("解除本机的 115 网盘绑定？已建书库和 NAS 缓存会保留，不会删除网盘文件。")) return;
    statusRequest.current?.abort();
    const controller = new AbortController();
    unlinkRequest.current = controller;
    setDisconnecting(true);
    setError("");
    try {
      await drive115.disconnect(controller.signal);
      if (!controller.signal.aborted) setStatus({ connected: false, libraries: status?.libraries ?? [] });
    } catch (err) {
      if (!controller.signal.aborted) setError(message(err));
    } finally {
      unlinkRequest.current = null;
      if (!controller.signal.aborted) setDisconnecting(false);
    }
  }

  function libraryChanged() {
    onLibraryChange();
    void refresh();
  }

  async function sync(id: string, action: "start" | "prepare" | "stop" | "check", initial?: Drive115Sync) {
    const active = requests.current;
    if (active.has(id) && action !== "stop") return;
    active.get(id)?.abort();
    const controller = new AbortController();
    const { signal } = controller;
    active.set(id, controller);
    const publish = (task: Task) => {
      if (!signal.aborted) setTasks(prev => ({ ...prev, [id]: task }));
    };
    let progress = initial ?? tasks[id]?.progress;
    let sawPreparing = (action === "check" || action === "stop") && !!progress?.preparing;
    try {
      if (action === "start" || action === "prepare") {
        publish({ pending: action });
        progress = await drive115[action](id, signal);
      } else if (action === "stop") {
        publish({ progress, pending: "stop" });
        const result = await drive115.stop(id, signal);
        // 中止是异步请求；若未返回快照，仍需确认本地任务已经退出。
        if (result && typeof result.running === "boolean") progress = result;
      } else {
        publish({ progress });
        progress = await drive115.progress(id, signal);
      }
      while (!signal.aborted && progress?.running) {
        // 同步快照已发布，不必等补齐结束；同一批后续只查询本机进度。
        if (progress.preparing && !sawPreparing) {
          sawPreparing = true;
          onLibraryChange();
        }
        publish({ progress, pending: action === "stop" ? "stop" : undefined });
        await wait(1500, signal);
        progress = await drive115.progress(id, signal);
      }
      if (signal.aborted) return;
      publish({ progress });
      libraryChanged();
    } catch (err) {
      publish({ progress, error: message(err) });
    } finally {
      if (active.get(id) === controller) active.delete(id);
    }
  }

  const busy = Object.values(tasks).some(task => task.pending || task.progress?.running);
  return { status, error, refresh, disconnect, disconnecting, libraryChanged, tasks, sync, busy };
}

type Drive = ReturnType<typeof useDrive115>;

function Authorize({ onConnected }: { onConnected: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const session = useRef<AbortController | null>(null);
  const [code, setCode] = useState("");
  const [hint, setHint] = useState("");
  const [retry, setRetry] = useState(false);

  function close() {
    session.current?.abort();
    dialog.current?.close();
    setCode("");
  }

  useEffect(() => () => session.current?.abort(), []);

  async function start() {
    const modal = dialog.current;
    if (!modal || document.hidden) return;
    if (!modal.open) modal.showModal();
    session.current?.abort();
    const controller = new AbortController();
    const { signal } = controller;
    session.current = controller;
    setCode("");
    setRetry(false);
    setHint("正在获取二维码…");
    const finish = (text: string) => {
      controller.abort();
      setCode("");
      setHint(text);
      setRetry(true);
    };
    let expiry: number | undefined;
    try {
      const { id, qrcode, expiresIn } = await drive115.authorize(signal);
      if (signal.aborted) return;
      if (!id || !qrcode || !(expiresIn > 0)) return finish("二维码无效或已过期");
      const expiresAt = Date.now() + expiresIn * 1000;
      expiry = window.setTimeout(() => finish("二维码已过期"), expiresIn * 1000);
      signal.addEventListener("abort", () => window.clearTimeout(expiry), { once: true });
      setCode(qrcode);
      setHint("请用 115 手机客户端扫码并确认授权。");
      while (!signal.aborted) {
        await wait(2100, signal);
        if (signal.aborted || !modal.open) return;
        if (Date.now() >= expiresAt) return finish("二维码已过期");
        // 切到手机客户端确认时不发检查请求，也不丢弃仍有效的二维码。
        if (document.hidden) continue;
        const { state } = await drive115.check(id, signal);
        if (signal.aborted) return;
        if (state === "connected") {
          close();
          onConnected();
          return;
        }
        if (state === "scanned") setHint("已扫码，请在手机上确认。");
        else if (state === "expired") return finish("二维码已过期");
        else if (state === "cancelled") return finish("已取消授权");
        else if (state !== "waiting") return finish("无法确认授权状态");
      }
    } catch (err) {
      if (!signal.aborted) finish(message(err));
    } finally {
      window.clearTimeout(expiry);
    }
  }

  return (
    <>
      <button type="button" className="ym-lib-action" aria-haspopup="dialog" onClick={start}><QrCode />扫码授权</button>
      <dialog ref={dialog} className="ym-lib-dialog ym-lib-auth" aria-label="115 扫码授权"
        onCancel={close} onClose={e => { if (!e.currentTarget.open) session.current?.abort(); }}
        onClick={e => { if (e.target === e.currentTarget) close(); }}>
        <div className="ym-lib-sheet">
          <header><h3>115 扫码授权</h3><button type="button" aria-label="关闭授权" onClick={close}><X /></button></header>
          {code && <QRCodeSVG value={code} size={224} marginSize={4} title="115 授权二维码" />}
          <p role="status">{hint}</p>
          {retry && <button type="button" className="ym-lib-action" onClick={start}>重新获取二维码</button>}
          <small>只读访问。关闭窗口即停止检查。</small>
        </div>
      </dialog>
    </>
  );
}

const root: Drive115Folder = { id: "0", name: "全部文件" };

function FolderPicker({ onCreated }: { onCreated: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const request = useRef<AbortController | null>(null);
  const [trail, setTrail] = useState([root]);
  const [folders, setFolders] = useState<Drive115Folder[]>([]);
  const [nextOffset, setNextOffset] = useState<number>();
  const [name, setName] = useState("");
  const [loading, setLoading] = useState(false);
  const [creating, setCreating] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [createError, setCreateError] = useState("");
  const current = trail[trail.length - 1];
  const selectable = !!current.id && current.id !== "0";
  useEffect(() => () => request.current?.abort(), []);

  function close() {
    if (creating) return;
    request.current?.abort();
    dialog.current?.close();
  }

  async function browse(path: Drive115Folder[], offset = 0) {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    const folder = path[path.length - 1];
    if (!offset) {
      setTrail(path);
      setName(folder.id === "0" ? "" : folder.name);
      setFolders([]);
      setNextOffset(undefined);
      setCreateError("");
    }
    setLoading(true);
    setLoadError("");
    try {
      const page = await drive115.folders(folder.id, offset, controller.signal);
      if (controller.signal.aborted) return;
      setFolders(prev => offset ? [...prev, ...page.folders] : page.folders);
      setNextOffset(page.nextOffset !== undefined && page.nextOffset > offset ? page.nextOffset : undefined);
    } catch (err) {
      if (!controller.signal.aborted) setLoadError(message(err));
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }

  async function create() {
    if (!selectable || !name.trim() || creating || loading || loadError) return;
    const controller = new AbortController();
    request.current = controller;
    setCreating(true);
    setCreateError("");
    try {
      await drive115.create(name.trim(), current, controller.signal);
      if (controller.signal.aborted) return;
      dialog.current?.close();
      onCreated();
    } catch (err) {
      if (!controller.signal.aborted) setCreateError(message(err));
    } finally {
      if (!controller.signal.aborted) setCreating(false);
    }
  }

  return (
    <>
      <button type="button" className="ym-lib-action" aria-haspopup="dialog" onClick={() => {
        dialog.current?.showModal();
        void browse([root]);
      }}><FolderPlus />选择文件夹</button>
      <dialog ref={dialog} className="ym-lib-dialog" aria-label="从 115 创建书库"
        onCancel={e => { e.preventDefault(); close(); }} onClick={e => { if (e.target === e.currentTarget) close(); }}>
        <form className="ym-lib-sheet" onSubmit={e => { e.preventDefault(); void create(); }}>
          <header><h3>从 115 创建书库</h3><button type="button" aria-label="关闭选目录" disabled={creating} onClick={close}><X /></button></header>
          <nav className="ym-lib-trail" aria-label="115 目录路径">
            {trail.map((folder, i) => (
              <button type="button" key={folder.id} disabled={creating || i === trail.length - 1}
                aria-current={i === trail.length - 1 ? "page" : undefined} onClick={() => browse(trail.slice(0, i + 1))}>
                {i > 0 && <ChevronRight />}{folder.name}
              </button>
            ))}
          </nav>
          <div className="ym-lib-folders" aria-busy={loading} key={current.id}>
            {folders.map(folder => (
              <button type="button" key={folder.id} disabled={creating} onClick={() => browse([...trail, folder])}>
                <Folder /><span>{folder.name}</span><ChevronRight />
              </button>
            ))}
            {loading ? <p role="status">读取中…</p> : loadError ? (
              <div role="alert">{loadError} <button type="button" disabled={creating} onClick={() => browse(trail, nextOffset)}>重试</button></div>
            ) : nextOffset !== undefined ? (
              <button type="button" className="ym-lib-link" disabled={creating} onClick={() => browse(trail, nextOffset)}>加载更多文件夹</button>
            ) : !folders.length && <p>没有子文件夹</p>}
          </div>
          {selectable ? (
            <>
              <p>已选文件夹：<strong>{current.name}</strong></p>
              <label>书库名称<input required value={name} disabled={creating} onChange={e => setName(e.target.value)} /></label>
            </>
          ) : <p>请进入一个文件夹，不能选择整个网盘。</p>}
          <small>仅创建私密漫画库。建库后请手动同步，不会自动扫描。</small>
          {createError && <p role="alert">{createError}</p>}
          <div className="ym-lib-tools">
            <button type="submit" className="ym-lib-action" disabled={!selectable || !name.trim() || loading || creating || !!loadError}>
              {creating ? "创建中…" : "创建书库"}
            </button>
            <button type="button" onClick={close} disabled={creating}>取消</button>
          </div>
        </form>
      </dialog>
    </>
  );
}

export function Drive115Panel({ drive, onCreated }: { drive: Drive; onCreated: () => void }) {
  const { status, error, disconnect, disconnecting, refresh, busy } = drive;
  return (
    <section className="ym-lib-drive" aria-label="115 网盘">
      <div>
        <h3><Cloud />115 网盘 <span className="ym-lib-stamp">只读</span></h3>
        <p>{status?.connected ? `已绑定${status.userName ? ` · ${status.userName}` : ""}`
          : status ? "未绑定。扫码后可选择文件夹建立漫画库。" : !error && "正在读取绑定状态…"}</p>
        {error && <p role="alert">{error}</p>}
      </div>
      <div className="ym-lib-tools">
        {status?.connected ? (
          <>
            {!disconnecting && <FolderPicker onCreated={onCreated} />}
            <button type="button" onClick={disconnect} disabled={disconnecting || busy} title={busy ? "请先结束同步" : undefined}>
              <Unlink />{disconnecting ? "解绑中…" : "解除绑定"}
            </button>
          </>
        ) : status ? <Authorize onConnected={refresh} /> : error && <button type="button" onClick={refresh}>重试</button>}
      </div>
    </section>
  );
}

function taskLabel({ progress, pending, error }: Task, needsSync?: boolean) {
  if (pending === "stop") return "正在中止…";
  if (pending === "prepare") return "正在启动补齐…";
  if (pending === "start") return "正在启动同步…";
  if (error) return progress?.running ? "进度查询中断" : "请求失败";
  if (!progress) return needsSync ? "待同步" : "";
  if (progress.running) return progress.preparing ? "正在补齐封面和目录" : "正在扫描网盘目录";
  if (progress.limited) return "目录扫描已达限额，30 分钟内可继续";
  if (progress.paused) return "补齐已暂停";
  if (progress.error) return progress.complete ? "补齐出错" : "同步出错";
  if (progress.failed) return "补齐结束，有失败项";
  if (!progress.complete) return "同步未完成";
  if (progress.prepareTotal) return (progress.prepared ?? 0) < progress.prepareTotal ? "补齐未完成" : "封面和目录已补齐";
  return "同步完成";
}

export function Drive115SyncControls({ drive, id, needsSync, children }: { drive: Drive; id: string; needsSync?: boolean; children: React.ReactNode }) {
  const task = drive.tasks[id] ?? {};
  const { progress, pending, error } = task;
  const running = progress?.running;
  const otherAccount = drive.status?.mismatch?.includes(id);
  const connected = drive.status?.connected && !otherAccount && !drive.disconnecting;
  const prepared = progress?.prepared ?? 0;
  const total = progress?.prepareTotal ?? 0;
  const resume = progress?.paused || progress?.failed || (progress?.complete && (progress.error || prepared < total));
  const canPrepare = !needsSync || progress?.complete || progress?.paused;
  const examples = progress?.conflicts?.slice(0, 5) ?? [];
  const conflicts = Math.max(progress?.conflictCount ?? 0, progress?.conflicts?.length ?? 0);
  const processed = prepared + (progress?.failed ?? 0);
  const percent = total ? Math.min(100, Math.floor(processed * 100 / total)) : 0;
  const label = taskLabel(task, needsSync);
  return (
    <div className="ym-lib-sync">
      {(progress || label) && <div className="ym-lib-task">
        <div className="ym-lib-status"><strong role="status">{label}</strong>{total > 0 && <b>{percent}%</b>}</div>
        {total > 0 && <progress aria-label="封面和目录补齐进度" value={processed} max={total} />}
        {progress && <div className="ym-lib-tally">
          {total > 0 && <span><Files />已处理 {processed} / {total} 个文件</span>}
          {(!!progress.failed || (!total && prepared > 0)) && <span>补齐成功 {prepared}</span>}
          {!!progress.failed && <strong role="alert">失败 {progress.failed}</strong>}
          {(!total || progress.folders > 0 || progress.files > 0) && (
            <span><Folder />扫描 {progress.folders} 个文件夹 · {progress.files} 个文件</span>
          )}
          {!!progress.added && <span>新增 {progress.added}</span>}
          {!!progress.updated && <span>更新 {progress.updated}</span>}
          {!!progress.chapterCovers && <span><Images />{progress.chapterCovers} 张章节封面</span>}
          {!!progress.missing && <span>缺失 {progress.missing} 个文件，收藏和进度已保留</span>}
          {conflicts > 0 && <span>已保留 {conflicts} 组同路径文件</span>}
        </div>}
        {progress?.error && <p role="alert">{progress.error}</p>}
        {error && error !== progress?.error && <p role="alert">{error}</p>}
        {examples.length > 0 && <ul aria-label="同路径示例">{examples.map(path => <li key={path}>{path}</li>)}</ul>}
      </div>}
      <div className="ym-lib-tools">
        {running ? (
          <>
            <button type="button" disabled={!!pending} onClick={() => drive.sync(id, "stop")}><Square />{progress.preparing ? "中止补齐" : "中止同步"}</button>
            {error && <button type="button" onClick={() => drive.sync(id, "check")}>重新查看进度</button>}
          </>
        ) : (
          <>
            <button type="button" className="ym-lib-action" disabled={!connected || !!pending} onClick={() => drive.sync(id, "start")}>
              <RefreshCw />{progress?.limited ? "继续同步" : "手动同步"}
            </button>
            {canPrepare && (
              <button type="button" disabled={!connected || !!pending} onClick={() => drive.sync(id, "prepare")}>
                {resume ? "继续补齐" : "补齐封面和目录"}
              </button>
            )}
          </>
        )}
        {children}
        {!connected && !running && <small>{otherAccount ? "请绑定原 115 账号" : "请先确认 115 绑定"}</small>}
      </div>
    </div>
  );
}
