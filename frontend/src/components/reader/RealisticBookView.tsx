"use client";

import { useLayoutEffect, useMemo, useRef, useState, type PointerEvent } from "react";
import { useImagePreloader } from "@/hooks/useImagePreloader";
import type { FitMode } from "@/types/reader";
import { BookFlip, BookTextures, layoutLeaves, spreadPages, type BookLayout, type Fold } from "./realisticFlip";

export interface RealisticBookViewProps {
  pages: string[];
  currentPage: number;
  totalPages: number;
  mode?: BookLayout["mode"];
  coverAlone?: boolean;
  direction: BookLayout["direction"];
  readerTheme: string;
  fitMode?: FitMode;
  containerWidth?: string;
  imageFilter?: string;
  preloadCount?: number;
  comicId?: string;
  physicalPage?: number;
  physicalTotal?: number;
  onPageChange: (page: number) => void;
  onBoundaryReached?: (direction: "next" | "prev") => void;
  onTapCenter?: () => void;
  disabled?: boolean;
}

type Leaf = {
  page: number;
  image?: HTMLImageElement;
  x: number;
  y: number;
  w: number;
  h: number;
};

type Context = CanvasRenderingContext2D;

function drawLeaf(ctx: Context, { page, image, x, y, w, h }: Leaf) {
  if (image?.complete && image.naturalWidth && image.naturalHeight) {
    ctx.drawImage(image, x, y, w, h);
  } else {
    ctx.fillStyle = "#17171b";
    ctx.fillRect(x, y, w, h);
    ctx.fillStyle = "#999";
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.font = `${Math.max(14, Math.min(w, h) * 0.05)}px system-ui`;
    ctx.fillText(String(page + 1), x + w / 2, y + h / 2);
  }
}

function drawSpread(ctx: Context, leaves: Leaf[]) {
  for (const leaf of leaves) drawLeaf(ctx, leaf);
  if (leaves.length !== 2) return;
  const spine = leaves[1].x;
  const h = Math.min(leaves[0].h, leaves[1].h);
  const r = Math.min(leaves[0].w, leaves[1].w) * 0.04;
  const shade = ctx.createLinearGradient(spine - r, 0, spine + r, 0);
  shade.addColorStop(0, "rgba(0,0,0,0)");
  shade.addColorStop(0.5, "rgba(0,0,0,0.20)");
  shade.addColorStop(1, "rgba(0,0,0,0)");
  ctx.fillStyle = shade;
  ctx.fillRect(spine - r, (ctx.canvas.height - h) / 2, 2 * r, h);
}

/** Clip in crease coordinates, but paint the flat pages in canvas coordinates.
 * A spread turns one leaf about the spine: its verso is the incoming inner
 * page. For a single sheet we see the print through its reflected paper back.
 * All textures come from the original images, never from the output canvas. */
function drawFold(ctx: Context, source: Leaf[], target: Leaf[], fold: Fold) {
  const { progress: p, fromRight, tilt } = fold;
  if (p <= 0) return drawSpread(ctx, source);
  if (p >= 1) return drawSpread(ctx, target);
  const { width, height } = ctx.canvas;
  const sign = fromRight ? 1 : -1;
  const double = source.length === 2 && target.length === 2;
  const front = source[fromRight ? source.length - 1 : 0];
  const back = target[fromRight ? 0 : target.length - 1];
  const center = width / 2;
  const radius = Math.max(center - source[0].x, center - target[0].x,
    source[source.length - 1].x + source[source.length - 1].w - center,
    target[target.length - 1].x + target[target.length - 1].w - center);
  const crease = center + sign * (double ? front.w * (1 - p) : radius * (1 - 2 * p));
  const lift = Math.sin(Math.PI * p);
  const angle = sign * (0.035 + 0.14 * tilt) * lift;
  const reach = width + height;
  const sheetHeight = double ? front.h + (back.h - front.h) * p : Math.max(...source.map(l => l.h));
  const sheetWidth = double ? p * back.w : 2 * radius * p;
  const edge = -sign * sheetWidth;

  function flatSide(leaves: Leaf[], side: number) {
    ctx.save();
    ctx.translate(crease, height / 2);
    ctx.rotate(angle);
    ctx.beginPath();
    ctx.rect(0, -reach, side * reach, reach * 2);
    ctx.clip();
    ctx.rotate(-angle);
    ctx.translate(-crease, -height / 2);
    // Hide any unmatched margins when the two spreads differ in aspect ratio.
    if (double && leaves === source) ctx.globalAlpha = Math.min(1, (1 - p) * 6);
    drawSpread(ctx, leaves);
    ctx.restore();
  }
  flatSide(target, sign);
  flatSide(source, -sign);

  ctx.save();
  if (!double) {
    // Once the free edge leaves the book, do not paint a reflected sheet
    // across the surrounding letterbox (especially on ultrawide screens).
    ctx.beginPath();
    ctx.rect(center - radius, 0, radius * 2, height);
    ctx.clip();
  }
  ctx.translate(crease, height / 2);
  ctx.rotate(angle);
  const shadowWidth = Math.min(radius * 0.12, sheetWidth);
  const shadow = ctx.createLinearGradient(edge, 0, edge - sign * shadowWidth, 0);
  shadow.addColorStop(0, `rgba(0,0,0,${0.42 * lift})`);
  shadow.addColorStop(1, "rgba(0,0,0,0)");
  ctx.fillStyle = shadow;
  ctx.fillRect(edge, -sheetHeight / 2, -sign * shadowWidth, sheetHeight);

  ctx.beginPath();
  ctx.rect(0, -sheetHeight / 2, edge, sheetHeight);
  ctx.clip();
  ctx.fillStyle = "#f5f2eb";
  ctx.fillRect(0, -sheetHeight / 2, edge, sheetHeight);
  ctx.save();
  if (double) {
    // Lay the verso down in reading orientation, with its free edge leading.
    ctx.translate(sign * (1 - p) * back.w - center, -height / 2);
    drawLeaf(ctx, back);
  } else {
    ctx.scale(-1, 1);
    ctx.rotate(-angle);
    ctx.translate(-crease, -height / 2);
    ctx.globalAlpha = 0.28;
    drawSpread(ctx, source);
  }
  ctx.restore();

  // A broad curl, narrow highlight and contact shadow along the fold.
  const curl = ctx.createLinearGradient(edge, 0, 0, 0);
  curl.addColorStop(0, `rgba(0,0,0,${0.14 * lift})`);
  curl.addColorStop(0.48, "rgba(0,0,0,0)");
  curl.addColorStop(0.86, `rgba(255,255,255,${0.33 * lift})`);
  curl.addColorStop(1, `rgba(0,0,0,${0.35 * lift})`);
  ctx.fillStyle = curl;
  ctx.fillRect(0, -sheetHeight / 2, edge, sheetHeight);
  ctx.restore();
}

export default function RealisticBookView({
  pages, currentPage, totalPages, mode = "single", coverAlone = false, direction,
  readerTheme, fitMode = "container", containerWidth, imageFilter, preloadCount = 2,
  comicId, physicalPage, physicalTotal, onPageChange, onBoundaryReached, onTapCenter, disabled,
}: RealisticBookViewProps) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const requestRender = useRef<(() => void) | null>(null);
  const textures = useMemo(() => new BookTextures(() => requestRender.current?.()), []);
  const preloads = useImagePreloader(pages, currentPage, preloadCount, comicId, physicalPage, physicalTotal,
    { mode, coverAlone, visibleImage: textures.visibleImage });
  const total = Math.min(pages.length, totalPages);
  const book = useMemo(() => ({ mode, coverAlone, direction, total }), [mode, coverAlone, direction, total]);
  // Never animate across chapters, users or incompatible layouts. A fresh array
  // containing the same URLs must not interrupt an in-flight turn.
  const flip = useMemo(() => new BookFlip(book), [book, preloads, pages[0], pages[total - 1]]);
  const [failed, setFailed] = useState<number[]>([]);
  const failedRef = useRef<number[]>([]);

  useLayoutEffect(() => () => textures.trim(), [textures, preloads]);

  useLayoutEffect(() => {
    const canvas = canvasRef.current;
    const ctx = canvas?.getContext("2d");
    if (!canvas || !ctx) return;
    const motion = window.matchMedia("(prefers-reduced-motion: reduce)");
    let raf: number | null = null;
    const schedule = () => {
      if (raf === null && !document.hidden) raf = requestAnimationFrame(render);
    };
    const stop = () => {
      if (raf !== null) cancelAnimationFrame(raf);
      raf = null;
    };
    const render = () => {
      raf = null;
      if (document.hidden) return;
      const fold = flip.frame(performance.now(), motion.matches);
      const keep = new Set<string>();
      const errors: number[] = [];
      function spread(page: number) {
        const indices = spreadPages(book, page);
        const images = indices.map(index => {
          const url = pages[index];
          keep.add(url);
          const image = textures.get(url, preloads);
          if (!fold && image?.complete && !image.naturalWidth) errors.push(index);
          return image;
        });
        const ratios = images.map(img => img?.naturalHeight && img.naturalWidth ? img.naturalWidth / img.naturalHeight : 0.7);
        const boxes = layoutLeaves(ratios, canvas!.width, canvas!.height, fitMode);
        return indices.map((page, i) => ({ page, image: images[i], ...boxes[i] }));
      }
      ctx.clearRect(0, 0, canvas.width, canvas.height);
      if (fold) drawFold(ctx, spread(fold.from), spread(fold.to), fold);
      else drawSpread(ctx, spread(currentPage));
      // Idle canvas owns exactly the visible spread, even with zero preloads.
      textures.trim(keep);
      if (errors.length !== failedRef.current.length || errors.some((v, i) => v !== failedRef.current[i])) {
        failedRef.current = errors;
        setFailed(errors);
      }
      if (flip.animating) schedule();
    };
    const resize = () => {
      const rect = canvas.getBoundingClientRect();
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const width = Math.max(1, Math.round(rect.width * dpr));
      const height = Math.max(1, Math.round(rect.height * dpr));
      if (canvas.width !== width) canvas.width = width;
      if (canvas.height !== height) canvas.height = height;
      schedule();
    };
    const onVisibility = () => {
      if (document.hidden) {
        stop();
        flip.reset();
        textures.trim();
      } else {
        resize();
        stop();
        render();
      }
    };
    requestRender.current = schedule;
    flip.sync(currentPage, performance.now());
    if (disabled) flip.reset();
    // Install both visible textures before the preloader observes their load.
    onVisibility();
    const observer = new ResizeObserver(resize);
    observer.observe(canvas);
    window.addEventListener("resize", resize);
    motion.addEventListener("change", schedule);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      requestRender.current = null;
      stop();
      observer.disconnect();
      window.removeEventListener("resize", resize);
      motion.removeEventListener("change", schedule);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [book, currentPage, pages, preloads, fitMode, flip, disabled, textures]);

  function down(e: PointerEvent<HTMLDivElement>) {
    if (disabled || !e.isPrimary || e.button !== 0) return;
    const { left, top, width, height } = e.currentTarget.getBoundingClientRect();
    if (flip.down(e.pointerId, e.clientX - left, e.clientY - top, width, height, performance.now())) {
      e.currentTarget.setPointerCapture(e.pointerId);
    }
  }

  function move(e: PointerEvent<HTMLDivElement>) {
    if (disabled || !e.isPrimary || !e.currentTarget.hasPointerCapture(e.pointerId)) return;
    const { left, top } = e.currentTarget.getBoundingClientRect();
    flip.move(e.pointerId, e.clientX - left, e.clientY - top);
    requestRender.current?.();
  }

  function up(e: PointerEvent<HTMLDivElement>) {
    if (disabled) return;
    const { left, top } = e.currentTarget.getBoundingClientRect();
    const action = flip.up(e.pointerId, e.clientX - left, e.clientY - top, performance.now());
    requestRender.current?.();
    if (action === "center") onTapCenter?.();
    else if (action === "next" || action === "prev") onBoundaryReached?.(action);
    else if (action) onPageChange(action.page);
  }

  function cancel(e: PointerEvent<HTMLDivElement>) {
    flip.cancel(e.pointerId, performance.now());
    requestRender.current?.();
  }

  const visible = spreadPages(book, currentPage);
  return (
    <div className="relative h-dvh w-full overflow-hidden select-none">
      <div
        className="h-full w-full cursor-grab touch-none active:cursor-grabbing"
        onPointerDown={down} onPointerMove={move} onPointerUp={up}
        onPointerCancel={cancel} onLostPointerCapture={cancel}
      >
        <canvas
          ref={canvasRef}
          className="mx-auto block h-full max-w-full"
          style={{ width: containerWidth || "100%", filter: imageFilter || undefined }}
        />
      </div>
      {visible.map((index, i) => failed.includes(index) && (
        <button
          key={index} type="button" disabled={disabled} onClick={() => textures.retry(pages[index])}
          className={`absolute top-1/2 min-h-[44px] -translate-x-1/2 -translate-y-1/2 rounded-lg px-4 py-2 text-sm ${
            readerTheme === "day" ? "bg-white text-gray-800" : "bg-gray-800 text-white"
          }`}
          style={{ left: `${(i + 0.5) * 100 / visible.length}%` }}
        >
          第 {index + 1} 页加载失败，重试
        </button>
      ))}
    </div>
  );
}
