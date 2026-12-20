"use client";

import {
  ArrowLeft, Bookmark, BookOpen, BookMarked, ChevronDown, ChevronLeft,
  ChevronRight, ChevronsLeft, ChevronsRight, Columns2, GalleryHorizontal, GalleryVertical, Grid2X2, Info,
  Keyboard, List, Maximize, Minimize, Moon, MoreHorizontal, Play, Repeat2,
  Settings, Square, Sun, X,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { ComicReadingMode, ReadingDirection } from "@/types/reader";
import { adjacentReaderPage, isAtBackwardBoundary, isAtForwardBoundary } from "@/lib/reader/continuousReading";
import { useLocale, useTranslation } from "@/lib/i18n";
import styles from "./ReaderToolbar.module.css";

export type ReaderTheme = "day" | "night" | "green" | "gray" | "white";

interface ReaderToolbarProps {
  visible: boolean;
  title: string;
  chapterTitle?: string;
  currentPage: number;
  totalPages: number;
  mode: ComicReadingMode;
  direction: ReadingDirection;
  isFullscreen: boolean;
  readerTheme: ReaderTheme;
  onBack: () => void;
  onPageChange: (page: number) => void;
  progressPage?: number;
  progressTotalPages?: number;
  onProgressChange?: (page: number) => void;
  onModeChange: (mode: ComicReadingMode) => void;
  onDirectionChange: (dir: ReadingDirection) => void;
  onToggleFullscreen: () => void;
  onToggleTheme: () => void;
  onShowInfo?: () => void;
  onShowSettings?: () => void;
  autoPageActive?: boolean;
  autoPageInterval?: number;
  onToggleAutoPage?: () => void;
  scrollSpeed?: number;
  onScrollSpeed?: (factor: number) => void;
  onInteracting?: (interacting: boolean) => void;
  isBookmarked?: boolean;
  onToggleBookmark?: () => void;
  onShowBookmarks?: () => void;
  bookmarkCount?: number;
  onShowShortcutsHelp?: () => void;
  isImmersive?: boolean;
  onToggleImmersive?: () => void;
  realisticFlipEnabled?: boolean;
  canUseRealisticFlip?: boolean;
  onToggleRealisticFlip?: () => void;
  realisticFlipDisabledReason?: string | null;
  onShowThumbnails?: () => void;
  chapterCurrent?: number;
  chapterTotal?: number;
  canGoPreviousChapter?: boolean;
  canGoNextChapter?: boolean;
  onPreviousChapter?: () => void;
  onNextChapter?: () => void;
  onShowChapters?: () => void;
  continuousReading?: boolean;
  onToggleContinuousReading?: () => void;
  doubleCoverAlone?: boolean;
  onToggleDoubleCoverAlone?: () => void;
}

export default function ReaderToolbar({
  visible, title, chapterTitle, currentPage, totalPages, mode, direction, isFullscreen, readerTheme,
  onBack, onPageChange, progressPage, progressTotalPages, onProgressChange,
  onModeChange, onDirectionChange, onToggleFullscreen, onToggleTheme, onShowInfo,
  onShowSettings, autoPageActive, autoPageInterval, onToggleAutoPage, onInteracting, scrollSpeed = 1, onScrollSpeed,
  isBookmarked, onToggleBookmark, onShowBookmarks, bookmarkCount, onShowShortcutsHelp,
  isImmersive, onToggleImmersive, realisticFlipEnabled, canUseRealisticFlip,
  onToggleRealisticFlip, realisticFlipDisabledReason, onShowThumbnails,
  chapterCurrent = 0, chapterTotal = 0, canGoPreviousChapter, canGoNextChapter,
  onPreviousChapter, onNextChapter, onShowChapters, continuousReading,
  onToggleContinuousReading, doubleCoverAlone, onToggleDoubleCoverAlone,
}: ReaderToolbarProps) {
  const t = useTranslation();
  const labels = t.readerToolbar;
  const en = useLocale().locale === "en";
  const hasChapters = chapterTotal > 1;
  const chapter = chapterTitle?.trim() !== title.trim() ? chapterTitle?.trim() : undefined;
  const chapterPosition = `${Math.max(1, chapterCurrent)} / ${chapterTotal}`;
  const rtl = direction === "rtl";
  const previousLabel = en ? t.reader.prevChapter : "上一话";
  const nextLabel = en ? t.reader.nextChapter : "下一话";
  const folio = useRef<HTMLButtonElement>(null);
  const [expanded, setExpanded] = useState(() => typeof window !== "undefined"
    && window.matchMedia("(min-width: 768px) and (min-height: 600px)").matches);
  const [showMoreMenu, setShowMoreMenu] = useState(false);
  const menuButton = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const [showPageInput, setShowPageInput] = useState(false);
  const [pageInputValue, setPageInputValue] = useState("");
  const [dragValue, setDragValue] = useState<number | null>(null);
  const rafRef = useRef(0);
  const progressCurrentPage = progressPage ?? currentPage;
  const progressPageCount = progressTotalPages ?? totalPages;
  const changeProgress = onProgressChange ?? onPageChange;
  const displayPage = dragValue ?? progressCurrentPage;
  const progress = progressPageCount > 1 ? displayPage / (progressPageCount - 1) : 0;
  const pageText = `${progressPageCount ? displayPage + 1 : 0} / ${progressPageCount}`;
  const closeJump = useCallback(() => {
    setShowPageInput(false);
    requestAnimationFrame(() => folio.current?.focus());
  }, []);
  const interaction = useRef(onInteracting);
  useEffect(() => { interaction.current = onInteracting; }, [onInteracting]);

  useEffect(() => {
    if (visible) return;
    setShowMoreMenu(false);
    setShowPageInput(false);
    setDragValue(null);
    cancelAnimationFrame(rafRef.current);
  }, [visible]);

  useEffect(() => {
    if (!visible || (!showMoreMenu && !showPageInput)) return;
    interaction.current?.(true);
    const menuItems = () => Array.from(menu.current?.querySelectorAll("button") ?? [])
      .filter((button) => !button.disabled && button.offsetWidth);
    if (showMoreMenu) menuItems()[0]?.focus();
    const handleMenuKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        if (showPageInput) closeJump();
        if (showMoreMenu) {
          setShowMoreMenu(false);
          menuButton.current?.focus();
        }
        return;
      }
      if (!showMoreMenu) return;
      // 菜单打开时不让阅读快捷键翻页；Tab 只在可见操作间移动。
      event.stopPropagation();
      if (event.key === "Tab") {
        const buttons = menuItems();
        if (!buttons.length) return;
        event.preventDefault();
        const index = buttons.findIndex((button) => button === document.activeElement);
        const next = event.shiftKey ? (index <= 0 ? buttons.length - 1 : index - 1) : (index + 1) % buttons.length;
        buttons[next].focus();
      }
    };
    window.addEventListener("keydown", handleMenuKey, true);
    return () => {
      interaction.current?.(false);
      window.removeEventListener("keydown", handleMenuKey, true);
    };
  }, [visible, showMoreMenu, showPageInput, closeJump]);

  // 适配层在交互结束时提交 PDF 目标页，必须先传最终值，再释放交互状态。
  useEffect(() => () => { cancelAnimationFrame(rafRef.current); }, []);
  const dragging = dragValue !== null;
  useEffect(() => {
    if (!dragging) return;
    const interrupt = () => {
      cancelAnimationFrame(rafRef.current);
      setDragValue(null);
    };
    window.addEventListener("blur", interrupt);
    return () => {
      window.removeEventListener("blur", interrupt);
      interaction.current?.(false);
    };
  }, [dragging]);
  const handleSliderInput = (event: React.ChangeEvent<HTMLInputElement>) => {
    const value = event.currentTarget.valueAsNumber;
    if (dragValue !== null) setDragValue(value);
    cancelAnimationFrame(rafRef.current);
    rafRef.current = requestAnimationFrame(() => changeProgress(value));
  };
  const handleSliderEnd = (event: React.PointerEvent<HTMLInputElement>) => {
    cancelAnimationFrame(rafRef.current);
    changeProgress(event.currentTarget.valueAsNumber);
    setDragValue(null);
  };

  const modeOptions = [
    { value: "single", icon: Square, label: labels.single },
    { value: "double", icon: Columns2, label: labels.double },
    { value: "webtoon", icon: GalleryVertical, label: labels.webtoon },
    { value: "strip", icon: GalleryHorizontal, label: en ? "Strip" : "横向" },
  ] as const;
  const currentMode = modeOptions.find((item) => item.value === mode);
  const bookmarkLabel = isBookmarked ? labels.bookmarked : labels.bookmark;
  const fullscreenLabel = isFullscreen ? labels.exitFullscreen : labels.fullscreen;
  const directionLabel = rtl ? t.readerOptions.rtl : t.readerOptions.ltr;
  const themeLabel = `${t.siteSettings.theme} · ${readerTheme === "day" ? labels.dayMode : labels.nightMode}`;
  const scrolling = mode === 'webtoon' || mode === 'strip';
  const autoLabel = scrolling
    ? (autoPageActive ? (en ? 'Pause scrolling' : '暂停滚动') : (en ? 'Auto scroll' : '自动滚动'))
    : autoPageActive ? labels.autoPageStop : labels.autoPage;
  const toolsLabel = expanded ? (en ? "Hide reading tools" : "收起阅读工具") : (en ? "Show reading tools" : "展开阅读工具");
  const runMenuAction = (action: () => void) => {
    setShowMoreMenu(false);
    menuButton.current?.focus();
    action();
  };
  // 避免空格激活按钮、方向键调节进度时同时触发阅读器翻页。
  const handleControlKey = (event: React.KeyboardEvent) => {
    if (event.key === " " || event.target instanceof HTMLSelectElement || (event.target instanceof HTMLInputElement &&
      (event.target.type === "number" || event.key.startsWith("Arrow")))) {
      event.stopPropagation();
    }
  };

  return (
    <>
      <div inert={!visible} data-visible={visible} onKeyDown={handleControlKey}
        className={`${styles.bar} ${styles.top} ${visible && showMoreMenu ? "z-[52]" : "z-50"}`}>
        <button onClick={onBack} aria-label={t.common.back} title={t.common.back}><ArrowLeft /></button>
        <div className={styles.heading}>
          <h1 title={title} dir="auto">{title}</h1>
          {(chapter || hasChapters) && (
            <div className={styles.subtitle}>
              {hasChapters && <span>{chapterPosition}</span>}
              {chapter && <bdi title={chapter}>{chapter}</bdi>}
            </div>
          )}
        </div>
        {onToggleBookmark && (
          <button onClick={onToggleBookmark} aria-pressed={!!isBookmarked} aria-label={bookmarkLabel} title={bookmarkLabel}>
            <Bookmark fill={isBookmarked ? "currentColor" : "none"} />
          </button>
        )}
        {onShowSettings && <button onClick={onShowSettings} title={labels.settings} aria-label={labels.settings}><Settings /></button>}
        <button className={styles.wide} onClick={onToggleFullscreen} title={fullscreenLabel} aria-label={fullscreenLabel}>
          {isFullscreen ? <Minimize /> : <Maximize />}
        </button>
        <button ref={menuButton} onClick={() => { setShowPageInput(false); setShowMoreMenu((value) => !value); }}
          aria-expanded={showMoreMenu} title={labels.more} aria-label={labels.more}>
          <MoreHorizontal />
        </button>
        {visible && showMoreMenu && (
          <>
            <div className="fixed inset-x-0 top-0 z-[60] h-dvh" onClick={(event) => {
              event.stopPropagation();
              setShowMoreMenu(false);
              menuButton.current?.focus();
            }} />
            <div ref={menu} role="group" aria-label={labels.more} className={`${styles.menu} z-[61]`}>
              {onShowThumbnails && <button onClick={() => runMenuAction(onShowThumbnails)}><Grid2X2 />{t.reader.thumbnailNav}</button>}
              {onShowBookmarks && (
                <button onClick={() => runMenuAction(onShowBookmarks)}>
                  <BookMarked />{t.readerBookmarks.title}{!!bookmarkCount && <span>{bookmarkCount}</span>}
                </button>
              )}
              {onShowInfo && <button onClick={() => runMenuAction(onShowInfo)}><Info />{labels.moreInfo}</button>}
              <button className={styles.narrow} onClick={() => runMenuAction(onToggleFullscreen)}>
                {isFullscreen ? <Minimize /> : <Maximize />}{fullscreenLabel}
              </button>
              {onToggleImmersive && (
                <button onClick={() => runMenuAction(onToggleImmersive)} aria-pressed={!!isImmersive}>
                  <Square />{isImmersive ? (en ? "Exit immersive mode" : "退出沉浸") : t.reader.immersiveMode}
                </button>
              )}
              {onToggleRealisticFlip && (canUseRealisticFlip || realisticFlipEnabled) && (
                <button onClick={() => runMenuAction(onToggleRealisticFlip)} aria-pressed={!!realisticFlipEnabled}
                  title={realisticFlipDisabledReason || undefined}>
                  <BookOpen />{realisticFlipEnabled ? labels.exitRealisticFlip : labels.realisticFlip}
                </button>
              )}
              {onShowShortcutsHelp && <button onClick={() => runMenuAction(onShowShortcutsHelp)}><Keyboard />{t.reader.shortcuts}</button>}
            </div>
          </>
        )}
      </div>

      <div inert={!visible || showMoreMenu} data-visible={visible} onKeyDown={handleControlKey}
        onWheel={(event) => event.stopPropagation()} className={`${styles.bar} ${styles.bottom} z-50`}>
        <div className={styles.navigation} data-chapters={hasChapters}>
          {showPageInput ? (
            <form className={styles.jump} onSubmit={(event) => {
              event.preventDefault();
              const page = Number(pageInputValue);
              if (!Number.isInteger(page) || page < 1 || page > progressPageCount) return;
              changeProgress(page - 1);
              closeJump();
            }} onBlur={(event) => {
              if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) setShowPageInput(false);
            }}>
              <input type="number" inputMode="numeric" autoFocus required min={1} max={progressPageCount}
                aria-label={t.home.pageInputPlaceholder} value={pageInputValue} onFocus={(event) => event.target.select()}
                onChange={(event) => setPageInputValue(event.target.value)} />
              <span>/ {progressPageCount}</span>
              <button type="submit">{t.home.goToPage}</button>
              <button type="button" onClick={closeJump} aria-label={en ? "Cancel jump" : "取消跳转"}><X /></button>
            </form>
          ) : (
            <>
              <div className={styles.timeline} dir={rtl ? "rtl" : "ltr"}>
                {hasChapters && (
                  <button onClick={onPreviousChapter} disabled={!canGoPreviousChapter || !onPreviousChapter}
                    title={previousLabel} aria-label={previousLabel}>
                    {rtl ? <ChevronsRight /> : <ChevronsLeft />}<span>{previousLabel}</span>
                  </button>
                )}
                <input type="range" min={0} max={Math.max(0, progressPageCount - 1)} value={displayPage}
                  style={{ "--progress": `${progress * 100}%` } as React.CSSProperties}
                  disabled={progressPageCount < 2} aria-label={t.reader.readProgress} aria-valuetext={pageText}
                  onPointerDown={(event) => {
                    event.currentTarget.setPointerCapture(event.pointerId);
                    setDragValue(progressCurrentPage);
                    onInteracting?.(true);
                  }}
                  onChange={handleSliderInput} onPointerUp={handleSliderEnd} onPointerCancel={handleSliderEnd} />
                {hasChapters && (
                  <button onClick={onNextChapter} disabled={!canGoNextChapter || !onNextChapter}
                    title={nextLabel} aria-label={nextLabel}>
                    <span>{nextLabel}</span>{rtl ? <ChevronsLeft /> : <ChevronsRight />}
                  </button>
                )}
              </div>
              {hasChapters && onShowChapters && (
                <button className={styles.contents} onClick={onShowChapters} title={t.reader.toc}
                  aria-label={`${t.reader.toc} ${chapterPosition}`}>
                  <List /><span>{t.reader.toc}</span>
                </button>
              )}
              <div className={styles.pages} dir={rtl ? "rtl" : "ltr"} role="group" aria-label={t.reader.turnPage}>
                <button onClick={() => changeProgress(adjacentReaderPage(mode, progressCurrentPage, -1, !!doubleCoverAlone))}
                  disabled={isAtBackwardBoundary(mode, progressCurrentPage, progressPageCount, !!doubleCoverAlone)} title={t.home.prevPage} aria-label={t.home.prevPage}>
                  {rtl ? <ChevronRight /> : <ChevronLeft />}
                </button>
                <button ref={folio} className={styles.folio} dir="ltr" disabled={!progressPageCount}
                  title={t.home.goToPage} aria-label={`${t.home.goToPage} ${pageText}`}
                  onClick={() => { setPageInputValue(String(displayPage + 1)); setShowPageInput(true); }}>
                  <b>{progressPageCount ? displayPage + 1 : 0}</b> / {progressPageCount}
                </button>
                <button onClick={() => changeProgress(adjacentReaderPage(mode, progressCurrentPage, 1, !!doubleCoverAlone))}
                  disabled={isAtForwardBoundary(mode, progressCurrentPage, progressPageCount, !!doubleCoverAlone)} title={t.home.nextPage} aria-label={t.home.nextPage}>
                  {rtl ? <ChevronLeft /> : <ChevronRight />}
                </button>
              </div>
              <button className={styles.expand} onClick={() => setExpanded((value) => !value)}
                title={toolsLabel} aria-label={`${toolsLabel} · ${currentMode?.label ?? mode}`} aria-expanded={expanded}>
                <span>{expanded ? t.common.collapse : currentMode?.label}</span><ChevronDown />
              </button>
            </>
          )}
        </div>
        {expanded && !showPageInput && (
          <div className={styles.options}>
            <div className={styles.modes} role="group" aria-label={en ? "Reading mode" : "阅读模式"}>
              {modeOptions.map(({ value, icon: Icon, label }) => (
                <button key={value} onClick={() => onModeChange(value)} aria-pressed={mode === value}>
                  <Icon />{label}
                </button>
              ))}
            </div>
            <div className={styles.switches}>
              {mode === "double" && onToggleDoubleCoverAlone && (
                <button onClick={onToggleDoubleCoverAlone} aria-pressed={!!doubleCoverAlone}
                  title={t.readerOptions.doubleCoverAloneDesc} aria-label={t.readerOptions.doubleCoverAlone}>
                  {en ? "Cover" : "首页独显"}
                </button>
              )}
              {onToggleContinuousReading && hasChapters && (
                <button onClick={onToggleContinuousReading} aria-pressed={!!continuousReading}
                  title={en ? "Continue to the next chapter" : "接续阅读下一话"}>
                  <Repeat2 className={styles.wide} />{en ? "Continuous" : "连续阅读"}
                </button>
              )}
              {mode !== "webtoon" && (
                <button onClick={() => onDirectionChange(rtl ? "ltr" : "rtl")}
                  title={directionLabel} aria-label={`${t.readerOptions.readingDirection} · ${directionLabel}`}>
                  {rtl ? labels.rtl : labels.ltr}
                </button>
              )}
              {onToggleAutoPage && !!autoPageInterval && autoPageInterval > 0 && <>
                <button onClick={onToggleAutoPage} aria-pressed={!!autoPageActive} title={autoLabel} aria-label={autoLabel}>
                  {autoPageActive ? <Square fill="currentColor" /> : <Play />}<span>{autoLabel}</span>
                </button>
                {scrolling && autoPageActive && onScrollSpeed && (
                  <select className={styles.speed} aria-label={en ? 'Scroll speed' : '滚动速度'} value={scrollSpeed}
                    onChange={e => onScrollSpeed(Number(e.target.value))}>
                    {[0.5, 0.75, 1, 1.25, 1.5, 2, 3].map(speed => <option key={speed} value={speed}>{speed}×</option>)}
                  </select>
                )}
              </>}
              <button onClick={onToggleTheme} title={themeLabel} aria-label={themeLabel}>
                {readerTheme === "day" ? <Sun /> : <Moon />}
              </button>
            </div>
          </div>
        )}
      </div>
    </>
  );
}
