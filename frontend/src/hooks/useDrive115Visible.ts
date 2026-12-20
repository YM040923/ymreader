import { useEffect, useRef } from "react";
import { apiPath } from "@/lib/base-path";

export function driveCoverId(url?: string) {
  return url?.match(/\/api\/comics\/(c115_[a-zA-Z0-9_-]+)\/thumbnail(?:\?|$)/)?.[1];
}

// Visibility only reorders an existing task. Never fetch cloud pages from here.
export function useDrive115Visible(scope: string, refresh: () => Promise<void>) {
  const latest = useRef(refresh);
  useEffect(() => { latest.current = refresh; }, [refresh]);
  useEffect(() => {
    if (!scope) return;
    const controller = new AbortController();
    let timer = 0;
    let running = false;
    let busy = false;
    let queued = false;
    const known = new Map<string, string>();
    function schedule(ms: number) {
      window.clearTimeout(timer);
      if (!controller.signal.aborted && !document.hidden) timer = window.setTimeout(check, ms);
    }
    async function check() {
      if (busy) { queued = true; return; }
      if (document.hidden || controller.signal.aborted) return;
      const visible = new Map<string, string>();
      for (const node of document.querySelectorAll<HTMLElement>("[data-drive115]")) {
        const id = node.dataset.drive115;
        if (!id || visible.has(id)) continue;
        const rect = node.getBoundingClientRect();
        if (!rect.width || rect.bottom <= 0 || rect.top >= innerHeight || rect.right <= 0 || rect.left >= innerWidth) continue;
        visible.set(id, node.dataset.coverUrl || "");
        if (visible.size === 64) break;
      }
      if (!visible.size) return;
      busy = true;
      try {
        const response = await fetch(apiPath("/api/drive115/visible"), {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ ids: [...visible.keys()] }), signal: controller.signal, cache: "no-store",
        });
        if (!response.ok) return;
        const state: { active: boolean; covers: Record<string, string>; indexed: string[]; chapterCovers?: number } = await response.json();
        if (controller.signal.aborted) return;
        let changed = running && !state.active;
        running = state.active;
        for (const [id, url] of visible) {
          const cover = state.covers[id] || "";
          const token = `${cover}:${state.indexed.includes(id)}:${state.chapterCovers ?? 0}`;
          if (known.has(id) ? known.get(id) !== token : cover && !url.includes("?chapter=") && apiPath(url) !== cover) changed = true;
          known.set(id, token);
        }
        if (changed) await latest.current();
        if (running) schedule(4000);
      } catch { /* Keep the current shelf usable if the local hint fails. */ }
      finally {
        busy = false;
        if (queued) { queued = false; schedule(300); }
      }
    }
    const onScroll = () => schedule(350);
    const resume = () => schedule(150);
    resume();
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onScroll);
    document.addEventListener("visibilitychange", resume);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onScroll);
      document.removeEventListener("visibilitychange", resume);
    };
  }, [scope]);
}
