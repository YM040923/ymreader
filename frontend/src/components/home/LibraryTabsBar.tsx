"use client";

import type { ReactNode } from "react";
import type { Library } from "@/api/libraries";
import { ShelfIcon } from "./ShelfArt";
import "./library-index.css";

interface LibraryTabsBarProps {
  libraries: Library[];
  selectedIds: string[];
  hiddenIds: string[];
  multiMode: boolean;
  files: boolean;
  locale: "zh" | "en";
  onChange: (ids: string[]) => void;
  children: ReactNode;
}

// Reveal a restored selection without changing the page's vertical scroll position.
function revealTab(tab: HTMLButtonElement | null) {
  const row = tab?.parentElement;
  if (!tab || !row) return;
  const left = tab.offsetLeft;
  const right = left + tab.offsetWidth;
  if (left < row.scrollLeft) row.scrollLeft = left;
  else if (right > row.scrollLeft + row.clientWidth) row.scrollLeft = right - row.clientWidth;
}

export function LibraryTabsBar({ libraries, selectedIds, hiddenIds, multiMode, files, locale, onChange, children }: LibraryTabsBarProps) {
  const zh = locale === "zh";
  const countFor = (lib: Library) => files ? lib.fileCount : lib.workCount ?? lib.comicCount;
  // Hiding a tab doesn't remove that library from the server's All query.
  const counts = libraries.filter(lib => files || libraries.length === 1 || lib.type !== "novel").map(countFor);
  const total = counts.every((n): n is number => typeof n === "number") ? counts.reduce((sum, n) => sum + n, 0) : undefined;

  function tab(lib?: Library) {
    const cloud = lib?.id.startsWith("d115_");
    const storage = cloud ? (zh ? "115 网盘" : "115 Drive") : (zh ? "本地" : "Local");
    const label = lib ? lib.name : zh ? "全部" : "All";
    const count = lib ? countFor(lib) : total;
    const number = count?.toLocaleString(zh ? "zh-CN" : "en-US");
    const unit = zh ? (files ? "个" : "部") : "";
    const noun = zh ? (files ? "文件" : "作品") : (files ? "file" : "work") + (count === 1 ? "" : "s");
    const title = label + (number ? ` ${number} ${unit}${noun}` : "") + (lib ? ` · ${storage}` : "");
    const selected = libraries.length === 1 || (lib ? selectedIds.includes(lib.id) : !selectedIds.length);
    const choose = () => {
      if (!lib) onChange([]);
      else if (!multiMode) onChange([lib.id]);
      else onChange(selected ? selectedIds.filter(id => id !== lib.id) : [...selectedIds, lib.id]);
    };
    return (
      <button key={lib?.id} type="button" className="shelf-tab" aria-pressed={selected}
        ref={selected ? revealTab : undefined} aria-label={title} title={title} onClick={choose}>
        {lib && <ShelfIcon name={cloud ? "cloud" : "local"} />}
        <span className="shelf-name">{label}</span>
        {number && <span className="shelf-tally">{number}</span>}
        {multiMode && selected && <ShelfIcon name="check" />}
      </button>
    );
  }

  return (
    <div className="shelf-line">
      <div className="shelf-collections" role="group" aria-label={zh ? "选择书库" : "Select libraries"}>
        {(libraries.length !== 1 || hiddenIds.includes(libraries[0].id)) && tab()}
        {libraries.map(lib => !hiddenIds.includes(lib.id) && tab(lib))}
      </div>
      {children && <div className="shelf-actions">{children}</div>}
    </div>
  );
}
