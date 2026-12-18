"use client";

import { useMemo, useRef, useState, type PointerEvent, type ReactNode } from "react";
import Link from "next/link";
import { ArrowRight, BookOpen, ChevronLeft, ChevronRight, Heart, Loader2, RotateCcw, Upload } from "lucide-react";
import { toggleComicFavorite } from "@/api/comics";
import { toggleWorkFavorite } from "@/api/workMetadata";
import NSFWCoverGuard from "@/components/NSFWCoverGuard";
import { useToast } from "@/components/Toast";
import { invalidateComicsCache } from "@/hooks/useComicList";
import { invalidateWorksCache, type useWorks } from "@/hooks/useWorks";
import { useLocale, useTranslation } from "@/lib/i18n";
import { isNSFW } from "@/lib/nsfw";
import { hasReadingStarted } from "@/lib/progress";
import { buildWorkDetailPath, workToComic } from "@/lib/work-model";
import { shelfQuantity } from "@/lib/reader/workFolio";
import type { Comic } from "@/types/comic";
import type { Work } from "@/types/work";
import { coverSource, depthPositions, shelfPositions, type useReadingShelf } from "./dashboard-shelf";
import type { ShelfLayout } from "./shelf-preference";
import "./dashboard-main.css";

interface DashboardProps {
  layout: ShelfLayout;
  reading: ReturnType<typeof useReadingShelf>;
  recent: ReturnType<typeof useWorks>;
  recentLink: ReactNode;
  children: ReactNode;
  hideNSFW: boolean;
  onUpload?: () => void;
}

type FavoriteControl = (comic: Comic, work: Work | null) => ReactNode;

function Shelf({ reading, layout, hideNSFW, favorite }: Pick<DashboardProps, "reading" | "layout" | "hideNSFW"> & {
  favorite: FavoriteControl;
}) {
  const t = useTranslation();
  const { locale } = useLocale();
  const previous = locale === "en" ? "Previous book" : "上一本";
  const next = locale === "en" ? "Next book" : "下一本";
  const selectLabel = locale === "en" ? "Select cover" : "选择封面";
  const { comics, active, select } = reading;
  const count = comics.length;
  const current = comics[active];
  const { position } = current;
  const unit = current.type === "novel" ? t.continueReading.chapterUnit || t.continueReading.chapter : t.continueReading.pageUnit;
  const covers = layout === "depth"
    ? depthPositions(count, active).map(({ index, offset }) => ({
        index, slot: `ds-step-${Math.abs(offset)} ${offset < 0 ? "ds-left" : "ds-right"}`,
        // 少于七本时，旧书架的两翼会绕回同一作品。
        key: count < 7 ? `${offset}:${comics[index].id}` : comics[index].id,
      }))
    : shelfPositions(count, active).map((slot, index) => ({ index, slot: `ds-position-${slot}`, key: comics[index].id }));
  const pointer = useRef<{ id: number; x: number; y: number } | null>(null);
  const dragged = useRef(false);
  const move = (direction: number) => select(comics[(active + direction + count) % count].id);

  function startDrag(event: PointerEvent<HTMLDivElement>) {
    if (!event.isPrimary || event.button !== 0) return;
    dragged.current = false;
    if (count < 2 || (event.target as Element).closest("a, .group button")) return;
    pointer.current = { id: event.pointerId, x: event.clientX, y: event.clientY };
  }

  function drag(event: PointerEvent<HTMLDivElement>) {
    const start = pointer.current;
    if (!start || start.id !== event.pointerId) return;
    const dx = event.clientX - start.x;
    if (!dragged.current) {
      if (Math.abs(dx) < 10 || Math.abs(dx) < Math.abs(event.clientY - start.y)) return;
      event.currentTarget.setPointerCapture(event.pointerId);
      dragged.current = true;
    }
    event.currentTarget.classList.add("ds-dragging");
    event.currentTarget.style.setProperty("--ds-drag", `${Math.max(-32, Math.min(32, dx * 0.3))}px`);
  }

  function endDrag(event: PointerEvent<HTMLDivElement>) {
    const start = pointer.current;
    if (!start || start.id !== event.pointerId) return;
    pointer.current = null;
    event.currentTarget.classList.remove("ds-dragging");
    event.currentTarget.style.removeProperty("--ds-drag");
    const dx = event.clientX - start.x;
    if (event.type === "pointerup" && Math.abs(dx) > 36 && Math.abs(dx) > Math.abs(event.clientY - start.y)) {
      dragged.current = true;
      move(dx < 0 ? 1 : -1);
    }
  }

  const detail = current.detailHref || buildWorkDetailPath(current.id);
  return (
    <div className="ds-spread" role="region" aria-label={t.dashboard.continueReading}
      onKeyDown={event => {
        if (event.altKey || event.ctrlKey || event.metaKey || count < 2) return;
        if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
          event.preventDefault();
          event.currentTarget.querySelector<HTMLElement>(".ds-shelf")?.focus({ preventScroll: true });
          move(event.key === "ArrowRight" ? 1 : -1);
        }
      }}>
      <div className="ds-art">
        <div className={`ds-shelf ds-${layout} ds-count-${count}`}
          role="group" aria-label={selectLabel} tabIndex={count > 1 ? 0 : -1}
          onDragStart={event => event.preventDefault()}
          onPointerDown={startDrag} onPointerMove={drag} onPointerUp={endDrag} onPointerCancel={endDrag}
          onPointerLeave={endDrag} onLostPointerCapture={endDrag}
          onClickCapture={event => {
            if (dragged.current && event.detail > 0) {
              event.preventDefault();
              event.stopPropagation();
            }
          }}>
          {covers.map(({ index, slot, key }) => {
            const comic = comics[index];
            const selected = index === active;
            return (
              <div key={key} className={`ds-feature ${slot}${selected ? " ds-active" : ""}`}>
                <NSFWCoverGuard key={`${comic.id}:${hideNSFW}`} src={coverSource(comic.coverUrl)} alt={selected ? comic.title : ""}
                  isNSFW={isNSFW(comic)} blurEnabled={hideNSFW} fill unoptimized className="object-cover"
                  sizes={selected ? "(max-width: 600px) 44vw, 245px" : "145px"} />
                {!selected && <button type="button" className="ds-cover-select" aria-label={`${selectLabel} ${comic.title}`}
                  tabIndex={-1} onClick={() => select(comic.id)} />}
              </div>
            );
          })}
        </div>
        {count > 1 && (
          <div className="ds-carousel-controls">
            <button type="button" onClick={() => move(-1)} aria-label={previous} title={previous}><ChevronLeft size={19} /></button>
            {comics.map((comic, index) => (
              <button type="button" key={comic.id} className="ds-dot" aria-current={index === active ? "true" : undefined}
                onClick={() => select(comic.id)} aria-label={`${selectLabel} ${index + 1} · ${comic.title}`} title={comic.title} />
            ))}
            <button type="button" onClick={() => move(1)} aria-label={next} title={next}><ChevronRight size={19} /></button>
          </div>
        )}
      </div>
      <div className="ds-caption">
        <div aria-live="polite" aria-atomic="true">
          <p className="ds-folio">{t.home.statusReading}{current.work?.libraryId.startsWith("d115_") && <span>{locale === "en" ? "115 Drive" : "115 网盘"}</span>}</p>
          <h1><Link href={detail} title={current.title}>{current.title}</Link></h1>
          {current.author && <p className="ds-author" title={current.author}>{current.author}</p>}
          {position && (
            <p className="ds-position">
              {position.title && position.title !== current.title && <span title={position.title}>{position.title}</span>}
              <span><b>{position.page}</b> / {position.count} {unit}</span>
            </p>
          )}
        </div>
        <div className="ds-actions">
          <Link state={current.readState} href={current.readHref || detail} className="ds-continue" aria-label={`${t.dashboard.continueAction} ${current.title}`}>
            <BookOpen size={18} />{t.dashboard.continueAction}
          </Link>
          {favorite(current, current.work)}
        </div>
      </div>
    </div>
  );
}

function RecentCard({ work, hideNSFW, favorite }: { work: Work; hideNSFW: boolean; favorite: FavoriteControl }) {
  const t = useTranslation();
  const { locale } = useLocale();
  const comic = useMemo(() => workToComic(work), [work]);
  const { unitCount, unitLabel } = shelfQuantity(work, locale === 'en');
  // 以整部作品的状态为准，仅在旧记录没有状态时回退到阅读痕迹。
  const reading = comic.readingStatus ? comic.readingStatus === "reading"
    : hasReadingStarted(comic.lastReadPage ?? 0, comic.lastReadAt);
  const progress = Math.min(99, comic.progress ?? 0);
  return (
    <article className="ds-recent-card">
      <div className="ds-recent-cover">
        <NSFWCoverGuard key={String(hideNSFW)} src={coverSource(comic.coverUrl)} alt={comic.title} isNSFW={isNSFW(comic)} blurEnabled={hideNSFW}
          fill unoptimized className="object-cover" sizes="(max-width: 540px) 45vw, (max-width: 1000px) 30vw, 190px" />
        {reading && (
          <div className="ds-recent-progress" role="progressbar" aria-label={`${t.home.statusReading} ${comic.title}`} aria-valuenow={progress}>
            <span style={{ width: `${progress}%` }} />
          </div>
        )}
      </div>
      <h3><Link href={buildWorkDetailPath(work.id)} className="ds-book-link" title={comic.title}
        aria-label={`${t.reader.viewDetail} ${comic.title}`}>{comic.title}</Link></h3>
      <div className="ds-recent-meta">
        <span><BookOpen size="1.15em" aria-hidden="true" />{unitCount} {unitLabel}</span>
        {favorite(comic, work)}
      </div>
    </article>
  );
}

function LoadError({ retry }: { retry: () => void }) {
  const t = useTranslation();
  return (
    <div className="ds-error" role="alert">
      {t.reader.loadError}
      <button type="button" className="ds-text-link" onClick={retry}><RotateCcw size={15} />{t.reader.retry}</button>
    </div>
  );
}

export default function DashboardMain({ layout, reading, recent, recentLink, hideNSFW, onUpload, children }: DashboardProps) {
  const t = useTranslation();
  const toast = useToast();
  const [saving, setSaving] = useState<string[]>([]);

  // 同一作品可能同时出现在主视觉与最近添加中，共享请求状态和收藏结果。
  const favorite: FavoriteControl = (comic, work) => {
    const key = `${work ? "work" : "novel"}:${comic.id}`;
    const busy = saving.includes(key);
    const label = comic.isFavorite ? t.batch.unfavorite : t.batch.favorite;
    async function toggle() {
      if (busy) return;
      setSaving(ids => [...ids, key]);
      try {
        const isFavorite = await (work ? toggleWorkFavorite(work) : toggleComicFavorite(comic.id));
        if (isFavorite === null) throw new Error();
        if (work) {
          invalidateWorksCache();
          const update = (works: Work[]) => works.map(item => item.id === work.id ? { ...item, isFavorite } : item);
          recent.setWorks(update);
          reading.setWorks(update);
        } else {
          invalidateComicsCache();
          reading.setNovels(items => items.map(item => item.id === comic.id ? { ...item, isFavorite } : item));
        }
      } catch {
        toast.error(t.contextMenu?.favoriteFailed || t.reader.loadError);
      } finally {
        setSaving(ids => ids.filter(id => id !== key));
      }
    }
    return (
      <button type="button" className="ds-favorite" disabled={busy} onClick={toggle}
        aria-label={`${label} ${comic.title}`} aria-pressed={!!comic.isFavorite} title={label}>
        {busy ? <Loader2 size={17} className="animate-spin" /> : <Heart size={17} fill={comic.isFavorite ? "currentColor" : "none"} />}
      </button>
    );
  };

  return (
    <main className="dashboard-shelves">
      <section className="ds-reading-section" aria-busy={reading.loading}>
        {reading.loading ? (
          <div className="ds-shelf-loading" role="status" aria-label={t.common.loading}>
            <div className="skeleton-shimmer" />
          </div>
        ) : reading.comics.length ? (
          <>
            <Shelf reading={reading} layout={layout} hideNSFW={hideNSFW} favorite={favorite} />
            {reading.error && <LoadError retry={reading.refetch} />}
          </>
        ) : (
          <div className="ds-empty">
            <BookOpen size={28} />
            <h2>{t.dashboard.continueReading}</h2>
            {reading.error ? <LoadError retry={reading.refetch} /> : <p>{t.common.noData}</p>}
            <Link href="/books" className="ds-text-link">{t.dashboard.browseLibrary}<ArrowRight size={15} /></Link>
          </div>
        )}
      </section>
      <section className="ds-recent-section" aria-busy={recent.loading}>
        <div className="ds-section-heading"><h2>{t.dashboard.recentlyAdded}</h2>{recentLink}</div>
        {recent.loading ? (
          <div className="ds-recent-grid" role="status" aria-label={t.common.loading}>
            {Array.from({ length: 6 }, (_, index) => <div key={index} className="ds-recent-skeleton skeleton-shimmer" />)}
          </div>
        ) : recent.error ? (
          <div className="ds-empty"><LoadError retry={recent.refetch} /></div>
        ) : recent.works.length ? (
          <div className="ds-recent-grid">
            {recent.works.map(work => <RecentCard key={work.id} work={work} hideNSFW={hideNSFW} favorite={favorite} />)}
          </div>
        ) : (
          <div className="ds-empty">
            <p>{t.dashboard.emptyRecentlyAdded}</p>
            {onUpload && <button type="button" className="ds-upload" onClick={onUpload}><Upload size={16} />{t.dashboard.uploadFile}</button>}
          </div>
        )}
      </section>
      {children}
    </main>
  );
}
