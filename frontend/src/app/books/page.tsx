"use client";

import { apiPath, getBasePath } from "@/lib/base-path";
import { useLocation } from "react-router-dom";
import { LIBRARY_ACCESS_CHANGED_EVENT } from "@/hooks/useComicList";
import ShelfFileCard from "./ShelfFileCard";
import { catalogQuery, fileBadge, positivePage, resolvedDirectory, restorePosition, shelfKey, shelfSource, type ShelfMode, type ShelfPosition } from "./shelf-model";
import { useShelfFiles } from "./useShelfFiles";
import { useDrive115Visible } from "@/hooks/useDrive115Visible";
import { useState, useMemo, useRef, useCallback, useEffect } from "react";
import { useRouter } from "next/navigation";
import Navbar from "@/components/Navbar";
import ComicCard, { type ShelfView } from "@/components/ComicCard";
import "@/components/library-book-card.css";
import DirectoryCard from "@/components/DirectoryCard";
import TagFilter from "@/components/TagFilter";
import { ShelfIcon } from "@/components/home/ShelfArt";
import BatchToolbar from "@/components/BatchToolbar";
import { useCategories } from "@/hooks/useComics";
import { Comic } from "@/types/comic";
import { useTranslation, useLocale } from "@/lib/i18n";
import { CheckCheck, Layers, LayoutGrid, Upload, BookOpen, Brain, Loader2, ChevronRight } from "lucide-react";
import DuplicateDetector from "@/components/DuplicateDetector";
import UploadDialog from "@/components/UploadDialog";
import { LibraryTabsBar } from "@/components/home/LibraryTabsBar";

import ComicContextMenu from "@/components/ComicContextMenu";
import ScrollReveal from "@/components/ScrollReveal";
import { useToast } from "@/components/Toast";
import { useAIStatus } from "@/hooks/useAIStatus";
import { useWorks } from "@/hooks/useWorks";
import { buildWorkDetailPath, getUnitEditions, getWorkComicIds, indexWorksByComicId, workToComic } from "@/lib/work-model";
import { shelfQuantity } from "@/lib/reader/workFolio";
import { batchWorkOperation, fetchAllWorks, fetchWorks, reorderWorks, scanBookshelf } from "@/api/works";
import type { Work } from "@/types/work";
import { fetchAccessibleLibraries, fetchLibraryDirectories, type Library, type LibraryDirectoryNode } from "@/api/libraries";
import { useAuth } from "@/lib/auth-context";

const DEFAULT_PAGE_SIZE = 24;

function unitDirectory(relativePath?: string): string {
  const normalized = (relativePath || "").replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
  const index = normalized.lastIndexOf("/");
  return index > 0 ? normalized.slice(0, index) : "";
}

/** Debounce hook: delays value updates to avoid rapid-fire API calls */
function useDebouncedValue<T>(value: T, delay: number): T {
  const [debouncedValue, setDebouncedValue] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setDebouncedValue(value), delay);
    return () => clearTimeout(timer);
  }, [value, delay]);
  return debouncedValue;
}

/** 安全读取 localStorage 中的字符串数组，损坏时 fallback 到 [] */
function readStringArrayFromLocalStorage(key: string): string[] {
  try {
    const raw = localStorage.getItem(key);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((item): item is string => typeof item === "string") : [];
  } catch {
    return [];
  }
}

function savedPosition(key: string): Partial<ShelfPosition> {
  try { return JSON.parse(localStorage.getItem(key) || "{}") || {}; }
  catch { return {}; }
}

export default function BooksPage() {
  const { user } = useAuth();
  const location = useLocation();
  if (!user) return null;
  const account = JSON.stringify([getBasePath(), user.id, user.role]);
  return <ShelfEntry key={`${account}:${location.key}`} account={account} />;
}

function ShelfEntry({ account }: { account: string }) {
  const [entry, setEntry] = useState<{ libraries: Library[]; size: number }>();
  const [failed, setFailed] = useState(false);
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    let cancelled = false;
    const refresh = () => { setEntry(undefined); setFailed(false); setRevision(v => v + 1); };
    window.addEventListener(LIBRARY_ACCESS_CHANGED_EVENT, refresh);
    Promise.all([
      fetchAccessibleLibraries(),
      fetch(apiPath("/api/site-settings")).then(r => r.json()).then(data => Number(data.pageSize) || DEFAULT_PAGE_SIZE).catch(() => DEFAULT_PAGE_SIZE),
    ]).then(([libraries, size]) => {
      if (!cancelled) setEntry({ libraries, size });
    }).catch(() => { if (!cancelled) setFailed(true); });
    return () => { cancelled = true; window.removeEventListener(LIBRARY_ACCESS_CHANGED_EVENT, refresh); };
  }, [revision]);
  if (!entry) return <div className="p-10 text-center text-sm text-muted">{failed ? <button onClick={() => { setFailed(false); setRevision(v => v + 1); }}>书库加载失败，点击重试</button> : "加载中…"}</div>;
  return <Shelf account={account} initialLibraries={entry.libraries} initialSize={entry.size} />;
}

function Shelf({ account, initialLibraries, initialSize }: { account: string; initialLibraries: Library[]; initialSize: number }) {
  const t = useTranslation();
  const router = useRouter();
  const { locale: rawLocale } = useLocale();
  const locale = rawLocale === "zh-CN" ? "zh" : "en";
  const toast = useToast();
  const { user } = useAuth();
  const isAdmin = user?.role === "admin";

  const [initialParams] = useState(() => {
    const owner = window.history.state?.shelfAccount;
    return new URLSearchParams(owner && owner !== account ? "" : window.location.search);
  });
  const hasTagLink = initialParams.has("tag") || initialParams.has("tags");
  const linkedView = initialParams.get("view");
  const requestedSort = initialParams.get("sortBy");
  const linkedSort = (linkedView === "files" || linkedView === "works") &&
    (requestedSort === "addedAt" || requestedSort === "title" || requestedSort === "lastReadAt") ? requestedSort : null;
  const linkedOrder = initialParams.get("sortOrder");
  const linkedFile = linkedView === "files" && (initialParams.has("focus") || initialParams.has("dir"));
  const [historyEntry] = useState(() => window.history.state?.shelfAccount === account ? window.history.state : null);
  const returning = Boolean(historyEntry);
  const [dashboardSearch] = useState(() => !returning && !initialParams.toString() ? sessionStorage.getItem("homeFilter:search") : null);
  const fresh = !returning && (linkedSort !== null || linkedFile || hasTagLink || dashboardSearch !== null || initialParams.has("search"));
  const [accessibleLibraries, setAccessibleLibraries] = useState(initialLibraries);
  const [mode, setMode] = useState<ShelfMode>(() => {
    if (initialParams.has("view")) return initialParams.get("view") === "files" ? "files" : "works";
    return !hasTagLink && localStorage.getItem(`${account}:mode`) === "files" ? "files" : "works";
  });
  const [selectedLibraryIds, setSelectedLibraryIds] = useState<string[]>(() => {
    const ids = initialParams.has("libraryId") ? initialParams.getAll("libraryId")
      : hasTagLink || returning || initialParams.has("view") ? [] : readStringArrayFromLocalStorage(`${account}:libraries`);
    return ids.filter(id => initialLibraries.some(lib => lib.id === id));
  });
  const [hiddenLibraryIds, setHiddenLibraryIds] = useState(() =>
    readStringArrayFromLocalStorage(`${account}:hidden`).filter(id => !selectedLibraryIds.includes(id) && initialLibraries.some(lib => lib.id === id)));
  const { libraryId: browseLibraryId, view: catalogView } = shelfSource(mode, selectedLibraryIds, accessibleLibraries);
  const canBrowseDirectories = Boolean(browseLibraryId);
  const readOnly = Boolean(catalogView);
  const positionKey = shelfKey(getBasePath(), account, browseLibraryId ? [browseLibraryId] : selectedLibraryIds, mode);
  const [initialPosition] = useState(() => {
    const validLink = !initialParams.has("libraryId") || selectedLibraryIds.length === initialParams.getAll("libraryId").filter(Boolean).length;
    const params = validLink ? new URLSearchParams(initialParams) : new URLSearchParams();
    if (dashboardSearch !== null) params.set("search", dashboardSearch);
    return restorePosition(params, validLink ? savedPosition(positionKey) : {}, canBrowseDirectories);
  });
  const [focus, setFocus] = useState(() => linkedFile && initialPosition.browse ? initialParams.get("focus") || "" : "");
  const filter = (name: string): string | null => {
    if (fresh) return null;
    if (historyEntry?.shelfFilters) return historyEntry.shelfFilters[name] ?? null;
    return sessionStorage.getItem(`${account}:filter:${name}`);
  };
  const [searchQuery, setSearchQuery] = useState<string>(() => {
    if (initialParams.has("focus")) return "";
    if (initialParams.has("search")) return initialParams.get("search") || "";
    if (hasTagLink || (fresh && dashboardSearch === null)) return "";
    return historyEntry?.shelfSearch ?? dashboardSearch ?? sessionStorage.getItem(`${account}:${mode}:search`) ?? "";
  });
  const debouncedSearch = useDebouncedValue(searchQuery, 300);
  const [selectedTags, setSelectedTags] = useState<string[]>(() => {
    if (initialParams.has("focus")) return [];
    if (initialParams.has("tag")) return initialParams.getAll("tag").map((tag) => tag.trim()).filter(Boolean);
    if (initialParams.has("tags")) return initialParams.get("tags")!.split(",").map((tag) => tag.trim()).filter(Boolean);
    if (returning && historyEntry?.shelfTags) return historyEntry.shelfTags;
    try {
      const saved = JSON.parse(filter("tags") || "[]");
      return Array.isArray(saved) ? saved.filter((tag) => typeof tag === "string") : [];
    } catch { return []; }
  });
  // 旧版 grid 即立体。文件与小说版本共用原来的两种布局，不覆盖作品偏好。
  const [views, setViews] = useState<Record<ShelfMode, ShelfView>>(() => {
    const legacy = localStorage.getItem("viewMode");
    const works = localStorage.getItem(`${account}:works:viewMode`) ?? legacy;
    const files = localStorage.getItem(`${account}:files:viewMode`) ?? legacy;
    return {
      works: works === "flat" || works === "list" ? works : "grid",
      files: files === "list" ? "list" : "grid",
    };
  });
  const viewScope = readOnly ? "files" : "works";
  const viewMode = views[viewScope];
  const layout = viewMode === "list" ? "list" : "grid";
  const cardsClass = layout === "list" ? "library-card-list" : "library-card-grid";
  const [uploadDialogOpen, setUploadDialogOpen] = useState(false);

  const hasManageableLibrary = useMemo(() => {
    return isAdmin || (accessibleLibraries?.some(lib => lib.canManage) ?? false);
  }, [isAdmin, accessibleLibraries]);

  const localTargets = accessibleLibraries.filter(lib => lib.enabled && !lib.id.startsWith("d115_") &&
    (!selectedLibraryIds.length || selectedLibraryIds.includes(lib.id)));
  const canUpload = !readOnly && localTargets.some(lib => isAdmin || lib.canManage);

  function changeShelf(ids: string[], nextMode: ShelfMode = mode) {
    const next = shelfSource(nextMode, ids, accessibleLibraries);
    const nextKey = shelfKey(getBasePath(), account, next.libraryId ? [next.libraryId] : ids, nextMode);
    if (nextKey === positionKey) return;
    const position = restorePosition(new URLSearchParams(), savedPosition(nextKey), !!next.libraryId);
    setMode(nextMode);
    setSelectedLibraryIds(ids);
    setFocus("");
    setBrowseDirectories(position.browse);
    setDirectory(position.directory);
    setDirectoryPage(position.directoryPage);
    setCurrentPage(position.page);
    setAiSearchMode(false);
    setShowDuplicates(false);
    setUploadDialogOpen(false);
    setContextMenu(null);
    setDragId(null);
    setDragOverId(null);
    exitBatchMode();
  }

  const handleToggleLibraryVisible = (id: string) => {
    const hidden = hiddenLibraryIds.includes(id);
    setHiddenLibraryIds(hidden ? hiddenLibraryIds.filter(x => x !== id) : [...hiddenLibraryIds, id]);
    if (!hidden && selectedLibraryIds.includes(id)) changeShelf(selectedLibraryIds.filter(x => x !== id));
  };

  const handleShowAllLibraries = () => setHiddenLibraryIds([]);

  const visibleLibraries = accessibleLibraries.filter((lib) => !hiddenLibraryIds.includes(lib.id));

  const [scanningLibrary, setScanningLibrary] = useState(false);
  const [favoritesOnly, setFavoritesOnly] = useState(() => filter("favorites") === "true");
  const [sortBy, setSortBy] = useState<string>(() => !returning && linkedSort ? linkedSort : filter("sortBy") || "title");
  const [sortOrder, setSortOrder] = useState(() => {
    if (!returning && linkedSort && (linkedOrder === "asc" || linkedOrder === "desc")) return linkedOrder;
    return filter("sortOrder") || "asc";
  });
  const [selectedCategory, setSelectedCategory] = useState<string | null>(() => filter("category") || null);

  const [browseEnabled, setBrowseDirectories] = useState(initialPosition.browse);
  const browseDirectories = browseEnabled && canBrowseDirectories;
  const [directory, setDirectory] = useState(initialPosition.directory);
  const [directoryNodes, setDirectoryNodes] = useState<LibraryDirectoryNode[]>([]);
  const [directoryCrumbs, setDirectoryCrumbs] = useState<{ name: string; path: string }[]>([]);
  const [directoriesLoading, setDirectoriesLoading] = useState(false);
  const [directoryPage, setDirectoryPage] = useState(initialPosition.directoryPage);
  const [directoryRevision, setDirectoryRevision] = useState(0);
  const [directoryError, setDirectoryError] = useState(false);
  const [listedKey, setListedKey] = useState("");
  const listingKey = JSON.stringify([positionKey, browseLibraryId, catalogView, directory, directoryPage, directoryRevision]);
  const waitingDirectory = browseDirectories && !!browseLibraryId && listedKey !== listingKey;
  const [directoryTotalPages, setDirectoryTotalPages] = useState(1);
  const [directoryTotal, setDirectoryTotal] = useState(0);
  const initializedRef = useRef(false);

  // AI 语义搜索 (Phase 4)
  const { aiConfigured } = useAIStatus();
  const [aiSearchMode, setAiSearchMode] = useState(false);
  const [aiSearchLoading, setAiSearchLoading] = useState(false);
  const [aiSearchResults, setAiSearchResults] = useState<{comicId:string;title:string;score:number;reason:string;matchedOn:string[]}[]>([]);

  // Batch selection
  const [batchMode, setBatchMode] = useState(false);
  const [multiMode, setMultiMode] = useState(selectedLibraryIds.length > 1);
  type Panel = "filters" | "manage" | "visibility" | "status" | "sort" | "directories" | "random";
  const [panel, setPanel] = useState<Panel | null>(() => {
    const saved = historyEntry?.shelfPanel;
    return saved === "manage" || (!readOnly && saved === "filters") ? saved : null;
  });
  const panelTrigger = useRef<HTMLButtonElement | null>(null);
  const closePanel = () => {
    setPanel(null);
    panelTrigger.current?.focus({ preventScroll: true });
  };
  const trigger = (name: Panel) => ({
    "aria-expanded": panel === name,
    "aria-controls": panel === name ? "shelf-options" : undefined,
    onClick: (event: React.MouseEvent<HTMLButtonElement>) => {
      // Compact visibility management replaces its parent menu, so restore focus to Manage.
      if (!event.currentTarget.closest("#shelf-options")) panelTrigger.current = event.currentTarget;
      setPanel(panel === name ? null : name);
    },
  });
  useEffect(() => {
    const shelfPanel = panel === "filters" || panel === "manage" ? panel : null;
    window.history.replaceState({ ...window.history.state, shelfPanel }, "");
  }, [panel]);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());

  // Duplicate detection
  const [showDuplicates, setShowDuplicates] = useState(false);

  // AI 批量标签状态
  const [aiTagsLoading, setAiTagsLoading] = useState(false);
  const [aiCategoryLoading, setAiCategoryLoading] = useState(false);

  const navigateDirectory = useCallback((path: string) => {
    setFocus("");
    setCurrentPage(1);
    setDirectory(path);
    setDirectoryPage(1);
    setDirectoryRevision(value => value + 1);
    setDirectoryTotalPages(1);
  }, []);

  // 右键菜单状态
  const [contextMenu, setContextMenu] = useState<{
    x: number;
    y: number;
    comic: Comic;
  } | null>(null);

  // 内容类型 Tab
  const [readingStatusFilter, setReadingStatusFilter] = useState(() => {
    const status = filter("readingStatus") || "";
    return ["unread", "reading", "finished"].includes(status) ? status : "";
  });
  const [uncategorized, setUncategorized] = useState(() => filter("uncategorized") === "true");
  const [untagged, setUntagged] = useState<boolean>(() => !selectedTags.length && filter("untagged") === "true");

  useEffect(() => {
    // 仪表盘的一次性搜索入口。书架自身的搜索按账号保存。
    sessionStorage.removeItem("homeFilter:search");
    sessionStorage.setItem(`${account}:${mode}:search`, searchQuery);
    const params = new URLSearchParams(window.location.search);
    if (searchQuery) params.set("search", searchQuery);
    else params.delete("search");
    const query = params.toString();
    window.history.replaceState(window.history.state, "", `${window.location.pathname}${query ? `?${query}` : ""}${window.location.hash}`);
  }, [account, mode, searchQuery]);
  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    params.delete("tags");
    params.delete("tag");
    if (!readOnly) selectedTags.forEach((tag) => params.append("tag", tag));
    const query = params.toString();
    window.history.replaceState(
      { ...window.history.state, shelfAccount: account, shelfTags: selectedTags, shelfSearch: searchQuery },
      "", `${window.location.pathname}${query ? `?${query}` : ""}${window.location.hash}`
    );
  }, [account, readOnly, selectedTags, searchQuery]);
  useEffect(() => {
    const shelfFilters = { favorites: String(favoritesOnly), category: selectedCategory || "", readingStatus: readingStatusFilter,
      tags: JSON.stringify(selectedTags), sortBy, sortOrder, uncategorized: String(uncategorized), untagged: String(untagged) };
    window.history.replaceState({ ...window.history.state, shelfFilters }, "");
    for (const [key, value] of Object.entries(shelfFilters)) sessionStorage.setItem(`${account}:filter:${key}`, value);
  }, [account, selectedTags, favoritesOnly, sortBy, sortOrder, selectedCategory, readingStatusFilter, uncategorized, untagged]);
  useEffect(() => {
    localStorage.setItem(`${account}:mode`, mode);
    localStorage.setItem(`${account}:libraries`, JSON.stringify(selectedLibraryIds));
    localStorage.setItem(`${account}:hidden`, JSON.stringify(hiddenLibraryIds));
  }, [account, mode, selectedLibraryIds, hiddenLibraryIds]);

  // AI 语义搜索 handler
  const handleAiSearch = useCallback(async (query: string) => {
    if (!query.trim() || aiSearchLoading) return;
    setAiSearchLoading(true);
    setAiSearchResults([]);
    try {
      const res = await fetch(apiPath("/api/ai/semantic-search"), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ query, targetLang: locale }),
      });
      if (res.ok) {
        const data = await res.json();
        const raw = data.results || [];
        const allWorks = await fetchAllWorks();
        const index = indexWorksByComicId(allWorks);
        const seen = new Set<string>();
        setAiSearchResults(raw.flatMap((result: {comicId:string;title:string;score:number;reason:string;matchedOn:string[]}) => {
          const work = index.get(result.comicId);
          if (!work || seen.has(work.id)) return [];
          seen.add(work.id);
          return [{ ...result, comicId: work.id, title: work.title }];
        }));
      }
    } catch { /* ignore */ }
    finally { setAiSearchLoading(false); }
  }, [aiSearchLoading, locale]);

  // 当 AI 模式下搜索词变化时触发 AI 搜索
  useEffect(() => {
    if (aiSearchMode && debouncedSearch && debouncedSearch.length >= 2) {
      handleAiSearch(debouncedSearch);
    }
    if (!debouncedSearch) {
      setAiSearchResults([]);
    }
  }, [aiSearchMode, debouncedSearch]); // eslint-disable-line react-hooks/exhaustive-deps



  // Drag state
  const [dragId, setDragId] = useState<string | null>(null);
  const [dragOverId, setDragOverId] = useState<string | null>(null);

  // 删除动画状态
  const [removingIds, setRemovingIds] = useState<Set<string>>(new Set());

  const [currentPage, setCurrentPage] = useState(() => initialPosition.page);
  const [workPageSize, setWorkPageSize] = useState(initialSize);
  const [filePageSize, setFilePageSize] = useState(() => {
    const size = Number(sessionStorage.getItem(`${account}:filePageSize`));
    return [12, 24, 36, 48, 60, 96].includes(size) ? size : initialSize;
  });
  const pageSize = readOnly ? filePageSize : workPageSize;

  function changeView(value: ShelfView) {
    setPanel(null);
    setViews(current => ({ ...current, [viewScope]: value }));
    localStorage.setItem(`${account}:${viewScope}:viewMode`, value);
  }

  const { categories, refetch: refetchCategories, initCategories } = useCategories();

  // URL 表达当前历史条目；不在持久缓存中保存一次性定位 ID。
  useEffect(() => {
    const position: ShelfPosition = { browse: browseDirectories, directory, directoryPage, page: currentPage };
    localStorage.setItem(positionKey, JSON.stringify(position));
    const params = new URLSearchParams(window.location.search);
    params.set("view", mode);
    params.delete("libraryId");
    selectedLibraryIds.forEach(id => params.append("libraryId", id));
    if (browseDirectories) params.set("dir", directory);
    else params.delete("dir");
    if (browseDirectories && directoryPage > 1) params.set("dirPage", String(directoryPage));
    else params.delete("dirPage");
    if (focus) params.set("focus", focus);
    else params.delete("focus");
    if (currentPage > 1) params.set("page", String(currentPage));
    else params.delete("page");
    const query = params.toString();
    const newUrl = `${window.location.pathname}${query ? `?${query}` : ""}${window.location.hash}`;
    window.history.replaceState(window.history.state, "", newUrl);
  }, [currentPage, positionKey, mode, selectedLibraryIds, browseDirectories, directory, directoryPage, focus]);

  // 书库展示逻辑作品：目录作品折叠为一项，散本保持独立，并由服务端排序分页。
  const shelfQuery = {
    page: currentPage,
    pageSize,
    search: debouncedSearch || undefined,
    tags: selectedTags.length > 0 ? selectedTags : undefined,
    favoritesOnly: favoritesOnly || undefined,
    sortBy: sortBy || undefined,
    sortOrder: sortOrder || undefined,
    category: selectedCategory || undefined,
    readingStatus: readingStatusFilter || undefined,
    uncategorized: uncategorized || undefined,
    untagged: untagged || undefined,
    libraryIds: selectedLibraryIds.length > 0 ? selectedLibraryIds : undefined,
    directory: browseDirectories ? directory : undefined,
  };
  const effectiveSort = readOnly && (sortBy === "custom" || sortBy === "rating") ? "title" : sortBy;
  const ready = !waitingDirectory && !(browseDirectories && directoryError);
  const workList = useWorks(shelfQuery, ready && !readOnly);
  const fileList = useShelfFiles(ready && catalogView ? catalogQuery(catalogView, { ...shelfQuery, sortBy: effectiveSort }, focus) : "");
  const { works: apiWorks, refetch } = workList;
  const driveScope = (readOnly ? fileList.files : apiWorks).filter(item => item.libraryId.startsWith("d115_")).map(item => item.id);
  if (browseDirectories && browseLibraryId?.startsWith("d115_")) {
    for (const node of directoryNodes) if (node.coverComicId) driveScope.push(node.coverComicId);
  }
  useDrive115Visible(driveScope.join(","), async () => {
    if (readOnly) await fileList.refreshVisible();
    else await workList.refreshVisible();
    if (browseDirectories && browseLibraryId) {
      const data = await fetchLibraryDirectories(browseLibraryId, directory, { page: directoryPage, view: catalogView });
      setDirectoryNodes(previous => previous === directoryNodes ? data.directories : previous);
    }
  });
  const { total: apiTotal, totalPages, page: actualPage, error: listError, fetching: listFetching } = readOnly ? fileList : workList;
  const fetching = waitingDirectory || listFetching;
  const [firstLoad, setFirstLoad] = useState(true);
  useEffect(() => { if (!fetching) setFirstLoad(false); }, [fetching]);
  const loading = firstLoad && fetching;
  const emptyLibrary = !readOnly && !fetching && !listError && apiTotal === 0 && !debouncedSearch.trim() && !selectedTags.length && !favoritesOnly &&
    !selectedCategory && !readingStatusFilter && !uncategorized && !untagged && !browseDirectories;
  const [picking, setPicking] = useState(false);
  const pickRequest = useRef(0);
  const [randomWork, setRandomWork] = useState<Work | null>(null);
  useEffect(() => {
    setRandomWork(null);
    setPanel(current => current === "random" ? null : current);
    return () => { pickRequest.current++; };
  }, [searchQuery, selectedTags, favoritesOnly, selectedCategory, readingStatusFilter, uncategorized,
    untagged, selectedLibraryIds, browseDirectories, directory, mode]);

  const pickRandom = async () => {
    if (picking) return;
    const request = ++pickRequest.current;
    setPanel("random");
    setPicking(true);
    try {
      const { works } = await fetchWorks({ ...shelfQuery, page: 1, pageSize: 1, sortBy: "random", excludeWorkId: randomWork?.id });
      if (request !== pickRequest.current) return;
      if (!works[0]) {
        if (randomWork) toast.warning(locale === "zh" ? "没有其他匹配的作品" : "No other matching books");
        else toast.warning(locale === "zh" ? "当前筛选下没有作品" : "No matching books");
        return;
      }
      setRandomWork(works[0]);
    } catch {
      if (request === pickRequest.current) toast.error(locale === "zh" ? "随机选书失败，请重试" : "Could not pick a book. Try again.");
    } finally {
      setPicking(false);
    }
  };
  const openRandomWork = () => {
    if (randomWork) router.push(buildWorkDetailPath(randomWork.id));
  };

  useEffect(() => {
    setDirectoryError(false);
    setDirectoryNodes([]);
    setDirectoryCrumbs([]);
    setDirectoryTotal(0);
    setDirectoryTotalPages(1);
    if (!browseDirectories || !browseLibraryId) {
      setListedKey("");
      setDirectoriesLoading(false);
      return;
    }
    let cancelled = false;
    setDirectoriesLoading(true);
    fetchLibraryDirectories(browseLibraryId, directory, { page: directoryPage, view: catalogView })
      .then(data => {
        if (cancelled) return;
        const resolved = resolvedDirectory(directory, data);
        if (resolved.changed) {
          setDirectory(resolved.directory);
          setCurrentPage(1);
          setFocus("");
        }
        setDirectoryPage(resolved.page);
        setDirectoryCrumbs(data.breadcrumbs || []);
        setDirectoryTotal(data.total || 0);
        setDirectoryTotalPages(data.totalPages || 1);
        setDirectoryNodes(data.directories || []);
        setListedKey(listingKey);
      })
      .catch(() => {
        if (cancelled) return;
        setListedKey(listingKey);
        setDirectoryError(true);
      })
      .finally(() => { if (!cancelled) setDirectoriesLoading(false); });
    return () => { cancelled = true; };
  }, [browseDirectories, browseLibraryId, directory, directoryPage, catalogView, listingKey]);

  // 只显示有内容的分类（count > 0）
  const effectiveCategories = categories.filter(c => c.count > 0);

  const activePage = currentPage;
  const setActivePage = (page: number | ((previous: number) => number)) => {
    setFocus("");
    setCurrentPage(page);
  };

  // 切库与切换模式在同一次更新中恢复位置，不属于筛选变更。
  const filterKey = JSON.stringify([searchQuery, selectedTags, favoritesOnly, selectedCategory, sortBy, sortOrder, readingStatusFilter, uncategorized, untagged]);
  const filterKeyRef = useRef(filterKey);
  useEffect(() => {
    if (filterKeyRef.current === filterKey) return;
    filterKeyRef.current = filterKey;
    setFocus("");
    setCurrentPage(1);
  }, [filterKey]);

  // Use real comics if API has been initialized (even if current page is empty due to filters)
  const useRealData = apiTotal > 0 || apiWorks.length > 0 || initializedRef.current;
  if (useRealData && !initializedRef.current) {
    initializedRef.current = true;
  }
  const displayComics: Comic[] = useMemo(() => {
    return apiWorks.map(workToComic);
  }, [apiWorks]);
  const workById = useMemo(() => new Map(apiWorks.map((work) => [work.id, work])), [apiWorks]);
  const comicIdsFor = useCallback((ids: Iterable<string>) => Array.from(ids)
    .flatMap((id) => {
      const work = workById.get(id);
      return work ? getWorkComicIds(work) : [];
    }), [workById]);
  const worksFor = useCallback(
    (ids: Iterable<string>) =>
      Array.from(ids)
        .map((id) => workById.get(id))
        .filter((work): work is Work => Boolean(work)),
    [workById],
  );
  const toggleWorkFavorite = useCallback(async (id: string) => {
    const work = workById.get(id);
    if (!work) return;
    try {
      await batchWorkOperation(work.isFavorite ? "unfavorite" : "favorite", [work], { isFavorite: !work.isFavorite });
      await refetch();
    } catch {
      toast.error(t.contextMenu?.favoriteFailed || "收藏操作失败");
    }
  }, [refetch, t, toast, workById]);
  const selectedWorksForDelete = useMemo(() => worksFor(selectedIds), [selectedIds, worksFor]);
  const deleteFileCount = useMemo(() => {
    const comicIds = new Set<string>();
    selectedWorksForDelete.forEach((work) => {
      work.units.flatMap(getUnitEditions).forEach((unit) => comicIds.add(unit.comicId));
    });
    return comicIds.size;
  }, [selectedWorksForDelete]);
  const deleteDirectoryCount = useMemo(() => {
    const directories = new Set<string>();
    selectedWorksForDelete.forEach((work) => {
      work.units.flatMap(getUnitEditions).forEach((unit) => directories.add(unitDirectory(unit.relativePath)));
    });
    return directories.size;
  }, [selectedWorksForDelete]);
  const deleteSpansDirectories = useMemo(
    () => selectedWorksForDelete.some((work) => {
      const directories = new Set<string>();
      work.units.flatMap(getUnitEditions).forEach((unit) => directories.add(unitDirectory(unit.relativePath)));
      return directories.size > 1;
    }),
    [selectedWorksForDelete],
  );

  // Extract all unique tags — fetch from API once on mount (not on every apiComics change)
  const [allTags, setAllTags] = useState<string[]>([]);
  const [tagsLoaded, setTagsLoaded] = useState(false);
  const fetchTags = useCallback(() => {
    fetch(apiPath("/api/tags"))
      .then((r) => r.json())
      .then((data) => {
        const tags = Array.isArray(data) ? data : data.tags;
        if (Array.isArray(tags)) {
          setAllTags(tags.map((t: { name: string }) => t.name).sort());
          setTagsLoaded(true);
        }
      })
      .catch(() => {});
  }, []);
  useEffect(() => {
    fetchTags();
  }, [fetchTags]);

  useEffect(() => {
    const refresh = () => { fetchTags(); void refetchCategories(); void refetch(); };
    const onStorage = (event: StorageEvent) => { if (event.key === "nowen-tags-updated") refresh(); };
    window.addEventListener("focus", refresh);
    window.addEventListener("storage", onStorage);
    return () => { window.removeEventListener("focus", refresh); window.removeEventListener("storage", onStorage); };
  }, [fetchTags, refetch, refetchCategories]);

  // Filter comics (server-side filtering is primary)
  const filteredComics = useMemo(() => {
    return displayComics;
  }, [displayComics]);

  // ── 滚动位置保存 & 恢复 ──
  // 离开页面时保存滚动位置
  useEffect(() => {
    const handleBeforeUnload = () => {
      sessionStorage.setItem(`${positionKey}:scroll`, String(window.scrollY));
    };
    // 使用 visibilitychange 和 beforeunload 双重保存
    const handleVisibility = () => {
      if (document.visibilityState === "hidden") {
        sessionStorage.setItem(`${positionKey}:scroll`, String(window.scrollY));
      }
    };
    window.addEventListener("beforeunload", handleBeforeUnload);
    document.addEventListener("visibilitychange", handleVisibility);
    return () => {
      // 组件卸载时保存（SPA 内部导航）
      sessionStorage.setItem(`${positionKey}:scroll`, String(window.scrollY));
      window.removeEventListener("beforeunload", handleBeforeUnload);
      document.removeEventListener("visibilitychange", handleVisibility);
    };
  }, [positionKey]);

  // 数据加载完成后恢复滚动位置（仅首次加载时恢复一次）
  const scrollRestoredRef = useRef(false);
  useEffect(() => {
    if (scrollRestoredRef.current) return;
    if (focus || fresh) { scrollRestoredRef.current = true; return; }
    if (loading || fetching) return;
    // 数据已加载完成，尝试恢复滚动位置
    const savedY = sessionStorage.getItem(`${positionKey}:scroll`);
    if (savedY) {
      const y = parseInt(savedY, 10);
      if (!isNaN(y) && y > 0) {
        // 延迟恢复，确保 DOM 已渲染
        requestAnimationFrame(() => {
          window.scrollTo(0, y);
        });
      }
    }
    scrollRestoredRef.current = true;
  }, [loading, fetching]);

  // Sort comics (server-side sorting is primary)
  const sortedComics = useMemo(() => {
    return filteredComics;
  }, [filteredComics]);

  const effectiveTotalPages = Math.max(1, totalPages);

  useEffect(() => {
    if (!ready || fetching || listError || searchQuery !== debouncedSearch) return;
    const page = Math.min(positivePage(actualPage ?? currentPage), effectiveTotalPages);
    if (page !== currentPage) setCurrentPage(page);
  }, [currentPage, actualPage, effectiveTotalPages, ready, fetching, listError, searchQuery, debouncedSearch]);

  useEffect(() => {
    if (!tagsLoaded || selectedTags.length === 0) return;
    const validNames = new Set(allTags);
    const remaining = selectedTags.filter(tag => validNames.has(tag));
    if (remaining.length === selectedTags.length) return;
    setSelectedTags(remaining);
    setCurrentPage(1);
    toast.warning(locale === "zh" ? "已清除不存在的标签筛选" : "Removed unavailable tag filters");
  }, [allTags, tagsLoaded, selectedTags, locale, toast]);

  const handleTagToggle = (tag: string) => {
    setUntagged(false);
    setCurrentPage(1);
    setSelectedTags((prev) =>
      prev.includes(tag) ? prev.filter((t) => t !== tag) : [...prev, tag]
    );
  };

  // Upload handler
  const handleUpload = useCallback(() => {
    setUploadDialogOpen(true);
  }, []);

  // 手动扫描文库
  const refreshShelf = useCallback(async () => {
    setDirectoryRevision(value => value + 1);
    await Promise.all([
      refetch(),
      fetchAccessibleLibraries().then(setAccessibleLibraries).catch(() => toast.warning("未能更新书库计数，请稍后刷新")),
    ]);
  }, [refetch, toast]);

  const handleScanLibrary = useCallback(async () => {
    setScanningLibrary(true);
    try {
      toast.success(await scanBookshelf());
    } catch (reason) {
      toast.error(typeof reason === "object" && reason && "message" in reason ? String(reason.message) : "书库扫描未完成");
    } finally {
      await refreshShelf();
      setScanningLibrary(false);
    }
  }, [refreshShelf, toast]);

  // Batch selection handlers
  const toggleSelect = useCallback((id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }, []);

  const handleSelectAll = useCallback(() => {
    const allComicIds = new Set(sortedComics.map((c) => c.id));
    const allComicsSelected = selectedIds.size === allComicIds.size;
    if (allComicsSelected) {
      setSelectedIds(new Set());
    } else {
      setSelectedIds(allComicIds);
    }
  }, [sortedComics, selectedIds.size]);

  const exitBatchMode = useCallback(() => {
    setBatchMode(false);
    setSelectedIds(new Set());
  }, []);

  const handleBatchDelete = useCallback(async (deleteFiles?: boolean, confirmExpandedDelete?: boolean) => {
    const targets = worksFor(selectedIds);
    exitBatchMode();
    try {
      await batchWorkOperation("delete", targets, deleteFiles ? {
        deleteFiles: true,
        confirmExpandedDelete: Boolean(confirmExpandedDelete),
      } : {});
    } catch (reason) {
      toast.error(typeof reason === "object" && reason && "message" in reason ? String(reason.message) : "删除失败");
    } finally {
      await refreshShelf();
    }
  }, [selectedIds, exitBatchMode, refreshShelf, worksFor, toast]);

  const handleBatchFavorite = useCallback(async () => {
    await batchWorkOperation("favorite", worksFor(selectedIds), { isFavorite: true });
    exitBatchMode();
    await refetch();
  }, [selectedIds, exitBatchMode, refetch, worksFor]);

  const handleBatchUnfavorite = useCallback(async () => {
    await batchWorkOperation("unfavorite", worksFor(selectedIds));
    exitBatchMode();
    await refetch();
  }, [selectedIds, exitBatchMode, refetch, worksFor]);

  const handleBatchAddTags = useCallback(
    async (tags: string[]) => {
      await batchWorkOperation("addTags", worksFor(selectedIds), { tags });
      exitBatchMode();
      await refetch();
    },
    [selectedIds, exitBatchMode, refetch, worksFor]
  );

  // AI 批量标签标注
  const handleAIBatchSuggestTags = useCallback(async () => {
    const ids = comicIdsFor(selectedIds);
    if (ids.length === 0) return;
    setAiTagsLoading(true);
    try {
      const res = await fetch(apiPath("/api/ai/batch-suggest-tags"), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          comicIds: ids,
          targetLang: locale === "en" ? "en" : "zh",
          apply: true,
        }),
      });
      if (!res.ok) {
        const err = await res.json();
        throw new Error(err.error || "Request failed");
      }
      const reader = res.body?.getReader();
      const decoder = new TextDecoder();
      if (!reader) throw new Error("No reader");
      let successCount = 0;
      let failCount = 0;
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        const chunk = decoder.decode(value, { stream: true });
        const lines = chunk.split("\n");
        for (const line of lines) {
          if (!line.startsWith("data: ")) continue;
          try {
            const data = JSON.parse(line.slice(6));
            if (data.done) {
              successCount = data.success || successCount;
              failCount = data.failed || failCount;
            } else if (data.suggestedTags) {
              successCount++;
            } else if (data.error) {
              failCount++;
            }
          } catch {
            // ignore
          }
        }
      }
      toast.success(
        `${t.batch?.aiSuggestTagsDone || "AI 标签完成"}: ${successCount} ✓${failCount > 0 ? ` / ${failCount} ✗` : ""}`
      );
      exitBatchMode();
      await refetch();
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : "AI tags failed");
    } finally {
      setAiTagsLoading(false);
    }
  }, [selectedIds, exitBatchMode, refetch, toast, t, locale]);

  // AI 批量分类
  const handleAIBatchSuggestCategory = useCallback(async () => {
    const ids = comicIdsFor(selectedIds);
    if (ids.length === 0) return;
    setAiCategoryLoading(true);
    try {
      const res = await fetch(apiPath("/api/ai/batch-suggest-category"), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          comicIds: ids,
          targetLang: locale === "en" ? "en" : "zh",
          apply: true,
        }),
      });
      if (!res.ok) {
        const err = await res.json();
        throw new Error(err.error || "Request failed");
      }
      const reader = res.body?.getReader();
      const decoder = new TextDecoder();
      if (!reader) throw new Error("No reader");
      let successCount = 0;
      let failCount = 0;
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        const chunk = decoder.decode(value, { stream: true });
        const lines = chunk.split("\n");
        for (const line of lines) {
          if (!line.startsWith("data: ")) continue;
          try {
            const data = JSON.parse(line.slice(6));
            if (data.done) {
              successCount = data.success || successCount;
              failCount = data.failed || failCount;
            } else if (data.suggestedCategories) {
              successCount++;
            } else if (data.error) {
              failCount++;
            }
          } catch {
            // ignore
          }
        }
      }
      toast.success(
        `${t.batch?.aiSuggestCategoryDone || "AI 分类完成"}: ${successCount} ✓${failCount > 0 ? ` / ${failCount} ✗` : ""}`
      );
      exitBatchMode();
      await refetch();
      refetchCategories();
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : "AI category failed");
    } finally {
      setAiCategoryLoading(false);
    }
  }, [selectedIds, exitBatchMode, refetch, refetchCategories, toast, t, locale]);

  const handleBatchSetCategory = useCallback(
    async (categorySlugs: string[]) => {
      await batchWorkOperation("setCategory", worksFor(selectedIds), { categorySlugs });
      exitBatchMode();
      await refetch();
      refetchCategories();
    },
    [selectedIds, exitBatchMode, refetch, refetchCategories, worksFor]
  );


  const handleBatchRemoveTags = useCallback(
    async (tags: string[]) => {
      await batchWorkOperation("removeTags", worksFor(selectedIds), { tags });
      exitBatchMode();
      await refetch();
    },
    [selectedIds, exitBatchMode, refetch, worksFor]
  );

  const handleBatchSetReadingStatus = useCallback(
    async (status: string) => {
      await batchWorkOperation("setReadingStatus", worksFor(selectedIds), { readingStatus: status });
      exitBatchMode();
      await refetch();
    },
    [selectedIds, exitBatchMode, refetch, worksFor]
  );
  // Drag & Drop handlers
  const handleDragStart = useCallback((id: string) => {
    setDragId(id);
  }, []);

  const handleDragOver = useCallback((id: string) => {
    setDragOverId(id);
  }, []);

  const handleDragEnd = useCallback(async () => {
    if (!dragId || !dragOverId || dragId === dragOverId) {
      setDragId(null);
      setDragOverId(null);
      return;
    }

    const items = [...sortedComics];
    const fromIndex = items.findIndex((c) => c.id === dragId);
    const toIndex = items.findIndex((c) => c.id === dragOverId);

    if (fromIndex === -1 || toIndex === -1) {
      setDragId(null);
      setDragOverId(null);
      return;
    }

    // Reorder
    const [moved] = items.splice(fromIndex, 1);
    items.splice(toIndex, 0, moved);

    // Build new sort orders
    const orderedWorks = items
      .map((comic) => workById.get(comic.id))
      .filter((work): work is Work => Boolean(work));

    // Switch to custom sort to see the effect
    setSortBy("custom");
    setSortOrder("asc");

    setDragId(null);
    setDragOverId(null);

    await reorderWorks(orderedWorks);
    await refetch();
  }, [dragId, dragOverId, sortedComics, refetch, workById]);

  const zh = locale === "zh";
  const viewOptions = [
    { value: "grid", label: readOnly ? (zh ? "网格" : "Grid") : (zh ? "立体" : "3D"),
      icon: readOnly ? <ShelfIcon name="grid" /> : <Layers className="shelf-icon" aria-hidden="true" /> },
    { value: "flat", label: zh ? "平面" : "Flat", icon: <ShelfIcon name="grid" /> },
    { value: "list", label: zh ? "列表" : "List", icon: <ShelfIcon name="list" /> },
  ] as const;
  const statuses = [
    { value: "", label: t.home.allStatuses },
    { value: "unread", label: t.dashboard.unread },
    { value: "reading", label: zh ? "阅读中" : t.home.statusReading },
    { value: "finished", label: t.home.statusFinished },
  ];
  const sorts = [
    { value: "title", label: t.home.sortByTitle, short: zh ? "标题" : "Title" },
    { value: "addedAt", label: t.home.sortByAdded, short: zh ? "添加" : "Added" },
    { value: "lastReadAt", label: zh ? "按最近阅读" : t.home.sortByLastRead, short: zh ? "最近" : "Recent" },
    ...readOnly ? [] : [
      { value: "rating", label: t.home.sortByRating, short: zh ? "评分" : "Rating" },
      { value: "custom", label: zh ? "按自定义" : t.home.sortByCustom, short: zh ? "自定" : "Custom" },
    ],
  ];
  const statusLabel = statuses.find(s => s.value === readingStatusFilter)!.label;
  const sort = sorts.find(s => s.value === effectiveSort) ?? sorts[0];
  const direction = sortOrder === "asc" ? `${t.home.ascending} → ${t.home.descending}` : `${t.home.descending} → ${t.home.ascending}`;
  const randomLabel = zh ? "随机一本" : t.dashboard.randomPick;
  const manageLabel = zh ? "管理" : "Manage";
  const visibilityLabel = zh ? "管理显示的书库" : "Manage visible libraries";
  const multiLabel = multiMode ? (zh ? "完成书库多选" : "Finish selecting libraries") : (zh ? "多选书库" : "Select multiple libraries");
  const folderLabel = zh ? "目录" : "Folders";
  const filterLabel = zh ? "筛选" : "Filters";
  const filterCount = Number(!!selectedCategory || uncategorized) + Number(untagged) + selectedTags.length;
  const activeFilters: { label: string; remove: () => void }[] = [];
  if (searchQuery) activeFilters.push({ label: `${zh ? "搜索：" : "Search: "}${searchQuery}`, remove: () => setSearchQuery("") });
  if (!readOnly) {
    if (selectedCategory) activeFilters.push({
      label: selectedCategory === "uncategorized" ? t.categoryFilter.uncategorized : categories.find(c => c.slug === selectedCategory)?.name || selectedCategory,
      remove: () => setSelectedCategory(null),
    });
    if (uncategorized) activeFilters.push({ label: t.categoryFilter.uncategorized, remove: () => setUncategorized(false) });
    if (untagged) activeFilters.push({ label: locale === "zh" ? "无标签" : "Untagged", remove: () => setUntagged(false) });
    for (const tag of selectedTags) activeFilters.push({ label: `#${tag}`, remove: () => handleTagToggle(tag) });
  }
  const clearFilters = () => {
    setSearchQuery("");
    if (!readOnly) {
      setFavoritesOnly(false);
      setReadingStatusFilter("");
      setUncategorized(false);
      setUntagged(false);
      setSelectedCategory(null);
      setSelectedTags([]);
    }
    setPanel(null);
  };

  const canChooseLibraries = accessibleLibraries.length > 1;
  const libraryActions = canChooseLibraries && <>
    {(visibleLibraries.length > 1 || multiMode) && (
      <button type="button" aria-pressed={multiMode} title={multiLabel} aria-label={multiLabel}
        onClick={() => { setMultiMode(!multiMode); if (multiMode || panel !== "manage") setPanel(null); }}>
        <ShelfIcon name={multiMode ? "check" : "multi"} />
        <span>{multiMode ? (zh ? "完成" : "Done") : (zh ? "多选" : "Multi-select")}</span>
      </button>
    )}
    <button type="button" {...trigger("visibility")} title={visibilityLabel} aria-label={visibilityLabel}>
      <ShelfIcon name="show" /><span>{zh ? "管理显示" : "Visibility"}</span>
    </button>
  </>;
  const showPanel = panel === "random" ? picking || !!randomWork : !!panel;
  const batchControls = !readOnly && hasManageableLibrary && <>
    <button type="button" aria-pressed={batchMode} onClick={() => {
      if (batchMode) exitBatchMode(); else setBatchMode(true);
      setPanel(null);
    }}>
      <ShelfIcon name="multi" />{batchMode ? t.navbar.exitBatch : zh ? "批量管理" : t.navbar.batch}
    </button>
    {batchMode && (
      <button type="button" onClick={handleSelectAll} aria-pressed={selectedIds.size === sortedComics.length && sortedComics.length > 0}>
        <CheckCheck size={20} />{t.navbar.selectAll} · {selectedIds.size}
      </button>
    )}
  </>;

  return (
    <div className="min-h-screen overflow-x-clip" style={{ background: "var(--theme-background)" }}>

      <Navbar
        searchQuery={searchQuery}
        onSearchChange={setSearchQuery}
        onUpload={canUpload ? handleUpload : undefined}
        uploading={uploadDialogOpen}
        aiSearchMode={!readOnly && aiSearchMode}
        onAiSearchModeChange={!readOnly && aiConfigured ? setAiSearchMode : undefined}
        onScanLibrary={readOnly || !localTargets.length ? undefined : handleScanLibrary}
        scanning={scanningLibrary}
      />

      {/* Main Content */}
      <div className={`mx-auto w-full max-w-[2200px] px-3 sm:px-6 lg:px-8 2xl:px-12 pt-[var(--shell-topbar-height)] ${batchMode ? "pb-32" : "pb-24 sm:pb-12"}`}>
      <main className="library-shelf min-w-0 pt-2 sm:pt-5">
        {!loading && emptyLibrary && displayComics.length === 0 && selectedLibraryIds.length === 0 && (
          <p className="mb-3 text-sm text-muted">
            {t.home.mockDataNotice} .zip / .cbz / .epub / .txt {t.home.mockDataNotice2} comics/ {t.home.mockDataNotice3}
          </p>
        )}

        {loading && (
          <div role="status" aria-label="加载中">
            <div className="my-6 h-6 w-40 rounded bg-card" />
            <div className={cardsClass} data-flat={viewMode === "flat" ? "" : undefined} aria-hidden>
              {Array.from({ length: 12 }, (_, i) => (
                <div key={i} className={`library-book-card ${viewMode === "list" ? "library-book-row" : ""}`}>
                  <div className="library-book-cover bg-card" />
                  <div className="mt-2 h-4 w-2/3 rounded bg-card" />
                </div>
              ))}
            </div>
          </div>
        )}

        {!loading && (
          <>
            <div className="library-index" lang={zh ? "zh-CN" : "en"}>
            <section className="shelf-stage" aria-label={zh ? "书库" : "Library"}
              onKeyDown={event => { if (event.key === "Escape" && panel) closePanel(); }}>
              {accessibleLibraries.length > 0 && (
                <LibraryTabsBar locale={locale} files={mode === "files"} libraries={accessibleLibraries}
                  selectedIds={selectedLibraryIds} hiddenIds={hiddenLibraryIds} multiMode={multiMode}
                  onChange={ids => { setPanel(null); changeShelf(ids); }}>
                  {libraryActions}
                </LibraryTabsBar>
              )}
              <div className={accessibleLibraries.length ? "sr-only" : "shelf-summary"} role="status" aria-live="polite">
                {accessibleLibraries.filter(lib => !canChooseLibraries || selectedLibraryIds.includes(lib.id)).map(lib => lib.name).join(zh ? "、" : ", ") || t.common.all}
                {` · ${apiTotal.toLocaleString(zh ? "zh-CN" : "en-US")} ${zh ? mode === "files" ? "个文件" : "部作品" : mode}`}
              </div>
              <div className="library-toolbar">
                <div className="shelf-group">
                  <div className="shelf-segment library-modes" role="group" aria-label={zh ? "浏览方式" : "Browse by"}>
                    {(["works", "files"] as const).map(value => (
                      <button key={value} type="button" aria-pressed={mode === value}
                        onClick={() => { setPanel(null); changeShelf(selectedLibraryIds, value); }}>
                        <ShelfIcon name={value} />{value === "works" ? (zh ? "作品" : "Works") : (zh ? "文件" : "Files")}
                      </button>
                    ))}
                  </div>
                  <div className="shelf-group shelf-facets">
                    {!readOnly && <>
                      <button type="button" className="shelf-heart" onClick={() => { setPanel(null); setFavoritesOnly(!favoritesOnly); }}
                        aria-pressed={favoritesOnly} aria-label={t.home.favorites} title={t.home.favorites}>
                        <ShelfIcon name="heart" /><span>{t.home.favorites}</span>
                      </button>
                      <button type="button" className="shelf-status" data-chosen={!!readingStatusFilter}
                        {...trigger("status")} title={statusLabel} aria-label={statusLabel}>
                        <ShelfIcon name="status" /><span>{statusLabel}</span><ShelfIcon name="down" />
                      </button>
                      <button type="button" className="shelf-filter" data-chosen={filterCount > 0} {...trigger("filters")}
                        title={`${t.categoryFilter.label} · ${t.tagFilter.label} (${allTags.length})`}
                        aria-label={filterCount ? `${filterLabel} (${filterCount})` : filterLabel}>
                        <ShelfIcon name="filter" /><span>{filterLabel}</span>{filterCount > 0 && <b>{filterCount}</b>}
                      </button>
                    </>}
                    <button type="button" className="shelf-folders" title={folderLabel} aria-label={folderLabel}
                      disabled={!canBrowseDirectories && !accessibleLibraries.length}
                      {...trigger("directories")} aria-pressed={browseDirectories}
                      onClick={event => {
                        if (browseDirectories) setPanel(null);
                        else trigger("directories").onClick(event);
                        if (canBrowseDirectories) {
                          setBrowseDirectories(!browseDirectories);
                          navigateDirectory("");
                        }
                      }}>
                      <ShelfIcon name="folder" /><span>{folderLabel}</span>
                    </button>
                  </div>
                </div>
                <div className="shelf-group">
                  <div className="shelf-group shelf-aux">
                    {!readOnly && (
                      <button type="button" className="shelf-random" disabled={picking || searchQuery !== debouncedSearch}
                        onClick={event => { panelTrigger.current = event.currentTarget; void pickRandom(); }}
                        aria-expanded={panel === "random" && showPanel} aria-label={randomLabel} title={randomLabel}>
                        {picking ? <Loader2 size={20} className="animate-spin" /> : <ShelfIcon name="dice" />}<span>{randomLabel}</span>
                      </button>
                    )}
                    {(!readOnly || canChooseLibraries) && (
                      <button type="button" className={readOnly ? "shelf-manage shelf-compact" : "shelf-manage"}
                        {...trigger("manage")} title={manageLabel} aria-label={manageLabel}>
                        <ShelfIcon name="more" /><span>{manageLabel}</span><ShelfIcon name="down" />
                      </button>
                    )}
                  </div>
                  <div className="shelf-group shelf-order">
                    <div className="library-sort">
                      <button type="button" {...trigger("sort")} title={sort.label} aria-label={sort.label}>
                        <span>{sort.label}</span><span>{sort.short}</span><ShelfIcon name="down" />
                      </button>
                      <button type="button" aria-label={direction} title={direction}
                        onClick={() => { setPanel(null); setSortOrder(o => o === "asc" ? "desc" : "asc"); }}>
                        <ShelfIcon name={sortOrder === "asc" ? "asc" : "desc"} />
                      </button>
                    </div>
                    <div className="shelf-segment library-view-switch" role="group" aria-label={zh ? "书架视图" : "Shelf view"}>
                      {viewOptions.map(({ value, label, icon }) => {
                        if (readOnly && value === "flat") return null;
                        return <button type="button" key={value} onClick={() => changeView(value)}
                          title={label} aria-pressed={viewMode === value}>
                          {icon}{label}
                        </button>;
                      })}
                    </div>
                  </div>
                </div>
              </div>

              {(activeFilters.length > 0 || (!readOnly && (favoritesOnly || readingStatusFilter))) && (
                <div className="library-active" role="group" aria-label={zh ? "附加筛选" : "Additional filters"}>
                  {activeFilters.map(({ label, remove }, index) => (
                    <button type="button" key={`${label}:${index}`} onClick={() => { setPanel(null); remove(); }} title={label}
                      aria-label={`${zh ? "移除" : "Remove"} ${label}`}>
                      <span>{label}</span><ShelfIcon name="close" />
                    </button>
                  ))}
                  <button type="button" onClick={clearFilters}><ShelfIcon name="reset" />{zh ? "清除筛选" : t.dataExport.clearFilters}</button>
                </div>
              )}
              {showPanel && (
                <div id="shelf-options" className={panel === "filters" ? "shelf-menu shelf-filter-panel" : "shelf-menu"}
                  role="group" aria-label={panel === "filters" ? filterLabel : zh ? "操作选项" : "Options"}>
                  {(panel === "sort" || (panel === "status" && !readOnly)) && <>
                    <strong>{panel === "sort" ? (zh ? "排序方式" : "Sort by") : (zh ? "阅读状态" : "Reading status")}</strong>
                    {(panel === "sort" ? sorts : statuses).map(({ value, label }) => {
                      const active = value === (panel === "sort" ? effectiveSort : readingStatusFilter);
                      return <button key={value} type="button" aria-pressed={active} onClick={() => {
                        if (panel === "sort") setSortBy(value); else setReadingStatusFilter(value);
                        closePanel();
                      }}>{active && <ShelfIcon name="check" />}{label}</button>;
                    })}
                  </>}
                  {panel === "visibility" && <>
                    <strong>{zh ? "显示书库" : "Visible libraries"}</strong>
                    {accessibleLibraries.map(lib => {
                      const hidden = hiddenLibraryIds.includes(lib.id);
                      return <button key={lib.id} type="button" aria-pressed={!hidden} onClick={() => handleToggleLibraryVisible(lib.id)}>
                        <ShelfIcon name={hidden ? "hide" : "show"} />{lib.name}
                      </button>;
                    })}
                    <button type="button" onClick={handleShowAllLibraries}>{zh ? "全部显示" : "Show all"}</button>
                  </>}
                  {panel === "directories" && browseLibraryId && <>
                    <strong>{accessibleLibraries.find(lib => lib.id === browseLibraryId)?.name}</strong>
                    <button type="button" aria-pressed={!directory} onClick={() => navigateDirectory("")}>
                      <ShelfIcon name="folder" />{zh ? "根目录" : "Root"}
                    </button>
                    {waitingDirectory ? <Loader2 size={20} className="animate-spin" /> : <>
                      {directory && <strong>{directoryCrumbs[directoryCrumbs.length - 1]?.name || directory}</strong>}
                      {directoryNodes.map(node => (
                        <button type="button" key={node.path} onClick={() => navigateDirectory(node.path)}>
                          <ShelfIcon name="folder" />{node.name}
                        </button>
                      ))}
                    </>}
                  </>}
                  {panel === "directories" && !browseLibraryId && <>
                    <strong>{zh ? "选择一个书库查看目录" : "Choose a library to browse folders"}</strong>
                    {visibleLibraries.map(lib => (
                      <button type="button" key={lib.id} onClick={() => {
                        changeShelf([lib.id]);
                        setBrowseDirectories(true);
                        navigateDirectory("");
                      }}><ShelfIcon name="folder" />{lib.name}</button>
                    ))}
                    {!visibleLibraries.length && <button type="button" {...trigger("visibility")}>{visibilityLabel}</button>}
                  </>}
                  {panel === "manage" && <>
                    {canChooseLibraries && <div className={readOnly ? "shelf-group" : "shelf-compact"}>{libraryActions}</div>}
                    {batchControls}
                    {!readOnly && <button type="button" onClick={() => { closePanel(); setShowDuplicates(true); }}>
                      <ShelfIcon name="copy" />{zh ? "重复检测" : t.duplicates.detect}
                    </button>}
                  </>}
                  {panel === "random" && !readOnly && <>
                    <ShelfIcon name="dice" />
                    {randomWork && <button type="button" className="shelf-choice" onClick={openRandomWork}>{randomWork.title}</button>}
                    {picking ? <Loader2 size={20} className="animate-spin" /> : (
                      <button type="button" onClick={pickRandom} disabled={searchQuery !== debouncedSearch}>{zh ? "换一本" : "Pick another"}</button>
                    )}
                  </>}
                  {panel === "filters" && !readOnly && <>
                    <div className="shelf-categories" role="group" aria-label={t.categoryFilter.label}>
                      <strong>{t.categoryFilter.label}</strong>
                      <button type="button" aria-pressed={!selectedCategory && !uncategorized}
                        onClick={() => { setSelectedCategory(null); setUncategorized(false); }}>{zh ? "全部分类" : "All categories"}</button>
                      {effectiveCategories.map(category => (
                        <button type="button" key={category.slug} aria-pressed={selectedCategory === category.slug}
                          onClick={() => { setSelectedCategory(category.slug); setUncategorized(false); }}>{category.name}</button>
                      ))}
                      <button type="button" aria-pressed={uncategorized || selectedCategory === "uncategorized"}
                        onClick={() => { setUncategorized(true); setSelectedCategory(null); }}>{t.categoryFilter.uncategorized}</button>
                    </div>
                    <TagFilter allTags={allTags} selectedTags={selectedTags} untagged={untagged}
                      onTagToggle={handleTagToggle}
                      onUntaggedToggle={() => { setUntagged(!untagged); if (!untagged) setSelectedTags([]); }}
                      onClearAll={() => { setSelectedTags([]); setUntagged(false); }}
                      onTagsTranslated={() => { refetch(); fetchTags(); }} />
                  </>}
                  <button type="button" className="shelf-close" title={t.common.close} aria-label={t.common.close} onClick={closePanel}>
                    <ShelfIcon name="close" />
                  </button>
                </div>
              )}
              {batchMode && !readOnly && panel !== "manage" && <div className="shelf-menu">{batchControls}</div>}
            </section>
            </div>

            {/* AI Semantic Search Results (Phase 4) */}
            {!readOnly && aiSearchMode && debouncedSearch && (
              <div className="mb-6">
                <div className="mb-3 flex items-center gap-2">
                  <Brain className="h-4 w-4 text-accent" />
                  <span className="text-sm font-medium text-accent">
                    {t.navbar?.aiSearchTitle || "AI 语义搜索结果"}
                  </span>
                  {aiSearchLoading && <Loader2 className="h-3.5 w-3.5 animate-spin text-accent" />}
                </div>
                {aiSearchResults.length > 0 ? (
                  <div className="space-y-2">
                    {aiSearchResults.map((result) => (
                      <a
                        key={result.comicId}
                        href={`${getBasePath()}${buildWorkDetailPath(result.comicId)}`}
                        className="flex items-baseline gap-3 py-1 hover:text-accent"
                      >
                        <span className="w-8 shrink-0 text-right text-sm font-semibold text-accent">{Math.round(result.score)}</span>
                        <div className="min-w-0 flex-1 [overflow-wrap:anywhere]">
                          <p className="text-sm font-medium">{result.title}</p>
                          {result.reason && <p className="mt-1 text-xs text-muted">{result.reason}</p>}
                          {!!result.matchedOn?.length && <p className="mt-1 text-xs text-muted">{result.matchedOn.slice(0, 3).join(" · ")}</p>}
                        </div>
                      </a>
                    ))}
                  </div>
                ) : !aiSearchLoading ? (
                  <p className="text-xs text-muted/50 py-4 text-center">
                    {t.navbar?.aiSearchNoResults || "未找到匹配结果，试试换个描述方式"}
                  </p>
                ) : null}
              </div>
            )}

            {browseDirectories && browseLibraryId && (
              <div className="mt-5 flex flex-wrap items-center gap-1 text-xs text-muted">
                <button
                  onClick={() => navigateDirectory("")}
                  className={`rounded-md px-2 py-1 transition-colors hover:bg-card-hover hover:text-foreground ${
                    directory === "" ? "text-foreground" : ""
                  }`}
                >
                  全部
                </button>
                {directoryCrumbs.map((crumb) => (
                  <span key={crumb.path} className="flex min-w-0 max-w-full items-center gap-1 break-all">
                    <ChevronRight className="h-3 w-3 opacity-50" />
                    <button
                      onClick={() => navigateDirectory(crumb.path)}
                      className={`rounded-md px-2 py-1 transition-colors hover:bg-card-hover hover:text-foreground ${
                        directory === crumb.path ? "text-foreground" : ""
                      }`}
                    >
                      {crumb.name}
                    </button>
                  </span>
                ))}
                {directoriesLoading && (
                  <span className="ml-1 text-[11px] opacity-60">加载中…</span>
                )}
              </div>
            )}

            <div className="flex flex-wrap items-baseline gap-x-3">
              <h2 className={browseDirectories ? "mb-3 mt-2 break-all text-base font-semibold text-foreground" : "sr-only"}>
                {browseDirectories
                  ? directory === "" ? "全部目录" : directoryCrumbs[directoryCrumbs.length - 1]?.name || "目录"
                  : mode === "files" ? "全部文件" : "全部作品"}
              </h2>
              {browseDirectories && directoryTotal > 0 && <span className="text-xs text-muted">{directoryTotal} 个目录</span>}
              {activePage > 1 && <span className="mb-4 text-xs text-muted">第 {activePage} 页</span>}
            </div>
            {viewMode === "flat" && (
              <svg className="absolute pointer-events-none" width="0" height="0" aria-hidden="true" focusable="false">
                <defs>
                  <filter id="shelf-flat-detail" x="0" y="0" width="100%" height="100%" colorInterpolationFilters="sRGB">
                    <feConvolveMatrix order="3" kernelMatrix="0 -0.035 0 -0.035 1.14 -0.035 0 -0.035 0" divisor="1" edgeMode="duplicate" preserveAlpha="true" />
                  </filter>
                </defs>
              </svg>
            )}
            <div className={`transition-opacity duration-200 ${fetching ? "opacity-50 pointer-events-none" : "opacity-100"}`}>
            {listError || (browseDirectories && directoryError) ? (
              <p role="alert" className="py-12 text-center text-sm text-muted">{listError || "目录加载失败"}</p>
            ) : waitingDirectory ? null : fileList.files.length > 0 || sortedComics.length > 0 || (browseDirectories && directoryNodes.length > 0) ? (
              <div className={cardsClass} data-flat={viewMode === "flat" ? "" : undefined}>
                {browseDirectories && directoryNodes.map((node) => (
                  <DirectoryCard
                    key={`dir:${node.path}`}
                    node={node}
                    files={mode === "files"}
                    viewMode={layout}
                    onOpen={(target) => {
                      navigateDirectory(target.path);
                      window.scrollTo({ top: 0, behavior: "smooth" });
                    }}
                  />
                ))}
                {readOnly && fileList.files.map(file => (
                  <ShelfFileCard key={file.id} file={file} viewMode={layout} focused={file.id === focus}
                    canManage={isAdmin || accessibleLibraries.some(lib => lib.id === file.libraryId && lib.canManage)} />
                ))}
                {!readOnly && sortedComics.map((comic, index) => (
                    <ScrollReveal key={comic.id} className={viewMode === "flat" ? "shelf-flat-slot" : undefined}
                      disabled={index < 20} delay={index >= 20 ? (index - 20) % 6 * 50 : 0}>
                    <ComicCard
                      comic={comic}
                      fileBadge={fileBadge(workById.get(comic.id))}
                      shelf={{
                        cloud: workById.get(comic.id)?.libraryId.startsWith("d115_"),
                        ...shelfQuantity(workById.get(comic.id), locale === 'en'),
                        formats: workById.get(comic.id)?.formats ?? [],
                        onFavorite: toggleWorkFavorite,
                      }}
                      isReal={useRealData}
                      viewMode={viewMode}
                      batchMode={batchMode}
                      isSelected={selectedIds.has(comic.id)}
                      onSelect={toggleSelect}
                      draggable={sortBy === "custom" && !batchMode}
                      onDragStart={handleDragStart}
                      onDragOver={handleDragOver}
                      onDragEnd={handleDragEnd}
                      isDragOver={dragOverId === comic.id}
                      isDragging={dragId === comic.id}
                      tagData={comic.tagData}
                      showTags={layout === "list"}
                      animationIndex={index < 20 ? index : undefined}
                      isRemoving={removingIds.has(comic.id)}
                      onContextMenu={(e, c) => {
                        setContextMenu({ x: e.clientX, y: e.clientY, comic: c });
                      }}
                    />
                    </ScrollReveal>
                ))}
              </div>
            ) : fetching ? null : readOnly ? (
              <p className="py-16 text-center text-sm text-muted">{mode === "files" ? "没有匹配的文件" : "没有匹配的作品"}</p>
            ) : (
              <div className="flex flex-col items-center justify-center py-24 sm:py-32 text-center">
                <BookOpen className="mb-4 text-muted" size={32} strokeWidth={1.5} aria-hidden />
                <h3 className="mb-2 text-lg font-medium text-foreground/80">
                  {emptyLibrary ? t.home.emptyLibrary : t.home.noMatchingComics}
                </h3>
                <p className="max-w-sm text-sm text-muted mb-5">
                  {emptyLibrary
                    ? selectedLibraryIds.length > 0
                      ? "当前书库还没有内容，你可以切换到全部，或去书库管理中扫描/导入内容。"
                      : t.home.emptyLibraryHint
                    : t.home.noMatchingHint}
                </p>
                {/* 引导性操作按钮 */}
                <div className="flex flex-wrap items-center justify-center gap-3">
                  {emptyLibrary ? (
                    <>
                      {canUpload && <button onClick={handleUpload} className="library-primary">
                        <Upload size={16} />{t.dataExport?.uploadFiles || "上传文件"}
                      </button>}
                      {isAdmin && (localTargets.length ? (
                        <button onClick={handleScanLibrary} disabled={scanningLibrary} className="px-3 py-2 text-sm hover:text-accent disabled:opacity-50">
                          {t.dataExport?.scanDirs || "扫描目录"}
                        </button>
                      ) : (
                        <button type="button" className="library-primary" onClick={() => router.push("/settings?tab=libraries")}>管理书库</button>
                      ))}
                    </>
                  ) : (
                    <button onClick={favoritesOnly ? () => setFavoritesOnly(false) : clearFilters} className="library-primary">
                      {t.dataExport?.clearFilters || "清除筛选条件"}
                    </button>
                  )}
                </div>
              </div>
            )}
            </div>

            {browseDirectories && directoryTotalPages > 1 && (
              <div className="mt-4 flex flex-wrap items-center justify-center gap-2 text-xs text-muted">
                <button onClick={() => setDirectoryPage(page => page - 1)} disabled={directoriesLoading || directoryPage <= 1}
                  className="rounded-lg border border-border/60 bg-card px-3 py-2 hover:text-accent disabled:opacity-40">上一页</button>
                <span>目录 {directoryPage} / {directoryTotalPages}</span>
                <button onClick={() => setDirectoryPage(page => page + 1)} disabled={directoriesLoading || directoryPage >= directoryTotalPages}
                  className="rounded-lg border border-border/60 bg-card px-3 py-2 hover:text-accent disabled:opacity-40">下一页</button>
              </div>
            )}

            {/* Pagination */}
            {effectiveTotalPages > 1 && (
              <div className="mt-6 sm:mt-8 flex flex-wrap items-center justify-center gap-1.5 sm:gap-2">
                <button
                  onClick={() => setActivePage(1)}
                  disabled={activePage === 1}
                  className="motion-button flex h-8 w-8 sm:h-9 sm:w-9 items-center justify-center rounded-lg border border-border/60 text-sm text-muted transition-colors hover:border-border hover:text-foreground disabled:opacity-30 disabled:pointer-events-none"
                  title={t.home.firstPage}
                >
                  «
                </button>
                <button
                  onClick={() => setActivePage((p) => Math.max(1, p - 1))}
                  disabled={activePage === 1}
                  className="motion-button flex h-8 w-8 sm:h-9 sm:w-9 items-center justify-center rounded-lg border border-border/60 text-sm text-muted transition-colors hover:border-border hover:text-foreground disabled:opacity-30 disabled:pointer-events-none"
                  title={t.home.prevPage}
                >
                  ‹
                </button>

                {(() => {
                  const pages: (number | string)[] = [];
                  const maxVisible = typeof window !== "undefined" && window.innerWidth < 640 ? 5 : 7;
                  if (effectiveTotalPages <= maxVisible) {
                    for (let i = 1; i <= effectiveTotalPages; i++) pages.push(i);
                  } else {
                    pages.push(1);
                    if (activePage > 3) pages.push("...");
                    const start = Math.max(2, activePage - 1);
                    const end = Math.min(effectiveTotalPages - 1, activePage + 1);
                    for (let i = start; i <= end; i++) pages.push(i);
                    if (activePage < effectiveTotalPages - 2) pages.push("...");
                    pages.push(effectiveTotalPages);
                  }
                  return pages.map((p, idx) =>
                    typeof p === "string" ? (
                      <span key={`ellipsis-${idx}`} className="px-0.5 sm:px-1 text-muted">
                        ...
                      </span>
                    ) : (
                      <button
                        key={p}
                        onClick={() => setActivePage(p)}
                        className={`flex h-8 min-w-[32px] sm:h-9 sm:min-w-[36px] items-center justify-center rounded-lg px-1.5 sm:px-2 text-xs sm:text-sm font-medium transition-colors ${
                          activePage === p
                            ? "bg-[var(--ym-action)] text-[color:var(--ym-on-action)]"
                            : "text-muted hover:text-foreground"
                        }`}
                      >
                        {p}
                      </button>
                    )
                  );
                })()}

                <button
                  onClick={() => setActivePage((p) => Math.min(effectiveTotalPages, p + 1))}
                  disabled={activePage === effectiveTotalPages}
                  className="motion-button flex h-8 w-8 sm:h-9 sm:w-9 items-center justify-center rounded-lg border border-border/60 text-sm text-muted transition-colors hover:border-border hover:text-foreground disabled:opacity-30 disabled:pointer-events-none"
                  title={t.home.nextPage}
                >
                  ›
                </button>
                <button
                  onClick={() => setActivePage(effectiveTotalPages)}
                  disabled={activePage === effectiveTotalPages}
                  className="motion-button flex h-8 w-8 sm:h-9 sm:w-9 items-center justify-center rounded-lg border border-border/60 text-sm text-muted transition-colors hover:border-border hover:text-foreground disabled:opacity-30 disabled:pointer-events-none"
                  title={t.home.lastPage}
                >
                  »
                </button>

                <span className="ml-2 sm:ml-3 text-xs text-muted">
                  {activePage} / {effectiveTotalPages}
                </span>

                {/* 页码跳转 */}
                <div className="ml-2 sm:ml-3 flex items-center gap-1">
                  <input
                    type="number"
                    min={1}
                    max={effectiveTotalPages}
                    placeholder={t.home.pageInputPlaceholder || "页码"}
                    className="w-14 sm:w-16 rounded-lg border border-border/60 bg-card px-2 py-1 text-xs text-center text-foreground outline-none focus:border-accent/50 transition-colors [appearance:textfield] [&::-webkit-outer-spin-button]:appearance-none [&::-webkit-inner-spin-button]:appearance-none"
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        const val = parseInt((e.target as HTMLInputElement).value, 10);
                        if (val >= 1 && val <= effectiveTotalPages) {
                          setActivePage(val);
                          (e.target as HTMLInputElement).value = "";
                          (e.target as HTMLInputElement).blur();
                        }
                      }
                    }}
                    onBlur={(e) => {
                      const val = parseInt(e.target.value, 10);
                      if (val >= 1 && val <= effectiveTotalPages) {
                        setActivePage(val);
                        e.target.value = "";
                      }
                    }}
                  />
                  <button
                    onClick={(e) => {
                      const input = (e.currentTarget as HTMLElement).previousElementSibling as HTMLInputElement;
                      const val = parseInt(input?.value, 10);
                      if (val >= 1 && val <= effectiveTotalPages) {
                        setActivePage(val);
                        input.value = "";
                      }
                    }}
                    className="motion-button rounded-lg border border-border/60 px-2 py-1 text-xs text-muted hover:text-foreground hover:border-border transition-colors"
                  >
                    {t.home.goToPage || "跳转"}
                  </button>
                </div>

                <div className="hidden sm:flex ml-4 items-center gap-1.5">
                  <LayoutGrid className="h-3.5 w-3.5 text-muted" />
                  <select
                    value={pageSize}
                    onChange={(e) => {
                      const newSize = parseInt(e.target.value);
                      setActivePage(1);
                      if (readOnly) {
                        setFilePageSize(newSize);
                        sessionStorage.setItem(`${account}:filePageSize`, String(newSize));
                        return;
                      }
                      setWorkPageSize(newSize);
                      fetch(apiPath("/api/site-settings"))
                        .then((r) => r.json())
                        .then((data) => {
                          fetch(apiPath("/api/site-settings"), {
                            method: "PUT",
                            headers: { "Content-Type": "application/json" },
                            body: JSON.stringify({ ...data, pageSize: newSize }),
                          });
                        })
                        .catch(() => {});
                    }}
                    className="motion-button rounded-lg border border-border/60 bg-card px-2 py-1 text-xs text-foreground outline-none focus:border-accent/50 transition-colors"
                  >
                    {[12, 24, 36, 48, 60, 96].map((n) => (
                      <option key={n} value={n}>{n}</option>
                    ))}
                  </select>
                </div>
              </div>
            )}
          </>
        )}
      </main>
    </div>

      {!readOnly && <>
      {/* Batch Toolbar */}
      {batchMode && selectedIds.size > 0 && (
        <BatchToolbar
          selectedCount={selectedIds.size}
          onCancel={exitBatchMode}
          onDelete={selectedWorksForDelete.some(work => work.libraryId.startsWith("d115_")) ? undefined : handleBatchDelete}
          onFavorite={handleBatchFavorite}
          onUnfavorite={handleBatchUnfavorite}
          onAddTags={handleBatchAddTags}
          onSetCategory={handleBatchSetCategory}
          onRemoveTags={handleBatchRemoveTags}
          onSetReadingStatus={handleBatchSetReadingStatus}
          onAISuggestTags={aiConfigured ? handleAIBatchSuggestTags : undefined}
          aiTagsLoading={aiTagsLoading}
          onAISuggestCategory={aiConfigured ? handleAIBatchSuggestCategory : undefined}
          aiCategoryLoading={aiCategoryLoading}
          isAdmin={hasManageableLibrary}
          deleteFileCount={deleteFileCount}
          deleteDirectoryCount={deleteDirectoryCount}
          deleteSpansDirectories={deleteSpansDirectories}
        />
      )}

      {/* Merge Group Dialog */}

      {/* Add to Group Dialog */}
      {/* 漫画右键菜单 */}
      {contextMenu && (
        <ComicContextMenu
          x={contextMenu.x}
          y={contextMenu.y}
          comicId={contextMenu.comic.id}
          comicTitle={contextMenu.comic.title}
          isFavorite={contextMenu.comic.isFavorite}
          isAdmin={hasManageableLibrary}
          canFavorite={true}
          canDelete={!workById.get(contextMenu.comic.id)?.libraryId.startsWith("d115_")}
          onClose={() => setContextMenu(null)}
          onRead={(id) => {
            const c = sortedComics.find((c) => c.id === id);
            if (c) {
              const isNovel = c.type === "novel" || (!c.type && c.filename && /\.(txt|epub|mobi|azw3|html|htm)$/i.test(c.filename));
              router.push(c.readHref || c.detailHref || (isNovel ? `/novel/${id}` : `/reader/${id}`), c.readState);
            }
          }}
          onDetail={() => router.push(contextMenu.comic.detailHref || `/work/${contextMenu.comic.id}`)}
          onToggleFavorite={toggleWorkFavorite}
          onDelete={async (id) => {
            setRemovingIds(new Set([id]));
            setTimeout(async () => {
              try {
                await batchWorkOperation("delete", worksFor([id]));
                await refreshShelf();
                toast.success(t.comicDetail?.deleteSuccess || "删除成功");
              } catch (reason) {
                toast.error(typeof reason === "object" && reason && "message" in reason ? String(reason.message) : "删除失败");
              } finally {
                setRemovingIds(new Set());
              }
            }, 400);
          }}
        />
      )}

      {/* 右键菜单"加入合集"弹窗 */}

      {/* Duplicate Detector */}
      <DuplicateDetector
        open={showDuplicates}
        onClose={() => setShowDuplicates(false)}
        onDeleted={refreshShelf}
      />

      {/* Unified Upload Dialog */}
      <UploadDialog
        open={uploadDialogOpen}
        onClose={() => setUploadDialogOpen(false)}
        defaultLibraryId={localTargets.length === 1 ? localTargets[0].id : ""}
        onUploaded={refreshShelf}
      />
      </>}
    </div>
  );
}
