"use client";

import { useEffect, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import dynamic from 'next/dynamic';
import {
  AlertTriangle, ArrowLeft, BarChart3, BookOpen, Brain, ChevronDown, Database,
  Eye, FileText, Globe, HardDrive, Info, Monitor,
  RefreshCw, Search, Shield, Sparkles, UserCog, Users, Wand2, X,
} from 'lucide-react';
import { ThemeSwitcher } from '@/components/Navbar';
import LanguageSwitcher from '@/components/LanguageSwitcher';
import { useAuth } from '@/lib/auth-context';
import { useLocale, useTranslation } from '@/lib/i18n';
import { palettes } from '@/lib/theme-context';
import { settingsGroups, settingsRoute, type SettingsTab } from './navigation';
import './settings.css';

const loading = () => <div className="space-y-4" aria-busy="true">
  <div className="h-6 w-40 animate-pulse rounded-lg bg-card" />
  <div className="h-48 animate-pulse rounded-2xl bg-card" />
</div>;
const AccountPanel = dynamic(() => import('@/components/AccountPanel').then(m => m.AccountPanel), { loading });
const AppearancePanel = dynamic(() => import('./Preferences').then(m => m.AppearancePanel), { loading });
const ReaderPreferencesPanel = dynamic(() => import('./Preferences').then(m => m.ReaderPreferencesPanel), { loading });
const LibraryManagementPanel = dynamic(() => import('@/components/LibraryManagementPanel').then(m => m.LibraryManagementPanel), { loading });
const ScanRulesPanel = dynamic(() => import('@/components/ScanRulesPanel').then(m => m.ScanRulesPanel), { loading });
const ScraperSettingsPanel = dynamic(() => import('@/components/SiteSettingsPanel').then(m => m.ScraperSettingsPanel), { loading });
const SiteSettingsPanel = dynamic(() => import('@/components/SiteSettingsPanel').then(m => m.SiteSettingsPanel), { loading });
const AISettingsPanel = dynamic(() => import('@/components/AISettingsPanel').then(m => m.AISettingsPanel), { loading });
const UserManagementPanel = dynamic(() => import('@/components/UserManagementPanel').then(m => m.UserManagementPanel), { loading });
const UserGroupManagementPanel = dynamic(() => import('@/components/UserGroupManagementPanel'), { loading });
const NASDiagnosticsPanel = dynamic(() => import('@/components/NASDiagnosticsPanel'), { loading });
const TitleRepairPanel = dynamic(() => import('@/components/ScanRulesPanel').then(m => m.TitleRepairPanel), { loading });
const DataAdminSettingsPanel = dynamic(() => import('@/components/SiteSettingsPanel').then(m => m.DataAdminSettingsPanel), { loading });
const StatsPanel = dynamic(() => import('@/components/StatsPanel'), { loading });
const FileStatsPanel = dynamic(() => import('@/components/FileStatsPanel'), { loading });
const LogsPanel = dynamic(() => import('@/components/LogsPanel'), { loading });
const DataQASettingsPanel = dynamic(() => import('@/app/data-qa/page'), { loading });
const SyncBackupPanel = dynamic(() => import('./SyncBackupPanel'), { loading });
const AboutPanel = dynamic(() => import('./AboutPanel'), { loading });

const icons = {
  account: UserCog, appearance: Monitor, reader: Eye, libraries: BookOpen, 'scan-rules': Wand2,
  scraper: Sparkles, site: Globe, ai: Brain, users: Users, 'user-groups': Shield,
  diagnostics: Shield, 'data-admin': HardDrive, logs: AlertTriangle, 'data-qa': Database,
  'sync-backup': RefreshCw, stats: BarChart3, 'file-stats': FileText, about: Info,
} satisfies Record<SettingsTab, typeof Eye>;

export default function SettingsPage() {
  const location = useLocation();
  const navigate = useNavigate();
  const t = useTranslation();
  const { user, loading: authenticating } = useAuth();
  const admin = user?.role === 'admin';
  const en = useLocale().locale === 'en';
  const { active, target, replace } = settingsRoute(location.search, location.hash, admin);
  const [query, setQuery] = useState('');
  const [expanded, setExpanded] = useState(false);
  const content = useRef<HTMLElement>(null);
  const nav = useRef<HTMLElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const groups = settingsGroups(admin, query, Object.values(palettes).flat().join(' '));
  const current = settingsGroups(admin).flatMap(group => group.tabs).find(tab => tab.id === active)!;
  const label = en ? current.en : current.label;
  const wide = ['stats', 'file-stats', 'logs', 'libraries', 'data-qa'].includes(active);

  function open(tab: SettingsTab, highlight = '') {
    const params = new URLSearchParams(location.search);
    params.set('tab', tab);
    if (tab !== active) {
      params.delete('libraryId');
      params.delete('groupId');
    }
    if (highlight) params.set('highlight', highlight);
    else params.delete('highlight');
    setQuery('');
    setExpanded(false);
    if (active !== tab || target !== highlight) navigate(`/settings?${params}`);
    else if (highlight) document.getElementById(highlight)?.scrollIntoView({ block: 'start' });
    else if (content.current) content.current.scrollTop = 0;
  }

  useEffect(() => {
    if (user && !authenticating && replace) navigate(replace, { replace: true });
  }, [authenticating, user, navigate, replace]);

  useEffect(() => {
    setQuery('');
    setExpanded(false);
    const main = content.current;
    if (!main || replace) return;
    main.scrollTop = 0;
    // Lazy panels and server-backed sections mount after the URL has changed.
    if (!target) return;
    const locate = () => {
      const section = document.getElementById(target);
      if (!section || !main.contains(section)) return false;
      section.tabIndex = -1;
      section.focus({ preventScroll: true });
      section.scrollIntoView({ block: 'start' });
      return true;
    };
    if (locate()) return;
    const observer = new MutationObserver(() => { if (locate()) observer.disconnect(); });
    observer.observe(main, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [location.key, active, target, replace, authenticating]);

  useEffect(() => {
    if (!query) nav.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest' });
  }, [active, expanded, query, authenticating]);

  if (authenticating || !user) return loading();
  return <div className="ym-settings" onKeyDown={event => {
    if (event.key === 'Escape' && expanded) { setExpanded(false); setQuery(''); trigger.current?.focus(); }
  }}>
    <header className="ys-bar">
      <button type="button" className="ys-icon" aria-label={en ? 'Home' : '返回首页'} onClick={() => navigate('/')}><ArrowLeft size={19} /></button>
      <h1>{t.settings.title}</h1>
      <button type="button" ref={trigger} aria-expanded={expanded} aria-controls="settings-index" className="ys-menu" onClick={() => setExpanded(!expanded)}>
        <span>{label}</span><ChevronDown size={17} />
      </button>
      <div className="ml-auto flex items-center gap-1"><LanguageSwitcher /><ThemeSwitcher /></div>
    </header>
    <div className="ys-body">
      {expanded && <button type="button" tabIndex={-1} aria-label={en ? 'Close menu' : '收起目录'} className="ys-scrim" onClick={() => setExpanded(false)} />}
      <aside id="settings-index" className="ys-index" data-expanded={expanded}>
        <label className="ys-search">
          <Search size={17} aria-hidden />
          <input type="search" value={query} onChange={event => setQuery(event.target.value)} aria-label={en ? 'Search settings' : '搜索设置项'} placeholder={en ? 'Search settings' : '搜索设置项'}
            onKeyDown={event => {
              if (event.key === 'Escape') setQuery('');
              if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
                const first = groups[0]?.tabs[0];
                if (first) open(first.id, first.target);
              }
            }} />
        </label>
        <nav ref={nav} aria-label={t.settings.title}>
          {groups.map(group => <section key={group.title}>
            <h2>{en ? group.en : group.title}</h2>
            {group.tabs.map(tab => {
              const Icon = icons[tab.id];
              return <button key={tab.id} type="button" aria-current={active === tab.id ? 'page' : undefined} onClick={() => open(tab.id, tab.target)}>
                <Icon size={18} aria-hidden /><span>{en ? tab.en : tab.label}{tab.hint && <small>{tab.hint}</small>}</span>
              </button>;
            })}
          </section>)}
          {!groups.length && <div role="status" className="space-y-2 p-3 text-sm text-muted">
            <p>{en ? 'No matching settings' : '没有匹配的设置项'}</p>
            <button type="button" onClick={() => setQuery('')}><X size={16} />{en ? 'Clear' : '清除搜索'}</button>
          </div>}
        </nav>
      </aside>
      <main ref={content} aria-label={label}>
        <div key={`${user.id}:${active}`} className="ys-page" data-wide={wide}>
          {active === 'account' && <AccountPanel />}
          {active === 'appearance' && <AppearancePanel />}
          {active === 'reader' && <ReaderPreferencesPanel />}
          {admin && <>
            {active === 'libraries' && <LibraryManagementPanel />}
            {active === 'scan-rules' && <ScanRulesPanel />}
            {active === 'scraper' && <ScraperSettingsPanel />}
            {active === 'site' && <SiteSettingsPanel />}
            {active === 'ai' && <AISettingsPanel />}
            {active === 'users' && <UserManagementPanel />}
            {active === 'user-groups' && <UserGroupManagementPanel />}
            {active === 'diagnostics' && <NASDiagnosticsPanel onOpenTab={open} />}
            {active === 'data-admin' && <div className="ys-stack"><DataAdminSettingsPanel /><TitleRepairPanel /></div>}
            {active === 'data-qa' && <DataQASettingsPanel embedded />}
            {active === 'sync-backup' && <SyncBackupPanel />}
            {active === 'stats' && <StatsPanel />}
            {active === 'file-stats' && <FileStatsPanel />}
            {active === 'logs' && <LogsPanel />}
          </>}
          {active === 'about' && <AboutPanel />}
        </div>
      </main>
    </div>
  </div>;
}
