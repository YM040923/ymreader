"use client";

import { apiPath } from "@/lib/base-path";
import React, { useCallback, useEffect, useRef, useState } from "react";
import { canOverwriteMetadata, metadataApplyWarning, metadataQuery, metadataSourceNames } from "@/lib/metadata-query";
import { useMetadataSources } from "@/hooks/useMetadataSources";
import type { MetadataSource } from "@/api/libraries";
import { useTranslation, useLocale } from "@/lib/i18n";
import { Search, Download, Check, Loader2, FileSearch, Filter } from "lucide-react";

interface MetadataResult {
  title?: string;
  author?: string;
  publisher?: string;
  year?: number;
  description?: string;
  language?: string;
  genre?: string;
  seriesName?: string;
  coverUrl?: string;
  source: string;
}

function isNovelFile(filename?: string): boolean {
  if (!filename) return false;
  const ext = filename.toLowerCase();
  return ext.endsWith(".txt") || ext.endsWith(".epub") || ext.endsWith(".mobi") || ext.endsWith(".azw3") || ext.endsWith(".html") || ext.endsWith(".htm");
}

const SOURCE_COLORS: Record<string, string> = {
  anilist: "bg-blue-500/15 text-blue-600 dark:text-blue-400",
  anilist_novel: "bg-blue-500/15 text-blue-600 dark:text-blue-400",
  bangumi: "bg-pink-500/15 text-pink-600 dark:text-pink-400",
  bangumi_novel: "bg-pink-500/15 text-pink-600 dark:text-pink-400",
  mangadex: "bg-orange-500/15 text-orange-600 dark:text-orange-400",
  mangaupdates: "bg-purple-500/15 text-purple-600 dark:text-purple-400",
  kitsu: "bg-amber-500/15 text-amber-600 dark:text-amber-400",
  tencent: "bg-sky-500/15 text-sky-600 dark:text-sky-400",
  bilibili: "bg-rose-500/15 text-rose-600 dark:text-rose-400",
  googlebooks: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400",
};

export function MetadataCoverPreview({ url, title }: { url: string; title?: string }) {
  const [failed, setFailed] = useState<string>();
  if (failed === url) {
    return <span className="h-16 w-12 shrink-0 rounded bg-card-hover pt-4 text-center text-xs leading-4 text-muted">封面预览<br />不可用</span>;
  }
  return <img
    referrerPolicy="no-referrer"
    src={url}
    alt={title || "封面"}
    className="w-12 h-16 object-cover rounded flex-shrink-0 bg-card-hover"
    onError={() => setFailed(url)}
  />;
}

interface SearchBoxProps {
  query: string;
  input: ReturnType<typeof metadataQuery>;
  isNovel: boolean;
  sources: MetadataSource[] | null;
  searching: boolean;
  disabled: boolean;
  onQuery: (value: string) => void;
  onSearch: () => void;
  onToggle: (id: string) => void;
  children?: React.ReactNode;
}

export function MetadataSearchBox({ query, input, isNovel, sources, searching, disabled, onQuery, onSearch, onToggle, children }: SearchBoxProps) {
  const t = useTranslation();
  const [showSources, setShowSources] = useState(false);
  const count = sources?.filter(source => source.enabled).length;
  const label = isNovel ? t.metadata?.searchPlaceholder || "搜索书名" : "书名或哔漫、腾讯动漫作品链接";
  const directName = input.direct ? metadataSourceNames[input.sources[0]] : "";
  const filterLabel = t.metadata?.selectSources || "选择数据源";
  const canSearch = sources && !searching && !disabled && !!query.trim() && (!!count || input.direct || !!input.error);
  const canFilter = !input.direct || /^\d+$/.test(query.trim());
  useEffect(() => {
    if (count === 0 || (input.error && input.query)) setShowSources(true);
  }, [count, input.error, input.query]);

  return <>
    {!isNovel && <div className="text-sm font-medium text-foreground">{input.direct ? `${directName} · ${input.query.split("/").pop()}` : label}</div>}
    <div className="flex flex-wrap gap-2">
      <div className="flex-1 min-w-0 relative">
        <Search className="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-muted" />
        <input
          type="text"
          value={query}
          disabled={disabled}
          onChange={event => onQuery(event.target.value)}
          onKeyDown={event => event.key === "Enter" && !event.nativeEvent.isComposing && canSearch && onSearch()}
          aria-label={label}
          placeholder={label}
          className="w-full pl-9 pr-3 py-2 bg-card border border-border rounded-lg text-sm text-foreground placeholder:text-muted focus:outline-none focus:border-accent"
        />
      </div>
      <div className="flex gap-1.5 shrink-0">
        <button type="button" onClick={onSearch} disabled={!canSearch}
          aria-label={input.direct ? `查询${directName}` : t.metadata?.search || "搜索"}
          className="px-2.5 sm:px-3 py-2 bg-[var(--ym-action)] text-[color:var(--ym-on-action)] rounded-lg text-sm hover:opacity-90 disabled:opacity-50 flex items-center gap-1.5">
          {searching || !sources ? <Loader2 className="w-4 h-4 animate-spin" /> : <Search className="w-4 h-4" />}
          <span className="hidden sm:inline">{t.metadata?.search || "搜索"}</span>
        </button>
        {canFilter && <button type="button"
          disabled={disabled || !sources}
          aria-expanded={showSources}
          aria-label={filterLabel}
          title={filterLabel}
          onClick={() => setShowSources(!showSources)}
          className={`px-2 py-2 rounded-lg text-sm flex items-center gap-1 transition-colors ${showSources
            ? "bg-[var(--ym-action)] text-[color:var(--ym-on-action)]"
            : "bg-card-hover text-foreground/70 hover:bg-surface"}`}>
          <Filter className="w-4 h-4" />{count}
        </button>}
        {children}
      </div>
    </div>
    {showSources && sources && canFilter && (
      <div role="group" aria-label={filterLabel} className="flex flex-wrap gap-1.5 p-2 bg-card border border-border rounded-lg">
        {sources.map(({ id, enabled }) => (
          <button type="button" key={id} disabled={disabled} aria-pressed={enabled} onClick={() => onToggle(id)}
            className={`min-h-8 px-2 py-1 rounded text-[13px] flex items-center gap-1 transition-colors ${enabled
              ? SOURCE_COLORS[id] || "bg-accent/20 text-accent" : "bg-card-hover text-muted"}`}>
            <Check aria-hidden="true" className={`h-3.5 w-3.5 ${enabled ? "" : "invisible"}`} />
            {metadataSourceNames[id] || (t.metadata?.sources as Record<string, string>)?.[id] || id}
          </button>
        ))}
      </div>
    )}
  </>;
}

interface Props {
  comicId: string;
  libraryId?: string;
  comicTitle: string;
  filename?: string;
  comicType?: string;
  entityType?: "work" | "comic";
  retry?: boolean;
  coverOnly?: boolean;
  onApplied?: (warning?: string) => void;
  onSuccess?: () => void;
}

export function MetadataSearch({ comicId, libraryId, comicTitle, filename, comicType, entityType = "comic", retry = false, coverOnly = false, onApplied, onSuccess }: Props) {
  const t = useTranslation();
  const { locale } = useLocale();
  const isNovel = comicType ? comicType === "novel" : isNovelFile(filename);
  const { sources, enabledSources, toggleSource } = useMetadataSources(libraryId, isNovel, comicId);
  const getSourceName = (id: string) => metadataSourceNames[id] || (t.metadata?.sources as Record<string, string>)?.[id] || id;
  const [query, setQuery] = useState(comicTitle);
  const [results, setResults] = useState<MetadataResult[]>([]);
  const [searching, setSearching] = useState(false);
  const [scanning, setScanning] = useState(false);
  const [applying, setApplying] = useState<number | null>(null);
  const [applied, setApplied] = useState<number | null>(null);
  const [error, setError] = useState("");
  const [skipCover, setSkipCover] = useState(false);
  const [overwrite, setOverwrite] = useState(false);
  const request = useRef<AbortController | null>(null);
  const input = metadataQuery(query, enabledSources, isNovel);
  const clearSearch = useCallback(() => {
    request.current?.abort();
    setSearching(false);
    setScanning(false);
    setResults([]);
    setApplied(null);
    setError("");
  }, []);
  useEffect(() => {
    setQuery(comicTitle);
    setOverwrite(false);
    setSkipCover(false);
  }, [comicId, comicTitle, entityType, libraryId, isNovel, coverOnly]);
  useEffect(() => {
    clearSearch();
    return () => request.current?.abort();
  }, [clearSearch, comicId, comicTitle, entityType, libraryId, isNovel, coverOnly, sources, locale]);

  const handleSearch = async (scan = false) => {
    if (!sources || searching || scanning || applying !== null) return;
    if (scan ? retry || coverOnly || input.direct || input.error : !query.trim()) return;
    clearSearch();
    const scanFile = scan && entityType === "comic";
    if (!scanFile && (input.error || !input.sources.length)) {
      setError(input.error || "请选择数据源");
      return;
    }
    const controller = new AbortController();
    request.current = controller;
    const { signal } = controller;
    const contentType = isNovel ? "novel" : "comic";
    const setBusy = scan ? setScanning : setSearching;
    setBusy(true);
    try {
      const params = new URLSearchParams({ q: input.query, sources: input.sources.join(","), lang: locale, contentType });
      const res = scan
        ? await fetch(apiPath(scanFile
            ? isNovel ? "/api/metadata/novel-scan" : "/api/metadata/scan"
            : `/api/works/${encodeURIComponent(comicId)}/scrape-metadata`), {
            method: "POST", signal,
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(scanFile ? { comicId, lang: locale, skipCover }
              : { query: input.query, sources: input.sources, lang: locale, contentType }),
          })
        : await fetch(apiPath(`/api/metadata/search?${params}`), { signal });
      const data = await res.json();
      if (signal.aborted) return;
      if (!res.ok) throw new Error(data.error || "搜索失败");
      if (scanFile) {
        if (data.status === "warning") {
          onApplied?.(data.message || "仅部分资料已保存");
        } else if (data.source && data.source !== "none" && data.status !== "skipped" && data.status !== "failed") {
          setApplied(-1);
          onApplied?.();
        } else {
          setError(data.message || (isNovel ? t.metadata?.noEpubMetadata || "未找到小说元数据" : t.metadata?.noComicInfo || "未找到 ComicInfo.xml"));
        }
        return;
      }
      const candidates: MetadataResult[] = data.results || [];
      const available = coverOnly ? candidates.filter(entry => entry.coverUrl?.trim()) : candidates;
      setResults(available);
      if (data.notice || !available.length) {
        setError(input.direct ? "未能读取作品，请检查链接或稍后重试" : data.notice || (coverOnly ? "没有可用的在线封面" : t.metadata?.noResults || "未找到结果"));
      }
    } catch (err) {
      if (!signal.aborted) setError(input.direct ? "暂时无法读取作品" : err instanceof Error ? err.message : "搜索失败");
    } finally {
      if (!signal.aborted) setBusy(false);
    }
  };

  const handleApply = async (index: number) => {
    const result = results[index];
    if (!result || applying !== null) return;
    const metadata = coverOnly ? { source: result.source, coverUrl: result.coverUrl } : result;
    const replace = !coverOnly && canOverwriteMetadata(overwrite, result.source);
    setApplying(index);
    setApplied(null);
    setError("");
    try {
      const res = entityType === "work"
        ? await fetch(apiPath(`/api/works/${encodeURIComponent(comicId)}/apply-metadata`), {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(coverOnly
              ? { metadata, fields: ["cover"] }
              : { metadata, applyAll: true, overwrite: replace, skipCover, syncTags: true }),
          })
        : await fetch(apiPath("/api/metadata/apply"), {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ comicId, metadata, lang: locale, overwrite: replace, skipCover }),
          });
      const warning = metadataApplyWarning(res.ok, await res.json());
      if (warning) {
        if (retry) setError(warning);
        onApplied?.(warning);
        return;
      }
      setApplied(index);
      onApplied?.();
      onSuccess?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : "应用失败");
    } finally {
      setApplying(null);
    }
  };

  return (
    <div className="space-y-3">
      <MetadataSearchBox query={query} input={input} isNovel={isNovel} sources={sources} searching={searching}
        disabled={applying !== null || scanning} onToggle={toggleSource} onSearch={() => handleSearch()}
        onQuery={value => { clearSearch(); setQuery(value); }}>
        {!retry && !coverOnly && !input.direct && !input.error && <button type="button"
          onClick={() => handleSearch(true)}
          disabled={!sources || scanning || searching || applying !== null || (entityType === "work" && !enabledSources.length)}
          className="px-2.5 sm:px-3 py-2 bg-card-hover text-foreground/70 rounded-lg text-sm hover:bg-surface disabled:opacity-50 flex items-center gap-1.5"
          title={isNovel ? t.metadata?.scanNovel || "刮削小说元数据" : t.metadata?.scanArchive || "扫描 ComicInfo.xml"}>
          {scanning ? <Loader2 className="w-4 h-4 animate-spin" /> : <FileSearch className="w-4 h-4" />}
        </button>}
      </MetadataSearchBox>

      {!coverOnly && (!retry || results.length > 0) && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm text-foreground">
          <label className="flex cursor-pointer select-none items-center gap-2">
            <input type="checkbox" checked={overwrite} disabled={applying !== null || scanning} onChange={event => {
              setOverwrite(event.target.checked);
              if (event.target.checked) setSkipCover(false);
            }} className="accent-[var(--ym-action)]" />
            覆盖现有数据（含手改和锁定内容）
          </label>
          <label className="flex cursor-pointer select-none items-center gap-2">
            <input type="checkbox" checked={skipCover} disabled={applying !== null || scanning} onChange={event => setSkipCover(event.target.checked)} className="accent-[var(--ym-action)]" />
            {t.metadata?.skipCover || "不替换书籍封面"}
          </label>
        </div>
      )}

      {error && <div role="alert" className="text-sm text-danger [overflow-wrap:anywhere]">{error}</div>}

      {applied === -1 && (
        <div className="text-sm text-green-400 flex items-center gap-1.5">
          <Check className="w-4 h-4" />
          {isNovel ? t.metadata?.appliedFromNovelScan || "已应用小说元数据" : t.metadata?.appliedFromArchive || "已应用 ComicInfo.xml"}
        </div>
      )}

      {results.length > 0 && (
        <div className="space-y-2 max-h-80 overflow-y-auto">
          {results.map((result, i) => (
            <div key={i} className="p-3 bg-card border border-border rounded-lg">
              <div className="flex items-start justify-between gap-2">
                {result.coverUrl && <MetadataCoverPreview url={result.coverUrl} title={result.title} />}
                <div className="flex-1 min-w-0">
                  <h4 className="text-sm font-semibold text-foreground [overflow-wrap:anywhere]">{result.title || "未知书名"}</h4>
                  <p className="mt-1 text-[13px] leading-5 text-foreground/80 [overflow-wrap:anywhere]">
                    {[result.author, result.year, result.publisher, result.language, !input.direct && getSourceName(result.source)].filter(Boolean).join(" · ")}
                  </p>
                  {result.description && <p className="mt-1 line-clamp-2 text-[13px] leading-5 text-muted [overflow-wrap:anywhere]">{result.description}</p>}
                  {result.genre && (
                    <div className="flex flex-wrap gap-1 mt-1">
                      {result.genre.split(",").slice(0, 5).map((g) => (
                        <span key={g} className="text-xs px-1.5 py-0.5 bg-card-hover rounded text-muted">
                          {g.trim()}
                        </span>
                      ))}
                    </div>
                  )}
                </div>
                <button
                  onClick={() => handleApply(i)}
                  disabled={applying !== null}
                  className={`min-h-9 flex-shrink-0 px-2.5 py-1.5 rounded-lg text-sm flex items-center gap-1 ${
                    applied === i
                      ? "bg-green-500/20 text-green-400"
                      : "bg-[var(--ym-action)] text-[color:var(--ym-on-action)] hover:opacity-90"
                  } disabled:opacity-50`}
                >
                  {applying === i ? (
                    <Loader2 className="w-3 h-3 animate-spin" />
                  ) : applied === i ? (
                    <Check className="w-3 h-3" />
                  ) : (
                    <Download className="w-3 h-3" />
                  )}
                  {applied === i
                    ? (t.metadata?.applied || "已应用")
                    : coverOnly ? "用此封面" : (t.metadata?.apply || "应用")}
                </button>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
