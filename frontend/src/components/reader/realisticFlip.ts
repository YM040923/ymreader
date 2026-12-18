import { adjacentReaderPage, spreadStart } from "../../lib/reader/continuousReading.ts";
import type { FitMode } from "../../types/reader.ts";
import type { ReaderPreloads } from "../../lib/reader/imagePreload.ts";

/** Own only the current spread and, while folding, the exposed one. Keep a
 * failed element until explicit retry: rendering a frame must never retry it. */
export class BookTextures {
  private cache = new Map<string, HTMLImageElement>();
  private invalidate: () => void;

  constructor(invalidate: () => void) {
    this.invalidate = invalidate;
  }

  visibleImage = (url: string) => this.cache.get(url);

  get(url: string, preloads: ReaderPreloads) {
    if (!url) return;
    const cached = this.cache.get(url);
    if (cached) return cached;
    const promoted = preloads.takeForCanvas(url);
    const image = promoted ?? new Image();
    image.decoding = "async";
    image.fetchPriority = "high";
    image.onload = image.onerror = this.invalidate;
    this.cache.set(url, image);
    if (!promoted) image.src = url;
    return image;
  }

  retry(url: string) {
    const image = this.cache.get(url);
    if (!image?.complete || image.naturalWidth) return;
    // Keep the element: the preloader is listening to its load event.
    if (image.src?.startsWith('blob:')) URL.revokeObjectURL(image.src);
    image.removeAttribute("src");
    image.src = url;
    this.invalidate();
  }

  trim(keep?: Set<string>) {
    for (const [url, image] of this.cache) {
      if (keep?.has(url)) continue;
      image.onload = image.onerror = null;
      if (image.src?.startsWith('blob:')) URL.revokeObjectURL(image.src);
      if (!image.complete) image.removeAttribute("src");
      this.cache.delete(url);
    }
  }
}

export interface BookLayout {
  mode: "single" | "double";
  direction: "ltr" | "rtl";
  coverAlone: boolean;
  total: number;
}

function firstPage(book: BookLayout, page: number) {
  return book.mode === "double" ? spreadStart(page, book.coverAlone) : page;
}

function neighbor(book: BookLayout, page: number, step: 1 | -1) {
  const target = adjacentReaderPage(book.mode, page, step, book.coverAlone);
  return target === page || target < 0 || target >= book.total ? null : target;
}

/** Physical order on the canvas, independent of the leaf used as a resume anchor. */
export function spreadPages(book: BookLayout, page: number): number[] {
  if (page < 0 || page >= book.total) return [];
  const first = firstPage(book, page);
  const end = neighbor(book, first, 1) ?? book.total;
  if (end === first + 1) return [first];
  return book.direction === "ltr" ? [first, first + 1] : [first + 1, first];
}

export function layoutLeaves(ratios: number[], width: number, height: number, fit: FitMode) {
  const slot = width / ratios.length;
  // Width fit lets dissimilar pages occupy their own half. Otherwise keep the
  // two leaves the same height. Neither preference may crop a fixed canvas.
  const commonHeight = Math.min(height, slot / Math.max(...ratios));
  return ratios.map((ratio, index) => {
    const h = fit === "width" ? Math.min(height, slot / ratio) : commonHeight;
    const w = h * ratio;
    const x = ratios.length === 1 ? (width - w) / 2 : index === 0 ? slot - w : slot;
    return { x, y: (height - h) / 2, w, h };
  });
}

export interface Fold {
  from: number;
  to: number;
  fromRight: boolean;
  progress: number;
  tilt: number;
}

type Turn = Fold & { tween?: { at: number; initial: number; end: 0 | 1; duration: number } };
type Press = {
  id: number; x: number; y: number; width: number; height: number; at: number;
  axis?: "vertical" | "horizontal";
  fromRight?: boolean;
};
type Action = { page: number } | "center" | "next" | "prev" | null;

const clamp = (value: number) => Math.max(0, Math.min(1, value));

function animate(turn: Turn, end: 0 | 1, at: number) {
  const initial = turn.progress;
  const duration = end ? 110 + 210 * (1 - initial) : 130 + 100 * initial;
  turn.tween = { at, initial, end, duration };
}

/** Only release issues navigation. A controlled page update (including wheel
 * or keyboard) drives the visual turn; finishing a frame never writes progress. */
export class BookFlip {
  private book: BookLayout;
  private anchor = -1;
  private first = -1;
  private press?: Press;
  private turn?: Turn;
  private boundaries = new Set<string>();

  constructor(book: BookLayout) {
    this.book = book;
  }

  reset() {
    this.press = undefined;
    this.turn = undefined;
  }

  sync(page: number, now: number) {
    if (page === this.anchor) return;
    const from = this.first;
    const to = page >= 0 && page < this.book.total ? firstPage(this.book, page) : -1;
    this.anchor = page;
    this.first = to;
    const previous = this.turn;
    this.reset();
    if (from === to) return;
    this.boundaries.clear();
    if (from < 0 || to < 0 || neighbor(this.book, from, to > from ? 1 : -1) !== to) return;

    // Continue from the actual crease on release, not from the outer edge.
    this.turn = previous?.from === from && previous.to === to ? previous : {
      from, to, fromRight: (to > from) === (this.book.direction === "ltr"), progress: 0, tilt: 0.55,
    };
    animate(this.turn, 1, now);
  }

  down(id: number, x: number, y: number, width: number, height: number, at: number) {
    if (this.press || this.first < 0 || width <= 0 || height <= 0) return false;
    this.press = { id, x, y, width, height, at };
    return true;
  }

  private step(fromRight: boolean) {
    return fromRight === (this.book.direction === "ltr") ? 1 : -1;
  }

  move(id: number, x: number, y: number) {
    const p = this.press;
    if (!p || id !== p.id) return;
    const dx = p.x - x;
    const dy = p.y - y;
    if (!p.axis) {
      if (Math.max(Math.abs(dx), Math.abs(dy)) < 8) return;
      p.axis = Math.abs(dx) > Math.abs(dy) ? "horizontal" : "vertical";
      p.fromRight = dx > 0;
    }
    if (p.axis !== "horizontal" || p.fromRight === undefined) return;
    const to = neighbor(this.book, this.first, this.step(p.fromRight));
    if (to === null) return;
    this.turn = {
      from: this.first, to, fromRight: p.fromRight,
      progress: clamp((p.fromRight ? dx : -dx) / p.width),
      tilt: 2 * clamp(y / p.height) - 1,
    };
  }

  cancel(id: number, now: number) {
    if (this.press?.id !== id) return;
    this.press = undefined;
    if (this.turn && !this.turn.tween) animate(this.turn, 0, now);
  }

  up(id: number, x: number, y: number, now: number): Action {
    const p = this.press;
    if (!p || p.id !== id) return null;
    this.move(id, x, y);
    // Bounce back unless the parent actually accepts a new anchor in sync().
    this.cancel(id, now);
    if (p.axis === "vertical") return null;
    const ratio = p.x / p.width;
    if (!p.axis && ratio > 0.3 && ratio < 0.7) return "center";
    const fromRight = p.fromRight ?? ratio >= 0.7;
    if (p.axis) {
      const distance = (p.x - x) * (fromRight ? 1 : -1);
      const flick = now - p.at < 280 && distance >= 50;
      if (!flick && distance < Math.min(180, p.width * 0.3)) return null;
    }
    const step = this.step(fromRight);
    const page = neighbor(this.book, this.first, step);
    if (page !== null) return { page };
    const edge = step === 1 ? "next" : "prev";
    if (this.boundaries.has(edge)) return null;
    this.boundaries.add(edge);
    return edge;
  }

  frame(now: number, reduced: boolean): Fold | undefined {
    const turn = this.turn;
    if (!turn) return;
    if (reduced) {
      this.turn = undefined;
      return;
    }
    const tween = turn.tween;
    if (tween) {
      const t = clamp((now - tween.at) / tween.duration);
      if (t >= 1) {
        this.turn = undefined;
        return;
      }
      const eased = tween.initial === 0 ? t * t * (3 - 2 * t) : 1 - (1 - t) ** 3;
      turn.progress = tween.initial + (tween.end - tween.initial) * eased;
    }
    return turn;
  }

  get animating() {
    return !!this.turn?.tween;
  }
}
