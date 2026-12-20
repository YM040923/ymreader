"use client";

import { useLocale } from "@/lib/i18n";

interface LanguageSwitcherProps {
  variant?: "button" | "inline";
}

export default function LanguageSwitcher({ variant = "button" }: LanguageSwitcherProps) {
  const { locale, setLocale } = useLocale();
  const next = locale === "zh-CN" ? "en" : "zh-CN";
  const label = next === "en" ? "Switch to English" : "切换到中文";

  return (
    <button
      type="button"
      className={variant === "inline" ? "flex-1 text-left text-sm text-muted hover:text-foreground" : "shell-icon-button shell-language"}
      onClick={() => setLocale(next)}
      lang={next}
      title={label}
      aria-label={label}
    >
      {next === "zh-CN" ? "中文" : variant === "inline" ? "English" : "EN"}
    </button>
  );
}
