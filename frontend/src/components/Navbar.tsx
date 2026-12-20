"use client";

import { useEffect, useRef, useState } from "react";
import {
  BarChart3, BookOpen, Brain, Check, ChevronDown, Database, History, Loader2,
  LogOut, Monitor, Moon, MoreHorizontal, PanelTopClose, RefreshCw, Search, Settings,
  Sun, Tag, Upload, Wrench, X,
} from "lucide-react";
import Link from "next/link";
import { useLocale, useTranslation } from "@/lib/i18n";
import { palettes, useTheme, type Palette } from "@/lib/theme-context";
import { useAuth } from "@/lib/auth-context";
import LanguageSwitcher from "@/components/LanguageSwitcher";
import { useScraperStore } from "@/hooks/useScraperStore";
import { getSiteIconUrl, useSiteSettings } from "@/hooks/useSiteSettings";
import { useShellChrome } from "@/lib/shell-chrome";
import "./app-shell-material.css";

// 只映射站点接口的默认值，不写回配置，也不替换自设名称中的字样。
export function displaySiteName(configured: string) {
  const name = configured.trim();
  return !name || name === "NowenReader" ? "YMReader" : name;
}

export function SiteMark({ icon }: { icon: string }) {
  if (icon) return <img className="site-mark" src={getSiteIconUrl()} alt="" />;
  return (
    <svg className="site-mark" aria-hidden="true" viewBox="0 0 28 30" fill="currentColor">
      <path d="M1 1H6.6L12.2 13 1 15.5ZM10 1H24L15.1 12.3ZM27 2V29H16V16.2ZM1 18.5 13 15.9V29H1Z" />
    </svg>
  );
}

// 弹层的首个按钮是打开它的入口。主动关闭时归还焦点，点到外面时不抢焦点。
function useShellPopup() {
  const root = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);

  function close() {
    setOpen(false);
    root.current?.querySelector("button")?.focus();
  }

  useEffect(() => {
    if (!open) return;
    const outside = (event: PointerEvent | FocusEvent) => {
      if (event.target instanceof Node && !root.current?.contains(event.target)) setOpen(false);
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.isComposing) return;
      event.preventDefault();
      close();
    };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("focusin", outside);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("pointerdown", outside);
      document.removeEventListener("focusin", outside);
      document.removeEventListener("keydown", escape);
    };
  }, [open]);

  return { root, open, toggle: () => setOpen(value => !value), close };
}

export function ThemeSwitcher() {
  const t = useTranslation();
  const { preference, setTheme, palette, setPalette } = useTheme();
  const { locale } = useLocale();
  const en = locale === "en";
  const paletteLabel = palettes[palette][en ? 1 : 0];
  const popup = useShellPopup();
  const themes = [
    { value: "light", label: t.siteSettings.themeLight, icon: Sun },
    { value: "dark", label: t.siteSettings.themeDark, icon: Moon },
    { value: "system", label: t.siteSettings.themeSystem, icon: Monitor },
  ] as const;
  const { icon: Icon, label } = themes.find(item => item.value === preference)!;

  return (
    <div ref={popup.root} className="shell-theme">
      <button
        type="button"
        className="shell-icon-button"
        title={`${t.siteSettings.theme} · ${label} · ${paletteLabel}`}
        aria-label={`${t.siteSettings.theme} · ${label} · ${paletteLabel}`}
        aria-expanded={popup.open}
        aria-controls={popup.open ? "shell-theme-options" : undefined}
        onClick={popup.toggle}
      >
        <Icon aria-hidden="true" />
        <span className="shell-theme-dot" aria-hidden="true" />
      </button>
      {popup.open && (
        <div id="shell-theme-options" className="shell-popup shell-theme-popup" role="group" aria-label={t.siteSettings.theme}>
          {themes.map(({ value, label, icon: OptionIcon }) => (
            <button
              type="button"
              key={value}
              className="shell-menu-action"
              aria-pressed={preference === value}
              onClick={() => { setTheme(value); popup.close(); }}
            >
              <OptionIcon aria-hidden="true" />{label}
              {preference === value && <Check aria-hidden="true" className="ml-auto" />}
            </button>
          ))}
          <div role="group" aria-label={en ? "Color palette" : "主题色"} className="shell-palettes">
            <strong>{en ? "Color palette" : "主题色"}</strong>
            {(Object.keys(palettes) as Palette[]).map(key => (
              <button type="button" key={key} data-palette={key} aria-pressed={key === palette} onClick={() => setPalette(key)}>
                <span aria-hidden="true">{key === palette && <Check />}</span>{palettes[key][en ? 1 : 0]}
              </button>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

interface NavbarProps {
  searchQuery: string;
  onSearchChange: (query: string) => void;
  onUpload?: () => void;
  uploading?: boolean;
  aiSearchMode?: boolean;
  onAiSearchModeChange?: (mode: boolean) => void;
  onScanLibrary?: () => void;
  scanning?: boolean;
  searchPlaceholder?: string;
  dashboardTitle?: string;
  onSearchSubmit?: () => void;
}

export default function Navbar({
  searchQuery,
  onSearchChange,
  onUpload,
  uploading,
  aiSearchMode = false,
  onAiSearchModeChange,
  onScanLibrary,
  scanning,
  searchPlaceholder,
  dashboardTitle,
  onSearchSubmit,
}: NavbarProps) {
  const t = useTranslation();
  const { locale } = useLocale();
  const en = locale === "en";
  const { user } = useAuth();
  const { siteName, siteIcon } = useSiteSettings();
  const brand = displaySiteName(siteName);
  const { topbarHidden, toggleTopbar, showTopbar } = useShellChrome();
  const search = useShellPopup();
  const account = useShellPopup();
  const inputRef = useRef<HTMLInputElement>(null);
  const name = user?.nickname?.trim() || user?.username || "";
  const searchLabel = en ? "Search library" : "搜索书库";
  const aiLabel = en ? "AI semantic search" : "AI 语义搜索";
  const clearLabel = en ? "Clear search" : "清除搜索";
  const uploadLabel = uploading ? t.navbar.uploading : t.navbar.upload;
  const scanLabel = scanning ? (t.dataQa?.scanning || t.common.loading) : t.navbar.scanLibrary;
  const hideLabel = en ? "Hide top bar" : "收起顶栏";
  const showLabel = en ? "Show top bar" : "展开顶栏";
  const canScan = user?.role === "admin" ? onScanLibrary : undefined;

  return (
    <>
      <header className={`shell-topbar fixed top-0 left-0 right-0 z-40 lg:left-[var(--shell-sidebar-width)] ${dashboardTitle ? "dashboard-topbar" : "app-shell-navbar"}`}>
        <div className="shell-topbar-inner">
          <Link
            href="/"
            className="flex min-w-0 items-center gap-2 lg:hidden"
            title={brand}
            aria-label={`${brand} · ${en ? "Home" : "首页"}`}
          >
            <SiteMark icon={siteIcon} />
            <span className="site-wordmark">{brand}</span>
          </Link>
          <h1 className="hidden truncate text-base font-semibold lg:block">{dashboardTitle || t.mobileNav.library}</h1>

          <div className="shell-tools">
            <div ref={search.root} className="library-search-control">
              <button
                type="button"
                className="shell-icon-button shell-search-button"
                aria-label={searchLabel}
                title={searchQuery ? `${searchLabel}: ${searchQuery}` : searchLabel}
                aria-haspopup="dialog"
                aria-expanded={search.open}
                aria-controls={search.open ? "shell-search" : undefined}
                data-active={!!searchQuery || aiSearchMode}
                onClick={search.toggle}
              >
                <Search aria-hidden="true" />
                <span className="hidden truncate lg:block">{searchQuery || (aiSearchMode ? aiLabel : searchLabel)}</span>
              </button>
              {search.open && (
                <section id="shell-search" className="shell-popup library-search-popover" role="dialog" aria-label={searchLabel}>
                  <form
                    className="flex min-w-0 items-center gap-1"
                    onSubmit={(event) => {
                      event.preventDefault();
                      if ((event.nativeEvent as SubmitEvent & { isComposing?: boolean }).isComposing) return;
                      onSearchSubmit?.();
                      search.close();
                    }}
                  >
                    <button type="submit" className="shell-icon-button" aria-label={t.reader.search}>
                      <Search aria-hidden="true" />
                    </button>
                    <input
                      ref={inputRef}
                      autoFocus
                      type="search"
                      enterKeyHint="search"
                      aria-label={aiSearchMode ? aiLabel : searchLabel}
                      placeholder={aiSearchMode ? t.navbar.aiSearchPlaceholder : searchPlaceholder || t.navbar.searchPlaceholder}
                      value={searchQuery}
                      onChange={(event) => onSearchChange(event.target.value)}
                      onKeyDown={(event) => {
                        if (event.key === "Enter" && event.nativeEvent.isComposing) event.preventDefault();
                      }}
                    />
                    {searchQuery && (
                      <button
                        type="button"
                        className="shell-icon-button"
                        aria-label={clearLabel}
                        title={clearLabel}
                        onClick={() => { onSearchChange(""); inputRef.current?.focus(); }}
                      >
                        <X aria-hidden="true" />
                      </button>
                    )}
                    <button type="button" onClick={search.close} className="h-11 shrink-0 px-2 text-sm text-muted hover:text-foreground">
                      {t.common.close}
                    </button>
                  </form>
                  {onAiSearchModeChange && (
                    <button
                      type="button"
                      className="shell-menu-action library-search-mode"
                      role="switch"
                      aria-checked={aiSearchMode}
                      onClick={() => { onAiSearchModeChange(!aiSearchMode); inputRef.current?.focus(); }}
                    >
                      <Brain aria-hidden="true" />{aiLabel}
                      {aiSearchMode && <Check aria-hidden="true" className="ml-auto" />}
                    </button>
                  )}
                </section>
              )}
            </div>
            {dashboardTitle && canScan && (
              <button type="button" onClick={canScan} disabled={scanning} className="shell-icon-button shell-scan" aria-label={scanLabel} title={scanLabel}>
                <RefreshCw aria-hidden="true" className={scanning ? "animate-spin" : ""} />
              </button>
            )}
            {/* 上传由页面按可管理书库授权，不限定为站点管理员。 */}
            {onUpload && (
              <button type="button" onClick={onUpload} disabled={uploading} className="shell-icon-button" aria-label={uploadLabel} title={uploadLabel}>
                {uploading ? <Loader2 aria-hidden="true" className="animate-spin" /> : <Upload aria-hidden="true" />}
              </button>
            )}
            <ThemeSwitcher />
            <LanguageSwitcher />
            {user && (
              <div ref={account.root} className="dashboard-user-menu">
                <button
                  type="button"
                  className="shell-user-button"
                  onClick={account.toggle}
                  aria-label={`${en ? "User menu" : "用户菜单"} · ${name}`}
                  aria-expanded={account.open}
                  aria-controls={account.open ? "shell-user-menu" : undefined}
                  title={name}
                >
                  <span className="truncate">{name}</span>
                  <ChevronDown aria-hidden="true" size={14} className={`shrink-0 ${account.open ? "rotate-180" : ""}`} />
                  <MoreHorizontal aria-hidden="true" size={20} />
                </button>
                {account.open && (
                  <MoreMenu
                    onClose={account.close}
                    onScanLibrary={canScan}
                    compactScan={!!dashboardTitle}
                    scanning={scanning}
                    scanLabel={scanLabel}
                  />
                )}
              </div>
            )}
            <button type="button" onClick={toggleTopbar} title={hideLabel} aria-label={hideLabel} className="shell-icon-button shell-hide-topbar">
              <PanelTopClose aria-hidden="true" />
            </button>
          </div>
        </div>
      </header>
      {topbarHidden && (
        <button
          type="button"
          className="shell-topbar-reveal hidden lg:block"
          onMouseEnter={showTopbar}
          onClick={showTopbar}
          title={showLabel}
          aria-label={showLabel}
        >
          <ChevronDown aria-hidden="true" size={16} />
        </button>
      )}
    </>
  );
}

interface MoreMenuProps {
  onClose: () => void;
  onScanLibrary?: () => void;
  compactScan: boolean;
  scanning?: boolean;
  scanLabel: string;
}

function MoreMenu({ onClose, onScanLibrary, compactScan, scanning, scanLabel }: MoreMenuProps) {
  const { user, logout } = useAuth();
  const { locale } = useLocale();
  const t = useTranslation();
  const { batchRunning } = useScraperStore();
  const { scraperEnabled } = useSiteSettings();
  const isAdmin = user?.role === "admin";
  const en = locale === "en";

  return (
    <div id="shell-user-menu" className="shell-popup shell-user-menu">
      <div className="flex items-center gap-2 px-3 py-3">
        <div className="min-w-0 flex-1">
          <div className="truncate text-sm font-semibold">{user?.nickname || user?.username}</div>
          <div className="truncate text-xs text-muted">@{user?.username}</div>
        </div>
        {isAdmin && <span className="text-xs text-muted">{en ? "Admin" : "管理员"}</span>}
      </div>
      <Link className="shell-menu-action" href="/history" onClick={onClose}>
        <History aria-hidden="true" />{en ? "Reading history" : "阅读历史"}
      </Link>
      <Link className="shell-menu-action" href="/recommendations" onClick={onClose}>
        <BookOpen aria-hidden="true" />{t.recommend.title}
      </Link>
      {isAdmin && (
        <div className="mt-3">
          {onScanLibrary && (
            <button type="button" className={`shell-menu-action${compactScan ? " shell-compact-scan" : ""}`} disabled={scanning} onClick={() => { onClose(); onScanLibrary(); }}>
              <RefreshCw aria-hidden="true" className={scanning ? "animate-spin" : ""} />{scanLabel}
            </button>
          )}
          <Link className="shell-menu-action" href="/stats" onClick={onClose}>
            <BarChart3 aria-hidden="true" />{t.stats.title}
          </Link>
          <Link className="shell-menu-action" href="/tag-manager" onClick={onClose}>
            <Tag aria-hidden="true" />{t.tagManager?.title || (en ? "Tags & categories" : "标签与分类")}
          </Link>
          <Link
            className="shell-menu-action"
            href={scraperEnabled ? "/scraper" : "/settings?tab=scraper&highlight=scraperEnabled#scraperEnabled"}
            title={!scraperEnabled ? t.scraper?.navDisabledTip : undefined}
            onClick={onClose}
          >
            <Wrench aria-hidden="true" />
            <span className="min-w-0 flex-1">{t.scraper?.navEntry || (en ? "Metadata scraper" : "元数据刮削")}</span>
            {scraperEnabled && batchRunning && <span className="h-2 w-2 rounded-full bg-accent" />}
            {!scraperEnabled && <span className="text-xs text-muted">{t.scraper?.navDisabledBadge || (en ? "Disabled" : "未启用")}</span>}
          </Link>
          <Link className="shell-menu-action" href="/data-admin" onClick={onClose}>
            <Database aria-hidden="true" />{en ? "Data management" : "数据管理"}
          </Link>
        </div>
      )}
      <Link className="shell-menu-action mt-3" href="/settings" onClick={onClose}>
        <Settings aria-hidden="true" />{t.settings.title}
      </Link>
      <button type="button" className="shell-menu-action shell-logout" onClick={() => { onClose(); void logout(); }}>
        <LogOut aria-hidden="true" />{t.auth.logout}
      </button>
    </div>
  );
}
