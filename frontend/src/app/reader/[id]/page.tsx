"use client";

import { lazy, Suspense, useState, useEffect, useCallback, useRef, useMemo } from "react";
import { useParams, useRouter } from "next/navigation";
import { useLocation } from "react-router-dom";
import {
  useComicPages,
  useComicDetail,
  toggleComicFavorite,
  updateComicRating,
  addComicTags,
  removeComicTag,
  clearAllComicTags,
} from "@/hooks/useComics";
import { defaultReaderOptions, type ComicReadingMode, type ReadingDirection } from "@/types/reader";
import { prefetchFirstSpread, NextSpread, SpreadReady } from '@/hooks/useImagePreloader';
import { useAuth } from '@/lib/auth-context';
import { drivePageUrls, ReaderPreloads } from '@/lib/reader/imagePreload';
import ReaderToolbar from "@/components/reader/ReaderToolbar";
import { calculateReadingProgress } from "@/lib/progress";
import ReaderDirectory from "@/components/reader/ReaderDirectory";
import ReaderThumbnails from "@/components/reader/ReaderThumbnails";
import { ReaderPanel, ReaderShortcuts, ReaderStatus } from "@/components/reader/ReaderPanel";
import { directoryPosition, readerDirectory } from "@/components/reader/readerPanelModel";
import panel from "@/components/reader/ReaderPanels.module.css";
import type { ReaderTheme } from "@/components/reader/ReaderToolbar";
import { useTheme } from "@/lib/theme-context";
import ReaderOptionsPanel from "@/components/reader/ReaderOptionsPanel";
import { Heart, Star, X, Plus, Info, Keyboard, Trash2, ExternalLink, Hand } from "lucide-react";
import { useTranslation, useLocale } from "@/lib/i18n";
import ForbiddenPage from "@/components/ForbiddenPage";
import AIChatPanel from "@/components/reader/AIChatPanel";
import PageTranslateOverlay from "@/components/reader/PageTranslateOverlay";
import { useAIStatus } from "@/hooks/useAIStatus";
import { useReaderOptions } from "@/hooks/useReaderOptions";
import { useComicBookmarks } from "@/hooks/useComicBookmarks";
import { useCoverAmbientColor } from "@/hooks/useCoverAmbientColor";
import BookmarkPanel from "@/components/reader/BookmarkPanel";
import { useReadingActivity } from "@/hooks/useReadingActivity";
import { useReadingRecall } from "@/hooks/useReadingRecall";
import { chapterTitle } from "@/lib/reader/workFolio";
import { apiPath, appPath } from "@/lib/base-path";
import { buildWorkReaderPath, parseReaderNavigation } from "@/lib/work-model";
import { RelatedEditions, UnitEditions } from "@/components/EditionPicker";
import { fetchWork } from "@/api/works";
import type { Work, WorkUnit } from "@/types/work";
import {
  buildUnitReaderPath,
  findActiveWorkUnit,
  driveOpening,
  openingPage,
  slicePagesForUnit,
} from "@/lib/reader/workNavigation";
import {
  adjacentReaderPage,
  anchorFromContinuousPage,
  anchorFromUnitPage,
  buildContinuousPages,
  continuousIndexForAnchor,
  isAtBackwardBoundary,
  isAtForwardBoundary,
  locateContinuousPage,
  shouldAutoAdvanceChapter,
  type ReadingAnchor,
} from "@/lib/reader/continuousReading";
import { buildWorkReadingContext } from "@/lib/reading-progress";

const SinglePageView = lazy(() => import("@/components/reader/SinglePageView"));
const DoublePageView = lazy(() => import("@/components/reader/DoublePageView"));
const WebtoonView = lazy(() => import("@/components/reader/WebtoonView"));
const HorizontalStripView = lazy(() => import("@/components/reader/HorizontalStripView"));
const PdfView = lazy(() => import("@/components/reader/PdfView"));
const RealisticBookView = lazy(() => import("@/components/reader/RealisticBookView"));

export default function ReaderPage() {
  const params = useParams();
  const router = useRouter();
  const location = useLocation();
  const comicId = params.id as string;
  const readerNavigation = useMemo(
    () => parseReaderNavigation(location.search),
    [location.search],
  );
  const readerOptionsScope = readerNavigation.workId
    ? `work:${readerNavigation.workId}`
    : `comic:${comicId}`;
  const [readerWork, setReaderWork] = useState<Work | null>(null);
  const [workLoading, setWorkLoading] = useState(false);
  const [workError, setWorkError] = useState<string | null>(null);
  const t = useTranslation();
  const { locale } = useLocale();
  const { aiConfigured } = useAIStatus();
  const uid = useAuth().user?.id;
  const staged = useMemo(() => new ReaderPreloads(), [uid, readerOptionsScope]);
  const [handoff, setHandoff] = useState<{ owner: ReaderPreloads; unit: WorkUnit; urls: string[] }>();
  const {
    pages: fetchedPages,
    libraryId: pageLibraryId,
    title: apiTitle,
    isNovel,
    isPdf,
    loading: checkingPages,
    error: apiError,
  } = useComicPages(comicId);
  const driveBook = comicId.startsWith("c115_");
  const opening = openingPage(location.state?.opening, readerNavigation, comicId);
  const prepared = checkingPages && !apiError && opening && handoff?.owner === staged &&
    handoff.unit.id === opening.unitId && handoff.unit.comicId === comicId && handoff.unit.workId === opening.workId &&
    handoff.urls[opening.page] ? handoff.urls : undefined;
  const apiPages = prepared ?? fetchedPages;
  const apiLoading = checkingPages && !prepared;
  useEffect(() => {
    if (!checkingPages && handoff?.unit.comicId === comicId) setHandoff(undefined);
  }, [checkingPages, comicId, handoff]);
  // A first unindexed read can replace a placeholder volume with actual chapter windows.
  const awaitCloudIndex = driveBook && !opening && !apiError && apiLoading;
  const libraryId = pageLibraryId || (readerWork?.id === readerNavigation.workId ? readerWork.libraryId : opening?.libraryId);
  const { options: readerOpts, updateOptions: updateReaderOpts, loaded: optsLoaded,
    error: optionsError, reset: resetOptions, inherited, hasOverride } =
    useReaderOptions(readerOptionsScope, libraryId);

  // 检测受限浏览器 — 微信/夸克/UC/百度等 WebView 不支持 PDF.js，需降级为后端图片渲染模式
  const isRestrictedBrowser = typeof navigator !== "undefined" && /micromessenger|wechat|quark|ucbrowser|baiduboxapp/i.test(navigator.userAgent);
  // 在受限浏览器中 PDF 使用后端图片渲染，不走 PdfView
  const usePdfView = isPdf && !isRestrictedBrowser;

  // Determine data source
  const [pdfTotalPages, setPdfTotalPages] = useState<number | null>(null);
  useEffect(() => { setPdfTotalPages(null); }, [comicId]);
  const physicalPages = useMemo(
    () => pdfTotalPages && usePdfView
      ? Array.from(
        { length: pdfTotalPages },
        (_, i) => apiPath(`/api/comics/${comicId}/page/${i}`),
      )
      : apiPages,
    [apiPages, comicId, pdfTotalPages, usePdfView],
  );
  const activeUnit = useMemo(
    () => readerWork
      ? findActiveWorkUnit(readerWork, readerNavigation, comicId)
      : null,
    [comicId, readerNavigation, readerWork],
  );
  const pages = useMemo(
    () => slicePagesForUnit(physicalPages, activeUnit),
    [activeUnit, physicalPages],
  );
  const readerWindowReady = !readerNavigation.workId || activeUnit !== null;
  const unitResolutionError =
    readerWork && readerNavigation.workId && !activeUnit
      ? "Requested unit does not belong to this comic"
      : null;
  const navigationKey = `${comicId}:${location.search}`;
  const [restoredKey, setRestoredKey] = useState("");
  const [departingKey, setDepartingKey] = useState("");
  const [jumpVersion, setJumpVersion] = useState(0);
  const restoring = readerWindowReady && pages.length > 0 && restoredKey !== navigationKey;
  const isLoading = apiLoading || workLoading || restoring || departingKey === navigationKey;
  useEffect(() => setDepartingKey(""), [navigationKey]);
  const useRealData = pages.length > 0;

  useEffect(() => {
    if (!readerNavigation.workId) {
      setReaderWork(null);
      setWorkLoading(false);
      setWorkError(null);
      return;
    }
    if (awaitCloudIndex) {
      setReaderWork(null);
      setWorkLoading(true);
      return;
    }
    if (driveBook && apiError) {
      setWorkLoading(false);
      return;
    }
    // Chapters of one archive are already in the loaded work. Never expand editions into seriesVolumes.
    if (readerWork?.id === readerNavigation.workId && readerWork.units.some((unit) =>
      unit.comicId === comicId && (!readerNavigation.unitId || unit.id === readerNavigation.unitId),
    )) {
      setWorkLoading(false);
      setWorkError(null);
      return;
    }
    let cancelled = false;
    const request = new AbortController();
    setWorkLoading(true);
    setWorkError(null);
    fetchWork(readerNavigation.workId, { unitId: readerNavigation.unitId, comicId }, request.signal)
      .then((work) => {
        if (!cancelled) setReaderWork(work);
      })
      .catch((error) => {
        if (!cancelled) {
          setReaderWork(null);
          setWorkError(
            error instanceof Error ? error.message : "Work not found",
          );
        }
      })
      .finally(() => {
        if (!cancelled) setWorkLoading(false);
      });
    return () => {
      cancelled = true;
      request.abort();
    };
  }, [readerNavigation.workId, readerNavigation.unitId, comicId, awaitCloudIndex, driveBook, apiError]);

  // Redirect novel files to the dedicated novel reader
  useEffect(() => {
    if (isNovel && !apiLoading && !apiError) {
      router.replace(`/novel/${comicId}`);
    }
  }, [isNovel, apiLoading, apiError, comicId, router]);

  // State
  const [currentPage, setCurrentPage] = useState(0);
  const [mode, setMode] = useState<ComicReadingMode>(defaultReaderOptions.mode);
  const [isSmallScreen, setIsSmallScreen] = useState(() => typeof window !== "undefined" && window.matchMedia("(max-width: 767px)").matches);
  const [isLandscape, setIsLandscape] = useState(() => typeof window !== "undefined" && window.innerWidth > window.innerHeight)
  useEffect(() => {
    const mql = window.matchMedia("(max-width: 767px)");
    const handler = (e: MediaQueryListEvent) => setIsSmallScreen(e.matches);
    mql.addEventListener("change", handler);
    setIsSmallScreen(mql.matches);
    return () => mql.removeEventListener("change", handler);
  }, []);
  useEffect(() => {
    const mql = window.matchMedia("(orientation: landscape)");
    const handler = (e: MediaQueryListEvent) => setIsLandscape(e.matches);
    mql.addEventListener("change", handler);
    setIsLandscape(mql.matches);
    return () => mql.removeEventListener("change", handler);
  }, []);
  // 尊重用户显式选择的阅读模式；小屏仅用于 UI 布局和提示，不再强制双页降级为单页。
  const effectiveMode: ComicReadingMode = mode;
  useEffect(() => {
    if (typeof window === "undefined") return;
    const isMobile = window.matchMedia("(max-width: 767px)").matches;
    if (!isMobile) return;
    const KEY = "nowen-reader:gesture-hint-seen";
    if (localStorage.getItem(KEY)) return;
    const timer = setTimeout(() => {
      setShowGestureHint(true);
      localStorage.setItem(KEY, "1");
      setTimeout(() => setShowGestureHint(false), 5000);
    }, 1200);
    return () => clearTimeout(timer);
  }, []);
  const [direction, setDirection] = useState<ReadingDirection>(defaultReaderOptions.direction);
  const [toolbarVisible, setToolbarVisible] = useState(true);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [showInfoPanel, setShowInfoPanel] = useState(false);
  const [showBookmarkPanel, setShowBookmarkPanel] = useState(false);
  const [showOptionsPanel, setShowOptionsPanel] = useState(false);
  const [showOverlay, setShowOverlay] = useState(false);
  const [showGestureHint, setShowGestureHint] = useState(false);
  const [autoPageActive, setAutoPageActive] = useState(false);
  const [showShortcutsHelp, setShowShortcutsHelp] = useState(false);
  const [immersiveMode, setImmersiveMode] = useState(false);
  const [showThumbnails, setShowThumbnails] = useState(false);
  const [assistant, setAssistant] = useState<"chat" | "translate" | null>(null);
  useEffect(() => setAssistant(null), [navigationKey]);
  // Realistic flip: preference from settings + session override
  const [realisticFlipSessionOverride, setRealisticFlipSessionOverride] = useState<boolean | null>(null);
  const preferredRealisticFlip = readerOpts.pageFlipEffect === "realistic";
  const realisticFlipEnabled = realisticFlipSessionOverride ?? preferredRealisticFlip;
  const [newTag, setNewTag] = useState("");
  const [isFavorite, setIsFavorite] = useState(false);
  const [rating, setRating] = useState<number>(0);
  const [readerTheme, setReaderTheme] = useState<ReaderTheme>("night");
  const { theme: globalTheme, toggleTheme: globalToggleTheme } = useTheme();

  // 系列跨卷连续阅读
  const seriesVolumes = useMemo(
    () => [...(readerWork?.units ?? [])].sort((left, right) => left.sortIndex - right.sortIndex),
    [readerWork],
  );
  const seriesName = readerWork?.title ?? "";
  const [showChapterDrawer, setShowChapterDrawer] = useState(false);
  const [extraFiles, setExtraFiles] = useState<Record<string, string[]>>({});
  const pendingContinuousAnchorRef = useRef<ReadingAnchor | null>(null);
  const currentChapterRef = useRef<HTMLButtonElement | null>(null);
  // 无感跳转过渡提示
  const [volumeTransitionHint, setVolumeTransitionHint] = useState<string | null>(null);
  const transitionTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  // 工具栏交互状态（正在拖进度条/输入页码时不自动隐藏）
  const [toolbarInteracting, setToolbarInteracting] = useState(false);
  // 首次使用手势引导
  const [showGestureGuide, setShowGestureGuide] = useState(false);

  // 从选项同步模式、方向
  useEffect(() => {
    if (!optsLoaded) return;
    setMode(readerOpts.mode);
    setDirection(readerOpts.mode === 'webtoon' ? 'ttb' : readerOpts.direction === 'ttb' ? defaultReaderOptions.direction : readerOpts.direction);
  }, [optsLoaded, readerOptionsScope, readerOpts.mode, readerOpts.direction]);

  useEffect(() => {
    if (optsLoaded && readerOpts.defaultOverlay) setShowOverlay(true);
  }, [optsLoaded, readerOptionsScope, readerOpts.defaultOverlay]);

  // Sync readerTheme with the configured reader background
  useEffect(() => {
    if (readerOpts.readerBackground === "day") {
      setReaderTheme("day");
      return;
    }
    if (readerOpts.readerBackground === "night") {
      setReaderTheme("night");
      return;
    }
    setReaderTheme(globalTheme === "light" ? "day" : "night");
  }, [globalTheme, readerOpts.readerBackground]);

  // 首次使用手势引导
  useEffect(() => {
    try {
      const key = "nowen-reader-gesture-guide-shown";
      if (!localStorage.getItem(key)) {
        setShowGestureGuide(true);
        localStorage.setItem(key, "1");
        setTimeout(() => setShowGestureGuide(false), 5000);
      }
    } catch {}
  }, []);

  // 阅读器工具条常驻（与腾讯一致），只有沉浸模式才收起
  useEffect(() => {
    setToolbarVisible(!immersiveMode);
  }, [immersiveMode]);

  // 阅读页专属滚动条样式
  useEffect(() => {
    document.documentElement.classList.add("reader-page");
    return () => document.documentElement.classList.remove("reader-page");
  }, []);

  // 系列导航辅助函数
  const continuousReadingEnabled = readerOpts.continuousReading;
  const continuousScrollEnabled =
    (effectiveMode === "webtoon" || effectiveMode === "strip") && continuousReadingEnabled;
  const continuousStartIdx = useMemo(
    () => seriesVolumes.findIndex((volume) => volume.id === activeUnit?.id),
    [seriesVolumes, activeUnit],
  );
  const continuousPages = useMemo(() => {
    if (continuousStartIdx < 0 || !continuousScrollEnabled) return [];
    const units: WorkUnit[] = [];
    const byUnit: Record<string, string[]> = {};
    for (let i = continuousStartIdx; i < seriesVolumes.length; i++) {
      const unit = seriesVolumes[i];
      const file = unit.comicId === comicId ? physicalPages : extraFiles[unit.comicId];
      if (!file?.length) break;
      units.push(unit);
      byUnit[unit.id] = slicePagesForUnit(file, unit);
    }
    return buildContinuousPages(units, byUnit);
  }, [continuousScrollEnabled, continuousStartIdx, comicId, extraFiles, physicalPages, seriesVolumes]);
  const readerPages = useMemo(
    () => continuousPages.length ? continuousPages.map((page) => page.url) : pages,
    [continuousPages, pages],
  );
  const visiblePage = locateContinuousPage(continuousPages, currentPage);
  const navigationUnitId = visiblePage?.unitId ?? activeUnit?.id;
  const currentVolumeIdx = useMemo(
    () => seriesVolumes.findIndex((unit) => unit.id === navigationUnitId),
    [seriesVolumes, navigationUnitId],
  );
  const visibleUnit = seriesVolumes[currentVolumeIdx] ?? activeUnit;
  const directory = useMemo(() => readerDirectory(seriesVolumes), [seriesVolumes]);
  const chapterPosition = directoryPosition(directory, currentVolumeIdx);
  const prevVolume = currentVolumeIdx > 0 ? seriesVolumes[currentVolumeIdx - 1] : null;
  const nextVolume = currentVolumeIdx >= 0 ? seriesVolumes[currentVolumeIdx + 1] : null;
  const currentChapterTitle = visibleUnit && chapterTitle(visibleUnit, locale === 'en');
  const title = currentChapterTitle || seriesName || apiTitle || t.reader.unknownComic;
  const visibleComicId = visiblePage?.comicId ?? comicId;
  const { comic: detail, loading: detailLoading, refetch: refetchDetail } = useComicDetail(visibleComicId);
  const comicDetail = detail?.id === visibleComicId ? detail : null;
  const ambientColors = useCoverAmbientColor(visibleComicId, comicDetail?.coverUrl);
  const visibleRelativePage = visiblePage?.relativePage ?? currentPage;
  const absoluteCurrentPage = visiblePage?.absolutePage ?? (activeUnit?.startPage ?? 0) + currentPage;
  const fileTotal = visibleComicId === comicId ? physicalPages.length : extraFiles[visibleComicId]?.length ?? 0;
  const workReadingContext = buildWorkReadingContext(readerNavigation.workId, visibleUnit, visibleRelativePage);
  const { finish } = useReadingActivity({
    comicId: visibleComicId,
    sessionKey: navigationUnitId || visibleComicId,
    enabled: !isLoading && !checkingPages && !apiError && !workError && readerWindowReady && restoredKey === navigationKey && pages.length > 0,
    page: absoluteCurrentPage,
    totalPages: fileTotal,
    trackProgress: readerOpts.progressTracking,
    ...workReadingContext,
  });
  useReadingRecall(
    optsLoaded && readerOpts.detailRecall && !checkingPages && !apiError && !workError && !isLoading && readerWindowReady && restoredKey === navigationKey && readerOpts.progressTracking !== false,
    readerNavigation.workId, navigationUnitId, visibleComicId, absoluteCurrentPage, readerPages[currentPage],
  );
  const switchingEdition = useRef(false);
  const openEdition = async (edition: WorkUnit, page: number) => {
    if (!readerWork || switchingEdition.current || edition.id === navigationUnitId) return;
    switchingEdition.current = true;
    if (transitionTimerRef.current) clearTimeout(transitionTimerRef.current);
    await finish();
    setShowInfoPanel(false);
    setShowChapterDrawer(false);
    router.replace(buildWorkReaderPath(readerWork, edition, page), location.state);
  };
  useEffect(() => { switchingEdition.current = false; }, [navigationKey]);
  const handleBack = useCallback(async () => {
    await finish();
    const workId = readerNavigation.workId;
    if (!workId) return router.back("/books");
    const detail = `/work/${encodeURIComponent(workId)}`;
    if (location.state?.fromWorkDetail === workId) return router.back(detail);
    router.replace(detail);
  }, [finish, readerNavigation.workId, location.state, router]);

  useEffect(() => {
    if (!restoring || !optsLoaded || apiLoading || workLoading) return;
    const requested = readerNavigation.startPage;
    if (requested === null && !activeUnit && readerOpts.progressTracking && detailLoading) return;
    const saved = activeUnit ? activeUnit.lastReadPage : comicDetail?.lastReadPage;
    const page = requested !== null
      ? requested - (activeUnit?.startPage ?? 0)
      : readerOpts.progressTracking ? saved ?? 0 : 0;
    setCurrentPage(Math.max(0, Math.min(pages.length - 1, page)));
    setRestoredKey(navigationKey);
  }, [restoring, optsLoaded, apiLoading, workLoading, detailLoading, readerNavigation.startPage,
    activeUnit, readerOpts.progressTracking, comicDetail, pages.length, navigationKey]);

  const displayedId = useRef(visibleComicId);
  useEffect(() => {
    displayedId.current = visibleComicId;
    setNewTag("");
  }, [visibleComicId]);
  useEffect(() => {
    setIsFavorite(comicDetail?.isFavorite ?? false);
    setRating(comicDetail?.rating ?? 0);
  }, [comicDetail]);
  const { bookmarks, isBookmarked, toggleBookmark, removeBookmark,
    ready: marksReady, error: marksError } = useComicBookmarks(visibleComicId);
  const chapterPages = useMemo(() => visibleUnit && visibleUnit !== activeUnit
    ? slicePagesForUnit(visibleComicId === comicId ? physicalPages : extraFiles[visibleComicId], visibleUnit)
    : pages, [visibleUnit, activeUnit, visibleComicId, comicId, physicalPages, extraFiles, pages]);
  const getCurrentReadingAnchor = useCallback((): ReadingAnchor | null => {
    if (continuousScrollEnabled) {
      return anchorFromContinuousPage(continuousPages, currentPage);
    }
    if (activeUnit) {
      return anchorFromUnitPage(activeUnit, currentPage);
    }
    return null;
  }, [
    activeUnit,
    continuousPages,
    continuousScrollEnabled,
    currentPage,
  ]);
  const setReaderPage = useCallback((page: number, totalPages: number) => {
    const clamped = Math.max(0, Math.min(Math.max(0, totalPages - 1), page));
    setCurrentPage(clamped);
  }, []);
  const enterContinuousAtAnchor = useCallback((anchor: ReadingAnchor | null) => {
    if (!anchor) return;
    pendingContinuousAnchorRef.current = anchor;
    const index = continuousIndexForAnchor(continuousPages, anchor);
    if (index >= 0) {
      pendingContinuousAnchorRef.current = null;
      setReaderPage(index, continuousPages.length);
    }
  }, [continuousPages, setReaderPage]);
  const leaveContinuousAtAnchor = useCallback((anchor: ReadingAnchor | null) => {
    if (!anchor || !visibleUnit || !readerNavigation.workId) return;
    if (visibleUnit.id === activeUnit?.id) {
      setReaderPage(anchor.relativePage, pages.length);
      return;
    }
    // React Router can commit one render after the mode switch; never report against the old route.
    setDepartingKey(navigationKey);
    router.replace(buildUnitReaderPath(readerNavigation.workId, visibleUnit, anchor.absolutePage), location.state);
  }, [activeUnit, navigationKey, pages.length, readerNavigation.workId, location.state, router, setReaderPage, visibleUnit]);

  useEffect(() => {
    if (!continuousScrollEnabled || !pendingContinuousAnchorRef.current) return;
    const index = continuousIndexForAnchor(
      continuousPages,
      pendingContinuousAnchorRef.current,
    );
    if (index < 0) return;
    pendingContinuousAnchorRef.current = null;
    setReaderPage(index, continuousPages.length);
  }, [continuousPages, continuousScrollEnabled, setReaderPage]);

  useEffect(() => {
    const clear = () => {
      staged.retain([], []);
      setHandoff(undefined);
    };
    const hidden = () => { if (document.hidden) clear(); };
    document.addEventListener('visibilitychange', hidden);
    window.addEventListener('pagehide', clear);
    return () => {
      document.removeEventListener('visibilitychange', hidden);
      window.removeEventListener('pagehide', clear);
      clear();
    };
  }, [staged]);
  const [activeTab, setActiveTab] = useState(() => !document.hidden);
  useEffect(() => {
    const changed = () => setActiveTab(!document.hidden);
    document.addEventListener('visibilitychange', changed);
    return () => document.removeEventListener('visibilitychange', changed);
  }, []);
  const [readyFile, setReadyFile] = useState('');
  const fileKey = `${navigationKey}:${visibleComicId}`;
  const onSpreadReady = useCallback(() => setReadyFile(fileKey), [fileKey]);
  const canPrepareNext = !visibleComicId.startsWith('c115_') || readyFile === fileKey;
  const pageLead = Math.min(6, Math.max(0, readerOpts.preloadCount));
  const nearBoundary = chapterPages.length > 0 && visibleRelativePage >= chapterPages.length - Math.max(2, pageLead);
  const followingFile = nextVolume && (nextVolume.comicId === comicId ? physicalPages : extraFiles[nextVolume.comicId]);
  useEffect(() => {
    if (!nextVolume || !activeTab || isLoading || !canPrepareNext || !nearBoundary || !continuousReadingEnabled || pageLead <= 0) return;
    const id = nextVolume.comicId;
    const cloud = id.startsWith('c115_');
    const net = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection;
    if (cloud && (net?.saveData || !nextVolume.pageCount)) return;
    const controller = new AbortController();
    const { signal } = controller;
    const prepare = async () => {
      const file = followingFile;
      if (!file) {
        const prefix = `/api/comics/${encodeURIComponent(id)}/`;
        const response = await fetch(apiPath(`${prefix}pages${cloud ? '?indexed=1&compact=1' : ''}`), { signal });
        if (response.status !== 200) return;
        const data = await response.json();
        if (signal.aborted || data?.comicId !== id || data.isNovel) return;
        const urls: string[] = cloud && data.compact ? drivePageUrls(apiPath(`${prefix}page/`), data.totalPages)
          : data.pages?.map((p: {url: string}) => apiPath(p.url));
        if (!urls?.length) return;
        setExtraFiles(old => ({ ...old, [id]: urls }));
        return;
      }
      if (continuousScrollEnabled && id === visibleComicId) return;
      const first = slicePagesForUnit(file, nextVolume).slice(0, Math.min(cloud ? 3 : 2, pageLead));
      staged.retain([], first.map((url, index) => ({ url, page: nextVolume.startPage + index })));
      await prefetchFirstSpread(id, nextVolume.startPage, first, signal, staged);
    };
    const timer = window.setTimeout(() => { void prepare().catch(() => {}); }, cloud ? 220 : 0);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [activeTab, isLoading, canPrepareNext, continuousReadingEnabled, continuousScrollEnabled, nearBoundary, nextVolume, pageLead, followingFile, visibleComicId, staged]);

  useEffect(() => {
    if (!showChapterDrawer) return;
    const frame = requestAnimationFrame(() => {
      currentChapterRef.current?.scrollIntoView({ block: "center", behavior: "instant" });
    });
    return () => cancelAnimationFrame(frame);
  }, [showChapterDrawer, navigationUnitId]);

  useEffect(() => () => {
    if (transitionTimerRef.current) clearTimeout(transitionTimerRef.current);
    transitionTimerRef.current = null;
  }, [navigationKey]);

  const handleBoundaryReached = useCallback((dir: "next" | "prev", turnBack = false) => {
    const unit = dir === "next" ? nextVolume : prevVolume;
    if (!unit || !readerWork || transitionTimerRef.current) return;
    const page = unit.startPage + (turnBack ? Math.max(0, unit.pageCount - 1) : 0);
    const opening = driveOpening(readerWork, unit, page);
    const ready = dir === 'next' && opening && followingFile?.[page] && staged.ready(followingFile[page]);
    if (!ready) {
      const label = dir === "next" ? t.series.nextVolume : t.series.prevVolume;
      setVolumeTransitionHint(`${label}: ${chapterTitle(unit, locale === 'en')}`);
    }
    transitionTimerRef.current = setTimeout(() => {
      transitionTimerRef.current = null;
      setVolumeTransitionHint(null);
      if (ready && followingFile && staged.ready(followingFile[page])) {
        setHandoff({ owner: staged, unit, urls: followingFile });
      }
      router.replace(buildUnitReaderPath(readerNavigation.workId, unit, page), { ...location.state, opening });
    }, ready ? 0 : 300);
  }, [nextVolume, prevVolume, readerWork, readerNavigation.workId, location.state, router, t.series.nextVolume, t.series.prevVolume, locale, staged, followingFile]);

  const handleReaderBoundaryReached = useCallback((dir: "next" | "prev") => {
    if (shouldAutoAdvanceChapter(readerOpts.continuousReading, effectiveMode)) {
      handleBoundaryReached(dir, dir === 'prev');
    }
  }, [effectiveMode, handleBoundaryReached, readerOpts.continuousReading]);

  const turnPage = useCallback((direction: 1 | -1) => {
    const atBoundary = direction === 1 ? isAtForwardBoundary : isAtBackwardBoundary;
    if (atBoundary(effectiveMode, currentPage, readerPages.length, readerOpts.doubleCoverAlone)) {
      handleReaderBoundaryReached(direction === 1 ? "next" : "prev");
      return;
    }
    setReaderPage(adjacentReaderPage(effectiveMode, currentPage, direction, readerOpts.doubleCoverAlone), readerPages.length);
  }, [effectiveMode, currentPage, readerPages.length, readerOpts.doubleCoverAlone, handleReaderBoundaryReached, setReaderPage]);

  const panelOpen = showChapterDrawer || showInfoPanel || showOptionsPanel || showThumbnails
    || showShortcutsHelp || (showBookmarkPanel && marksReady) || showOverlay || showGestureGuide;
  const handleKeyDown = useCallback(
    (e: KeyboardEvent) => {
      // Dialogs own Escape and focus. In particular, closing a bookmark must not also leave the reader.
      if (panelOpen || e.defaultPrevented || e.isComposing) return;
      if (assistant && e.key === "Escape") {
        e.preventDefault();
        setAssistant(null);
        return;
      }
      if ((mode === "webtoon" || mode === "strip") && !immersiveMode && e.key !== "t" && e.key !== "?") return;

      const isForward =
        direction === "ltr"
          ? e.key === "ArrowRight" || e.key === "d"
          : e.key === "ArrowLeft" || e.key === "a";

      const isBack =
        direction === "ltr"
          ? e.key === "ArrowLeft" || e.key === "a"
          : e.key === "ArrowRight" || e.key === "d";

      if (isForward || e.key === "ArrowDown" || e.key === " ") {
        e.preventDefault();
        turnPage(1);
      } else if (isBack || e.key === "ArrowUp") {
        e.preventDefault();
        turnPage(-1);
      } else if (e.key === "Escape") {
        if (immersiveMode) {
          setImmersiveMode(false);
        } else if (isFullscreen) {
          document.exitFullscreen?.();
        } else {
          void handleBack();
        }
      } else if (e.key === "f") {
        toggleFullscreen();
      } else if (e.key === "i") {
        setImmersiveMode((v) => !v);
      } else if (e.key === "t") {
        setShowThumbnails((v) => !v);
      } else if (e.key === "?") {
        setShowShortcutsHelp((v) => !v);
      }
    },
    [
      direction,
      mode,
      isFullscreen,
      panelOpen,
      assistant,
      turnPage,
      handleBack,
      immersiveMode,
    ]
  );

  useEffect(() => {
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [handleKeyDown]);


  // Mouse wheel page turning — only for paged modes (webtoon/strip handle their own scrolling)
  const wheelThrottleRef = useRef(false);
  useEffect(() => {
    if (mode === "webtoon" || mode === "strip") return;
    const handleWheel = (e: WheelEvent) => {
      if (panelOpen || toolbarInteracting) return;
      if (wheelThrottleRef.current) return;
      const delta = e.deltaY;
      if (Math.abs(delta) < 30) return;
      wheelThrottleRef.current = true;
      setTimeout(() => { wheelThrottleRef.current = false; }, 300);
      turnPage(delta > 0 ? 1 : -1);
    };
    window.addEventListener("wheel", handleWheel, { passive: true });
    return () => window.removeEventListener("wheel", handleWheel);
  }, [mode, panelOpen, toolbarInteracting, turnPage]);

  // Fullscreen — fullscreenchange is the single source of truth for isFullscreen.
  const toggleFullscreen = useCallback(async () => {
    try {
      if (!document.fullscreenElement) {
        await document.documentElement.requestFullscreen?.();
      } else {
        await document.exitFullscreen?.();
      }
    } catch {
      // 浏览器拒绝或不支持全屏时保持当前状态，交由 fullscreenchange 同步真实结果。
    }
  }, []);

  useEffect(() => {
    const onFsChange = () => {
      setIsFullscreen(!!document.fullscreenElement);
      // 全屏切换后部分浏览器不会立刻按新视口重排 100dvh，
      // 这里强制读一次布局并触发一次重绘，避免上下留出旧高度的空白。
      void document.documentElement.offsetHeight;
      window.dispatchEvent(new Event("resize"));
    };
    document.addEventListener("fullscreenchange", onFsChange);
    document.addEventListener("webkitfullscreenchange", onFsChange);
    return () => {
      document.removeEventListener("fullscreenchange", onFsChange);
      document.removeEventListener("webkitfullscreenchange", onFsChange);
    };
  }, []);

  const handleTapCenter = useCallback(() => {
    setToolbarVisible((v) => !v);
  }, []);

  const handlePageChange = useCallback((page: number) => {
    setReaderPage(page, readerPages.length);
  }, [readerPages.length, setReaderPage]);

  useEffect(() => {
    if (restoring || !visiblePage || !visibleUnit || !readerNavigation.workId) return;
    const path = buildUnitReaderPath(readerNavigation.workId, visibleUnit, visiblePage.absolutePage);
    window.history.replaceState(window.history.state, "", appPath(path));
  }, [restoring, visiblePage, visibleUnit, readerNavigation.workId]);

  const toolbarProgressPage = visibleRelativePage;
  const toolbarProgressTotal = chapterPages.length;
  const chapterStart = currentPage - visibleRelativePage;
  const handleToolbarProgressChange = useCallback((page: number) => {
    handlePageChange(chapterStart + page);
    setJumpVersion((v) => v + 1);
  }, [chapterStart, handlePageChange]);

  const [scrollSpeed, setScrollSpeed] = useState(1);
  const scrolling = mode === 'webtoon' || mode === 'strip';
  const canPlay = autoPageActive && activeTab && !isLoading && !panelOpen && !assistant && !toolbarInteracting && readerOpts.autoPageInterval > 0;
  const stripPlayback = scrolling && canPlay ? {
    secondsPerScreen: readerOpts.autoPageInterval / scrollSpeed,
    onPause: () => setAutoPageActive(false),
    onEnd: () => {
      if (continuousScrollEnabled && nextVolume && visiblePage?.unitId === continuousPages[continuousPages.length - 1]?.unitId) {
        handleBoundaryReached('next');
      } else setAutoPageActive(false);
    },
  } : undefined;
  useEffect(() => {
    if (!canPlay || scrolling) return;

    const timer = setTimeout(() => {
      if (isAtForwardBoundary(effectiveMode, currentPage, readerPages.length, readerOpts.doubleCoverAlone)) {
        if (continuousReadingEnabled && nextVolume) handleBoundaryReached('next');
        else setAutoPageActive(false);
        return;
      }
      handlePageChange(adjacentReaderPage(effectiveMode, currentPage, 1, readerOpts.doubleCoverAlone));
    }, readerOpts.autoPageInterval * 1000);

    return () => clearTimeout(timer);
  }, [canPlay, scrolling, readerOpts.autoPageInterval, readerOpts.doubleCoverAlone, effectiveMode,
    currentPage, readerPages.length, handlePageChange, continuousReadingEnabled, nextVolume, handleBoundaryReached]);

  // 选项面板 onChange 处理
  const handleOptionsChange = useCallback((partial: Partial<typeof readerOpts>, restore = false) => {
    const anchor = getCurrentReadingAnchor();
    let nextMode = partial.mode ?? mode;
    if (!partial.mode) {
      if (partial.direction === "ttb" || partial.infiniteScroll) nextMode = "webtoon";
      else if (mode === "webtoon" && (partial.infiniteScroll === false || partial.direction)) nextMode = "single";
    }
    const wasContinuous = continuousScrollEnabled;
    const willContinuous =
      (nextMode === "webtoon" || nextMode === "strip")
      && (partial.continuousReading ?? readerOpts.continuousReading);

    if (restore) resetOptions();
    else updateReaderOpts(partial);
    setMode(nextMode);
    if (partial.direction !== undefined) setDirection(partial.direction);
    if (wasContinuous && !willContinuous) {
      leaveContinuousAtAnchor(anchor);
    } else if (!wasContinuous && willContinuous) {
      enterContinuousAtAnchor(anchor);
    }
  }, [
    continuousScrollEnabled,
    enterContinuousAtAnchor,
    getCurrentReadingAnchor,
    leaveContinuousAtAnchor,
    mode,
    readerOpts.continuousReading,
    readerOpts.mode,
    resetOptions,
    updateReaderOpts,
  ]);

  const handleModeChange = useCallback((nextMode: ComicReadingMode) => {
    handleOptionsChange({ mode: nextMode, infiniteScroll: nextMode === 'webtoon' });
  }, [handleOptionsChange]);

  const handleDirectionChange = useCallback((nextDirection: ReadingDirection) => {
    if (nextDirection === "ttb") {
      handleOptionsChange({
        direction: nextDirection,
        infiniteScroll: true,
        mode: "webtoon",
      });
      return;
    }
    const nextMode = mode === "webtoon" ? "single" : mode;
    handleOptionsChange({
      direction: nextDirection,
      infiniteScroll: false,
      mode: nextMode,
    });
  }, [handleOptionsChange, mode]);

  const handleOpenComicDetail = useCallback(async () => {
    await finish();
    if (readerNavigation.workId) {
      router.push(`/work/${encodeURIComponent(readerNavigation.workId)}`);
    } else {
      router.push(`/comic/${visibleComicId}`);
    }
  }, [finish, visibleComicId, readerNavigation.workId, router]);

  // 图片 CSS 滤镜
  const imageFilter = useMemo(() => {
    const b = readerOpts.imageBrightness;
    const co = readerOpts.imageContrast;
    const g = readerOpts.imageGrayscale;
    if (b === 100 && co === 100 && g === 0) return "";
    return `brightness(${b}%) contrast(${co}%) grayscale(${g}%)`;
  }, [readerOpts.imageBrightness, readerOpts.imageContrast, readerOpts.imageGrayscale]);

  // 计算容器宽度样式
  const containerWidthStyle = readerOpts.containerWidth
    ? (readerOpts.containerWidth.includes("%") || readerOpts.containerWidth.includes("px")
      ? readerOpts.containerWidth
      : `${readerOpts.containerWidth}px`)
    : undefined;

  // Realistic flip guard: only image comics in single/double mode, non-small screen, no reduced-motion
  const [reducedMotion, setReducedMotion] = useState(false);
  useEffect(() => {
    const mq = window.matchMedia("(prefers-reduced-motion: reduce)");
    const handler = () => setReducedMotion(mq.matches);
    handler();
    mq.addEventListener("change", handler);
    return () => mq.removeEventListener("change", handler);
  }, []);


  const realisticFlipDisabledReason = useMemo(() => {
    if (isNovel) return t.readerToolbar?.realisticFlipDisabledNovel || "小说暂不支持真实翻页";
    if (isPdf || usePdfView) return t.readerToolbar?.realisticFlipDisabledPdf || "PDF 暂不支持真实翻页";
    if (effectiveMode === "webtoon" || effectiveMode === "strip") return t.readerToolbar?.realisticFlipDisabledWebtoon || "长条模式暂不支持真实翻页";
    if (pages.length <= 1) return t.readerToolbar?.realisticFlipDisabledInsufficientPages || "页数不足，无法使用真实翻页";
    if (isSmallScreen) return t.readerToolbar?.realisticFlipDisabledSmallScreen || "小屏设备暂不支持真实翻页";
    if (reducedMotion) return t.readerToolbar?.realisticFlipDisabledReducedMotion || "系统已开启减少动态效果";
    return null;
  }, [isNovel, isPdf, usePdfView, effectiveMode, pages.length, isSmallScreen, reducedMotion, t]);
  const canUseRealisticFlip = realisticFlipDisabledReason === null;

  // Debug log for realistic flip conditions (dev only)
  useEffect(() => {
    if (import.meta.env.DEV) {
      console.debug("[realisticFlip]", {
        isNovel,
        isPdf,
        usePdfView,
        mode,
        effectiveMode,
        pagesLength: pages.length,
        isSmallScreen,
        reducedMotion,
        pageFlipEffect: readerOpts.pageFlipEffect,
        canUseRealisticFlip,
        disabledReason: realisticFlipDisabledReason,
      });
    }
  }, [isNovel, isPdf, usePdfView, mode, effectiveMode, pages.length, isSmallScreen, reducedMotion, readerOpts.pageFlipEffect, canUseRealisticFlip, realisticFlipDisabledReason]);

  // Theme toggle
  const handleToggleTheme = useCallback(() => {
    globalToggleTheme();
    // 手动在阅读器里切换背景时，把固定的背景偏好改回跟随主题，
    // 否则设置页里固定的 day/night 会把这次切换覆盖掉。
    if (readerOpts.readerBackground !== "system") {
      updateReaderOpts({ readerBackground: "system" });
    }
  }, [globalToggleTheme, readerOpts.readerBackground, updateReaderOpts]);

  const handleToggleFavorite = async () => {
    const result = await toggleComicFavorite(visibleComicId);
    if (result !== null && displayedId.current === visibleComicId) setIsFavorite(result);
  };

  const handleRating = async (newRating: number) => {
    const r = newRating === rating ? 0 : newRating;
    setRating(r);
    await updateComicRating(visibleComicId, r || null);
  };

  const handleAddTag = async () => {
    if (!newTag.trim()) return;
    await addComicTags(visibleComicId, [newTag.trim()]);
    if (displayedId.current !== visibleComicId) return;
    setNewTag("");
    void refetchDetail();
  };

  const handleRemoveTag = async (tagName: string) => {
    await removeComicTag(visibleComicId, tagName);
    if (displayedId.current === visibleComicId) void refetchDetail();
  };

  const handleClearAllTags = async () => {
    if (!comicDetail?.tags.length || !window.confirm(t.reader.clearAllTagsConfirm)) return;
    await clearAllComicTags(visibleComicId);
    if (displayedId.current === visibleComicId) void refetchDetail();
  };

  const en = locale === "en";
  const start = readerNavigation.startPage;
  const openingUrl = driveBook && !apiError && !workError && !isPdf && start !== null
    ? opening && apiLoading ? apiPath(`/api/comics/${encodeURIComponent(comicId)}/page/${opening.page}`)
      : apiPages[start]
    : undefined;
  const openingStatus = <ReaderStatus loading title={driveBook ? (en ? "Opening the 115 book…" : "正在读取 115 漫画…") : t.reader.loading}
    openingUrl={openingUrl ? staged.source(openingUrl) : undefined} filter={imageFilter} onBack={driveBook ? handleBack : undefined} />;
  if (isLoading) return openingStatus;
  if (apiError && pages.length === 0 && (apiError.startsWith("403") || apiError.toLowerCase().includes("forbidden") || apiError.includes("do not have access"))) {
    return <div className={panel.denied}><ForbiddenPage /></div>;
  }
  const loadError = workError || unitResolutionError || (!pages.length && apiError);
  if (loadError) {
    return <ReaderStatus title={t.reader.loadError} message={loadError} retry onBack={handleBack} />;
  }

  if (!pages.length) return <ReaderStatus title={t.reader.comicNotFound} onBack={handleBack} />;

  const chapterProgress = calculateReadingProgress(visibleRelativePage, chapterPages.length);

  return (
    <div className={`reader-shell h-dvh w-full overflow-hidden overflow-x-hidden transition-colors duration-300 ${immersiveMode ? "cursor-none " : ""}${
      readerTheme === "day" ? "bg-gray-100" : "bg-[#050505]"
    }`}>
      {/* Immersive ambient background — 沉浸阅读舱氛围（封面取色） */}
      {readerTheme !== "day" && (
        <div
          className="reader-ambient-bg"
          style={{
            background: [
              `radial-gradient(ellipse at 50% 8%, rgba(${ambientColors.primary}, 0.18) 0%, transparent 50%)`,
              `radial-gradient(ellipse at 20% 40%, rgba(${ambientColors.secondary}, 0.10) 0%, transparent 35%)`,
              `radial-gradient(ellipse at 80% 70%, rgba(${ambientColors.primary}, 0.06) 0%, transparent 30%)`,
              "linear-gradient(180deg, #07070a 0%, #050505 50%, #030303 100%)",
            ].join(", "),
          }}
        />
      )}

      <NextSpread.Provider value={staged}>
      <SpreadReady.Provider value={onSpreadReady}>
      <Suspense fallback={openingStatus}>
      {realisticFlipEnabled && canUseRealisticFlip ? (
        <RealisticBookView
          key={navigationKey}
          mode={effectiveMode === 'double' ? 'double' : 'single'}
          coverAlone={readerOpts.doubleCoverAlone}
          onBoundaryReached={handleReaderBoundaryReached}
          imageFilter={imageFilter}
          disabled={panelOpen || !!assistant || toolbarInteracting}
          preloadCount={readerOpts.preloadCount}
          comicId={visibleComicId}
          physicalPage={absoluteCurrentPage}
          physicalTotal={fileTotal}
          pages={pages}
          currentPage={currentPage}
          totalPages={readerPages.length}
          direction={direction === "rtl" ? "rtl" : "ltr"}
          readerTheme={readerTheme}
          fitMode={readerOpts.fitMode}
          containerWidth={containerWidthStyle}
          onPageChange={handlePageChange}
          onTapCenter={handleTapCenter}
        />
      ) : usePdfView && effectiveMode === "single" ? (
        <PdfView
          comicId={comicId}
          totalPages={pages.length}
          currentPage={currentPage}
          onPageChange={handlePageChange}
          onTotalPagesChange={setPdfTotalPages}
          onTapCenter={handleTapCenter}
          readerTheme={readerTheme}
        />
      ) : effectiveMode === "single" ? (
        <SinglePageView
          pages={pages}
          currentPage={currentPage}
          onPageChange={handlePageChange}
          onTapCenter={handleTapCenter}
          direction={direction === "ttb" ? "ltr" : direction}
          useRealData={useRealData}
          readerTheme={readerTheme}
          fitMode={readerOpts.fitMode}
          containerWidth={containerWidthStyle}
          preloadCount={readerOpts.preloadCount}
          comicId={visibleComicId}
          physicalPage={absoluteCurrentPage}
          physicalTotal={fileTotal}
          onBoundaryReached={handleReaderBoundaryReached}
          imageFilter={imageFilter}
        />
      ) : effectiveMode === "double" ? (
        <DoublePageView
          pages={pages}
          currentPage={currentPage}
          onPageChange={handlePageChange}
          onTapCenter={handleTapCenter}
          direction={direction === "ttb" ? "ltr" : direction}
          useRealData={useRealData}
          readerTheme={readerTheme}
          fitMode={readerOpts.fitMode}
          containerWidth={containerWidthStyle}
          preloadCount={readerOpts.preloadCount}
          comicId={visibleComicId}
          physicalPage={absoluteCurrentPage}
          physicalTotal={fileTotal}
          onBoundaryReached={handleReaderBoundaryReached}
          coverAlone={readerOpts.doubleCoverAlone}
          noGap={readerOpts.doublePageNoGap}
          imageFilter={imageFilter}
        />
      ) : effectiveMode === "strip" ? (
        <HorizontalStripView
          key={navigationKey}
          playback={stripPlayback}
          jumpVersion={jumpVersion}
          pages={readerPages}
          currentPage={currentPage}
          onPageChange={handlePageChange}
          onTapCenter={handleTapCenter}
          readerTheme={readerTheme}
          direction={direction === "ltr" ? "ltr" : "rtl"}
          onBoundaryReached={handleReaderBoundaryReached}
          nextVolumeTitle={continuousReadingEnabled && nextVolume ? chapterTitle(nextVolume, locale === 'en') : undefined}
          imageFilter={imageFilter}
          comicId={visibleComicId}
          physicalPage={absoluteCurrentPage}
          physicalTotal={fileTotal}
          preloadCount={readerOpts.preloadCount}
        />
      ) : (
        <WebtoonView
          key={navigationKey}
          playback={stripPlayback}
          pages={readerPages}
          currentPage={currentPage}
          jumpVersion={jumpVersion}
          onPageChange={handlePageChange}
          onTapCenter={handleTapCenter}
          useRealData={useRealData}
          readerTheme={readerTheme}
          containerWidth={containerWidthStyle}
          preloadCount={readerOpts.preloadCount}
          comicId={visibleComicId}
          physicalPage={absoluteCurrentPage}
          physicalTotal={fileTotal}
          onBoundaryReached={handleReaderBoundaryReached}
          nextVolumeTitle={continuousReadingEnabled && nextVolume ? chapterTitle(nextVolume, locale === 'en') : undefined}
          imageFilter={imageFilter}
        />
      )}
      </Suspense>
      </SpreadReady.Provider>
      </NextSpread.Provider>

      {/* 无感跳转过渡提示（底部 toast 样式） */}
      {volumeTransitionHint && (
        <div className={panel.toast} role="status">{volumeTransitionHint}</div>
      )}

      {toolbarVisible && (marksError || optionsError) && (
        <div role="status" className={panel.notice}>
          {marksError && <div>{en ? "Bookmarks not synced: " : "书签未同步："}{marksError}</div>}
          {optionsError && <div>{en ? "Preferences not synced: " : "阅读偏好未同步："}{optionsError}</div>}
        </div>
      )}
      {/* Toolbar */}
      <ReaderToolbar
        visible={toolbarVisible}
        title={seriesName || title}
        chapterTitle={currentChapterTitle || undefined}
        currentPage={currentPage}
        totalPages={pages.length}
        progressPage={toolbarProgressPage}
        progressTotalPages={toolbarProgressTotal}
        onProgressChange={handleToolbarProgressChange}
        mode={mode}
        direction={direction}
        isFullscreen={isFullscreen}
        readerTheme={readerTheme}
        onBack={() => { void handleBack(); }}
        onPageChange={handlePageChange}
        onModeChange={handleModeChange}
        onDirectionChange={handleDirectionChange}
        onToggleFullscreen={toggleFullscreen}
        onToggleTheme={handleToggleTheme}
        onShowInfo={useRealData ? () => setShowInfoPanel(true) : undefined}
        onShowSettings={() => setShowOptionsPanel(true)}
        autoPageActive={autoPageActive}
        autoPageInterval={readerOpts.autoPageInterval}
        scrollSpeed={scrollSpeed}
        onScrollSpeed={setScrollSpeed}
        onToggleAutoPage={() => setAutoPageActive((v) => !v)}
        onInteracting={setToolbarInteracting}
            isBookmarked={isBookmarked(absoluteCurrentPage)}
            onToggleBookmark={marksReady ? () => toggleBookmark(absoluteCurrentPage) : undefined}
            onShowBookmarks={marksReady ? () => setShowBookmarkPanel(true) : undefined}
            bookmarkCount={bookmarks.length}
            onShowShortcutsHelp={() => setShowShortcutsHelp(true)}
            isImmersive={immersiveMode}
            onToggleImmersive={() => setImmersiveMode((v) => !v)}
            onShowThumbnails={() => setShowThumbnails(true)}
            realisticFlipEnabled={realisticFlipEnabled && canUseRealisticFlip}
            canUseRealisticFlip={canUseRealisticFlip}
            onToggleRealisticFlip={() => setRealisticFlipSessionOverride((v) => v === null ? !preferredRealisticFlip : !v)}
            realisticFlipDisabledReason={realisticFlipDisabledReason}
            chapterCurrent={chapterPosition.current}
            chapterTotal={chapterPosition.total}
            canGoPreviousChapter={Boolean(prevVolume)}
            canGoNextChapter={Boolean(nextVolume)}
            onPreviousChapter={() => handleBoundaryReached("prev")}
            onNextChapter={() => handleBoundaryReached("next")}
            onShowChapters={() => setShowChapterDrawer(true)}
            continuousReading={readerOpts.continuousReading}
            onToggleContinuousReading={() => {
              const anchor = getCurrentReadingAnchor();
              const next = !readerOpts.continuousReading;
              updateReaderOpts({ continuousReading: next });
              if (effectiveMode !== "webtoon" && effectiveMode !== "strip") return;
              if (next) {
                enterContinuousAtAnchor(anchor);
              } else {
                leaveContinuousAtAnchor(anchor);
              }
            }}
            doubleCoverAlone={readerOpts.doubleCoverAlone}
            onToggleDoubleCoverAlone={() => updateReaderOpts({
              doubleCoverAlone: !readerOpts.doubleCoverAlone,
            })}
      />

      {/* Page number indicator (页码指示器可见性控制) */}
      {readerOpts.headerVisible && mode !== "webtoon" && mode !== "strip" && !toolbarVisible && !(isSmallScreen && isLandscape) && (
        <div className={panel.folio} dir="ltr">{visibleRelativePage + 1} / {chapterPages.length}</div>
      )}


      {/* Gesture hint — mobile only, shown once */}
      {showGestureHint && !panelOpen && <div className={panel.toast} role="status">{t.readerToolbar.gestureHint}</div>}

      {aiConfigured && <div className={panel.assistants} data-toolbar={toolbarVisible}
        onKeyDown={event => { if (event.key === " ") event.stopPropagation(); }}>
        {!isNovel && !isPdf && readerOpts.showTranslate && (
          <PageTranslateOverlay comicId={visibleComicId} pageIndex={absoluteCurrentPage} locale={locale}
            pageLabel={`${title} · ${visibleRelativePage + 1} / ${chapterPages.length}`}
            open={assistant === "translate"} onOpen={() => setAssistant("translate")} onClose={() => setAssistant(null)} />
        )}
        {readerOpts.showAIChat && (
          <AIChatPanel comicId={visibleComicId} locale={locale} contextImageUrl={readerPages[currentPage]}
            contextLabel={`${t.reader.currentPage}: ${visibleRelativePage + 1} / ${chapterPages.length}`}
            comicControls={{ open: assistant === "chat", onOpen: () => setAssistant("chat"), onClose: () => setAssistant(null) }} />
        )}
      </div>}

      {/* 手势引导提示（首次使用时显示） */}
      {showGestureGuide && (
        <ReaderPanel name="gestures" title={en ? "Reading gestures" : "阅读手势"} icon={<Hand />}
          onClose={() => setShowGestureGuide(false)}>
          <button type="button" className={panel.guide} onClick={() => setShowGestureGuide(false)}>
            <span>{en ? "Tap either edge or swipe to turn a page. Tap the center for controls." : "点两侧或滑动翻页，点中间显示或隐藏工具栏。"}</span>
            <span>{en ? "Pinch or double-tap to zoom." : "双指捏合或双击可缩放。"}</span>
            <strong>{en ? "Got it" : "知道了"}</strong>
          </button>
        </ReaderPanel>
      )}

      {/* Reader Options Panel */}
      {showOptionsPanel && (
        <ReaderOptionsPanel
          options={readerOpts}
          onChange={handleOptionsChange}
          onReset={hasOverride ? () => {
            handleOptionsChange(inherited, true);
            setShowOptionsPanel(false);
          } : undefined}
          resetLabel={locale === "en" ? "Use inherited settings" : "恢复跟随默认"}
          onClose={() => setShowOptionsPanel(false)}
        />
      )}

      {/* Bookmark Panel */}
      {showBookmarkPanel && marksReady && (
        <BookmarkPanel
          key={visibleComicId}
          comicId={visibleComicId}
          title={comicDetail?.title || seriesName || title}
          units={seriesVolumes}
          bookmarks={bookmarks}
          currentPage={absoluteCurrentPage}
          onJump={(pageIndex) => {
            setShowBookmarkPanel(false);
            const relative = pageIndex - (visibleUnit?.startPage ?? 0);
            if (relative >= 0 && relative < chapterPages.length) {
              handleToolbarProgressChange(relative);
              return;
            }
            const unit = seriesVolumes.find((candidate) => candidate.comicId === visibleComicId
              && pageIndex >= candidate.startPage && pageIndex < candidate.startPage + candidate.pageCount);
            if (unit) router.replace(buildUnitReaderPath(readerNavigation.workId, unit, pageIndex), location.state);
          }}
          onAdd={() => toggleBookmark(absoluteCurrentPage)}
          onRemove={removeBookmark}
          onClose={() => setShowBookmarkPanel(false)}
        />
      )}

      {showChapterDrawer && readerWork && seriesVolumes.length > 1 && (
        <ReaderDirectory key={navigationUnitId} work={readerWork} directory={directory} current={visibleUnit}
          page={visibleRelativePage} total={chapterPages.length} currentRef={currentChapterRef}
          onOpen={openEdition} onClose={() => setShowChapterDrawer(false)} />
      )}

      {(showOverlay || showThumbnails) && !showGestureGuide && (
        <ReaderThumbnails comicId={visibleComicId} title={title} pages={chapterPages} current={visibleRelativePage}
          overlay={showOverlay} onJump={handleToolbarProgressChange}
          onClose={() => { setShowOverlay(false); setShowThumbnails(false); }} />
      )}

      {showInfoPanel && useRealData && (
        <ReaderPanel name="info" title={t.reader.infoPanel} icon={<Info />} onClose={() => setShowInfoPanel(false)}>
          <div className={panel.info}>
            <section className={panel.readingCard}>
              <button type="button" className={panel.detail} onClick={handleOpenComicDetail} title={t.reader.viewDetail}>
                <strong dir="auto">{seriesName || title}</strong><ExternalLink />
              </button>
              {seriesName && title !== seriesName && <p dir="auto">{title}</p>}
              <dl aria-label={t.reader.readingInfo}>
                <div><dt>{t.reader.currentPage}</dt><dd dir="ltr">{visibleRelativePage + 1} / {chapterPages.length}</dd></div>
                <div><dt>{t.reader.readProgress}</dt><dd>{chapterProgress}%</dd></div>
              </dl>
              <div className={panel.progress}><span style={{ width: `${chapterProgress}%` }} /></div>
              {comicDetail?.lastReadAt && <p>{t.reader.lastRead} · {new Date(comicDetail.lastReadAt).toLocaleDateString(locale)}</p>}
            </section>
            <section>
              <div className={panel.line}>
                <h3>{t.reader.rating}</h3>
                <button type="button" onClick={handleToggleFavorite} aria-pressed={isFavorite} className={panel.secondary}>
                  <Heart fill={isFavorite ? "currentColor" : "none"} />
                  {isFavorite ? t.reader.favorited : t.reader.addFavorite}
                </button>
              </div>
              <div className={panel.rating} role="group" aria-label={t.reader.rating}>
                {[1, 2, 3, 4, 5].map(star => (
                  <button type="button" key={star} onClick={() => handleRating(star)} aria-pressed={rating === star}
                    aria-label={`${t.reader.rating} ${star} / 5`} data-filled={star <= rating}>
                    <Star fill={star <= rating ? "currentColor" : "none"} />
                  </button>
                ))}
              </div>
            </section>

            <section>
              <div className={panel.line}>
                <h3>{t.reader.tagsLabel}</h3>
                {comicDetail?.tags?.length ? (
                  <button type="button" className={panel.textButton} onClick={handleClearAllTags}>
                    <Trash2 />{t.reader.clearAllTags}
                  </button>
                ) : <span className={panel.hint}>{t.reader.noTags}</span>}
              </div>
              {!!comicDetail?.tags?.length && <div className={panel.tags}>
                {comicDetail.tags.map(tag => (
                  <span key={tag.name}>
                    <bdi>{tag.name}</bdi>
                    <button type="button" onClick={() => handleRemoveTag(tag.name)}
                      aria-label={`${en ? "Remove tag" : "删除标签"} ${tag.name}`}><X /></button>
                  </span>
                ))}
              </div>}
              <form className={panel.field} onSubmit={event => { event.preventDefault(); void handleAddTag(); }}>
                <input type="text" value={newTag} onChange={event => setNewTag(event.target.value)}
                  aria-label={t.reader.addTagPlaceholder} placeholder={t.reader.addTagPlaceholder} />
                <button type="submit" className={panel.action} aria-label={t.reader.addTagPlaceholder} disabled={!newTag.trim()}><Plus /></button>
              </form>
            </section>
            <div className={panel.editions}>
              {readerWork && visibleUnit && (
                <UnitEditions dark work={readerWork} unit={visibleUnit} currentId={navigationUnitId} onOpen={openEdition} />
              )}
              <RelatedEditions key={visibleComicId} comicId={visibleComicId} beforeOpen={finish} />
            </div>

            <section><h3>{t.reader.shortcuts}</h3><ReaderShortcuts compact /></section>
          </div>
        </ReaderPanel>
      )}

      {showShortcutsHelp && (
        <ReaderPanel name="shortcuts" title={t.reader.shortcuts} icon={<Keyboard />} onClose={() => setShowShortcutsHelp(false)}>
          <ReaderShortcuts />
        </ReaderPanel>
      )}

      {isSmallScreen && mode === "double" && effectiveMode === "single" && (
        <div role="status" className={panel.notice}>{t.reader.mobileAutoSingle}</div>
      )}

    </div>
  );
}