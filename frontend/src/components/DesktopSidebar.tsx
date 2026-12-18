"use client";

import { useEffect, useRef, useState, type SyntheticEvent } from "react";
import Link from "next/link";
import { useLocation } from "react-router-dom";
import {
  Home, Library, BookOpen, History, Settings, Tag, BarChart3,
  Database, Wrench, PanelLeftClose, PanelLeftOpen,
} from "lucide-react";
import { useAuth } from "@/lib/auth-context";
import { useLocale, useTranslation } from "@/lib/i18n";
import { useSiteSettings } from "@/hooks/useSiteSettings";
import { useShellChrome } from "@/lib/shell-chrome";
import { displaySiteName, SiteMark } from "./Navbar";
import "./desktop-dock.css";

export default function DesktopSidebar() {
  const { pathname } = useLocation();
  const { user } = useAuth();
  const { locale } = useLocale();
  const t = useTranslation();
  const en = locale === "en";
  const isAdmin = user?.role === "admin";
  const { siteName, siteIcon, scraperEnabled } = useSiteSettings();
  const brand = displaySiteName(siteName);
  const { sidebarCollapsed, toggleSidebar } = useShellChrome();
  const sidebarRef = useRef<HTMLElement>(null);
  const [tooltip, setTooltip] = useState<{ label: string; top: number } | null>(null);
  // 其他模块使用自己的页头，不随首页、书库的顶栏一起隐藏。
  const sharesTopbar = pathname === "/" || pathname === "/books";
  const toggleLabel = sidebarCollapsed
    ? (en ? "Expand sidebar" : "展开侧栏")
    : (en ? "Collapse sidebar" : "收起侧栏");

  useEffect(() => {
    setTooltip(null);
  }, [pathname, isAdmin, sidebarCollapsed, locale]);

  function tooltipEvents(label: string, always = false) {
    function show(event: SyntheticEvent<HTMLElement>) {
      if (!sidebarCollapsed && !always) return;
      const rect = event.currentTarget.getBoundingClientRect();
      const top = rect.top + rect.height / 2 - (sidebarRef.current?.getBoundingClientRect().top ?? 0);
      setTooltip({ label, top });
    }
    const hide = () => setTooltip(null);
    return { onMouseEnter: show, onFocus: show, onMouseLeave: hide, onBlur: hide, onClick: hide };
  }

  const reading = [
    { href: "/", icon: Home, label: en ? "Home" : "首页" },
    { href: "/books", icon: Library, label: t.mobileNav.library },
    { href: "/recommendations", icon: BookOpen, label: en ? "Explore" : t.recommend.title },
    { href: "/history", icon: History, label: en ? "Reading history" : "阅读历史" },
  ];
  const management = [
    { href: "/stats", icon: BarChart3, label: t.stats.title },
    { href: "/tag-manager", icon: Tag, label: en ? "Tags & categories" : t.tagManager?.title || "标签与分类" },
    { href: "/data-admin", icon: Database, label: en ? "Manage data" : "数据管理" },
    { href: "/scraper", icon: Wrench, label: en ? "Scraper" : t.scraper?.navEntry || "元数据刮削" },
  ];

  function renderItem({ href, icon: Icon, label }: typeof reading[number]) {
    const active = pathname === href || (href !== "/" && pathname.startsWith(`${href}/`));
    const disabledScraper = href === "/scraper" && !scraperEnabled;
    const hint = disabledScraper ? t.scraper?.navDisabledTip || label : label;
    return (
      <Link
        key={href}
        href={disabledScraper ? "/settings?tab=scraper&highlight=scraperEnabled#scraperEnabled" : href}
        aria-label={disabledScraper ? `${label} · ${hint}` : label}
        aria-current={active ? "page" : undefined}
        className="sidebar-row"
        {...tooltipEvents(hint, disabledScraper)}
      >
        <Icon aria-hidden="true" />
        {!sidebarCollapsed && <span>{label}</span>}
      </Link>
    );
  }

  return (
    <aside
      ref={sidebarRef}
      className="desktop-sidebar w-[var(--shell-sidebar-width)]"
      aria-label={en ? "Desktop navigation" : "桌面导航"}
      onKeyDown={(event) => { if (event.key === "Escape") setTooltip(null); }}
    >
      <Link
        href="/"
        className={`desktop-brand${sharesTopbar ? " desktop-brand-full" : ""}`}
        aria-label={`${brand} · ${en ? "Home" : "首页"}`}
        title={brand}
      >
        <SiteMark icon={siteIcon} />
        {!sidebarCollapsed && <span className="site-wordmark">{brand}</span>}
      </Link>
      <nav id="sidebar-navigation" className="sidebar-navigation" aria-label={en ? "Main navigation" : "主导航"} onScroll={() => setTooltip(null)}>
        <div>{reading.map(renderItem)}</div>
        {isAdmin && <div>{management.map(renderItem)}</div>}
        <div className="sidebar-footer">
          {renderItem({ href: "/settings", icon: Settings, label: t.settings.title })}
          <button
            type="button"
            className="sidebar-row sidebar-toggle"
            aria-label={toggleLabel}
            aria-expanded={!sidebarCollapsed}
            aria-controls="sidebar-navigation"
            {...tooltipEvents(toggleLabel)}
            onClick={toggleSidebar}
          >
            {sidebarCollapsed ? <PanelLeftOpen aria-hidden="true" /> : <PanelLeftClose aria-hidden="true" />}
            {!sidebarCollapsed && <span>{toggleLabel}</span>}
          </button>
        </div>
      </nav>
      {tooltip && <span className="sidebar-tooltip" aria-hidden="true" style={{ top: tooltip.top }}>{tooltip.label}</span>}
    </aside>
  );
}
