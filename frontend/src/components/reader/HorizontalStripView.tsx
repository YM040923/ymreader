"use client";

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ReaderTheme } from '@/components/reader/ReaderToolbar';
import { useImagePreloader } from '@/hooks/useImagePreloader';
import { useStripPlayback, type StripPlayback } from '@/hooks/useStripPlayback';
import { webtoonPageAt } from '@/lib/reader/webtoonLayout';
import { displayStripImage } from '@/lib/reader/imagePreload';

interface HorizontalStripViewProps {
  pages: string[];
  currentPage: number;
  onPageChange: (page: number) => void;
  onTapCenter: () => void;
  readerTheme?: ReaderTheme;
  direction?: 'ltr' | 'rtl';
  onBoundaryReached?: (dir: 'next' | 'prev') => void;
  nextVolumeTitle?: string;
  imageFilter?: string;
  comicId?: string;
  physicalPage?: number;
  physicalTotal?: number;
  preloadCount?: number;
  playback?: StripPlayback;
  jumpVersion?: number;
}

export default function HorizontalStripView({
  pages, currentPage, onPageChange, onTapCenter, readerTheme = 'night', direction = 'rtl',
  onBoundaryReached, nextVolumeTitle, imageFilter = '', comicId, physicalPage, physicalTotal,
  preloadCount = 5, playback, jumpVersion = 0,
}: HorizontalStripViewProps) {
  const container = useRef<HTMLDivElement>(null);
  const [viewport, setViewport] = useState({ width: 0, height: 0 });
  const [ratios, setRatios] = useState(() => new Map<string, number>());
  const [errors, setErrors] = useState(() => new Set<string>());
  const [range, setRange] = useState({ start: Math.max(0, currentPage - 1), end: currentPage + 3 });
  const last = useRef<{ offsets: number[]; width: number; direction: string; jump: number } | null>(null);
  const reported = useRef(currentPage);
  const pending = useRef<number | null>(currentPage);
  const atEdge = useRef(false);
  const cloud = !!comicId?.startsWith('c115_');
  const sign = direction === 'rtl' ? -1 : 1;
  const isDay = readerTheme === 'day';
  const offsets = useMemo(() => {
    const edges = [0];
    for (const url of pages) edges.push(edges[edges.length - 1] + Math.max(1, Math.round(viewport.height * (ratios.get(url) ?? 0.7))));
    return edges;
  }, [pages, ratios, viewport.height]);
  const preloads = useImagePreloader(pages, currentPage, preloadCount, comicId, physicalPage, physicalTotal, { mode: 'strip' });
  useStripPlayback(container, direction, playback);

  useLayoutEffect(() => {
    const node = container.current!;
    const size = () => setViewport(old => old.width === node.clientWidth && old.height === node.clientHeight ? old : { width: node.clientWidth, height: node.clientHeight });
    const observer = new ResizeObserver(size);
    observer.observe(node);
    size();
    return () => observer.disconnect();
  }, []);

  const centerAt = (index: number) => Math.max(0, (offsets[index] + offsets[index + 1] - viewport.width) / 2);
  const updateRange = useCallback((position: number) => {
    const start = Math.max(0, webtoonPageAt(offsets, position) - (cloud ? 0 : 1));
    const end = Math.min(pages.length, webtoonPageAt(offsets, position + viewport.width - 1) + (cloud ? 1 : 3));
    setRange(old => old.start === start && old.end === end ? old : { start, end });
  }, [cloud, offsets, pages.length, viewport.width]);

  useLayoutEffect(() => {
    const el = container.current;
    if (!el || !viewport.height || !pages.length) return;
    const prev = last.current;
    if (!prev || currentPage !== reported.current || prev.jump !== jumpVersion || direction !== prev.direction) {
      pending.current = Math.min(pages.length - 1, currentPage);
      reported.current = currentPage;
    }
    if (pending.current != null) {
      const target = Math.min(pages.length - 1, pending.current);
      el.scrollLeft = sign * centerAt(target);
      if (ratios.has(pages[target])) pending.current = null;
    } else if (prev && prev.offsets !== offsets && Math.abs(el.scrollLeft) > 0) {
      // Preserve the point under the reading line when an earlier placeholder changes width.
      const x = Math.abs(el.scrollLeft) + prev.width / 2;
      const i = Math.min(webtoonPageAt(prev.offsets, x), pages.length - 1);
      const f = (x - prev.offsets[i]) / (prev.offsets[i + 1] - prev.offsets[i]);
      el.scrollLeft = sign * Math.max(0, offsets[i] + (offsets[i + 1] - offsets[i]) * f - viewport.width / 2);
    }
    last.current = { offsets, width: viewport.width, direction, jump: jumpVersion };
    updateRange(Math.abs(el.scrollLeft));
  }, [currentPage, direction, jumpVersion, offsets, pages, ratios, sign, updateRange, viewport]);

  function onScroll() {
    const el = container.current!;
    const x = Math.abs(el.scrollLeft);
    const max = el.scrollWidth - el.clientWidth;
    if (x > 3 && x < max - 3) atEdge.current = false;
    updateRange(x);
    if (pending.current !== null) return;
    const index = x <= 1 ? 0 : x >= max - 1 ? pages.length - 1 : webtoonPageAt(offsets, x + el.clientWidth / 2);
    if (index >= 0 && index !== reported.current) {
      reported.current = index;
      onPageChange(index);
    }
  }

  useEffect(() => {
    const el = container.current!;
    const wheel = (event: WheelEvent) => {
      pending.current = null;
      if (event.ctrlKey || !event.deltaY || Math.abs(event.deltaX) >= Math.abs(event.deltaY)) return;
      event.preventDefault();
      const x = Math.abs(el.scrollLeft);
      const forward = event.deltaY > 0;
      if (!atEdge.current && (forward ? x >= el.scrollWidth - el.clientWidth - 1 : x <= 1)) {
        atEdge.current = true;
        onBoundaryReached?.(forward ? 'next' : 'prev');
      } else {
        el.scrollLeft += sign * event.deltaY;
      }
    };
    el.addEventListener('wheel', wheel, { passive: false });
    return () => el.removeEventListener('wheel', wheel);
  }, [sign, onBoundaryReached]);

  function onClick(event: React.MouseEvent<HTMLDivElement>) {
    const el = event.currentTarget;
    const ratio = (event.clientX - el.getBoundingClientRect().left) / el.clientWidth;
    if (ratio > 0.3 && ratio < 0.7) return onTapCenter();
    const step = (ratio < 0.3 ? -1 : 1) * sign;
    const index = reported.current + step;
    if (index < 0 || index >= pages.length) {
      onBoundaryReached?.(index < 0 ? 'prev' : 'next');
      return;
    }
    const left = centerAt(index) * sign;
    if (Math.abs(el.scrollLeft - left) < 1 || Math.abs(el.scrollLeft) >= el.scrollWidth - el.clientWidth - 1 && step > 0) {
      reported.current = index;
      onPageChange(index);
    } else el.scrollTo({ left, behavior: 'smooth' });
  }

  const start = Math.min(pages.length, range.start), end = Math.min(pages.length, range.end);
  return <div ref={container} className={`h-dvh w-full select-none overflow-x-auto overflow-y-hidden scrollbar-hide ${isDay ? 'bg-gray-100' : 'bg-black'}`}
    style={{ direction, overflowAnchor: 'none' }} onScroll={onScroll} onClick={onClick} onPointerDown={() => { pending.current = null; }}>
    <div className="flex h-full items-stretch" style={{ width: 'max-content' }}>
      <div style={{ width: offsets[start] }} />
      {!!viewport.height && pages.slice(start, end).map((src, local) => {
        const index = start + local;
        const failed = errors.has(src);
        return <div key={`${index}:${src}`} data-reading-pending={failed ? 'error' : ratios.has(src) ? undefined : 'loading'}
          className="relative flex h-full shrink-0 items-center justify-center overflow-hidden" style={{ width: offsets[index + 1] - offsets[index] }}>
          {failed ? <button type="button" className="rounded-xl bg-accent px-4 py-2" onClick={e => {
            e.stopPropagation();
            setErrors(prev => { const next = new Set(prev); next.delete(src); return next; });
          }}>第 {index + 1} 页 · 重试</button> : displayStripImage(cloud, index, currentPage, ratios.has(pages[currentPage]) || ratios.has(src)) && <img data-reader-url={src} src={preloads.source(src)} alt={`第 ${index + 1} 页`} draggable={false}
            className="h-full w-full max-w-none select-none object-contain" style={imageFilter ? { filter: imageFilter } : undefined}
            fetchPriority={index === currentPage ? 'high' : 'auto'}
            onError={() => { preloads.forget(src); setErrors(prev => new Set(prev).add(src)); }}
            onLoad={event => {
              const img = event.currentTarget;
              if (img.naturalWidth && img.naturalHeight) {
                const ratio = img.naturalWidth / img.naturalHeight;
                setRatios(prev => prev.get(src) === ratio ? prev : new Map(prev).set(src, ratio));
              }
            }} />}
        </div>;
      })}
      <div style={{ width: offsets[pages.length] - offsets[end] }} />
      <div className="flex h-full w-44 shrink-0 flex-col items-center justify-center gap-3 text-center px-3">
        <span className={`text-sm ${isDay ? 'text-gray-600' : 'text-white/70'}`}>已到末尾</span>
        {nextVolumeTitle && onBoundaryReached && <button type="button" onClick={e => { e.stopPropagation(); onBoundaryReached('next'); }}
          className="rounded-xl bg-accent px-4 py-2 text-sm font-medium">{nextVolumeTitle}</button>}
      </div>
    </div>
  </div>;
}
