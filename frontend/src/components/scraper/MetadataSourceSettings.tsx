"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { ChevronDown, ChevronUp, GripVertical, Loader2, Settings2, X } from "lucide-react";
import {
  fetchLibraries, fetchMetadataSources, saveMetadataSources, METADATA_SOURCES_CHANGED,
  type Library, type MetadataSource, type MetadataSourcePreferences,
} from "@/api/libraries";
import { metadataSourceNames } from "@/lib/metadata-query";

export function MetadataSourceSettings({ inline = false, libraryId = '' }: { inline?: boolean; libraryId?: string }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [libraries, setLibraries] = useState<Library[]>([]);
  const [prefs, setPrefs] = useState<MetadataSourcePreferences>();
  const [scope, setScope] = useState("");
  const [inherit, setInherit] = useState(false);
  const [items, setItems] = useState<MetadataSource[]>([]);
  const [drag, setDrag] = useState<string>();
  const [over, setOver] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [dirty, setDirty] = useState(false);
  const disabled = busy || inherit;
  const shown = inherit && prefs ? prefs.global : items;

  function select(id: string, saved: MetadataSourcePreferences) {
    const override = id && Object.prototype.hasOwnProperty.call(saved.libraries, id) ? saved.libraries[id] : undefined;
    setScope(id);
    setInherit(!!id && !override);
    setItems(override || saved.global);
    setDirty(false);
    setNotice("");
    setError("");
  }

  const requestId = useRef(0);
  const open = useCallback(async () => {
    if (!inline && !dialog.current?.open) dialog.current?.showModal();
    const current = ++requestId.current;
    setBusy(true);
    setPrefs(undefined);
    setError("");
    setNotice("");
    try {
      const [saved, libs] = await Promise.all([fetchMetadataSources(), fetchLibraries()]);
      if (current !== requestId.current) return;
      const eligible = libs.filter(lib => lib.type !== 'novel');
      if (libraryId && !eligible.some(lib => lib.id === libraryId)) throw new Error('此书库不存在或不支持漫画刮削，请返回书库管理核对。');
      setLibraries(eligible);
      setPrefs(saved);
      select(libraryId, saved);
    } catch (err) {
      if (current === requestId.current) setError(err instanceof Error ? err.message : "读取设置失败");
    } finally {
      if (current === requestId.current) setBusy(false);
    }
  }, [inline, libraryId]);

  useEffect(() => {
    if (inline) void open();
    return () => { requestId.current++; };
  }, [inline, open]);

  function edit(message = "") {
    setDirty(true);
    setNotice(message);
    setError("");
  }

  function move(id: string, to: number) {
    const from = items.findIndex(item => item.id === id);
    if (disabled || from < 0 || from === to || to < 0 || to >= items.length) return;
    const next = [...items];
    next.splice(to, 0, ...next.splice(from, 1));
    setItems(next);
    edit(`${metadataSourceNames[id]} 已移到第 ${to + 1} 位`);
  }

  async function save() {
    if (!dirty || busy) return;
    setBusy(true);
    setError("");
    try {
      const saved = await saveMetadataSources(scope, inherit ? null : items);
      setPrefs(saved);
      select(scope, saved);
      window.dispatchEvent(new CustomEvent(METADATA_SOURCES_CHANGED, { detail: scope }));
      setNotice("已保存");
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存失败");
    } finally {
      setBusy(false);
    }
  }

  function allowDiscard() {
    return !dirty || window.confirm("放弃尚未保存的数据源设置？");
  }

  const editor = <>
        {busy && !prefs && <div role="status" className="flex items-center gap-2 p-5 text-sm"><Loader2 className="h-4 w-4 animate-spin" />读取设置中</div>}
        {prefs && (
          <div className={inline ? 'space-y-4' : 'space-y-3 p-4'}>
            <label className="flex items-center gap-3 text-sm">
              <span className="shrink-0">应用范围</span>
              <select className="min-w-0 flex-1 rounded-lg border border-border bg-card px-2 py-2 text-foreground" value={scope} disabled={busy}
                onChange={event => { if (allowDiscard()) select(event.target.value, prefs); }}>
                <option value="">全局默认</option>
                {libraries.map(lib => <option key={lib.id} value={lib.id}>{lib.id.startsWith("d115_") ? "115 · " : ""}{lib.name}{Object.prototype.hasOwnProperty.call(prefs.libraries, lib.id) ? "（独立设置）" : ""}</option>)}
              </select>
            </label>
            {scope && <div className="flex flex-wrap gap-4 text-sm" role="group" aria-label="来源规则">
              {[true, false].map(value => <label key={String(value)} className="flex min-h-10 items-center gap-2">
                <input type="radio" name="source-mode" className="accent-[var(--ym-action)]" checked={inherit === value} disabled={busy}
                  onChange={() => { setInherit(value); edit(value ? '保存后将移除此书库的独立规则' : '仅修改本库，不影响全局'); }} />
                {value ? '跟随全局设置' : '自定义本库'}
              </label>)}
            </div>}
            <p id="scrape-source-help" className="text-sm leading-relaxed text-muted">
              {inherit ? `自动刮削：${shown.filter(item => item.enabled).map(item => metadataSourceNames[item.id]).join(' → ') || '已关闭'}。`
                : '拖动或用方向键排序。自动刮削优先采用首个书名匹配结果，其余来源只补缺项。'}
              手动搜索初始按已保存的顺序和开关勾选，可临时改选。
            </p>
            {!inherit && <>
            <ol className="rounded-xl bg-background p-1">
              {shown.map(({ id, enabled }, index) => (
                <li key={id} className={`flex items-center gap-1 px-1.5 py-1 sm:gap-2 ${id === over ? "bg-accent/10" : ""}`}
                  onDragOver={event => { if (drag && !disabled) { event.preventDefault(); setOver(id); } }}
                  onDrop={event => { event.preventDefault(); if (drag) move(drag, index); setDrag(undefined); setOver(undefined); }}>
                  <button type="button" disabled={disabled} aria-label={`排序 ${metadataSourceNames[id]}，第 ${index + 1} 位`} aria-describedby="scrape-source-help"
                    className="flex h-9 cursor-grab items-center gap-1 rounded px-1 text-sm tabular-nums text-muted disabled:cursor-default" draggable={!disabled}
                    onDragStart={event => { event.dataTransfer.effectAllowed = "move"; event.dataTransfer.setData("text/plain", id); setDrag(id); }}
                    onDragEnd={() => { setDrag(undefined); setOver(undefined); }}
                    onKeyDown={event => {
                      if (event.key === "ArrowUp" || event.key === "ArrowDown") {
                        event.preventDefault();
                        move(id, index + (event.key === "ArrowUp" ? -1 : 1));
                      }
                    }}>
                    <GripVertical className="h-4 w-4" />{index + 1}
                  </button>
                  <span className="min-w-0 flex-1 text-sm font-medium">{metadataSourceNames[id]}</span>
                  <button type="button" disabled={disabled || index === 0} aria-label={`上移 ${metadataSourceNames[id]}`} onClick={() => move(id, index - 1)} className="rounded-lg p-2 hover:bg-card-hover disabled:opacity-30"><ChevronUp className="h-4 w-4" /></button>
                  <button type="button" disabled={disabled || index === shown.length - 1} aria-label={`下移 ${metadataSourceNames[id]}`} onClick={() => move(id, index + 1)} className="rounded-lg p-2 hover:bg-card-hover disabled:opacity-30"><ChevronDown className="h-4 w-4" /></button>
                  <button type="button" role="switch" aria-checked={enabled} aria-label={`${metadataSourceNames[id]} 参与自动刮削和手动搜索初选`} disabled={disabled}
                    onClick={() => { setItems(items.map(item => item.id === id ? { ...item, enabled: !item.enabled } : item)); edit(); }}
                    className="rounded-lg p-1.5 disabled:opacity-60">
                    <span className={`flex h-5 w-9 items-center rounded-full p-0.5 ${enabled ? "justify-end bg-[var(--ym-action)]" : "bg-border"}`}>
                      <span className={`h-4 w-4 rounded-full shadow-sm ${enabled ? "bg-[var(--ym-on-action)]" : "bg-card"}`} />
                    </span>
                  </button>
                </li>
              ))}
            </ol>
            </>}
            {!inherit && !shown.some(item => item.enabled) && <p className="text-xs text-muted">全部关闭后，此范围的漫画将跳过自动在线搜索。</p>}
          </div>
        )}
        {error && <p role="alert" className="px-4 py-2 text-sm text-red-500">{error}</p>}
        <div className={`flex items-center justify-between gap-3 ${inline ? 'pt-4' : 'p-4'}`}>
          <p role="status" className="text-xs text-muted">{notice || (dirty ? "尚未保存" : "")}</p>
          {!prefs && !busy ? <button type="button" onClick={open} className="text-sm text-[color:var(--color-accent)]">重试</button> : (
            <button type="button" disabled={busy || !dirty} onClick={save} className="shrink-0 rounded-lg bg-[var(--ym-action)] px-4 py-2 text-sm font-medium text-[color:var(--ym-on-action)] disabled:opacity-50">
              {busy && prefs ? "保存中" : "保存设置"}
            </button>
          )}
        </div>
  </>;
  if (inline) return <div className="min-w-0">{editor}</div>;
  return <>
    <button type="button" onClick={open} disabled={busy} className="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-lg border border-border px-2.5 text-xs font-medium text-[color:var(--color-accent)] hover:bg-card-hover">
      <Settings2 className="h-4 w-4" />刮削源
    </button>
    <dialog ref={dialog} aria-labelledby="scrape-source-title" className="m-auto max-h-[90dvh] w-[94vw] max-w-lg overflow-y-auto rounded-2xl border border-border bg-card text-foreground shadow-xl backdrop:bg-black/50"
      onCancel={event => { if (busy || !allowDiscard()) event.preventDefault(); }}>
      <div className="flex items-center justify-between px-4 py-3">
        <h2 id="scrape-source-title" className="text-base font-semibold">漫画刮削源与优先级</h2>
        <button type="button" aria-label="关闭" disabled={busy} className="rounded-lg p-2 text-muted hover:bg-card-hover" onClick={() => { if (allowDiscard()) dialog.current?.close(); }}><X className="h-4 w-4" /></button>
      </div>
      {editor}
    </dialog>
  </>;
}
