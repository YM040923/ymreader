"use client";

import { useSyncExternalStore } from "react";
import { apiPath, appPath } from "@/lib/base-path";

// 同格式替换会复用服务器文件名。只在图标变更成功时换版本，按站点保留到下次加载。
const iconEndpoint = apiPath("/api/site-settings/icon");
const iconVersionKey = `nowen:icon:${iconEndpoint}`;
let iconVersion = 0;
try {
  iconVersion = Number(localStorage.getItem(iconVersionKey)) || 0;
} catch { /* 存储不可用时仅在当前页面共享 */ }

export function getSiteIconUrl() {
  return iconVersion ? `${iconEndpoint}?v=${iconVersion}` : iconEndpoint;
}

interface SiteSettings {
  siteName: string;
  siteIcon: string;
  scraperEnabled: boolean;
}

const defaultSettings: SiteSettings = {
  siteName: "NowenReader",
  siteIcon: "",
  scraperEnabled: true,
};

// 模块级缓存，避免每个组件都重复请求
let cachedSettings: SiteSettings | null = null;
let fetchPromise: Promise<SiteSettings> | null = null;
const listeners = new Set<() => void>();

function getSnapshot() {
  return cachedSettings ?? defaultSettings;
}

function publish(settings: SiteSettings) {
  cachedSettings = settings;
  const link = document.querySelector<HTMLLinkElement>("link[rel~='icon']");
  const href = settings.siteIcon ? getSiteIconUrl() : appPath("/icons/icon-192.png");
  if (link && link.getAttribute("href") !== href) link.href = href;
  listeners.forEach((notify) => notify());
}

async function fetchSiteSettings(): Promise<SiteSettings> {
  try {
    const res = await fetch(apiPath("/api/site-settings"));
    if (!res.ok) return getSnapshot();
    const data = await res.json();
    return {
      siteName: data.siteName || "NowenReader",
      siteIcon: data.siteIcon || "",
      scraperEnabled: data.scraperEnabled ?? true,
    };
  } catch {
    return getSnapshot();
  }
}

// 首次订阅或保存设置后刷新；旧请求不能覆盖期间上传或移除的图标。
export function invalidateSiteSettings() {
  const version = iconVersion;
  const request = fetchSiteSettings();
  fetchPromise = request;
  request.then((settings) => {
    if (fetchPromise !== request) return;
    fetchPromise = null;
    publish(version === iconVersion ? settings : { ...settings, siteIcon: getSnapshot().siteIcon });
  });
}

export function updateSiteIcon(siteIcon: string) {
  iconVersion = Math.max(Date.now(), iconVersion + 1);
  try {
    localStorage.setItem(iconVersionKey, String(iconVersion));
  } catch { /* 存储不可用时仍刷新当前页面 */ }
  publish({ ...getSnapshot(), siteIcon });
}

function subscribe(notify: () => void) {
  listeners.add(notify);
  if (!cachedSettings && !fetchPromise) invalidateSiteSettings();
  return () => listeners.delete(notify);
}

export function useSiteSettings(): SiteSettings {
  return useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
}
