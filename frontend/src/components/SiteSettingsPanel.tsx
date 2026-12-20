"use client";

import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useLocation } from 'react-router-dom';
import Link from 'next/link';
import { ExternalLink, ImagePlus, Trash2 } from 'lucide-react';
import { apiPath } from '@/lib/base-path';
import { getSiteIconUrl, invalidateSiteSettings, updateSiteIcon } from '@/hooks/useSiteSettings';
import { siteChanges, type SiteFields, type SiteSection } from '@/app/settings/site-fields';
import { MetadataSourceSettings } from './scraper/MetadataSourceSettings';
import '@/app/settings/settings.css';

interface SiteConfig extends SiteFields { siteIcon: string }

function message(err: unknown) {
  return err instanceof Error ? err.message : '请求失败，请重试。';
}

async function json<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(apiPath(path), init);
  const body = await response.json().catch(() => null);
  if (!response.ok || !body || body.success === false) {
    throw new Error(body?.error || `服务器未确认操作（HTTP ${response.status}），请刷新核对。`);
  }
  return body;
}

function SiteForm({ section, children }: {
  section: SiteSection;
  children: (state: {
    draft: SiteConfig; saved: SiteConfig; change: (fields: Partial<SiteFields>) => void;
    dirty: boolean; saving: boolean; save: ReactNode;
  }) => ReactNode;
}) {
  const [config, setConfig] = useState<SiteConfig>();
  const [changes, setChanges] = useState<Partial<SiteFields>>({});
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    let current = true;
    setError('');
    json<Partial<SiteConfig>>('/api/site-settings', { cache: 'no-store', credentials: 'include' }).then(data => {
      if (!current) return;
      if (data.scraperEnabled == null) delete data.scraperEnabled;
      setConfig({
        siteName: '', siteIcon: '', language: 'auto', thumbnailWidth: 400, thumbnailHeight: 560,
        ebookTypeAutoDetect: 'comics', scraperEnabled: true,
        ...data,
      });
    }).catch(err => { if (current) setError(message(err)); });
    return () => { current = false; };
  }, [retry]);
  if (!config) return error ? <div className="ys-card"><p role="alert">{error}</p>
    <button className="ys-secondary" onClick={() => setRetry(n => n + 1)}>重新加载设置</button></div> : <p role="status">正在加载设置…</p>;

  const draft = { ...config, ...changes };
  const patch = siteChanges(section, config, draft);
  const dirty = Object.keys(patch).length > 0;
  const change = (fields: Partial<SiteFields>) => {
    setChanges(prev => ({ ...prev, ...fields }));
    setError('');
    setNotice('');
  };
  const submit = async () => {
    if (!dirty || saving) return;
    if (section === 'site' && !draft.siteName.trim()) { setError('请输入站点名称。'); return; }
    if (section === 'thumbnails' && (!Number.isInteger(draft.thumbnailWidth) || !Number.isInteger(draft.thumbnailHeight) ||
        draft.thumbnailWidth < 100 || draft.thumbnailWidth > 1200 || draft.thumbnailHeight < 100 || draft.thumbnailHeight > 1600)) {
      setError('宽度应为 100–1200，高度应为 100–1600 的整数。'); return;
    }
    setSaving(true);
    setError('');
    try {
      const result = await json<{ success: boolean }>('/api/site-settings', {
        method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(patch),
      });
      if (!result.success) throw new Error('保存结果未确认，请刷新核对。');
      setConfig({ ...config, ...patch });
      setChanges({});
      setNotice('已保存');
      invalidateSiteSettings();
    } catch (err) { setError(message(err)); }
    finally { setSaving(false); }
  };
  const labels = { site: '保存站点名称', ebook: '保存识别策略', scraper: '保存刮削设置', thumbnails: '保存缩略图尺寸' };
  const save = <div className="ys-actions">
    <button type="button" className="ys-primary" disabled={saving || !dirty} onClick={submit}>{saving ? '正在保存…' : labels[section]}</button>
    {error ? <p role="alert">{error}</p> : <p role="status">{notice || (dirty ? '有未保存的修改' : '')}</p>}
  </div>;
  return children({ draft, saved: config, change, dirty, saving, save });
}

export function SiteSettingsPanel() {
  return <SiteForm section="site">{({ draft, saved, saving, change, save }) => <div className="ys-stack">
    <fieldset className="ys-card" id="identity" disabled={saving}>
      <div><h2>站点设置</h2><p>名称和图标对所有读者可见。默认名称 NowenReader 在顶栏显示为 YMReader。</p></div>
      <label className="ys-field">站点名称<input value={draft.siteName} onChange={event => change({ siteName: event.target.value })} /></label>
      {save}
    </fieldset>
    <IconEditor initial={saved.siteIcon} />
    <div className="ys-actions">
      <Link href="/settings?tab=scraper&highlight=scraperEnabled">{saved.scraperEnabled ? '管理元数据刮削' : '刮削已关闭，前往启用'}</Link>
      <Link href="/settings?tab=libraries">管理书库目录</Link>
    </div>
  </div>}</SiteForm>;
}

function IconEditor({ initial }: { initial: string }) {
  const [icon, setIcon] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const input = useRef<HTMLInputElement>(null);
  async function apply(file?: File) {
    setNotice('');
    setError('');
    if (file && (!['image/png', 'image/jpeg', 'image/webp'].includes(file.type) || file.size > 2 * 1024 * 1024)) {
      setError('请选择不超过 2 MB 的 PNG、JPG 或 WebP 图片。'); return;
    }
    if (!file && !window.confirm('删除自定义图标并恢复站点默认图标？')) return;
    setBusy(true);
    try {
      const form = new FormData();
      if (file) form.append('file', file);
      const result = await json<{ iconPath: string }>('/api/site-settings/icon', file ? { method: 'POST', body: form } : { method: 'DELETE' });
      if (file && !result.iconPath) throw new Error('未收到图标路径，请重新加载。');
      const path = file ? result.iconPath : '';
      updateSiteIcon(path);
      setIcon(path);
      setNotice(file ? '图标已更新' : '已恢复默认图标');
    } catch (err) { setError(message(err)); }
    finally { setBusy(false); }
  }
  return <fieldset id="icon" className="ys-card" disabled={busy}>
    <div><h3>站点图标</h3><p>上传或移除后立即生效，不需要再保存名称。支持 PNG、JPG、WebP，最大 2 MB。</p></div>
    <div className="ys-actions">
      {icon && <img alt="当前图标" className="size-16 rounded-xl object-contain" src={getSiteIconUrl()} />}
      <input hidden ref={input} type="file" accept="image/png,image/jpeg,image/webp" onChange={event => {
        const file = event.target.files?.[0]; event.target.value = ''; if (file) void apply(file);
      }} />
      <button type="button" className="ys-secondary" onClick={() => input.current?.click()}><ImagePlus size={18} />{icon ? '更换图标' : '上传图标'}</button>
      {icon && <button type="button" className="ys-secondary" onClick={() => apply()}><Trash2 size={17} />移除</button>}
    </div>
    {error ? <p role="alert">{error}</p> : notice && <p role="status">{notice}</p>}
  </fieldset>;
}

export function EbookTypeSettings() {
  const modes = [
    ['comics', '仅漫画目录', '只对识别为漫画目录的电子书做内容判断，减少图文教材误判。'],
    ['off', '仅按目录区分', '不分析文件内容。'],
    ['all', '全部识别', '按图片占比识别，图文教材也可能被归为漫画。'],
  ] as const;
  return <section id="ebook"><SiteForm section="ebook">{({ draft, saving, change, save }) => <fieldset className="ys-card" disabled={saving}>
    <div><h3>电子书类型识别</h3><p>扫描 EPUB、MOBI、AZW3 时如何区分漫画和小说。单独保存，不会启动扫描或入库后操作。</p></div>
    {modes.map(([key, label, description]) => <label key={key} className="flex items-start gap-3">
      <input type="radio" className="mt-1 size-4 shrink-0 accent-[var(--ym-action)]" name="ebook-type" checked={draft.ebookTypeAutoDetect === key} onChange={() => change({ ebookTypeAutoDetect: key })} />
      <span>{label}<span className="block text-sm text-muted">{description}</span></span>
    </label>)}
    {save}
  </fieldset>}</SiteForm></section>;
}

export function ScraperSettingsPanel() {
  const { search } = useLocation();
  const libraryId = new URLSearchParams(search).get('libraryId') || '';
  return <SiteForm section="scraper">{({ saved, draft, change, dirty, saving, save }) => <div className="ys-stack">
    <fieldset id="scraperEnabled" className="ys-card" disabled={saving}>
      <div><h2>元数据刮削</h2><p>全站当前{saved.scraperEnabled ? '已开启' : '已关闭'}。关闭后保留来源配置，可随时在这里重新开启。</p></div>
      <div className="ys-row"><strong>启用内容刮削</strong>
        <button type="button" className="ys-switch" role="switch" aria-label="启用内容刮削" aria-checked={draft.scraperEnabled} onClick={() => change({ scraperEnabled: !draft.scraperEnabled })}><span /></button>
      </div>
      <label className="ys-row"><span><strong>资料语言</strong><span className="block text-sm text-muted">用于批量刮削与全库翻译，不改变界面语言。</span></span>
        <select value={draft.language} onChange={event => change({ language: event.target.value })}>
          <option value="auto">自动（浏览器语言）</option><option value="zh-CN">简体中文</option><option value="en">English</option>
          {!['auto', 'zh-CN', 'en'].includes(draft.language) && <option value={draft.language}>{draft.language}</option>}
        </select>
      </label>
      {save}
    </fieldset>
    <section id="sources" className="ys-card">
      <div><h3>刮削源与优先级</h3><p>与刮削页共用同一套来源。这里的顺序和启停单独保存，不会启动任务。</p></div>
      {saved.scraperEnabled ? <MetadataSourceSettings key={libraryId} inline libraryId={libraryId} />
        : <p>全站刮削关闭时无法读取来源。请先在上方开启并保存，再设置全局或单库规则。</p>}
    </section>
    <section className="ys-card" id="tasks">
      <div><h3>查找与批量处理</h3><p>在刮削页搜索候选、选择字段、仅补缺或全部重查。115 批量检索使用书名，不读取网盘原件。</p></div>
      <div className="ys-actions">
        {saved.scraperEnabled && !dirty ? <Link href="/scraper">打开刮削页 <ExternalLink size={16} /></Link> : <p>请先开启并保存刮削设置。</p>}
        <Link href="/settings?tab=ai">AI 服务</Link>
      </div>
    </section>
    {saved.scraperEnabled ? <BatchTranslation language={saved.language} disabled={dirty || saving} />
      : <section className="ys-card" id="translation"><h3>全库翻译</h3><p>请先在上方启用内容刮削并保存。</p></section>}
  </div>}</SiteForm>;
}

interface BatchProgress {
  type: string; current?: number; total?: number; title?: string; translated?: number;
  success?: number; failed?: number; skipped?: number; error?: string;
}

async function consumeBatchSSE(response: Response, terminalType: 'done', onProgress: (event: BatchProgress) => void) {
  if (!response.ok) {
    const data = await response.json().catch(() => null);
    throw new Error(data?.error || `批量翻译请求失败（HTTP ${response.status}）`);
  }
  const reader = response.body?.getReader();
  if (!reader) throw new Error('批处理响应没有可读取的数据流');
  const decoder = new TextDecoder();
  let buffer = '';
  try {
    while (true) {
      const { done, value } = await reader.read();
      buffer += decoder.decode(value, { stream: !done });
      const blocks = buffer.split(/\r?\n\r?\n/);
      buffer = done ? '' : blocks.pop() || '';
      for (const block of blocks) {
        const text = block.split(/\r?\n/).filter(line => line.startsWith('data:')).map(line => line.slice(5).trimStart()).join('\n').trim();
        if (!text) continue;
        let event: BatchProgress;
        try { event = JSON.parse(text); } catch { throw new Error('无法解析翻译进度'); }
        if (event?.type === terminalType) return event;
        if (event?.type === 'progress') onProgress(event);
        else if (event?.type !== 'start') throw new Error(event?.error || '翻译进度格式错误');
      }
      if (done) throw new Error('翻译进度在收到完成事件前中断，请检查实际结果。');
    }
  } finally { reader.releaseLock(); }
}

function BatchTranslation({ language, disabled }: { language: string; disabled: boolean }) {
  const [engines, setEngines] = useState<{ id: string; name: string; available: boolean }[]>([]);
  const [engine, setEngine] = useState('');
  const [translateError, setTranslateError] = useState('');
  const [translateProgress, setTranslateProgress] = useState<BatchProgress>();
  const [done, setDone] = useState<BatchProgress>();
  const [running, setRunning] = useState(false);
  const abort = useRef<AbortController | null>(null);
  const targetLang = language === 'auto' ? (navigator.language.startsWith('zh') ? 'zh-CN' : 'en') : language;
  useEffect(() => {
    json<{ engines: typeof engines }>('/api/translate/engines').then(data => setEngines(data.engines || []))
      .catch(() => setTranslateError('未能读取引擎列表，可使用自动选择。'));
    return () => abort.current?.abort();
  }, []);
  async function run() {
    if (running || disabled || !window.confirm(`按 ${targetLang} 翻译全库作品资料并写回？可能产生服务费用。`)) return;
    const controller = new AbortController();
    abort.current = controller;
    setRunning(true); setTranslateProgress(undefined); setDone(undefined); setTranslateError('');
    try {
      const res = await fetch(apiPath('/api/metadata/translate-batch'), {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, signal: controller.signal,
        body: JSON.stringify({ targetLang, engine: engine || undefined }),
      });
      const result = await consumeBatchSSE(res, "done", setTranslateProgress);
      setDone({ ...result, success: result.translated ?? 0 });
    } catch (err) {
      setTranslateError(controller.signal.aborted ? '已断开进度，服务端任务可能仍在进行。' : message(err));
    } finally { setRunning(false); abort.current = null; }
  }
  return <section className="ys-card" id="translation">
    <div><h3>全库翻译</h3><p>目标语言：{targetLang}。翻译并写回全库作品资料，不限于上方选中的书库。离开页面会断开进度。</p></div>
    <label className="ys-row"><strong>翻译引擎</strong><select value={engine} disabled={disabled || running} onChange={event => setEngine(event.target.value)}>
      <option value="">自动选择</option>{engines.filter(item => item.available).map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
    </select></label>
    {running ? <div className="ys-actions"><p role="status">{translateProgress ? `${translateProgress.current} / ${translateProgress.total} · ${translateProgress.title || ''}` : '正在准备…'}</p>
      <button className="ys-secondary" onClick={() => abort.current?.abort()}>断开进度</button></div>
      : <button className="ys-secondary" disabled={disabled} onClick={run}>开始全库翻译</button>}
    {done && <p role="status">已翻译 {done.success} 项，跳过 {done.skipped} 项，失败 {done.failed} 项。</p>}
    {translateError && <p role="alert">{translateError}</p>}
  </section>;
}

interface ThumbnailStats { total: number; existing: number; missing: number }
function post<T>(path: string, action: string) {
  return json<T>(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ action }) });
}

export function DataAdminSettingsPanel() {
  const [stats, setStats] = useState<ThumbnailStats>();
  const [statsError, setStatsError] = useState('');
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const [cleanup, setCleanup] = useState('');
  const [cleanupError, setCleanupError] = useState('');
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    let current = true;
    setStats(undefined); setStatsError('');
    post<ThumbnailStats>('/api/thumbnails/manage', 'stats').then(data => { if (current) setStats(data); })
      .catch(err => { if (current) setStatsError(message(err)); });
    return () => { current = false; };
  }, [refresh]);
  async function manage(action: 'clear-thumbnails' | 'generate-missing' | 'regenerate-all') {
    if (busy) return;
    if (action !== 'generate-missing' && !window.confirm(action === 'clear-thumbnails' ? '清理全站缩略图缓存？不会删除原件。' : '清除现有漫画缩略图并为全部记录重新生成？这可能需要较长时间。')) return;
    setBusy(true); setNotice(''); setError('');
    try {
      if (action === 'clear-thumbnails') {
        const result = await post<{ deleted: number }>('/api/cache', action);
        setNotice(`已清理 ${result.deleted} 个缩略图缓存。`);
      } else {
        const result = await post<{ generated: number; total: number; skipped?: number; failed?: number }>('/api/thumbnails/manage', action);
        const skipped = result.skipped ?? 0;
        setNotice(`已生成 ${result.generated} 项，跳过 ${skipped} 项，失败 ${result.failed ?? result.total - skipped - result.generated} 项。`);
      }
    } catch (err) { setError(message(err)); }
    finally { setBusy(false); setRefresh(n => n + 1); }
  }
  async function clean() {
    if (busy || !window.confirm('确认本地书库挂载正常？将检查缺失文件并删除超过宽限期的失效记录，无法撤销。')) return;
    setBusy(true); setCleanup(''); setCleanupError('');
    try {
      const result = await json<{ removed: number }>('/api/comics/cleanup', { method: 'POST' });
      setCleanup(`已移除 ${result.removed} 条失效记录。`); setRefresh(n => n + 1);
    } catch (err) { setCleanupError(message(err)); }
    finally { setBusy(false); }
  }
  return <div className="ys-stack">
    <section className="ys-card" id="storage">
      <div><h2>数据管理</h2><p>查看存储占用，按类型清理页面、转换文件等缓存，或执行数据库检查和维护。</p></div>
      <div className="ys-actions"><Link href="/data-admin">打开数据管理页 <ExternalLink size={16} /></Link><Link href="/settings?tab=data-qa">巡检数据一致性</Link></div>
    </section>
    <section id="thumbnails"><SiteForm section="thumbnails">{({ draft, change, saving, dirty, save }) => <fieldset className="ys-card" disabled={busy || saving}>
      <div><h3>封面缩略图</h3><p>保存尺寸不会改动已有缓存。只补缺图或按新尺寸重建，不执行在线资料刮削。</p></div>
      <div className="grid grid-cols-2 gap-4">
        <label className="ys-field">宽度（像素）<input type="number" value={draft.thumbnailWidth || ''} min={100} max={1200} onChange={e => change({ thumbnailWidth: Number(e.target.value) })} /></label>
        <label className="ys-field">高度（像素）<input type="number" value={draft.thumbnailHeight || ''} min={100} max={1600} onChange={e => change({ thumbnailHeight: Number(e.target.value) })} /></label>
      </div>
      {save}
      <div className="ys-row">{statsError ? <p role="alert">{statsError}</p> : <p>{stats ? `共 ${stats.total} 项 · 已缓存 ${stats.existing} · 缺少 ${stats.missing}` : '统计中…'}</p>}
        <button className="ys-secondary" onClick={() => setRefresh(n => n + 1)}>刷新统计</button></div>
      <div className="ys-actions">
        <button className="ys-secondary" disabled={dirty} onClick={() => manage('generate-missing')}>生成缺失缩略图</button>
        <button className="ys-secondary" disabled={dirty} onClick={() => manage('regenerate-all')}>全部重建</button>
        <button className="ys-secondary" onClick={() => manage('clear-thumbnails')}>清理缩略图缓存</button>
      </div>
      {error && <p role="alert">{error}</p>}{notice && <p role="status">{notice}</p>}
    </fieldset>}</SiteForm></section>
    <section className="ys-card" id="cleanup">
      <div><h3>失效记录</h3><p>检查本地漫画文件，标记缺失项，移除超过宽限期仍缺失的记录。不清理 115，操作前请确认磁盘挂载正常。</p></div>
      <button className="ys-secondary" disabled={busy} onClick={clean}>检查并清理失效记录</button>
      {cleanupError && <p role="alert">{cleanupError}</p>}{cleanup && <p role="status">{cleanup}</p>}
    </section>
    {busy && <p role="status">正在处理，请勿重复执行…</p>}
  </div>;
}
