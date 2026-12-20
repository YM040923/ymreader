"use client";

import { useEffect, useRef } from "react";
import { Bookmark, BookmarkPlus, Download, Trash2 } from "lucide-react";
import type { ComicBookmark } from "@/hooks/useComicBookmarks";
import { useLocale, useTranslation } from "@/lib/i18n";
import { comicNotes } from "@/lib/reader/comicNotes";
import { chapterTitle } from "@/lib/reader/workFolio";
import type { WorkUnit } from "@/types/work";
import { ReaderPanel } from "./ReaderPanel";
import styles from "./ReaderPanels.module.css";

interface BookmarkPanelProps {
  comicId: string;
  title: string;
  units: WorkUnit[];
  bookmarks: ComicBookmark[];
  currentPage: number;
  onJump: (pageIndex: number) => void;
  onAdd: () => void;
  onRemove: (pageIndex: number) => void;
  onClose: () => void;
}

export default function BookmarkPanel({
  comicId, title, units, bookmarks, currentPage, onJump, onAdd, onRemove, onClose,
}: BookmarkPanelProps) {
  const t = useTranslation();
  const rb = t.readerBookmarks;
  const { locale } = useLocale();
  const en = locale === "en";
  const activeMark = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    activeMark.current?.scrollIntoView({ block: "center", behavior: "instant" });
  }, [currentPage]);

  const exportNotes = () => {
    const doc = comicNotes(comicId, title, bookmarks, units);
    if (!doc) return;
    const link = document.createElement("a");
    const url = URL.createObjectURL(new Blob([doc.text], { type: "text/markdown;charset=utf-8" }));
    link.download = doc.filename;
    link.href = url;
    link.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  };

  const chapters = units.filter(unit => unit.comicId === comicId);
  return <ReaderPanel name="bookmarks" title={rb.title} icon={<Bookmark />} subtitle={title} onClose={onClose}
    count={bookmarks.length || undefined}
    footer={bookmarks.length > 0 && <button type="button" className={styles.secondary} onClick={exportNotes}>
      <Download />{en ? "Export Markdown" : "导出 Markdown"}
    </button>}>
    {bookmarks.length === 0 ? (
      <div className={styles.empty}>
        <BookmarkPlus aria-hidden="true" />
        <h3>{rb.empty}</h3>
        <p>{t.reader.addBookmarkHint}</p>
        <button type="button" className={styles.action} onClick={() => {
          onAdd();
          requestAnimationFrame(() => activeMark.current?.focus());
        }}>{en ? "Bookmark this page" : "为当前页添加书签"}</button>
      </div>
    ) : (
      <ol className={styles.bookmarks}>
        {bookmarks.map(mark => {
          const page = mark.pageIndex;
          const active = page === currentPage;
          const chapter = chapters.find(unit => page >= unit.startPage && page < unit.startPage + unit.pageCount);
          const label = en ? `Page ${page + 1}` : `第 ${page + 1} 页`;
          return <li key={page} data-current={active}>
            <button type="button" ref={active ? activeMark : undefined} className={styles.entry}
              aria-current={active ? "page" : undefined} onClick={() => onJump(page)}>
              <Bookmark fill={active ? "currentColor" : "none"} />
              <span className={styles.entryText}>
                <strong>{label}{chapter && ` · ${chapterTitle(chapter, en)}`}</strong>
                {mark.note && <span>{mark.note}</span>}
                <span>{new Date(mark.createdAt).toLocaleDateString(locale)}{active && ` · ${t.reader.currentPage}`}</span>
              </span>
            </button>
            <button type="button" className={styles.iconButton} aria-label={`${rb.remove} · ${label}`} title={rb.remove}
              onClick={event => {
                const row = event.currentTarget.parentElement!;
                const next = row.nextElementSibling || row.previousElementSibling;
                const target = next?.querySelector("button") || row.closest('[role="dialog"]')?.querySelector<HTMLButtonElement>("[data-autofocus]");
                target?.focus();
                onRemove(page);
              }}><Trash2 /></button>
          </li>;
        })}
      </ol>
    )}
  </ReaderPanel>;
}
