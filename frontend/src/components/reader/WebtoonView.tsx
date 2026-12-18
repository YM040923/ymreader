"use client";

import { useEffect, useLayoutEffect, useMemo, useRef, useCallback, useState } from "react";
import { reflowWebtoon, webtoonOffsets, webtoonPageAt } from "@/lib/reader/webtoonLayout";
import { useTranslation } from "@/lib/i18n";
import type { ReaderTheme } from "@/components/reader/ReaderToolbar";
import { useImagePreloader } from "@/hooks/useImagePreloader";
import { displayStripImage } from '@/lib/reader/imagePreload';
import { useStripPlayback, type StripPlayback } from '@/hooks/useStripPlayback';

interface WebtoonViewProps {
  playback?: StripPlayback;
  pages: string[];
  currentPage: number;
  onPageChange: (page: number) => void;
  onTapCenter: () => void;
  useRealData?: boolean;
  readerTheme?: ReaderTheme;
  containerWidth?: string;
  preloadCount?: number;
  comicId?: string;
  physicalPage?: number;
  physicalTotal?: number;
  jumpVersion?: number;
  /** 滚动超出边界时触发 */
  onBoundaryReached?: (direction: "next" | "prev") => void;
  /** 下一卷信息（用于底部提示） */
  nextVolumeTitle?: string;
  imageFilter?: string;
}

const RENDER_BUFFER = 5;

export default function WebtoonView({
  playback,
  pages,
  currentPage,
  onPageChange,
  onTapCenter,
  useRealData,
  readerTheme = "night",
  containerWidth,
  preloadCount = 5,
  comicId,
  physicalPage,
  physicalTotal,
  jumpVersion = 0,
  onBoundaryReached,
  nextVolumeTitle,
  imageFilter = "",
}: WebtoonViewProps) {
  const cloud = !!comicId?.startsWith('c115_');
  const containerRef = useRef<HTMLDivElement>(null);
  const columnRef = useRef<HTMLDivElement>(null);
  const t = useTranslation();
  const [viewport, setViewport] = useState({ width: 0, height: 0 });
  const [ratios, setRatios] = useState(() => new Map<string, number>());
  const offsets = useMemo(
    () => webtoonOffsets(pages, ratios, viewport.width, !!useRealData),
    [pages, ratios, viewport.width, useRealData],
  );
  const [range, setRange] = useState({ start: Math.max(0, currentPage - RENDER_BUFFER), end: currentPage + RENDER_BUFFER + 1 });
  const previousLayout = useRef<{ offsets: number[]; height: number } | null>(null);
  const lastPosition = useRef(0);
  const reported = useRef<number | null>(null);
  const target = useRef<number | null>(currentPage);
  const previousJump = useRef(jumpVersion);

  // Track which pages failed to load
  const [errorPages, setErrorPages] = useState<Set<number>>(new Set());

  // Zoom state
  const [scale, setScale] = useState(1);
  const [translate, setTranslate] = useState({ x: 0, y: 0 });
  const panStartRef = useRef<{ x: number; y: number; tx: number; ty: number } | null>(null);
  const isPanningRef = useRef(false);
  const lastTapTimeRef = useRef(0);
  const touchHandledRef = useRef(false);
  const pinchStartDistRef = useRef<number | null>(null);
  const pinchStartScaleRef = useRef(1);
  const isPinchingRef = useRef(false);
  const scaleRef = useRef(1);

  const preloads = useImagePreloader(pages, currentPage, preloadCount, comicId, physicalPage, physicalTotal, { mode: 'webtoon' });
  useStripPlayback(containerRef, 'vertical', scale === 1 ? playback : undefined);

  useLayoutEffect(() => {
    const container = containerRef.current!;
    const column = columnRef.current!;
    const measure = () => {
      const width = column.clientWidth;
      const height = container.clientHeight;
      if (!width || !height) return;
      setViewport((old) => old.width === width && old.height === height ? old : { width, height });
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(container);
    observer.observe(column);
    return () => observer.disconnect();
  }, []);

  const updateRange = useCallback((top: number, height: number) => {
    const buffer = cloud ? 0 : RENDER_BUFFER;
    const start = Math.max(0, webtoonPageAt(offsets, top) - buffer);
    const end = Math.min(pages.length, webtoonPageAt(offsets, top + height - 1) + buffer + 1);
    setRange((old) => old.start === start && old.end === end ? old : { start, end });
  }, [cloud, offsets, pages.length]);

  useLayoutEffect(() => {
    if (currentPage !== reported.current || jumpVersion !== previousJump.current) {
      target.current = currentPage;
      setScale(1);
      setTranslate({ x: 0, y: 0 });
    }
    reported.current = currentPage;
    previousJump.current = jumpVersion;
  }, [currentPage, jumpVersion]);

  useLayoutEffect(() => {
    const container = containerRef.current;
    if (!container || !pages.length || !viewport.height) return;
    const previous = previousLayout.current;
    if (target.current !== null) {
      container.scrollTop = offsets[Math.min(target.current, pages.length - 1)];
    } else if (previous && (previous.offsets !== offsets || previous.height !== viewport.height)) {
      container.scrollTop = reflowWebtoon(previous.offsets, offsets, lastPosition.current, previous.height, viewport.height);
    }
    lastPosition.current = container.scrollTop;
    previousLayout.current = { offsets, height: viewport.height };
    updateRange(container.scrollTop, viewport.height);
  }, [currentPage, jumpVersion, offsets, pages.length, updateRange, viewport.height]);

  const handleScroll = () => {
    const container = containerRef.current;
    if (!container || isPinchingRef.current || scale > 1) return;
    const top = Math.max(0, container.scrollTop);
    if (top === lastPosition.current) return;
    lastPosition.current = top;
    target.current = null;
    updateRange(top, container.clientHeight);
    const page = webtoonPageAt(offsets, top + container.clientHeight / 3);
    if (page !== reported.current) {
      reported.current = page;
      onPageChange(page);
    }
  };

  // Sync scale to ref for use in non-React event listeners
  useEffect(() => {
    scaleRef.current = scale;
  }, [scale]);

  // Native touchmove with passive:false to reliably call preventDefault on iOS Safari.
  // React synthetic touch events are passive by default and cannot prevent browser gestures.
  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const onTouchMove = (e: globalThis.TouchEvent) => {
      // Prevent Safari rubber-band / zoom during pinch or when zoomed in
      if (e.touches.length >= 2 || isPinchingRef.current || scaleRef.current > 1) {
        e.preventDefault();
      }
    };
    el.addEventListener("touchmove", onTouchMove, { passive: false });
    return () => el.removeEventListener("touchmove", onTouchMove);
  }, []);

  const handleImageLoad = useCallback((url: string, img: HTMLImageElement) => {
    if (!img.naturalHeight || !img.naturalWidth) return;
    const ratio = img.naturalHeight / img.naturalWidth;
    setRatios((prev) => prev.get(url) === ratio ? prev : new Map(prev).set(url, ratio));
  }, []);

  // Touch gesture handlers for double-tap zoom, pinch-to-zoom, and pan
  const getTouchDistance = (touches: React.TouchList): number => {
    const dx = touches[0].clientX - touches[1].clientX;
    const dy = touches[0].clientY - touches[1].clientY;
    return Math.hypot(dx, dy);
  };

  const handleTouchStart = useCallback((e: React.TouchEvent) => {
    if (e.touches.length === 2) {
      // Pinch start
      pinchStartDistRef.current = getTouchDistance(e.touches);
      pinchStartScaleRef.current = scale;
      isPinchingRef.current = true;
      panStartRef.current = null;
      return;
    }
    if (e.touches.length === 1 && scale > 1) {
      panStartRef.current = {
        x: e.touches[0].clientX,
        y: e.touches[0].clientY,
        tx: translate.x,
        ty: translate.y,
      };
    }
  }, [scale, translate]);

  const handleTouchMove = useCallback((e: React.TouchEvent) => {
    // Pinch-to-zoom
    if (e.touches.length === 2 && pinchStartDistRef.current !== null) {
      const currentDist = getTouchDistance(e.touches);
      const nextScale = Math.min(3, Math.max(1, pinchStartScaleRef.current * (currentDist / pinchStartDistRef.current)));
      setScale(nextScale);
      if (nextScale <= 1) {
        setTranslate({ x: 0, y: 0 });
      }
      return;
    }
    // Single-finger pan (only when zoomed in and not pinching)
    if (e.touches.length === 1 && panStartRef.current && scale > 1 && !isPinchingRef.current) {
      const dx = e.touches[0].clientX - panStartRef.current.x;
      const dy = e.touches[0].clientY - panStartRef.current.y;
      isPanningRef.current = true;
      setTranslate({
        x: panStartRef.current.tx + dx,
        y: panStartRef.current.ty + dy,
      });
    }
  }, [scale]);

  const handleTouchEnd = useCallback((e: React.TouchEvent) => {
    // End pinch gesture
    if (isPinchingRef.current && e.touches.length < 2) {
      pinchStartDistRef.current = null;
      isPinchingRef.current = false;
      // Snap to 1x if close enough
      if (scale <= 1.05) {
        setScale(1);
        setTranslate({ x: 0, y: 0 });
      }
      touchHandledRef.current = true;
      setTimeout(() => { touchHandledRef.current = false; }, 400);
      panStartRef.current = null;
      return;
    }

    panStartRef.current = null;

    // Double-tap detection (only when not pinching)
    const now = Date.now();
    if (now - lastTapTimeRef.current < 300 && e.changedTouches.length === 1) {
      lastTapTimeRef.current = 0;
      touchHandledRef.current = true;
      setTimeout(() => { touchHandledRef.current = false; }, 400);

      if (scale > 1) {
        setScale(1);
        setTranslate({ x: 0, y: 0 });
      } else {
        setScale(2);
        setTranslate({ x: 0, y: 0 });
      }
    } else {
      lastTapTimeRef.current = now;
    }

    // Reset panning state after a short delay
    setTimeout(() => { isPanningRef.current = false; }, 50);
  }, [scale]);

  const handleDoubleClick = (e: React.MouseEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    if (scale > 1) {
      setScale(1);
      setTranslate({ x: 0, y: 0 });
    } else {
      setScale(2);
      setTranslate({ x: 0, y: 0 });
    }
  };

  const handleClick = (e: React.MouseEvent<HTMLDivElement>) => {
    // Ignore clicks that follow a pan or double-tap gesture
    if (isPanningRef.current || touchHandledRef.current) return;
    if (scale > 1) return;
    const rect = e.currentTarget.getBoundingClientRect();
    const x = e.clientX - rect.left;
    const width = rect.width;
    const ratio = x / width;

    if (ratio > 0.25 && ratio < 0.75) {
      onTapCenter();
    }
  };

  const start = Math.min(range.start, pages.length);
  const end = Math.min(range.end, pages.length);

  return (
    <div
      ref={containerRef}
      className={`h-dvh w-full overflow-x-hidden overflow-y-auto select-none transition-colors duration-300 ${
        readerTheme === "day" ? "bg-gray-100" : "bg-black"
      }`}
      onScroll={handleScroll}
      onClick={handleClick}
      onDoubleClick={handleDoubleClick}
      onTouchStart={handleTouchStart}
      onTouchMove={handleTouchMove}
      onTouchEnd={handleTouchEnd}
      style={{ overflowAnchor: "none", touchAction: scale > 1 ? "none" : undefined }}
    >
      <div
        ref={columnRef}
        className="mx-auto"
        style={{
          ...(containerWidth ? { width: containerWidth, maxWidth: "100%" } : { maxWidth: "48rem" }),
          transform: `translate(${translate.x}px, ${translate.y}px) scale(${scale})`,
          transformOrigin: "center top",
          transition: isPanningRef.current ? "none" : "transform 0.2s ease-out",
        }}
      >
        <div style={{ height: offsets[start] }} />
        {pages.slice(start, end).map((pageUrl, localIndex) => {
          const index = start + localIndex;
          const loaded = !useRealData || ratios.has(pageUrl);
          return (
            <div
              key={`${index}:${pageUrl}`}
              data-reading-pending={errorPages.has(index) ? 'error' : loaded ? undefined : 'loading'}
              className="relative w-full overflow-clip"
              style={{ height: offsets[index + 1] - offsets[index] }}
            >
              {errorPages.has(index) ? (
                <div className={`flex h-full w-full justify-center ${readerTheme === "day" ? "bg-gray-200" : "bg-white/5"}`}>
                  <div className="sticky top-0 flex h-full max-h-dvh flex-col items-center justify-center gap-2 text-center">
                    <p className={`text-xs ${readerTheme === "day" ? "text-gray-600" : "text-white/70"}`}>第 {index + 1} 页加载失败，请重试</p>
                    <button
                      onClick={(e) => {
                        e.stopPropagation();
                        setErrorPages((prev) => {
                          const next = new Set(prev);
                          next.delete(index);
                          return next;
                        });
                      }}
                      className="min-h-[44px] rounded-lg bg-accent/20 px-4 py-2 text-xs font-medium text-accent hover:bg-accent/30 active:bg-accent/40 transition-colors"
                    >重试</button>
                  </div>
                </div>
              ) : displayStripImage(cloud, index, currentPage, ratios.has(pages[currentPage]) || loaded) && (
                <img
                  fetchPriority={index === currentPage ? 'high' : 'auto'}
                  data-reader-url={pageUrl}
                  src={preloads.source(pageUrl)}
                  alt={`Page ${index + 1}`}
                  className={`block h-full w-full ${loaded ? "" : "opacity-0"}`}
                  style={imageFilter ? { filter: imageFilter } : undefined}
                  loading={Math.abs(index - currentPage) < 3 ? "eager" : "lazy"}
                  onLoad={(e) => handleImageLoad(pageUrl, e.currentTarget)}
                  onError={() => { preloads.forget(pageUrl); setErrorPages(prev => new Set(prev).add(index)); }}
                />
              )}
            </div>
          );
        })}
        <div style={{ height: offsets[pages.length] - offsets[end] }} />

        <div className="flex items-center justify-center py-16 pb-[calc(env(safe-area-inset-bottom)+4rem)]">
          <div className="text-center">
            <p className={`text-sm ${readerTheme === "day" ? "text-gray-400" : "text-white/40"}`}>{t.reader.reachedLastPage}</p>
            {nextVolumeTitle && onBoundaryReached && (
              <button
                onClick={() => onBoundaryReached("next")}
                className="mt-4 rounded-xl bg-accent px-6 py-2.5 text-sm font-medium text-white shadow-sm shadow-accent/25 transition-all hover:bg-accent/90 hover:shadow-md"
              >
                {nextVolumeTitle} →
              </button>
            )}
          </div>
        </div>
      </div>

      {/* Zoom level indicator */}
      {scale > 1 && (
        <div className="fixed bottom-20 right-4 z-50 pointer-events-none">
          <div className="rounded-full bg-elevated px-3.5 py-1.5 text-sm font-medium text-foreground shadow-float">
            {Math.round(scale * 100)}%
          </div>
        </div>
      )}
    </div>
  );
}
