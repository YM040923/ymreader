import type { ReaderTheme } from "./ReaderToolbar";
import type { PageMode } from "./text-reader-themes";

const legacyKeys = {
  theme: "novelReaderTheme",
  fontSize: "textReaderFontSize",
  lineHeight: "textReaderLineHeight",
  font: "textReaderFontFamily",
  padding: "textReaderPadding",
  webPageMode: "textReaderPageMode",
  autoScrollSpeed: "textReaderAutoScrollSpeed",
  ttsRate: "textReaderTtsRate",
  aiTtsEnabled: "textReaderAiTts",
};

// 仅迁移实际保存过的选项；空偏好和重置不产生写操作。
export function readLegacyNovelPreferences(): Record<string, unknown> {
  const values: Record<string, unknown> = {};
  if (typeof window === "undefined") return values;
  try {
    for (const [field, key] of Object.entries(legacyKeys)) {
      const raw = window.localStorage.getItem(key)?.trim();
      if (!raw) continue;
      if (["fontSize", "lineHeight", "autoScrollSpeed", "ttsRate"].includes(field)) {
        if (Number.isFinite(Number(raw))) values[field] = Number(raw);
      } else if (field === "aiTtsEnabled") {
        if (raw === "true" || raw === "false") values[field] = raw === "true";
      } else {
        values[field] = raw;
      }
    }
  } catch { /* 禁用本地存储时仍可使用账号设置 */ }
  return values;
}

function numberInRange(value: unknown, min: number, max: number, fallback: number) {
  return typeof value === "number" && value >= min && value <= max ? value : fallback;
}

export function novelPreferences(values: Record<string, unknown>, fallbackTheme: ReaderTheme) {
  const { theme, font, padding } = values;
  const pageMode: PageMode = (values.webPageMode ?? values.appPageMode) === "swipe" ? "swipe" : "scroll";
  return {
    theme: typeof theme === "string" && ["day", "night", "green", "gray", "white"].includes(theme)
      ? theme as ReaderTheme : fallbackTheme,
    fontSize: numberInRange(values.fontSize, 12, 32, 18),
    lineHeight: numberInRange(values.lineHeight, 1.2, 3, 1.8),
    font: typeof font === "string" && ["system", "serif", "sans", "kai", "mono"].includes(font) ? font : "system",
    padding: padding === "compact" || padding === "wide" ? padding : "standard",
    pageMode,
    autoScrollSpeed: values.autoScrollSpeed === 1 || values.autoScrollSpeed === 3 ? values.autoScrollSpeed : 2,
    ttsRate: numberInRange(values.ttsRate, 0.5, 2, 1),
    aiTtsEnabled: values.aiTtsEnabled === true,
  };
}
