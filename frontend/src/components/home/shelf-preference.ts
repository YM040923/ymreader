import { useSyncExternalStore } from "react";
import { getBasePath } from "@/lib/base-path";

export type ShelfLayout = "stacked" | "depth";
const changed = "ym:home-shelf-changed";

function preferenceKey(userId: string) {
  return `ym:home-shelf:${JSON.stringify([getBasePath(), userId])}`;
}

export function readShelfLayout(userId: string): ShelfLayout {
  try {
    if (userId && window.localStorage.getItem(preferenceKey(userId)) === "depth") return "depth";
  } catch { /* 禁用本地存储时仍可阅读。 */ }
  return "stacked";
}

export function saveShelfLayout(userId: string, layout: ShelfLayout) {
  if (!userId) return false;
  try {
    window.localStorage.setItem(preferenceKey(userId), layout);
  } catch {
    return false;
  }
  window.dispatchEvent(new Event(changed));
  return true;
}

function subscribe(refresh: () => void) {
  window.addEventListener(changed, refresh);
  window.addEventListener("storage", refresh);
  return () => {
    window.removeEventListener(changed, refresh);
    window.removeEventListener("storage", refresh);
  };
}

export function useShelfLayout(userId: string): ShelfLayout {
  return useSyncExternalStore(subscribe, () => readShelfLayout(userId), () => "stacked" as const);
}
