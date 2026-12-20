"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { fetchWorks } from "@/api/works";
import { LIBRARY_ACCESS_CHANGED_EVENT } from "@/hooks/useComicList";
import { useAuth } from "@/lib/auth-context";
import { getBasePath } from "@/lib/base-path";
import type { Work, WorkListResponse, WorkQueryOptions } from "@/types/work";
import { buildWorkQuery } from "@/lib/work-model";

const cache = new Map<string, { data: WorkListResponse; timestamp: number }>();
const CACHE_TTL = 30_000;

export function invalidateWorksCache() {
  cache.clear();
}

export function useWorks(options: WorkQueryOptions = {}, enabled = true) {
  const { user, loading: signingIn } = useAuth();
  const page = options.page ?? 1;
  const scope = enabled && user && !signingIn
    ? JSON.stringify([getBasePath(), user.id, user.role, buildWorkQuery({ ...options, page: undefined })]) : "";
  const key = scope ? JSON.stringify([scope, page, options.cursor]) : "";
  const lastPage = useRef("");
  const [result, setResult] = useState<{ key: string; data?: WorkListResponse; error?: string; fetching: boolean }>();
  const controller = useRef<AbortController | null>(null);
  const activeKey = useRef("");

  const pending = useRef(false);
  const load = useCallback(async (force = false, quiet = false) => {
    if (!key || activeKey.current !== key || (quiet && pending.current)) return;
    pending.current = true;
    controller.current?.abort();
    const request = new AbortController();
    controller.current = request;
    const cached = cache.get(key);
    const data = !force && cached && Date.now() - cached.timestamp < CACHE_TTL ? cached.data : undefined;
    if (!quiet) setResult(prev => ({ key, data: data ?? (prev?.key === key ? prev.data : undefined), fetching: true }));
    try {
      // Keep page in the request for jumps, older servers and expired cursors.
      const previousKey = JSON.stringify([scope, page - 1, undefined]);
      const previous = !force && page > 1 && lastPage.current === previousKey ? cache.get(previousKey) : undefined;
      const cursor = options.cursor ?? (previous && previous.data.page === page - 1 &&
        Date.now() - previous.timestamp < CACHE_TTL ? previous.data.nextCursor : undefined);
      const response = await fetchWorks({ ...options, cursor }, request.signal);
      if (request.signal.aborted) return;
      lastPage.current = key;
      if (cache.size >= 20) {
        const oldest = cache.keys().next().value;
        if (oldest !== undefined) cache.delete(oldest);
      }
      cache.set(key, { data: response, timestamp: Date.now() });
      setResult({ key, data: response, fetching: false });
    } catch (reason) {
      if (request.signal.aborted || quiet) return;
      const error = reason instanceof Error ? reason.message : "作品加载失败";
      setResult({ key, error, fetching: false });
    } finally {
      if (controller.current === request) pending.current = false;
    }
  }, [key]);

  useEffect(() => {
    activeKey.current = key;
    if (!key) {
      setResult(undefined);
      return;
    }
    void load();
    const refresh = () => {
      invalidateWorksCache();
      setResult(undefined);
      void load(true);
    };
    window.addEventListener(LIBRARY_ACCESS_CHANGED_EVENT, refresh);
    return () => {
      activeKey.current = "";
      controller.current?.abort();
      window.removeEventListener(LIBRARY_ACCESS_CHANGED_EVENT, refresh);
    };
  }, [key, load]);

  const refetch = useCallback(async () => {
    invalidateWorksCache();
    await load(true);
  }, [load]);
  const setWorks = useCallback((update: Work[] | ((previous: Work[]) => Work[])) => {
    setResult(prev => {
      if (!prev?.data || prev.key !== key) return prev;
      const works = typeof update === "function" ? update(prev.data.works) : update;
      return { ...prev, data: { ...prev.data, works } };
    });
  }, [key]);
  const current = result?.key === key ? result : undefined;
  return {
    works: current?.data?.works ?? [], setWorks, refetch,
    refreshVisible: () => load(true, true),
    loading: enabled && !current?.data && !current?.error,
    fetching: Boolean(key && (!current || current.fetching)), error: current?.error ?? null,
    total: current?.data?.total ?? 0, totalPages: current?.data?.totalPages ?? 1,
    page: current?.data?.page,
  };
}
