"use client";

import Link from "next/link";
import { useLocation } from "react-router-dom";
import { Home, Library, BookOpen, History, Settings } from "lucide-react";
import { useLocale, useTranslation } from "@/lib/i18n";
import { useAuth } from "@/lib/auth-context";
import "./app-shell-material.css";

/** 阅读器、作品/系列详情保留全屏。平板与手机共用导航，直到桌面侧栏出现。 */
export default function MobileBottomNav() {
  const { pathname } = useLocation();
  const { user } = useAuth();
  const { locale } = useLocale();
  const t = useTranslation();
  const en = locale === "en";

  if (!user || /^\/(reader|novel|comic|work|series|dev)\//.test(pathname)) return null;

  const navItems = [
    { href: "/", icon: Home, label: en ? "Home" : "首页" },
    { href: "/books", icon: Library, label: t.mobileNav.library },
    { href: "/recommendations", icon: BookOpen, label: en ? "Explore" : "推荐" },
    { href: "/history", icon: History, label: en ? "History" : "历史" },
    { href: "/settings", icon: Settings, label: t.settings.title },
  ];

  return (
    <>
      {!/^\/settings\/?$/.test(pathname) && <div className="mobile-nav-space lg:hidden" aria-hidden="true" />}
      <nav aria-label={en ? "Mobile navigation" : "移动导航"} className="mobile-bottom-nav fixed bottom-0 left-0 right-0 z-30 lg:hidden">
        <div>
          {navItems.map(({ href, label, icon: Icon }) => (
            <Link key={href} href={href} data-nav-item aria-current={pathname === href ? "page" : undefined}>
              <Icon aria-hidden="true" size={19} />
              <span>{label}</span>
            </Link>
          ))}
        </div>
      </nav>
    </>
  );
}
