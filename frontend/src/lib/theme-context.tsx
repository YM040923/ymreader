"use client";

import { createContext, useContext, useState, useEffect, useLayoutEffect, useCallback } from "react";

export type AppTheme = "dark" | "light";
export type ThemePreference = AppTheme | "system";

export const palettes = {
  cinnabar: ["朱印", "Vermilion"],
  amber: ["琥珀", "Amber"],
  mono: ["纸墨", "Ink"],
  orange: ["蜜橘", "Tangerine"],
  butter: ["奶油黄", "Butter"],
  lime: ["青柠", "Lime"],
  mint: ["薄荷", "Mint"],
  sky: ["晴空", "Sky"],
  iris: ["鸢尾蓝", "Iris"],
  taro: ["香芋", "Taro"],
  sakura: ["樱花粉", "Sakura"],
  peach: ["蜜桃", "Peach"],
} as const;
export type Palette = keyof typeof palettes;
const PALETTE_KEY = "ym-palette";

function storedPalette(): Palette {
  try {
    const value = localStorage.getItem(PALETTE_KEY);
    if (value && Object.prototype.hasOwnProperty.call(palettes, value)) return value as Palette;
    const legacy: Record<string, Palette> = { jade: 'mint', ocean: 'sky', plum: 'taro', rose: 'sakura' };
    if (value && Object.prototype.hasOwnProperty.call(legacy, value)) return legacy[value];
  } catch { /* Storage may be blocked. */ }
  return "cinnabar";
}

interface ThemeContextValue {
  palette: Palette;
  setPalette: (palette: Palette) => void;
  // Readers consume the resolved color, never the "system" preference.
  theme: AppTheme;
  preference: ThemePreference;
  toggleTheme: () => void;
  setTheme: (theme: ThemePreference) => void;
}

const STORAGE_KEY = "app-theme";
const DARK_QUERY = "(prefers-color-scheme: dark)";
const ThemeContext = createContext<ThemeContextValue>({
  theme: "dark",
  preference: "dark",
  palette: "cinnabar",
  setPalette: () => {},
  toggleTheme: () => {},
  setTheme: () => {},
});

function storedPreference(): ThemePreference {
  try {
    const value = localStorage.getItem(STORAGE_KEY);
    if (value === "light" || value === "system") return value;
  } catch { /* Storage may be blocked. */ }
  return "dark";
}

function systemTheme(): AppTheme {
  return typeof window !== "undefined" && window.matchMedia?.(DARK_QUERY).matches === false ? "light" : "dark";
}

export function ThemeProvider({ children }: { children: React.ReactNode }) {
  const [preference, setPreference] = useState<ThemePreference>(storedPreference);
  const [palette, changePalette] = useState<Palette>(storedPalette);
  const setPalette = useCallback((next: Palette) => {
    changePalette(next);
    try { localStorage.setItem(PALETTE_KEY, next); } catch { /* Tab-only preference. */ }
  }, []);
  const [system, setSystem] = useState<AppTheme>(systemTheme);
  const theme = preference === "system" ? system : preference;

  useLayoutEffect(() => {
    const root = document.documentElement;
    root.classList.toggle("light", theme === "light");
    root.classList.toggle("dark", theme === "dark");
    const scheme = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
    const color = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
    if (scheme) scheme.content = preference === "system" ? "light dark" : theme;
    root.dataset.palette = palette;
    if (color) color.content = getComputedStyle(root).getPropertyValue("--theme-background").trim();
  }, [preference, theme, palette]);

  useEffect(() => {
    const media = window.matchMedia?.(DARK_QUERY);
    const update = () => setSystem(media?.matches === false ? "light" : "dark");
    const sync = (event: StorageEvent) => {
      if (event.key === STORAGE_KEY || event.key === null) setPreference(storedPreference());
      if (event.key === PALETTE_KEY || event.key === null) changePalette(storedPalette());
    };
    media?.addEventListener?.("change", update);
    window.addEventListener("storage", sync);
    return () => {
      media?.removeEventListener?.("change", update);
      window.removeEventListener("storage", sync);
    };
  }, []);

  const setTheme = useCallback((next: ThemePreference) => {
    setPreference(next);
    try {
      localStorage.setItem(STORAGE_KEY, next);
    } catch { /* Still apply the change for this tab. */ }
  }, []);

  const toggleTheme = useCallback(() => {
    setTheme(theme === "dark" ? "light" : "dark");
  }, [setTheme, theme]);

  return (
    <ThemeContext.Provider value={{ theme, preference, toggleTheme, setTheme, palette, setPalette }}>
      {children}
    </ThemeContext.Provider>
  );
}

export function useTheme() {
  return useContext(ThemeContext);
}
