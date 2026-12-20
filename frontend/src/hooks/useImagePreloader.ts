"use client";

import { createContext, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { apiPath } from "@/lib/base-path";
import { useAuth } from "@/lib/auth-context";
import { preloadPlan, ReaderPreloads, type PreloadOptions, type ReaderConnection } from "@/lib/reader/imagePreload";

export const SpreadReady = createContext<(() => void) | undefined>(undefined);
export const NextSpread = createContext<ReaderPreloads | undefined>(undefined);

async function triggerWarmup(
  comicId: string, sessionId: string, startPage: number, count: number,
  signal: AbortSignal,
): Promise<boolean> {
  const response = await fetch(apiPath(`/api/comics/${comicId}/warmup`), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ sessionId, startPage, count }),
    signal,
  });
  if (!response.ok) return false;
  const data = await response.json();
  return data.sessionActive === true;
}

async function warmImage(comicId: string, sessionId: string, startPage: number, signal: AbortSignal) {
  const response = await fetch(apiPath(`/api/comics/${comicId}/warmup`), {
    method: 'POST', signal,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ sessionId, startPage, count: 1, drive115: true, image: true }),
  });
  return response.status === 200 && response.headers.get('Content-Type')?.startsWith('image/') ? response : false;
}

function triggerWarmupDone(comicId: string, sessionId: string) {
  const body = JSON.stringify({ sessionId });
  if (navigator.sendBeacon?.(apiPath(`/api/comics/${comicId}/warmup-done`), new Blob([body], { type: "application/json" }))) return;
  fetch(apiPath(`/api/comics/${comicId}/warmup-done`), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body,
    keepalive: true,
  }).catch(() => {});
}

export async function prefetchFirstSpread(comicId: string, start: number, urls: string[], signal: AbortSignal, staged: ReaderPreloads) {
  if (!urls.length || document.hidden || signal.aborted) return;
  const cloud = comicId.startsWith('c115_');
  const id = crypto.randomUUID?.() ?? `next-${Date.now()}-${Math.random().toString(36).slice(2)}`;
  const held: HTMLImageElement[] = [];
  const release = () => {
    for (const image of held) if (!image.complete) image.removeAttribute('src');
    held.length = 0;
  };
  signal.addEventListener('abort', release, { once: true });
  try {
    if (cloud && !await triggerWarmup(comicId, id, start, -1, signal)) return;
    for (const [index, url] of urls.entries()) {
      if (signal.aborted || document.hidden) return;
      if (mountedImage(url)) continue;
      if (cloud) {
        if (staged.ready(url)) continue;
        const ok = await staged.stage(url, start + index, (page, s) => warmImage(comicId, id, page, s), signal);
        if (!ok) return;
        continue;
      }
      const image = new Image();
      image.fetchPriority = 'low';
      image.decoding = 'async';
      held.push(image);
      image.src = url;
      void image.decode?.().catch(() => {});
    }
  } finally {
    if (cloud) triggerWarmupDone(comicId, id);
  }
}

interface ReaderSession {
  queue: ReaderPreloads;
  id: string;
  controller: AbortController;
  lease: Promise<boolean>;
  bucket?: number;
}

function mountedImage(url: string) {
  const key = CSS.escape(url);
  return document.querySelector<HTMLImageElement>(`.reader-shell img:is([src="${key}"],[data-reader-url="${key}"])`);
}

/** Indices are relative to pages; physicalPage always identifies currentPage,
 * including the second leaf of a spread or a page in a continuous strip. */
export function useImagePreloader(
  pages: string[],
  currentPage: number,
  range: number = 5,
  comicId?: string,
  physicalPage = currentPage,
  physicalTotal = pages.length,
  { mode, coverAlone, visibleImage }: PreloadOptions = {},
) {
  const uid = useAuth().user?.id;
  const onSpreadReady = useContext(SpreadReady);
  const following = useContext(NextSpread);
  const queue = useMemo(() => new ReaderPreloads(following), [comicId, uid, following]);
  const [session, setSession] = useState<ReaderSession>();
  const pageRef = useRef(physicalPage);
  pageRef.current = physicalPage;
  const hasPages = pages.length > 0;

  useEffect(() => {
    if (!hasPages) return;
    let active: ReaderSession | undefined;
    let heartbeat: ReturnType<typeof setInterval> | undefined;
    const stop = () => {
      clearInterval(heartbeat);
      active?.controller.abort();
      queue.retain([], []);
      if (comicId && active) triggerWarmupDone(comicId, active.id);
      active = undefined;
    };
    const start = () => {
      if (document.hidden || active) return;
      const id = crypto.randomUUID?.() ?? `web-${Date.now()}-${Math.random().toString(36).slice(2)}`;
      const controller = new AbortController();
      const reader = { queue, id, controller, lease: Promise.resolve(false) };
      if (comicId) {
        const renew = () => {
          reader.lease = triggerWarmup(comicId, id, pageRef.current, -1, controller.signal).catch(() => false);
        };
        renew(); // A zero setting still protects an active reader from scans.
        heartbeat = setInterval(renew, 30_000);
      }
      active = reader;
      setSession(reader);
    };
    const visibilityChanged = () => document.hidden ? stop() : start();
    start();
    document.addEventListener("visibilitychange", visibilityChanged);
    window.addEventListener("pagehide", stop);
    window.addEventListener("pageshow", start);
    return () => {
      stop();
      document.removeEventListener("visibilitychange", visibilityChanged);
      window.removeEventListener("pagehide", stop);
      window.removeEventListener("pageshow", start);
    };
  }, [queue, comicId, hasPages]);

  useLayoutEffect(() => {
    if (!session || session.queue !== queue || session.controller.signal.aborted) return;
    if (!pages[currentPage] || !(range > 0)) {
      queue.retain([], []);
      return;
    }
    const now = performance.now();
    const network = (navigator as Navigator & { connection?: ReaderConnection }).connection;
    const plan = preloadPlan(pages, currentPage, range, comicId, physicalPage, physicalTotal,
      { mode, coverAlone }, queue.pace, now, network);
    const visible = [...plan.visible];
    if (plan.cloud && (mode === 'webtoon' || mode === 'strip')) {
      document.querySelectorAll<HTMLImageElement>('.reader-shell img[data-reader-url]').forEach(img => {
        if (img.dataset.readerUrl && !visible.includes(img.dataset.readerUrl)) visible.push(img.dataset.readerUrl);
      });
    }
    queue.retain(visible, plan.targets, plan.delay > 0);
    const waiting = new AbortController();
    const { signal } = waiting;
    const cancel = () => waiting.abort();
    session.controller.signal.addEventListener("abort", cancel, { once: true });
    const whenVisible = () => {
      if (signal.aborted || document.hidden) return;
      // Do not compete with the visible page(s), including a retried element.
      for (const url of plan.visible) {
        const img = visibleImage ? visibleImage(url) : mountedImage(url);
        if (!img?.complete || !img.naturalWidth) return;
      }
      waiting.abort();
      if (plan.cloud) onSpreadReady?.();
      if (!plan.delay) queue.pace.loaded(performance.now() - now);
      const targets = plan.targets.filter(({ url }) => {
        const img = mountedImage(url);
        return !img || (!img.complete && img.loading === "lazy" && !img.currentSrc);
      });
      if (plan.cloud && comicId) {
        queue.start(targets, async (page, taskSignal) => {
          if (!await session.lease || taskSignal.aborted || document.hidden) return false;
          return warmImage(comicId, session.id, page, taskSignal);
        });
      } else {
        queue.start(targets);
        const bucket = Math.floor((plan.start - 1) / 4);
        if (comicId && plan.start >= 0 && plan.start < physicalTotal && session.bucket !== bucket) {
          session.bucket = bucket;
          triggerWarmup(comicId, session.id, plan.start, Math.min(8, physicalTotal - plan.start), session.controller.signal)
            .catch(() => false).then(ok => {
              if (!ok && session.bucket === bucket) session.bucket = undefined;
            });
        }
      }
    };
    const timer = setTimeout(() => {
      if (signal.aborted) return;
      if (visibleImage) {
        for (const url of plan.visible) visibleImage(url)?.addEventListener("load", whenVisible, { signal });
      } else {
        document.addEventListener("load", whenVisible, { capture: true, signal });
      }
      whenVisible();
    }, plan.delay);
    return () => {
      clearTimeout(timer);
      waiting.abort();
      session.controller.signal.removeEventListener("abort", cancel);
    };
  }, [pages, currentPage, physicalPage, physicalTotal, range, comicId, mode, coverAlone, visibleImage, queue, session, onSpreadReady]);

  return queue;
}

/** Key status and retries by URL, not by the previous spread's left/right slot. */
export function useReaderImage(url: string | null, queue: ReaderPreloads) {
  const ref = useRef<HTMLImageElement>(null);
  const [status, setStatus] = useState({ url, retry: 0, loaded: false, error: false });
  const current = status.url === url ? status : { url, retry: 0, loaded: false, error: false };
  const retry = current.retry;
  useLayoutEffect(() => {
    const img = ref.current;
    setStatus({ url, retry, loaded: !!img?.complete && img.naturalWidth > 0, error: false });
  }, [url, retry]);
  return {
    ref,
    src: url ? queue.source(url) : undefined,
    key: `${url}:${retry}`,
    loaded: current.loaded || (!!url && !current.error && !!queue.ready(url)),
    error: current.error,
    retryCount: retry,
    onLoad: () => setStatus({ url, retry, loaded: true, error: false }),
    onError: () => {
      if (url) queue.forget(url);
      setStatus({ url, retry, loaded: false, error: true });
    },
    retry: () => setStatus({ url, retry: retry + 1, loaded: false, error: false }),
  };
}
