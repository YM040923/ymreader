import { useEffect, useState } from "react";
import { apiClient } from "@/lib/apiClient";
import type { ShelfFile } from "./shelf-model";

interface CatalogPage {
  files: ShelfFile[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
}

export function useShelfFiles(query: string) {
  const [result, setResult] = useState<{ query: string; data?: CatalogPage; error?: string }>();
  useEffect(() => {
    setResult(undefined);
    if (!query) return;
    const request = new AbortController();
    const { signal } = request;
    apiClient.get<CatalogPage>(`/catalog/files?${query}`, { signal })
      .then(data => { if (!signal.aborted) setResult({ query, data }); })
      .catch(() => { if (!signal.aborted) setResult({ query, error: "文件加载失败，请稍后重试" }); });
    return () => request.abort();
  }, [query]);
  const current = result?.query === query ? result : undefined;
  const refreshVisible = async () => {
    if (!current?.data) return;
    const data = await apiClient.get<CatalogPage>(`/catalog/files?${query}`);
    setResult(previous => previous === current ? { query, data } : previous);
  };
  return {
    refreshVisible,
    files: current?.data?.files ?? [], total: current?.data?.total ?? 0,
    totalPages: current?.data?.totalPages ?? 1, page: current?.data?.page,
    fetching: Boolean(query && !current), error: current?.error,
  };
}
