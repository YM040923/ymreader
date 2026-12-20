"use client";

import { useEffect, useState } from 'react';
import { Check, Copy, ExternalLink, FileText, Github, History } from 'lucide-react';
import Link from 'next/link';
import { SiteMark } from '@/components/Navbar';
import { apiClient } from '@/lib/apiClient';
import { appPath, getBasePath } from '@/lib/base-path';
import { useLocale } from '@/lib/i18n';
import { formatAppVersion, formatUptime } from '@/lib/version';

const project = 'https://github.com/YM040923/ymreader';
const upstream = 'https://github.com/cropflre/nowen-reader';
const external = { target: '_blank', rel: 'noopener noreferrer' };

type Health = {
  version: string;
  uptimeSeconds: number;
  buildTime?: string;
  runtime?: { go: string; os: string; arch: string; memoryMB: number };
};

function Connections({ en }: { en: boolean }) {
  const root = window.location.origin + getBasePath();
  const [copied, setCopied] = useState('');
  const [failed, setFailed] = useState('');
  const clients = [
    { name: 'YMReader', path: '', hint: en ? 'Web and native clients · server address' : '网页和原生客户端 · 填服务器地址' },
    { name: 'Nowen Reader', path: '/upstream', hint: en ? 'Original app · reading compatibility, not the legacy collection manager' : '原版客户端 · 支持阅读和续读，不支持旧版合集管理' },
    { name: 'Komga', path: '', hint: en ? 'Use the site address. Append /api/v1 only if the app asks for the API URL.' : '通常填站点地址。只有要求填写 API 地址时才加 /api/v1。' },
    { name: 'OPDS', path: '/api/opds', hint: en ? 'Catalog URL · no progress write-back' : '订阅目录 · 可读取已有进度，不回写进度' },
  ];
  useEffect(() => {
    if (!copied) return;
    const timeout = window.setTimeout(() => setCopied(''), 2000);
    return () => window.clearTimeout(timeout);
  }, [copied]);

  async function copy(name: string, address: string) {
    setFailed('');
    setCopied('');
    try {
      await navigator.clipboard.writeText(address);
      setCopied(name);
    } catch {
      const text = document.createElement('textarea');
      text.value = address;
      text.style.cssText = 'position:fixed;top:0;left:0;opacity:0';
      const focus = document.activeElement;
      document.body.appendChild(text);
      try {
        text.select();
        if (document.execCommand('copy')) setCopied(name);
        else setFailed(name);
      } catch { setFailed(name); }
      finally {
        text.remove();
        if (focus instanceof HTMLElement) focus.focus({ preventScroll: true });
      }
    }
  }

  return <section className="ys-card" id="connections">
    <div className="ys-row">
      <h3>{en ? 'Connect a reader' : '接入阅读器'}</h3>
      <Link className="ys-text-link" href="/settings?tab=account&highlight=keys">{en ? 'Manage API keys' : '管理 API 密钥'}</Link>
    </div>
    <div className="ys-connections">
      {clients.map(({ name, path, hint }) => <div className="ys-endpoint" key={name}>
        <div>
          <strong>{name}</strong>
          <p>{hint}</p>
          <code dir="ltr">{root + path}</code>
          {failed === name && <p role="alert">{en ? 'Select the address to copy it manually.' : '请选中地址手动复制。'}</p>}
        </div>
        <button type="button" className="ys-secondary" onClick={() => copy(name, root + path)}
          aria-label={en ? `Copy ${name} address` : `复制 ${name} 地址`}>
          {copied === name ? <Check size={16} /> : <Copy size={16} />}
          <span aria-live="polite">{copied === name ? (en ? 'Copied' : '已复制') : (en ? 'Copy' : '复制')}</span>
        </button>
      </div>)}
    </div>
    <p>{en ? 'All four use the same library. Resume sync depends on your reader sending progress for the same account.' : '四种方式共用同一套书库。跨端续读需要使用同一账号，并由阅读器提交进度。'}</p>
  </section>;
}

export default function AboutPanel() {
  const en = useLocale().locale === 'en';
  const [info, setInfo] = useState<Health>();
  const [failed, setFailed] = useState(false);
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setFailed(false);
    apiClient.get<Health>('/api/health', { signal: controller.signal }).then(data => {
      if (!controller.signal.aborted) setInfo(data);
    }).catch(() => { if (!controller.signal.aborted) setFailed(true); });
    return () => controller.abort();
  }, [retry]);
  const runtime = info?.runtime;
  const date = Date.parse(info?.buildTime ?? '');
  return <div className="ys-stack ys-about">
    <section className="ys-card" id="project">
      <div className="ys-product">
        <SiteMark icon="" />
        <h2>YMReader</h2>
        {info?.version && <span>{formatAppVersion(info.version)}</span>}
      </div>
      <div className="ys-intro">
        <strong>{en ? 'A self-hosted library built around comics' : '专注漫画阅读的自托管书库'}</strong>
        <p>{en ? 'I started this fork to organize volumes and chapters as one series, read local and 115 collections, and switch readers without starting over. Novel support is still here.' : '我平时看漫画比较多，希望把分卷、散话和合订本整理到同一部作品下。不管漫画放在本地还是 115 网盘，换个阅读器也能接着看。这就是我开发 YMReader 的初衷。小说阅读功能依然保留。'}</p>
      </div>
      <div className="ys-actions">
        <a {...external} href={project}><Github size={17} />{en ? 'YMReader on GitHub' : '本项目 · GitHub'}</a>
        <a {...external} href={`${project}/blob/main/docs/PROJECT_HISTORY.md`}><History size={17} />{en ? 'Project history' : '项目沿革'}</a>
      </div>
    </section>
    <section className="ys-card" id="credits">
      <div>
        <h3>{en ? 'Based on Nowen Reader' : '源自 Nowen Reader（弄文阅读）'}</h3>
        <p>{en ? 'Thank you to cropflre and all Nowen Reader contributors for the original library, readers and OPDS support. YMReader is an unofficial fork maintained independently by YM040923. Please direct fork-specific feedback to YMReader, not upstream.' : '感谢原作者 cropflre 和所有贡献者开放源码，提供了书库管理、漫画与小说阅读、OPDS 等基础功能。YMReader 是由 YM040923 独立维护的非官方分支，分支改动及问题由本项目负责，请勿向上游提交本分支特有的问题。'}</p>
      </div>
      <div className="ys-actions">
        <a {...external} href={upstream}><Github size={17} />{en ? 'Original project' : '原项目 · Nowen Reader'}</a>
        <a {...external} href={`${project}/blob/main/LICENSE`}><FileText size={17} />{en ? 'GPL v3 license' : 'GPL v3 许可全文'}</a>
      </div>
      <p>{en ? 'Copyright remains with the respective contributors. Modified by YM040923, 2026-12-18. You may modify and redistribute under GNU GPL v3. Provided without warranty.' : '版权归各自贡献者所有。YM040923 于 2026 年 12 月 18 日修改本分支。可依 GNU GPL v3 修改和再分发，本软件不提供担保。'}</p>
    </section>
    <Connections en={en} />
    <section id="runtime" className="ys-card">
      <div className="ys-row"><h3>{en ? 'Server details' : '运行信息'}</h3>
        <a className="ys-text-link" {...external} href={appPath('/api-doc.html')}>{en ? 'API docs' : 'API 文档'} <ExternalLink size={15} /></a>
      </div>
      {failed ? <div className="ys-row"><p role="alert">{en ? 'Server details unavailable.' : '暂时无法读取运行信息。'}</p><button className="ys-secondary" onClick={() => setRetry(n => n + 1)}>{en ? 'Retry' : '重试'}</button></div>
        : !info ? <p role="status">{en ? 'Loading…' : '正在读取…'}</p> : <dl className="ys-runtime">
          {Number.isFinite(date) && <div><dt>{en ? 'Built' : '构建日期'}</dt><dd>{new Date(date).toLocaleDateString(en ? 'en-US' : 'zh-CN')}</dd></div>}
          <div><dt>{en ? 'Uptime' : '运行时间'}</dt><dd>{formatUptime(info.uptimeSeconds, en)}</dd></div>
          {runtime && <>
            <div><dt>{en ? 'Platform' : '运行平台'}</dt><dd>{runtime.os} / {runtime.arch}</dd></div>
            <div><dt>{en ? 'Go heap' : 'Go 堆内存'}</dt><dd>{runtime.memoryMB} MiB</dd></div>
            <div><dt>{en ? 'Server' : '服务端'}</dt><dd>{runtime.go} · Gin</dd></div>
          </>}
          <div><dt>{en ? 'Web' : '网页端'}</dt><dd>React 19 · Vite</dd></div>
          <div><dt>{en ? 'Database' : '数据库'}</dt><dd>SQLite · WAL</dd></div>
        </dl>}
    </section>
  </div>;
}
