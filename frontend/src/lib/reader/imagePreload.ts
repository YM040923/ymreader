import { adjacentReaderPage, spreadStart } from "./continuousReading.ts";

export interface PreloadOptions {
  mode?: "single" | "double" | "webtoon" | "strip";
  coverAlone?: boolean;
  // Canvas pages aren't in the DOM. Only observe their foreground texture.
  visibleImage?: (url: string) => HTMLImageElement | undefined;
}

export interface ReaderConnection {
  effectiveType?: string;
  saveData?: boolean;
  rtt?: number;
}

export function displayStripImage(cloud: boolean, index: number, current: number, ready: boolean) {
  // Reserving the scroll geometry must not start any offscreen cloud reads.
  return !cloud || index === current || ready;
}

export function drivePageUrls(prefix: string, total: number) {
  if (!Number.isSafeInteger(total) || total < 1 || total > 100_000) throw new Error('115 页数无效');
  return Array.from({ length: total }, (_, index) => prefix + index);
}

type Target = { url: string; page: number };
type WarmPage = (page: number, signal: AbortSignal) => Promise<Response | false>;

export class ReadingPace {
  private last?: { first: number; at: number };
  private turnMs = 1800;
  private loadMs = 0;
  private quietUntil = 0;

  turn(first: number, step: number, now: number) {
    const last = this.last;
    if (last?.first === first) return Math.max(0, this.quietUntil - now);
    this.last = { first, at: now };
    if (!last) return 0;
    const elapsed = now - last.at;
    // Don't interpret dragging the scrubber as a very fast reading speed.
    if (Math.abs(first - last.first) > step || elapsed < 180) {
      this.quietUntil = now + 220;
      return 220;
    }
    this.turnMs = 0.5 * this.turnMs + 0.5 * Math.min(8000, elapsed);
    return 0;
  }

  loaded(ms: number) {
    if (ms < 20) return; // memory hit, not a measure of the link
    const sample = Math.min(8000, ms);
    this.loadMs = this.loadMs ? 0.6 * this.loadMs + 0.4 * sample : sample;
  }

  range(setting: number, step: number, cloud: boolean, network?: ReaderConnection) {
    if (!Number.isFinite(setting) || setting < 1) return 0;
    const max = Math.min(Math.floor(setting), cloud ? 6 : 20);
    if (network?.saveData || network?.effectiveType === "slow-2g" || network?.effectiveType === "2g") return 1;
    if (network?.effectiveType === "3g") return Math.min(2, max);
    if (!cloud) return max;
    const latency = this.loadMs || Math.max(1000, network?.rtt || 0);
    // A next spread plus enough lead to hide recent warm + transfer + decode time.
    const groups = 1 + Math.ceil((2 * latency) / this.turnMs);
    return Math.min(max, groups * step);
  }
}

export function preloadPlan(
  pages: string[], current: number, range: number, comicId: string | undefined,
  physical: number, total: number, options: PreloadOptions, pace: ReadingPace,
  now: number, network?: ReaderConnection,
) {
  const double = options.mode === "double";
  const cover = !!options.coverAlone;
  const first = double ? spreadStart(current, cover) : current;
  const next = Math.min(pages.length, double ? adjacentReaderPage("double", first, 1, cover) : first + 1);
  const step = double ? 2 : 1;
  const cloud = !!comicId?.startsWith("c115_");
  const delay = pace.turn(physical + first - current, step, now);
  const count = pace.range(range, step, cloud, network);
  const visible = pages.slice(first, next).filter(Boolean);
  const seen = new Set(visible);
  const targets: Target[] = [];
  const start = physical + next - current;
  if (pages[current] && count > 0) {
    for (let i = next; i < Math.min(next + count, pages.length); i++) {
      const url = pages[i];
      const page = physical + i - current;
      if (!url || page < 0 || page >= total) break;
      // A continuous strip may contain a different file, or skip a chapter.
      // Never turn a hint about one file into a foreground GET for another.
      const match = /\/api\/comics\/([^/]+)\/page\/(\d+)(?:[?#]|$)/.exec(url);
      if (match && (cloud || match[1].startsWith("c115_")) && (match[1] !== comicId || Number(match[2]) !== page)) break;
      if (!seen.has(url)) targets.push({ url, page });
      seen.add(url);
    }
    if (!cloud && !network?.saveData && count > 1) {
      for (let i = first - 1; i >= Math.max(0, first - 2); i--) {
        const url = pages[i];
        if (url && !seen.has(url) && !url.includes("/api/comics/c115_")) targets.push({ url, page: physical + i - current });
        seen.add(url);
      }
    }
  }
  return { visible, targets, start, delay, cloud };
}

type Entry = {
  controller: AbortController;
  image?: HTMLImageElement;
  objectUrl?: string;
  ready: boolean;
  warming: boolean;
};

// One per mounted reader/user, not a process-wide URL cache. Keep decoded images
// strongly referenced only for this window, including the spread now on screen.
export class ReaderPreloads {
  readonly pace = new ReadingPace();
  private entries = new Map<string, Entry>();
  private pending: Target[] = [];
  private visible = new Set<string>();
  private warm?: WarmPage;
  private following?: ReaderPreloads;

  constructor(following?: ReaderPreloads) {
    this.following = following;
  }

  ready(url: string): HTMLImageElement | undefined {
    const entry = this.entries.get(url);
    return entry?.ready ? entry.image : this.following?.ready(url);
  }

  source(url: string): string {
    return this.entries.get(url)?.objectUrl ?? this.following?.ready(url)?.src ?? url;
  }

  private adopt(url: string) {
    const staged = this.following?.entries.get(url);
    if (!staged?.objectUrl || !staged.ready || this.entries.has(url)) return;
    this.following?.entries.delete(url);
    this.entries.set(url, staged);
  }

  async stage(url: string, page: number, warm: WarmPage, signal: AbortSignal) {
    if (signal.aborted || this.entries.has(url)) return false;
    const entry: Entry = { controller: new AbortController(), ready: false, warming: true };
    this.entries.set(url, entry);
    const discard = () => { if (this.entries.get(url) === entry && !entry.ready) this.forget(url); };
    signal.addEventListener('abort', discard, { once: true });
    try {
      await this.load(url, page, entry, warm);
      if (entry.image && !entry.ready) await entry.image.decode?.().catch(() => {});
      return !entry.controller.signal.aborted && !!entry.image;
    } finally {
      signal.removeEventListener('abort', discard);
    }
  }

  // The canvas takes ownership of the image and any object URL.
  takeForCanvas(url: string) {
    this.visible.add(url);
    this.adopt(url);
    const entry = this.entries.get(url);
    if (!entry?.image) return;
    this.entries.delete(url);
    entry.controller.abort();
    entry.image.onload = entry.image.onerror = null;
    return entry.image;
  }

  forget(url: string) {
    const entry = this.entries.get(url);
    if (!entry) return;
    this.entries.delete(url);
    entry.controller.abort();
    if (entry.objectUrl) URL.revokeObjectURL(entry.objectUrl);
    if (entry.image) {
      entry.image.onload = entry.image.onerror = null;
      if (!entry.image.complete) entry.image.removeAttribute("src");
    }
  }

  // Pause before the foreground loads. Promote overlapping work instead of
  // aborting and restarting the same page on every turn.
  retain(visible: string[], targets: Target[], seeking = false) {
    this.pending = [];
    this.visible = new Set(visible);
    for (const url of visible) this.adopt(url);
    for (const { url } of targets) this.adopt(url);
    const keep = new Set(targets.map(t => t.url));
    for (const [url, entry] of this.entries) {
      if (this.visible.has(url)) continue;
      if (!keep.has(url) || (seeking && !entry.ready)) this.forget(url);
    }
  }

  start(targets: Target[], warm?: WarmPage) {
    this.warm = warm;
    this.pending = targets.filter(t => !this.entries.has(t.url));
    this.pump();
  }

  private pump() {
    // Pipeline one cold 115 page with the preceding browser transfer. Never
    // start a second cloud fill, or more than two image/decode jobs at once.
    let running = 0;
    for (const entry of this.entries.values()) {
      if (entry.warming) return;
      if (!entry.ready) running++;
    }
    while (running < 2 && this.pending.length) {
      const { url, page } = this.pending.shift()!;
      if (this.entries.has(url) || this.visible.has(url)) continue;
      const entry: Entry = { controller: new AbortController(), ready: false, warming: !!this.warm };
      this.entries.set(url, entry);
      running++;
      void this.load(url, page, entry, this.warm);
      if (entry.warming) return;
    }
  }

  private async load(url: string, page: number, entry: Entry, warm?: WarmPage) {
    const { signal } = entry.controller;
    const started = performance.now();
    const finish = (success: boolean) => {
      if (signal.aborted) return;
      if (success) {
        entry.ready = true;
        this.pace.loaded(performance.now() - started);
      } else {
        this.forget(url); // retry on a later window, never spin on a failed URL
      }
      this.pump();
    };
    if (warm) {
      const response = await warm(page, signal).catch(() => false as const);
      if (signal.aborted) return;
      entry.warming = false;
      if (!response || this.visible.has(url)) {
        if (!response) this.pending = [];
        finish(false);
        return;
      }
      // Headers mean the NAS released its cold-read slot. Overlap the next fill with transfer.
      this.pump();
      const data = await response.blob().catch(() => null);
      if (signal.aborted) return;
      if (!data?.size || data.size > 64 * 1024 * 1024 || this.visible.has(url)) {
        finish(false);
        return;
      }
      entry.objectUrl = URL.createObjectURL(data);
    }
    const img = new Image();
    entry.image = img;
    img.decoding = "async";
    img.fetchPriority = "low";
    img.onerror = () => finish(false);
    img.onload = async () => {
      img.onload = img.onerror = null;
      try {
        await img.decode?.();
        finish(img.complete && img.naturalWidth > 0);
      } catch {
        finish(false);
      }
    };
    img.src = entry.objectUrl ?? url;
  }
}
