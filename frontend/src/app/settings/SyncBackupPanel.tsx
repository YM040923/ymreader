"use client";

import { useEffect, useState } from 'react';
import { Download, History, RefreshCw } from 'lucide-react';
import Link from 'next/link';
import type { Library } from '@/api/libraries';
import { LibraryLayoutDialog } from '@/components/LibraryLayoutDialog';
import { invalidateWorksCache } from '@/hooks/useWorks';
import { apiClient } from '@/lib/apiClient';
import { apiPath } from '@/lib/base-path';
import { useLocale, useTranslation } from '@/lib/i18n';

type Snapshot = { id: string; createdAt: string; workCount: number; fileCount: number };
type Source = Pick<Library, 'id' | 'name' | 'type'> & { snapshots: Snapshot[] };

function Snapshots({ en }: { en: boolean }) {
  const [libraries, setLibraries] = useState<Source[]>([]);
  const [selected, setSelected] = useState('');
  const [preview, setPreview] = useState<{ library: Source; id: string }>();
  const [reload, setReload] = useState(0);
  const [state, setState] = useState<'loading' | 'ready' | 'error'>('loading');
  const [restored, setRestored] = useState('');
  const library = libraries.find(lib => lib.id === selected) ?? libraries[0];
  useEffect(() => {
    const controller = new AbortController();
    setState('loading');
    apiClient.get<{ libraries: Source[] }>('/api/admin/libraries/layout-snapshots', { signal: controller.signal })
      .then(data => {
        if (controller.signal.aborted) return;
        if (!Array.isArray(data.libraries)) throw new Error('Missing library index');
        setLibraries(data.libraries);
        setState('ready');
      }).catch(() => { if (!controller.signal.aborted) setState('error'); });
    return () => controller.abort();
  }, [reload]);
  return <section className="ys-card" id="snapshots">
    <div className="ys-row">
      <h3>{en ? 'Library snapshots' : '书库快照'}</h3>
      <button type="button" className="ys-secondary" disabled={state === 'loading' || !!preview} onClick={() => setReload(n => n + 1)}>
        <RefreshCw size={16} />{en ? 'Refresh' : '刷新'}
      </button>
    </div>
    <p>{en ? 'Each library keeps up to 10 snapshots from before layout changes. Restore from server history only. Grouping and metadata may change, but files and reading history stay in place.' : '更改归组或版本规则前自动保存，每个书库保留最近 10 份。恢复仅限服务器上的快照，可能改变作品归属和资料，不移动原件、不回滚阅读记录。'}</p>
    {restored && <p role="status">{en ? `Snapshot restored: ${restored}` : `已恢复「${restored}」的书库快照。`}</p>}
    {state === 'loading' ? <p role="status">{en ? 'Loading…' : '正在读取快照…'}</p>
      : state === 'error' ? <p role="alert">{en ? 'Could not load snapshots. Refresh to retry.' : '快照读取失败，请刷新重试。'}</p>
      : !library ? <p role="status">{en ? 'No library snapshots yet.' : '暂时还没有书库快照。'}</p> : <>
        <label className="ys-row"><span>{en ? 'Library' : '选择书库'}</span>
          <select value={library.id} onChange={e => { setSelected(e.target.value); setRestored(''); }}>
            {libraries.map(lib => <option key={lib.id} value={lib.id}>{lib.name} · {lib.id.startsWith('d115_') ? '115' : (en ? 'Local' : '本地')} ({lib.snapshots.length})</option>)}
          </select>
        </label>
        <ul className="ys-snapshot-list">
          {library.snapshots.map(s => <li className="ys-row" key={s.id}>
            <div>
              <time dateTime={s.createdAt}>{new Date(s.createdAt).toLocaleString(en ? 'en-US' : 'zh-CN')}</time>
              <p>{en ? `${s.workCount} works · ${s.fileCount} files` : `${s.workCount} 部作品 · ${s.fileCount} 个文件`}</p>
            </div>
            <div className="ys-actions">
              <a download href={apiPath(`/api/admin/libraries/${encodeURIComponent(library.id)}/layout/snapshots/${encodeURIComponent(s.id)}`)}><Download size={16} />{en ? 'Download JSON' : '下载 JSON'}</a>
              <button type="button" className="ys-secondary" aria-haspopup="dialog" onClick={() => { setRestored(''); setPreview({ library, id: s.id }); }}>
                <History size={16} />{en ? 'Preview restore' : '预览恢复'}
              </button>
            </div>
          </li>)}
        </ul>
      </>}
    {preview && <LibraryLayoutDialog library={preview.library} restoreId={preview.id} onClose={() => setPreview(undefined)} onApplied={() => {
      invalidateWorksCache();
      setRestored(preview.library.name);
      setPreview(undefined);
      setReload(n => n + 1);
    }} />}
  </section>;
}

export default function SyncBackupPanel() {
  const en = useLocale().locale === 'en';
  const { dataExport } = useTranslation();
  return <div className="ys-stack">
    <section className="ys-card" id="sync">
      <div><h2>{en ? 'Reading sync' : '阅读同步'}</h2>
        <p>{en ? 'Use the same account on your devices for progress, bookmarks and reader preferences. Third-party readers vary. OPDS cannot send progress back.' : '登录同一账号可在设备间同步阅读进度、书签和阅读偏好。第三方阅读器支持范围不同，OPDS 不回写进度。'}</p>
      </div>
      <div className="ys-actions"><Link href="/settings?tab=about&highlight=connections">{en ? 'Reader addresses' : '查看接入地址'}</Link>
        <Link href="/settings?tab=reader&highlight=tools">{en ? 'Progress preferences' : '阅读进度设置'}</Link></div>
    </section>
    <section className="ys-card" id="exports">
      <div><h3>{en ? 'Export my reading data' : '导出我的阅读数据'}</h3>
        <p>{en ? 'JSON includes the file list, file tags and categories, comic bookmarks, sessions and statistics. It excludes novel notes, series metadata, originals and server settings. It is not a restore package.' : 'JSON 导出文件清单、文件标签与分类、漫画书签、阅读记录和统计。不含小说批注、作品级资料、原件或站点配置，不能用于整站还原。'}</p>
      </div>
      <div className="ys-actions">
        <a download href={apiPath('/api/export/json')}><Download size={16} />{dataExport.jsonFull}</a>
        <a download href={apiPath('/api/export/csv/sessions')}><Download size={16} />{dataExport.csvSessions}</a>
        <a download href={apiPath('/api/export/csv/comics')}><Download size={16} />{dataExport.csvComics}</a>
      </div>
    </section>
    <Snapshots en={en} />
    <section className="ys-card" id="backup">
      <div><h3>{en ? 'Full site backup' : '整站备份'}</h3>
        <p>{en ? 'Use your deployment’s backup tools. Stop the service before copying the database, configuration and deployment files. Keep a separate copy of your books. Account sync and library snapshots do not replace this backup.' : '请在部署端停止服务后备份数据库、应用配置和部署文件，并单独保留书籍原件。账号同步和书库快照不能代替整站备份。'}</p>
      </div>
    </section>
  </div>;
}
