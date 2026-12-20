"use client";

import { apiPath } from "@/lib/base-path";
import { useRef, useState, useCallback, useMemo } from "react";
import { ChevronDown, Languages, Search, X } from "lucide-react";
import { useTranslation, useLocale } from "@/lib/i18n";

interface TagFilterProps {
  allTags: string[];
  selectedTags: string[];
  untagged: boolean;
  onTagToggle: (tag: string) => void;
  onUntaggedToggle: () => void;
  onClearAll: () => void;
  onTagsTranslated?: () => void;
}

const FOLD_THRESHOLD = 10;

export default function TagFilter({
  allTags,
  selectedTags,
  untagged,
  onTagToggle,
  onUntaggedToggle,
  onClearAll,
  onTagsTranslated,
}: TagFilterProps) {
  const t = useTranslation();
  const { locale } = useLocale();
  const [translating, setTranslating] = useState(false);
  const [collapsed, setCollapsed] = useState(true);
  const [input, setInput] = useState("");
  const [query, setQuery] = useState("");
  const composing = useRef(false);
  const searchRef = useRef<HTMLInputElement>(null);
  const searchLabel = locale === "en" ? "Search tags" : "搜索标签";
  const updateSearch = (value: string) => {
    setInput(value);
    if (!composing.current) setQuery(value.trim().toLowerCase());
  };
  const clearSearch = () => {
    updateSearch("");
    searchRef.current?.focus();
  };

  // 搜索只临时展开候选项，清空搜索后恢复原来的展开状态。
  const canFold = allTags.length > FOLD_THRESHOLD;
  const folded = canFold && collapsed && !query;
  const selected = useMemo(() => new Set(selectedTags), [selectedTags]);
  const matches = useMemo(() => query
    ? allTags.filter(tag => tag.toLowerCase().includes(query))
    : allTags, [allTags, query]);
  const visibleTags = useMemo(() => folded
    ? [...selected]
    : [...selected, ...matches.filter(tag => !selected.has(tag))], [folded, selected, matches]);

  const handleTranslate = useCallback(async () => {
    if (translating) return;
    setTranslating(true);
    try {
      const res = await fetch(apiPath("/api/tags/translate"), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ targetLang: locale }),
      });
      if (res.ok) {
        const data = await res.json();
        if (data.success) {
          // 重命名不影响“无标签”筛选。
          if (data.renamed > 0 && selectedTags.length > 0) onClearAll();
          onTagsTranslated?.();
        }
      }
    } catch {
      // ignore
    } finally {
      setTranslating(false);
    }
  }, [translating, locale, selectedTags.length, onClearAll, onTagsTranslated]);

  return (
    <div className="library-filters" role="group" aria-label={t.tagFilter.label}>
      <div className="shelf-tag-tools">
        <strong>{t.tagFilter.label}</strong>
        {allTags.length > 0 && <>
          <div className="shelf-tag-search">
            <Search aria-hidden="true" />
            <input
              ref={searchRef}
              type="text"
              role="searchbox"
              aria-label={searchLabel}
              aria-controls="shelf-tag-options"
              placeholder={searchLabel}
              value={input}
              onCompositionStart={() => { composing.current = true; }}
              onCompositionEnd={(event) => {
                composing.current = false;
                updateSearch(event.currentTarget.value);
              }}
              onChange={(event) => updateSearch(event.target.value)}
              onKeyDown={(event) => {
                const inComposition = composing.current || event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229;
                if (!inComposition && event.key === "Escape" && !input) return;
                event.stopPropagation();
                if (inComposition) return;
                if (event.key === "Enter") event.preventDefault();
                if (event.key === "Escape") clearSearch();
              }}
            />
            {input && (
              <button type="button" aria-label={locale === "en" ? "Clear tag search" : "清空标签搜索"} onClick={clearSearch}>
                <X aria-hidden="true" />
              </button>
            )}
          </div>
          <div className="shelf-tag-actions">
            <button type="button" onClick={handleTranslate} disabled={translating} aria-busy={translating}>
              <Languages aria-hidden="true" />
              {translating ? t.tagFilter.translating : t.tagFilter.translate}
            </button>
            {canFold && (
              <button
                type="button"
                aria-expanded={!folded}
                aria-controls="shelf-tag-options"
                onClick={() => {
                  if (query) updateSearch("");
                  setCollapsed(!folded);
                }}
              >
                {folded ? `${locale === "en" ? "Expand" : "展开"} (${allTags.length})` : t.common.collapse}
                <ChevronDown aria-hidden="true" />
              </button>
            )}
          </div>
        </>}
      </div>
      <div id="shelf-tag-options" className="shelf-tag-options">
        <button type="button" aria-pressed={!untagged && !selected.size} onClick={onClearAll}>{t.common.all}</button>
        <button type="button" aria-pressed={untagged} onClick={onUntaggedToggle}>
          {locale === "en" ? "Untagged" : "无标签"}
        </button>
        {visibleTags.map(tag => (
          <button type="button" key={tag} aria-pressed={selected.has(tag)} onClick={() => onTagToggle(tag)}>
            {tag}{selected.has(tag) && <X aria-hidden="true" />}
          </button>
        ))}
        {!allTags.length && !selected.size && <span role="status">{t.tagFilter.empty}</span>}
        {query && allTags.length > 0 && !matches.length && <span role="status">{t.common.noSearchResults}</span>}
      </div>
    </div>
  );
}
