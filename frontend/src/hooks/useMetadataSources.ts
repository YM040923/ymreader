"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { apiPath } from "@/lib/base-path";
import { fetchMetadataSources, METADATA_SOURCES_CHANGED, type MetadataSource } from "@/api/libraries";
import { manualMetadataSources } from "@/lib/metadata-query";

export async function loadManualSources(libraryId: string | undefined, novel: boolean, signal?: AbortSignal) {
  const prefs = novel ? undefined : await fetchMetadataSources(signal).catch(() => undefined);
  return manualMetadataSources(novel, prefs, libraryId);
}

export function useMetadataSources(libraryId: string | undefined, novel: boolean, targetId: string) {
  const [sources, setSources] = useState<MetadataSource[] | null>(null);
  const temporary = useRef(new Map<string, boolean>());

  useEffect(() => {
    temporary.current.clear();
    let pending: AbortController;
    function reload(event?: Event) {
      const scope = (event as CustomEvent<string> | undefined)?.detail;
      if (scope && scope !== libraryId) return;
      pending?.abort();
      const controller = new AbortController();
      pending = controller;
      setSources(null);
      void loadManualSources(libraryId, novel, controller.signal).then(items => {
        if (controller.signal.aborted) return;
        // 同页保存设置时更新顺序和初选，但保留本次明确改过的开关。
        setSources(items.map(({ id, enabled }) => ({ id, enabled: temporary.current.get(id) ?? enabled })));
      });
    }
    reload();
    if (!novel) window.addEventListener(METADATA_SOURCES_CHANGED, reload);
    return () => {
      pending.abort();
      window.removeEventListener(METADATA_SOURCES_CHANGED, reload);
    };
  }, [libraryId, novel, targetId]);

  // 按显示顺序取勾选项，取消后再勾选也不会改变优先级。
  const enabledSources = sources?.filter(source => source.enabled).map(source => source.id) ?? [];
  const toggleSource = (id: string) => {
    const source = sources?.find(item => item.id === id);
    if (!source) return;
    const enabled = !source.enabled;
    temporary.current.set(id, enabled);
    setSources(current => current?.map(item => item.id === id ? { id, enabled } : item) ?? null);
  };
  return { sources, enabledSources, toggleSource };
}

// “从平台获取”没有独立的选源框，使用当前书库的手动初选，按匹配顺序尝试封面。
export function usePlatformCoverSearch(targetId: string, libraryId: string | undefined, novel: boolean, lang: string) {
  const request = useRef<AbortController | null>(null);
  useEffect(() => () => request.current?.abort(), [targetId, libraryId, novel, lang]);

  return useCallback(async (title: string, save: (url: string) => Promise<Response>) => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    const { signal } = controller;
    try {
      const choices = await loadManualSources(libraryId, novel, signal);
      if (signal.aborted) return false;
      const sources = choices.filter(source => source.enabled).map(source => source.id);
      if (!sources.length) throw new Error("未启用数据源，请在手动搜索中选择");
      const params = new URLSearchParams({ q: title, sources: sources.join(","), lang, contentType: novel ? "novel" : "comic", matchedOnly: "1" });
      const res = await fetch(apiPath(`/api/metadata/search?${params}`), { signal });
      if (!res.ok) throw new Error("在线封面搜索失败");
      const { results } = await res.json();
      for (const result of results || []) {
        if (signal.aborted) return false;
        if (result.coverUrl && (await save(result.coverUrl)).ok) return !signal.aborted;
      }
      throw new Error("未取得在线封面");
    } catch (err) {
      if (signal.aborted) return false;
      throw err;
    }
  }, [libraryId, novel, lang]);
}
