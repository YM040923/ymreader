"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ThemeSwitcher } from "@/components/Navbar";
import { useLocale } from "@/lib/i18n";
import { useCoverAmbientColor } from "@/hooks/useCoverAmbientColor";
import { recentMarks } from "@/hooks/useReadingRecall";
import { chapterHeading, chapterLabel, isSupplement, recallFrames, volumeCatalog, type VolumeCard } from "@/lib/reader/workFolio";
import { WorkCover, Recall, ArtworkDialog } from "./Artwork";
import { useReaderOptions } from "@/hooks/useReaderOptions";
import { driveOpening } from "@/lib/reader/workNavigation";
import { ChapterCatalog } from "./ChapterCatalog";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import Link from "next/link";
import {
  ArrowLeft,
  BookOpen,
  Check,
  ChevronDown,
  FileStack,
  Bookmark, ChevronsDown, ChevronsUp, CircleCheck, Info, Pause, Play, Star,
  HardDrive,
  Loader2,
  Pencil,
  Save,
  FileSearch,
  Heart,
  GitMerge,
  RotateCcw,
  Scissors,
  Undo2,
  MoreHorizontal,
  RefreshCw,
  ListTree,
  X,
} from "lucide-react";
import { backfillWorkChapterTitles, fetchAllWorks, fetchWork, fetchWorkComic, mergeWorks, refreshWorkFiles, restoreWorkAutoGrouping, splitWork, undoLastWorkOperation } from "@/api/works";
import { UnitEditions } from "@/components/EditionPicker";
import { WorkFilesDialog } from "@/components/WorkFilesDialog";
import { apiPath } from "@/lib/base-path";
import { useDialogA11y } from "@/lib/dialog-a11y";
import { invalidateWorksCache } from "@/hooks/useWorks";
import { useDrive115Visible } from "@/hooks/useDrive115Visible";
import {
  buildWorkReaderPath,
  calculateWorkProgress,
  selectWorkReadingTarget,
  getWorkMetadataTarget,
  canManageWorkLibrary,
  getUnitEditions,
  unitFormat,
  unitProgress,
} from "@/lib/work-model";
import { formatDuration, formatFileSize } from "@/lib/comic-utils";
import type { ApiComic } from "@/hooks/useComicTypes";
import type { Work, WorkUnit } from "@/types/work";
import { useAuth } from "@/lib/auth-context";
import { usePrivacyMode } from "@/hooks/usePrivacyMode";
import { isNSFW } from "@/lib/nsfw";
import { WorkMetadataSearch } from "@/components/WorkMetadataSearch";
import { fetchAccessibleLibraries, type Library } from "@/api/libraries";
import {
  setWorkCategories,
  setWorkCoverUrl,
  setWorkTags,
  toggleWorkFavorite,
  updateWorkMetadata,
  uploadWorkCover,
} from "@/api/workMetadata";
import { SimilarComics } from "@/components/Recommendations";
import { useToast } from "@/components/Toast";
import styles from "./detail.module.css";

function workCover(work: Work): string {
  return work.coverUrl
    || (work.coverComicId
      ? apiPath(`/api/comics/${encodeURIComponent(work.coverComicId)}/thumbnail`)
      : apiPath("/api/placeholder/400/560"));
}

const METADATA_FIELD_LABELS = {
  title: "标题",
  author: "作者",
  publisher: "出版社",
  year: "年份",
  language: "语言",
  genre: "类型",
  status: "状态",
  tags: "标签（逗号分隔）",
  categories: "分类标识（逗号分隔）",
  coverUrl: "封面网址",
} as const;

export default function WorkDetailPage() {
  const params = useParams();
  const router = useRouter();
  const id = String(params?.id || "");
  const search = useSearchParams();
  const fileId = search.get("comicId");
  const fileUnitId = search.get("unitId");
  const [work, setWork] = useState<Work | null>(null);
  const [coverComic, setCoverComic] = useState<ApiComic>();
  const [showFiles, setShowFiles] = useState(false);
  const [showNotes, setShowNotes] = useState(false);
  const [folded, setFolded] = useState(false);
  const [scrolled, setScrolled] = useState(false);
  const [showCover, setShowCover] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [recallMissing, setRecallMissing] = useState(false);
  const [savingFavorite, setSavingFavorite] = useState(false);
  const [paused, setPaused] = useState(() => matchMedia('(prefers-reduced-motion: reduce)').matches || localStorage.getItem('work:pause') === 'yes');
  const heroRef = useRef<HTMLDivElement>(null);
  const descriptionRef = useRef<HTMLParagraphElement>(null);
  const [clipped, setClipped] = useState(false);
  const en = useLocale().locale === 'en';
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [showMetadata, setShowMetadata] = useState(false);
  const [editingTitle, setEditingTitle] = useState(false);
  const [viewMode, setViewMode] = useState<"cards" | "list" | "grid">(() => {
    const saved = localStorage.getItem("work:unitView");
    return saved === "grid" || saved === "list" ? saved : "cards";
  });
  const [showMerge, setShowMerge] = useState(false);
  const [adminMenuOpen, setAdminMenuOpen] = useState(false);
  const [backfillingTitles, setBackfillingTitles] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [mergeCandidates, setMergeCandidates] = useState<Work[]>([]);
  const [mergeQuery, setMergeQuery] = useState("");
  const [mergeTargetId, setMergeTargetId] = useState("");
  const [mergeLoading, setMergeLoading] = useState(false);
  const [merging, setMerging] = useState(false);
  const [splitMode, setSplitMode] = useState(false);
  const [selectedUnitIds, setSelectedUnitIds] = useState<Set<string>>(new Set());
  const [splitTitle, setSplitTitle] = useState("");
  const [splitting, setSplitting] = useState(false);
  const [showRestore, setShowRestore] = useState(false);
  const [restoring, setRestoring] = useState(false);
  const [showUndo, setShowUndo] = useState(false);
  const [undoing, setUndoing] = useState(false);
  const [membershipError, setMembershipError] = useState("");
  const [libraries, setLibraries] = useState<Library[]>([]);
  const [savingMetadata, setSavingMetadata] = useState(false);
  const [draft, setDraft] = useState({
    title: "", author: "", publisher: "", year: "", description: "",
    language: "", genre: "", status: "", tags: "", categories: "", coverUrl: "",
  });
  const { user } = useAuth();
  const { options, loaded: preferencesReady, error: preferenceError } = useReaderOptions();
  const recallEnabled = preferencesReady && options.detailRecall && !preferenceError;
  const flatCover = options.detailCoverMode === 'flat';
  const { enabled: privacyEnabled, blurNSFW } = usePrivacyMode();
  const toast = useToast();
  const canManage = work
    ? canManageWorkLibrary(user, work.libraryId, libraries)
    : user?.role === "admin";

  useDialogA11y(showUndo, "undo-dialog", () => {
    if (undoing) return;
    setShowUndo(false);
    setMembershipError("");
  });
  useDialogA11y(showRestore, "restore-dialog", () => {
    if (restoring) return;
    setShowRestore(false);
    setMembershipError("");
  });
  useDialogA11y(showMerge, "merge-dialog", () => {
    if (merging) return;
    setShowMerge(false);
    setMergeTargetId("");
    setMembershipError("");
  });

  const load = useCallback(async () => {
    if (!id || !preferencesReady) return;
    setLoading(true);
    setError("");
    try {
      const result = await fetchWork(id, { comicId: fileId || undefined, recall: recallEnabled });
      setWork(result);
      setDraft({
        title: result.title || "",
        author: result.author || "",
        publisher: result.publisher || "",
        year: result.year ? String(result.year) : "",
        description: result.description || "",
        language: result.language || "",
        genre: result.genre || "",
        status: result.status || "",
        tags: (result.tags || []).map((tag) => tag.name).join(", "),
        categories: (result.categories || []).map((category) => category.slug || category.name).join(", "),
        coverUrl: result.coverUrl || "",
      });
      setCoverComic(undefined);
    } catch (caught) {
      setError(
        typeof caught === "object" && caught && "message" in caught
          ? String(caught.message)
          : "作品加载失败",
      );
    } finally {
      setLoading(false);
    }
  }, [id, fileId, preferencesReady, recallEnabled]);

  const watching = work?.libraryId.startsWith("d115_") && !loading && !editingTitle && !showMetadata &&
    !showFiles && !showMerge && !splitMode && !savingMetadata && !refreshing;
  useDrive115Visible(watching ? id : "", async () => {
    const next = await fetchWork(id, { comicId: fileId || undefined, recall: recallEnabled });
    setWork(current => current === work ? next : current);
    invalidateWorksCache();
  });

  const cacheDriveCover = async () => {
    if (!work?.coverComicId || !canManage || refreshing) return;
    setRefreshing(true);
    try {
      const response = await fetch(apiPath(`/api/comics/${encodeURIComponent(work.coverComicId)}/drive-cover`), { method: "POST" });
      if (!response.ok) {
        const body = await response.json().catch(() => null);
        throw new Error(body?.error || "未能缓存 115 封面");
      }
      invalidateWorksCache();
      await load();
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "未能缓存 115 封面");
    } finally {
      setRefreshing(false);
    }
  };

  const refreshFiles = async () => {
    if (!work || !canManage || refreshing) return;
    setRefreshing(true);
    try {
      const { refreshed, updated, failed } = await refreshWorkFiles(work.id);
      invalidateWorksCache();
      if (failed > 0) {
        toast.warning(`已刷新 ${refreshed} 个文件，${failed} 个读取失败，已保留原记录`);
      } else {
        toast.success(`已刷新 ${refreshed} 个文件，${updated} 个文件的大小或页数有变化`);
      }
      await load();
    } catch (reason) {
      toast.error(typeof reason === "object" && reason && "message" in reason ? String(reason.message) : "刷新文件失败");
    } finally {
      setRefreshing(false);
    }
  };

  const backfillTitles = useCallback(async () => {
    if (!work || backfillingTitles) return;
    setBackfillingTitles(true);
    try {
      const result = await backfillWorkChapterTitles(work.id);
      if (result.matched > 0) {
        toast.success(`已补全 ${result.matched} 个章节标题`);
        await load();
      } else if (result.needed === 0) {
        toast.info("所有章节都已有标题");
      } else {
        toast.warning(result.error || "没有找到可回填的章节标题");
      }
    } catch (caught) {
      toast.error(caught instanceof Error ? caught.message : "补全章节标题失败");
    } finally {
      setBackfillingTitles(false);
    }
  }, [backfillingTitles, load, toast, work]);

  useEffect(() => {
    load();
  }, [load]);

  useEffect(() => {
    fetchAccessibleLibraries().then(setLibraries).catch(() => setLibraries([]));
  }, []);

  useEffect(() => {
    if (!adminMenuOpen) return;
    const closeOutside = (event: Event) => {
      if (!(event.target instanceof Element && event.target.closest("[data-work-admin]"))) setAdminMenuOpen(false);
    };
    document.addEventListener("pointerdown", closeOutside);
    document.addEventListener("focusin", closeOutside);
    return () => {
      document.removeEventListener("pointerdown", closeOutside);
      document.removeEventListener("focusin", closeOutside);
    };
  }, [adminMenuOpen]);

  useEffect(() => {
    localStorage.setItem("work:unitView", viewMode);
  }, [viewMode]);

  const saveMetadata = useCallback(async () => {
    if (!work || !canManage) return;
    setSavingMetadata(true);
    try {
      await updateWorkMetadata(work, {
        title: draft.title.trim(),
        author: draft.author.trim(),
        publisher: draft.publisher.trim(),
        year: draft.year.trim() ? Number(draft.year) : null,
        description: draft.description,
        language: draft.language.trim(),
        genre: draft.genre.trim(),
        status: draft.status.trim(),
      });
      await Promise.all([
        setWorkTags(work, draft.tags.split(/[,，]/).map((value) => value.trim()).filter(Boolean)),
        setWorkCategories(work, draft.categories.split(/[,，]/).map((value) => value.trim()).filter(Boolean)),
        draft.coverUrl.trim() ? setWorkCoverUrl(work, draft.coverUrl.trim()) : Promise.resolve(),
      ]);
      await load();
    } finally {
      setSavingMetadata(false);
    }
  }, [canManage, draft, load, work]);

  const saveTitle = useCallback(async () => {
    if (!work || !canManage || !draft.title.trim()) return;
    setSavingMetadata(true);
    try {
      await updateWorkMetadata(work, { title: draft.title.trim() });
      await load();
      setEditingTitle(false);
    } finally {
      setSavingMetadata(false);
    }
  }, [canManage, draft.title, load, work]);

  useEffect(() => {
    if (!work?.coverComicId || (work.author !== undefined && work.description !== undefined)) return;
    let cancelled = false;
    fetchWorkComic(work.coverComicId).then((comic) => {
      if (!cancelled) setCoverComic(comic);
    }).catch(() => {});
    return () => { cancelled = true; };
  }, [work]);
  useEffect(() => {
    const paragraph = descriptionRef.current;
    if (!paragraph || expanded) return;
    const observer = new ResizeObserver(() => setClipped(paragraph.scrollHeight > paragraph.clientHeight + 1));
    observer.observe(paragraph);
    return () => observer.disconnect();
  }, [loading, expanded, work?.description, coverComic?.description]);
  const coverColors = useCoverAmbientColor(work?.coverComicId || '', work ? workCover(work) : undefined);
  useEffect(() => {
    if (loading || !heroRef.current) return;
    const hero = heroRef.current;
    const observer = new IntersectionObserver(([entry]) => setScrolled(entry.boundingClientRect.bottom < 70), { rootMargin: '-60px 0px 0px' });
    observer.observe(hero);
    return () => observer.disconnect();
  }, [loading, folded]);
  useEffect(() => {
    setRecallMissing(false);
    setExpanded(false);
  }, [id, fileId]);
  useEffect(() => {
    if (editingTitle || showMetadata) {
      setFolded(false);
      window.scrollTo({ top: 0 });
    }
  }, [editingTitle, showMetadata]);
  const target = useMemo(() => {
    if (!work) return null;
    if (coverComic && work.units.every((unit) => unit.lastReadPage === undefined)) {
      return selectWorkReadingTarget(work, { [coverComic.id]: coverComic });
    }
    return selectWorkReadingTarget(work, {});
  }, [work, coverComic]);
  const sortedUnits = useMemo(() => [...(work?.units || [])].sort((a, b) => a.sortIndex - b.sortIndex), [work]);
  const fileTarget = useMemo(() => {
    if (!work || !fileId || !fileUnitId) return null;
    let fallback = null;
    for (const [index, volume] of sortedUnits.entries()) {
      const unit = getUnitEditions(volume).find(item => item.comicId === fileId);
      if (!unit) continue;
      const { page, started } = unitProgress(unit, work);
      const selection = { unit, page, isContinue: started, index };
      if (unit.id === fileUnitId) return selection;
      if (!fallback || unit.id === work.continueUnitId) fallback = selection;
    }
    return fallback;
  }, [work, sortedUnits, fileId, fileUnitId]);
  const unitIndexes = useMemo(() => new Map(sortedUnits.map((unit, index) => [unit.id, index])), [sortedUnits]);
  const volumes = useMemo(() => splitMode ? [] : volumeCatalog(sortedUnits), [sortedUnits, splitMode]);
  const metadataTarget = useMemo(
    () => (work ? getWorkMetadataTarget(work) : null),
    [work],
  );

  if (loading) {
    return (
      <main className="flex min-h-screen items-center justify-center bg-background">
        <Loader2 className="h-8 w-8 animate-spin text-accent" />
      </main>
    );
  }

  if (!work || error) {
    return (
      <main className="flex min-h-screen flex-col items-center justify-center gap-4 bg-background px-6 text-center">
        <FileStack className="h-14 w-14 text-muted/30" />
        <p className="text-sm text-muted">{error || "作品不存在"}</p>
        <div className="flex gap-2">
          <button
            onClick={() => router.push("/books")}
            className="rounded-xl bg-accent px-4 py-2 text-sm font-medium text-white"
          >
            返回书库
          </button>
          <button
            onClick={load}
            className="rounded-xl border border-border px-4 py-2 text-sm text-muted"
          >
            重试
          </button>
        </div>
      </main>
    );
  }

  const openMergeDialog = async () => {
    setShowMerge(true);
    setMergeQuery("");
    setMergeTargetId("");
    setMergeCandidates([]);
    setMergeLoading(true);
    setMembershipError("");
    try {
      const list = await fetchAllWorks({ libraryIds: [work.libraryId] });
      setMergeCandidates(list.filter((candidate) => candidate.id !== work.id));
    } catch (error) {
      setMergeCandidates([]);
      setMembershipError(error instanceof Error ? error.message : "加载作品列表失败");
    } finally {
      setMergeLoading(false);
    }
  };

  const confirmMerge = async (target: Work) => {
    if (merging) return;
    setMerging(true);
    setMembershipError("");
    try {
      await mergeWorks([target.id, work.id]);
      router.push(`/work/${encodeURIComponent(target.id)}`);
      router.refresh();
    } catch (error) {
      setMembershipError(error instanceof Error ? error.message : "合并失败");
      setMerging(false);
    }
  };

  const closeMergeDialog = () => {
    if (merging) return;
    setShowMerge(false);
    setMergeTargetId("");
    setMembershipError("");
  };

  const closeRestoreDialog = () => {
    if (restoring) return;
    setShowRestore(false);
    setMembershipError("");
  };

  const confirmRestore = async () => {
    if (restoring) return;
    setRestoring(true);
    setMembershipError("");
    try {
      await restoreWorkAutoGrouping(work.id);
      setShowRestore(false);
      router.push("/books");
      router.refresh();
    } catch (error) {
      setMembershipError(error instanceof Error ? error.message : "恢复失败");
      setRestoring(false);
    }
  };

  const closeUndoDialog = () => {
    if (undoing) return;
    setShowUndo(false);
    setMembershipError("");
  };

  const confirmUndo = async () => {
    if (undoing) return;
    setUndoing(true);
    setMembershipError("");
    try {
      await undoLastWorkOperation(work.id);
      setShowUndo(false);
      router.push("/books");
      router.refresh();
    } catch (error) {
      setMembershipError(error instanceof Error ? error.message : "撤销失败");
      setUndoing(false);
    }
  };

  const toggleSplitUnit = (unitId: string) => {
    setSelectedUnitIds((current) => {
      const next = new Set(current);
      if (next.has(unitId)) next.delete(unitId);
      else next.add(unitId);
      return next;
    });
  };

  const confirmSplit = async () => {
    if (selectedUnitIds.size === 0 || selectedUnitIds.size >= sortedUnits.length || splitting) return;
    setSplitting(true);
    setMembershipError("");
    try {
      const result = await splitWork(work.id, [...selectedUnitIds], splitTitle);
      setSplitMode(false);
      setSelectedUnitIds(new Set());
      setSplitTitle("");
      router.push(`/work/${encodeURIComponent(result.workId)}`);
    } catch (error) {
      setMembershipError(error instanceof Error ? error.message : "拆分失败");
    } finally {
      setSplitting(false);
    }
  };

  const metadata = {
    author: work.author || coverComic?.author || "",
    publisher: work.publisher || coverComic?.publisher || "",
    year: work.year ?? coverComic?.year ?? null,
    description: work.description || coverComic?.description || "",
    language: work.language || coverComic?.language || "",
    genre: work.genre || coverComic?.genre || "",
    rating: work.rating ?? coverComic?.rating ?? null,
    tags:
      work.tags?.length
        ? work.tags
        : (coverComic?.tags || []).map((tag) => ({
            name: tag.name,
            color: tag.color,
          })),
    categories:
      work.categories?.length
        ? work.categories
        : coverComic?.categories || [],
  };
  const completedItemCount = work.completedItemCount
    ?? sortedUnits.filter((unit) => unit.readingStatus === "finished").length;
  const overallProgress = work.readingStatus === "finished" ? 100 : target?.isContinue
    ? Math.min(99, calculateWorkProgress(work, target.unit.id, target.page)) : 0;
  const mergeMatches = mergeCandidates.filter((candidate) =>
    candidate.title.toLowerCase().includes(mergeQuery.trim().toLowerCase()),
  );
  const mergeTarget = mergeCandidates.find((candidate) => candidate.id === mergeTargetId) || null;

  const resumeIndex = target?.isContinue
    ? sortedUnits.findIndex((unit) => getUnitEditions(unit).some((entry) => entry.id === target.unit.id))
    : -1;
  const openReader = (unit: WorkUnit, page: number) =>
    router.push(buildWorkReaderPath(work, unit, page), {
      fromWorkDetail: work.id, opening: driveOpening(work, unit, page),
    });
  const readingTarget = fileTarget ?? target;
  const positionIndex = fileTarget?.index ?? resumeIndex;
  const positionUnit = sortedUnits[positionIndex];
  const cover = workCover(work);
  const hideCover = privacyEnabled && blurNSFW && (isNSFW(work) || isNSFW(metadata));
  const frames = !recallEnabled || hideCover || recallMissing || (fileTarget && fileTarget.unit.id !== target?.unit.id)
    ? [] : recallFrames(work, sortedUnits, target, recentMarks(user?.id, work.id));
  const mini = folded || scrolled;
  const positionLabel = positionUnit && chapterHeading(positionUnit, en);
  const relativePage = readingTarget ? readingTarget.page - readingTarget.unit.startPage + 1 : 1;
  const actionText = readingTarget?.isContinue ? (en ? 'Continue' : '继续阅读') : (en ? 'Read' : '开始阅读');
  const read = () => { if (readingTarget) openReader(readingTarget.unit, readingTarget.page); };
  const favorite = async () => {
    if (savingFavorite) return;
    setSavingFavorite(true);
    try {
      const next = await toggleWorkFavorite(work);
      if (next != null) {
        invalidateWorksCache();
        setWork(current => current?.id === work.id ? { ...current, isFavorite: next } : current);
      }
    } catch { toast.error(en ? 'Could not update favorite' : '收藏更新失败，请重试'); }
    finally { setSavingFavorite(false); }
  };
  const unfold = () => { setFolded(false); window.scrollTo({ top: 0 }); setScrolled(false); };
  const renderUnit = (unit: WorkUnit, index: number, highlighted: boolean, volume?: VolumeCard) => {
    const inCard = (at: number) => at === index || !!volume?.units.includes(sortedUnits[at]);
    const currentTarget = fileTarget && inCard(fileTarget.index) ? fileTarget : inCard(resumeIndex) ? target : null;
    if (volume) {
      const latest = volume.units.reduce((a, b) => (b.lastReadAt ?? '') > (a.lastReadAt ?? '') ? b : a);
      unit = volume.units.find(u => getUnitEditions(u).some(v => v.id === currentTarget?.unit.id)) ?? latest;
    }
    const editions = getUnitEditions(unit);
    const preferred = currentTarget?.unit ?? unit;
    const progress = unitProgress(preferred, work);
    const page = currentTarget?.page ?? progress.page;
    const position = page - preferred.startPage + 1;
    const started = progress.started || !!currentTarget?.isContinue;
    const finished = volume ? volume.units.every(u => u.readingStatus === 'finished')
      : preferred.readingStatus === 'finished' || (started && preferred.pageCount > 0 && position === preferred.pageCount);
    const isCurrent = !finished && inCard(resumeIndex) && target?.unit.id === preferred.id;
    const unitCover = volume ? apiPath(`/api/comics/${encodeURIComponent(preferred.comicId)}/thumbnail`)
      : preferred.coverUrl || (preferred === unit ? unit.coverUrl : undefined);
    const { number, name } = volume ? { number: en ? `Vol. ${volume.number}` : `第 ${volume.number} 卷`, name: '' } : chapterLabel(unit, en);
    const volumePages = volume?.units.reduce((sum, u) => sum + u.pageCount, 0) ?? 0;
    const priorPages = volume?.units.slice(0, volume.units.indexOf(unit)).reduce((sum, u) => sum + u.pageCount, 0) ?? 0;
    const percent = volumePages ? (priorPages + position) * 100 / volumePages : progress.percentage;
    const title = [number, name].filter(Boolean).join(' ');
    const category = isSupplement(unit) ? (en ? 'Extras & appendices' : '番外与附录') : '';
    const showCategory = !number && category && category !== name;
    const state = finished ? (en ? 'Read' : '已读') : isCurrent ? (en ? 'Resume' : '续读') : started ? (en ? 'Reading' : '在读') : (en ? 'Unread' : '未读');
    const openUnit = () => {
      if (splitMode) {
        toggleSplitUnit(unit.id);
        return;
      }
      openReader(preferred, page);
    };
    const selectedForSplit = selectedUnitIds.has(unit.id);
    return (
      <article key={unit.id} className={styles.unit} data-unit-index={index} data-selected={selectedForSplit} data-highlighted={highlighted} data-current={isCurrent}>
        <button
          type="button"
          onClick={openUnit}
          className={styles.openUnit}
          aria-pressed={splitMode ? selectedForSplit : undefined}
          aria-current={isCurrent ? "step" : undefined}
          title={title}
        >
          {viewMode !== 'list' && <span className={styles.thumbnail}
            data-chapter-cover={hideCover ? undefined : unitCover || ''}
            data-cloud-id={!hideCover && preferred.comicId.startsWith('c115_') ? preferred.comicId : undefined}
            data-cover-url={preferred.comicId.startsWith('c115_') ? unitCover : undefined}>
            <span aria-hidden="true">{(!category && number.match(/\d+(?:\.\d+)?/)?.[0].padStart(2, '0')) || <BookOpen size={22} />}</span>
            {!hideCover && unitCover && <img key={unitCover} alt="" loading="lazy" decoding="async"
              onError={event => { event.currentTarget.hidden = true; }} />}
          </span>}
          {splitMode && <span className={styles.selection}>{selectedForSplit && <Check size={16} />}</span>}
          <span className={styles.unitInfo}>
            <span className={styles.unitMeta}>
              {number ? <span>{number}</span> : showCategory ? <span className={styles.supplement}>{category}</span> : <span className={styles.unitTitle}>{name}</span>}
              {started ? <span className={styles.progress} data-finished={finished} title={state}>
                {finished ? <CircleCheck size={16} /> : <Bookmark size={16} fill="currentColor" />}<span>{state}</span>
              </span> : <span className="sr-only">{state}</span>}
            </span>
            {(number || showCategory) && name && <span className={styles.unitTitle}>{name}</span>}
            {started && !finished && percent > 0 && <span className={styles.inPage}>
              <i style={{ width: `${Math.min(99, percent)}%` }} />
            </span>}
          </span>
        </button>
        {!splitMode && editions.length > 1 && (
          <details className={styles.editions}>
            <summary>{editions.length} 个版本 <ChevronDown size={14} /></summary>
            <UnitEditions unit={unit} work={work} currentId={isCurrent ? preferred.id : undefined}
              onOpen={(edition, savedPage) => openReader(edition, edition.id === currentTarget?.unit.id ? page : savedPage)} />
          </details>
        )}
      </article>
    );
  };

  return (
    <main className={`${styles.page} min-h-screen bg-background ${splitMode ? "pb-52" : "pb-24"}`}>
      <div className={styles.sheet}>
        <header className={styles.topbar} data-mini={mini}>
          <button type="button" onClick={() => router.back('/books')} className={styles.back} aria-label={en ? 'Back' : '返回'}>
            <ArrowLeft size={21} /><span>{en ? 'Back' : '返回'}</span>
          </button>
          {mini && <button type="button" className={styles.mini} onClick={unfold}>
            {!hideCover && <img alt="" src={cover} />}<strong>{work.title}</strong>
            {positionLabel && <span>{positionLabel}</span>}
          </button>}
          {mini && readingTarget && <button type="button" className={styles.miniRead} onClick={read}>{actionText}</button>}
          <button type="button" className={styles.files} aria-label={en ? 'Files' : '作品文件'} onClick={() => setShowFiles(true)} disabled={refreshing || splitting || savingMetadata || backfillingTitles}>
            <HardDrive size={17} /><span>{en ? 'Files' : '作品文件'}</span>
          </button>
          {canManage && (
            <div data-work-admin className="relative" onKeyDown={(event) => {
              if (event.key === "Escape") {
                setAdminMenuOpen(false);
                event.currentTarget.querySelector("button")?.focus();
              }
            }}>
              <button type="button" disabled={refreshing} aria-expanded={adminMenuOpen}
                onClick={() => setAdminMenuOpen((value) => !value)} title="管理作品" aria-label="管理作品">
                {refreshing ? <Loader2 size={18} className="animate-spin" /> : <MoreHorizontal size={20} />}
                <span>管理</span>
              </button>
              {adminMenuOpen && (
                <div className={styles.adminMenu}>
                  <button type="button" onClick={() => { setAdminMenuOpen(false); setEditingTitle(true); }}><Pencil size={16} />修改作品标题</button>
                  <button type="button" onClick={() => { setAdminMenuOpen(false); setShowMetadata((value) => !value); }}><FileSearch size={16} />刮削与元数据</button>
                  <button type="button" disabled={backfillingTitles} onClick={() => { setAdminMenuOpen(false); void backfillTitles(); }}><ListTree size={16} />{backfillingTitles ? "补全中…" : "补全章节标题"}</button>
                  {work.libraryId.startsWith("d115_") ? (
                    <button type="button" disabled={refreshing || !work.coverComicId} onClick={() => { setAdminMenuOpen(false); void cacheDriveCover(); }}><RefreshCw size={16} />缓存 115 封面</button>
                  ) : (
                    <button type="button" disabled={refreshing || editingTitle || showMetadata || splitMode} onClick={() => { setAdminMenuOpen(false); void refreshFiles(); }}><RefreshCw size={16} />刷新作品文件</button>
                  )}
                  <button type="button" onClick={() => { setAdminMenuOpen(false); openMergeDialog(); }}><GitMerge size={16} />合并作品</button>
                  {sortedUnits.length > 1 && <button type="button" onClick={() => { setAdminMenuOpen(false); setSplitMode((value) => !value); setSelectedUnitIds(new Set()); setSplitTitle(""); setMembershipError(""); }}><Scissors size={16} />{splitMode ? "退出拆分" : "拆分单元"}</button>}
                  {work.manualMembership && <>
                    <button type="button" onClick={() => { setAdminMenuOpen(false); setMembershipError(""); setShowUndo(true); }}><RotateCcw size={16} />撤销上次整理</button>
                    <button type="button" onClick={() => { setAdminMenuOpen(false); setMembershipError(""); setShowRestore(true); }}><Undo2 size={16} />恢复自动分组</button>
                  </>}
                </div>
              )}
            </div>
          )}
          <ThemeSwitcher />
          <button type="button" aria-expanded={!mini} aria-controls="work-hero" className={styles.fold}
            title={mini ? (en ? 'Expand details' : '展开详情') : (en ? 'Collapse details' : '收起详情')}
            onClick={() => mini ? unfold() : setFolded(true)}>
            {mini ? <ChevronsDown size={19} /> : <ChevronsUp size={19} />}
          </button>
        </header>
        <div ref={heroRef} id="work-hero" className={styles.retract} data-folded={folded} inert={folded}>
          <div className={styles.heroBox}>
          <section className={styles.hero} aria-label={en ? 'Book details' : '作品详情'} data-recall={!!frames.length}
            data-paused={paused || mini || showCover} style={{ '--tint': `rgb(${coverColors.primary})` } as React.CSSProperties}>
          <WorkCover key={cover} cover={cover} title={work.title} flat={flatCover} hidden={hideCover} enlarge={() => setShowCover(true)} />
          <div className={styles.imprint}>
            <div className={styles.bookInfo}>
            {canManage && editingTitle ? (
              <div className={styles.titleEditor}>
                <input aria-label="作品标题" value={draft.title} onChange={(event) => setDraft((value) => ({ ...value, title: event.target.value }))} autoFocus />
                <button type="button" onClick={saveTitle} disabled={savingMetadata || !draft.title.trim()}><Save size={16} />保存</button>
                <button type="button" aria-label="取消修改" disabled={savingMetadata} onClick={() => {
                  setDraft((value) => ({ ...value, title: work.title }));
                  setEditingTitle(false);
                }}><X size={16} /></button>
              </div>
            ) : <div className={styles.title}>
              <h1 data-long={work.title.length > 10}>{work.title}</h1>
              {(target?.isContinue || work.readingStatus === 'finished') && <span className={styles.stamp}>
                {work.readingStatus === 'finished' ? (en ? 'Read' : '已读') : (en ? 'Reading' : '在读')}
              </span>}
            </div>}
            <div className={styles.byline}>
              {metadata.author && <strong><Pencil size={16} />{metadata.author}</strong>}
              {metadata.publisher && <span>{metadata.publisher}</span>}
              {!!metadata.year && <span>{metadata.year}{!en && ' 年'}</span>}
            </div>
            <div className={styles.labels}>
              {(work.externalRating != null || !!metadata.rating) && <span className={styles.rating}>
                <Star size={18} fill="currentColor" /><b>{work.externalRating ?? metadata.rating}</b>
                {work.externalRating != null && work.externalRatingSource}
              </span>}
              {metadata.tags.slice(0,3).map(tag => <Link key={tag.name} href={`/books?tag=${encodeURIComponent(tag.name)}`}>{tag.name}</Link>)}
              {!metadata.tags.length && metadata.genre && <span>{metadata.genre}</span>}
            </div>
            </div>
            {metadata.description && <div className={styles.description}>
              <p ref={descriptionRef} data-expanded={expanded}>{metadata.description}</p>
              {(expanded || clipped) && <button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
                {expanded ? (en ? 'Less' : '收起') : (en ? 'More' : '展开')}
              </button>}
            </div>}
            {fileTarget && <p className={styles.fileSelection}>{en ? 'Selected' : '已选文件'} · {positionLabel}
              {getUnitEditions(positionUnit).length > 1 && ` · ${unitFormat(fileTarget.unit)}`}
            </p>}
            <div className={styles.actions}>
              {readingTarget && <button type="button" onClick={read} className={styles.read}>
                <BookOpen size={22} />{actionText}
                {positionLabel && <small><span title={positionLabel}>{positionLabel}</span> · {en ? `p. ${relativePage}` : `第 ${relativePage} 页`}</small>}
              </button>}
              <button type="button" aria-pressed={!!work.isFavorite} className={styles.favorite} disabled={savingFavorite}
                aria-label={work.isFavorite ? (en ? 'Unfavorite' : '取消收藏') : (en ? 'Favorite' : '收藏')} onClick={favorite}>
                <Heart size={20} fill={work.isFavorite ? 'currentColor' : 'none'} />
                <span>{work.isFavorite ? (en ? 'Saved' : '已收藏') : (en ? 'Save' : '收藏')}</span>
              </button>
              <button type="button" className={styles.info} aria-label={en ? 'Book information' : '作品资料'} title={en ? 'Book information' : '作品资料'} aria-expanded={showNotes} aria-controls="work-notes" onClick={() => setShowNotes(!showNotes)}><Info size={22} /></button>
            </div>
          </div>
          {!!frames.length && <Recall frames={frames} units={sortedUnits} onEmpty={() => setRecallMissing(true)} />}
          </section>
          <div id="work-notes" className={styles.notes} hidden={!showNotes}>
            <div className={styles.publication}>
              {work.libraryId.startsWith('d115_') && <span>115 网盘</span>}
              {work.status && <span>{work.status}</span>}
              {!flatCover && <button type="button" onClick={() => { localStorage.setItem('work:pause',paused ? 'no' : 'yes'); setPaused(!paused); }}>
                {paused ? <Play size={16} /> : <Pause size={16} />}{paused ? (en ? 'Play animation' : '播放动效') : (en ? 'Pause animation' : '暂停动效')}
              </button>}
            </div>
            <div className={styles.tags}>
              {metadata.categories.filter(c => !metadata.tags.some(t => t.name === c.name)).map(category => <span key={`category-${category.id ?? category.name}`}>{category.name}</span>)}
              {metadata.tags.slice(3).map((tag) => (
                <Link key={`tag-${tag.name}`} href={`/books?tag=${encodeURIComponent(tag.name)}`}>{tag.name}</Link>
              ))}
              {!metadata.tags.length && metadata.genre && <span>{metadata.genre}</span>}
            </div>
            <div className={styles.publication}>
              {metadata.language && <span>{metadata.language}</span>}
              {work.externalRating != null && <span>{work.externalRatingSource || "评分"} {work.externalRating}{work.externalRatingMax ? `/${work.externalRatingMax}` : ""}</span>}
              {work.pageCount > 0 && <span>共 {work.pageCount} 页</span>}
              {work.fileSize > 0 && <span>{formatFileSize(work.fileSize)}</span>}
              {!!work.formats?.length && <span>{work.formats.join("、").toUpperCase()}</span>}
              {work.totalReadTime != null && <span>已读 {formatDuration(work.totalReadTime)}</span>}
              {work.updatedAt && <span>更新于 {new Date(work.updatedAt).toLocaleDateString("zh-CN")}</span>}
            </div>
            {work.rootPath && work.rootPath !== work.title && <p className="text-muted">{work.rootPath}</p>}
          </div>
          </div>
        </div>
        {showCover && !hideCover && <ArtworkDialog src={cover} label={work.title} close={() => setShowCover(false)} />}

        {canManage && showMetadata && metadataTarget && (
          <section className="mt-6">
            <div className="mb-4 flex items-center justify-between"><h2 className="text-lg font-semibold text-foreground">刮削、元数据与封面</h2><button type="button" onClick={() => setShowMetadata(false)} className="text-sm text-muted hover:text-foreground">收起</button></div>
            <div className="grid gap-3 sm:grid-cols-2">
              {(["title", "author", "publisher", "year", "language", "genre", "status", "tags", "categories", "coverUrl"] as const).map((field) => <label key={field} className="space-y-1 text-xs text-muted"><span>{METADATA_FIELD_LABELS[field]}</span><input value={draft[field]} onChange={(event) => setDraft((value) => ({ ...value, [field]: event.target.value }))} className="w-full rounded-xl border border-border/60 bg-background px-3 py-2 text-sm text-foreground outline-none focus:border-accent" /></label>)}
              <label className="space-y-1 text-xs text-muted sm:col-span-2"><span>简介</span><textarea value={draft.description} onChange={(event) => setDraft((value) => ({ ...value, description: event.target.value }))} rows={5} className="w-full rounded-xl border border-border/60 bg-background px-3 py-2 text-sm text-foreground outline-none focus:border-accent" /></label>
            </div>
            <div className="my-4 flex flex-wrap gap-2">
              <button onClick={saveMetadata} disabled={savingMetadata} className="rounded-xl bg-accent px-4 py-2 text-sm font-medium text-white disabled:opacity-50">{savingMetadata ? "保存中…" : "保存元数据"}</button>
              <label className="cursor-pointer rounded-xl border border-border/60 px-4 py-2 text-sm text-muted hover:text-foreground">上传作品封面<input type="file" accept="image/*" className="hidden" onChange={async (event) => { const file = event.target.files?.[0]; if (!file) return; await uploadWorkCover(work, file); await load(); }} /></label>
            </div>
            <WorkMetadataSearch workId={metadataTarget.id} libraryId={work.libraryId} groupName={work.title} contentType="comic"
              onApplied={warning => {
                invalidateWorksCache();
                if (warning) toast.warning(warning);
                else toast.success("作品资料已更新");
                void load();
              }} />
          </section>
        )}

        {canManage && splitMode && (
          <div id="split-action-bar" className="fixed inset-x-0 bottom-0 z-40 bg-card px-4 pb-[calc(0.75rem+env(safe-area-inset-bottom))] pt-3 sm:px-6">
            <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-2">
              <span className={`text-xs ${selectedUnitIds.size >= sortedUnits.length ? "text-accent" : "text-muted"}`}>
                {selectedUnitIds.size >= sortedUnits.length ? "至少保留一个单元" : `已选 ${selectedUnitIds.size} 个单元 · 同卷版本一起移动`}
              </span>
              <input aria-label="新作品标题" value={splitTitle} onChange={(event) => setSplitTitle(event.target.value)} placeholder="新作品标题（可选）" className="h-9 min-w-48 flex-1 rounded-lg border border-border bg-background px-3 text-sm outline-none focus:border-accent" />
              <button type="button" onClick={confirmSplit} disabled={selectedUnitIds.size === 0 || selectedUnitIds.size >= sortedUnits.length || splitting} className="h-9 rounded-lg bg-accent px-4 text-sm font-medium text-white disabled:opacity-40">{splitting ? "拆分中…" : "确认拆分"}</button>
              <button type="button" onClick={() => { setSplitMode(false); setSelectedUnitIds(new Set()); setSplitTitle(""); setMembershipError(""); }} className="h-9 rounded-lg border border-border px-3 text-sm text-muted">取消</button>
              {membershipError && <span className="text-xs text-accent">{membershipError}</span>}
            </div>
          </div>
        )}

        <ChapterCatalog key={`${work.id}:${fileId || ''}:${fileUnitId || ''}:${splitMode}`} units={sortedUnits} volumes={volumes}
          indexes={unitIndexes} current={resumeIndex} selected={positionIndex} completed={completedItemCount}
          percent={overallProgress} view={viewMode} setView={setViewMode} renderUnit={renderUnit} />

        {(work.representativeComicId || work.coverComicId) && <SimilarComics comicId={work.representativeComicId || work.coverComicId} />}
      </div>

      {showFiles && (
        <WorkFilesDialog work={work} libraries={libraries} canManage={canManage && !splitMode && !editingTitle && !showMetadata}
          onClose={() => setShowFiles(false)} onUpdated={async (removed) => {
            setShowFiles(false);
            if (removed) {
              router.replace("/books");
              return;
            }
            setSelectedUnitIds(new Set());
            setMembershipError("");
            await load();
          }} />
      )}
      {showMerge && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
          <div className="absolute inset-0 bg-black/60 backdrop-blur-sm animate-backdrop-in" onClick={closeMergeDialog} />
          <div id="merge-dialog" role="dialog" aria-modal="true" aria-labelledby="merge-dialog-title" className="relative w-full max-w-lg rounded-2xl border border-border bg-card p-5 shadow-2xl animate-modal-in">
            <div className="mb-4 flex items-center justify-between">
              <div>
                <h2 id="merge-dialog-title" className="text-base font-semibold text-foreground">合并作品</h2>
                <p className="mt-0.5 text-xs text-muted">把当前作品并入所选作品，章节与阅读进度随之合并</p>
              </div>
              <button type="button" onClick={closeMergeDialog} className="rounded-lg p-1.5 text-muted hover:bg-background hover:text-foreground" title="关闭"><X className="h-4 w-4" /></button>
            </div>
            <input autoFocus data-autofocus value={mergeQuery} onChange={(event) => setMergeQuery(event.target.value)} placeholder="搜索目标作品标题" className="mb-3 h-9 w-full rounded-lg border border-border bg-background px-3 text-sm outline-none focus:border-accent" />
            {membershipError && <p className="mb-2 text-xs text-accent">{membershipError}</p>}
            <div className="max-h-80 space-y-1 overflow-y-auto">
              {mergeLoading && <p className="py-6 text-center text-sm text-muted">加载中…</p>}
              {!mergeLoading && mergeMatches.map((candidate) => {
                const selected = candidate.id === mergeTargetId;
                return (
                  <button key={candidate.id} type="button" disabled={merging} onClick={() => setMergeTargetId(selected ? "" : candidate.id)} className={`flex w-full items-center gap-3 rounded-lg p-2 text-left transition-colors disabled:opacity-50 ${selected ? "bg-accent/10" : "hover:bg-background"}`}>
                    {!(privacyEnabled && blurNSFW && isNSFW(candidate)) && <img src={workCover(candidate)} alt="" className="h-12 w-9 shrink-0 rounded-md object-cover" />}
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-sm font-medium text-foreground">{candidate.title}</span>
                      <span className="block text-[11px] text-muted">{candidate.itemCount} 话/卷 · {candidate.pageCount} 页</span>
                    </span>
                    <GitMerge className={`h-4 w-4 shrink-0 ${selected ? "text-accent" : "text-muted"}`} />
                  </button>
                );
              })}
              {!mergeLoading && mergeMatches.length === 0 && (
                <p className="py-6 text-center text-sm text-muted">没有可合并的作品</p>
              )}
            </div>
            {mergeTarget && (
              <div className="mt-3 flex items-center gap-3">
                <span className="min-w-0 flex-1 truncate text-xs text-muted">当前作品将并入《{mergeTarget.title}》</span>
                <button type="button" disabled={merging} onClick={() => confirmMerge(mergeTarget)} className="h-9 shrink-0 rounded-lg bg-accent px-4 text-sm font-medium text-white disabled:opacity-40">{merging ? "合并中…" : "确认合并"}</button>
              </div>
            )}
          </div>
        </div>
      )}
      {showUndo && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
          <div className="absolute inset-0 bg-black/60 backdrop-blur-sm animate-backdrop-in" onClick={closeUndoDialog} />
          <div id="undo-dialog" role="dialog" aria-modal="true" aria-labelledby="undo-dialog-title" className="relative w-full max-w-md rounded-2xl border border-border bg-card p-5 shadow-2xl animate-modal-in">
            <div className="mb-3 flex items-start justify-between gap-3">
              <div>
                <h2 id="undo-dialog-title" className="text-base font-semibold text-foreground">撤销上次整理</h2>
                <p className="mt-1 text-xs text-muted">只恢复最近一次合并或拆分前的作品归属。文件、阅读进度和已经保存的元数据不会删除。</p>
              </div>
              <button type="button" onClick={closeUndoDialog} className="rounded-lg p-1.5 text-muted hover:bg-background hover:text-foreground" title="关闭"><X className="h-4 w-4" /></button>
            </div>
            {membershipError && <p className="mb-3 text-xs text-accent">{membershipError}</p>}
            <div className="flex justify-end gap-2">
              <button type="button" data-autofocus onClick={closeUndoDialog} disabled={undoing} className="h-9 rounded-lg border border-border px-4 text-sm text-muted disabled:opacity-40">取消</button>
              <button type="button" onClick={confirmUndo} disabled={undoing} className="h-9 rounded-lg bg-accent px-4 text-sm font-medium text-white disabled:opacity-40">{undoing ? "撤销中…" : "确认撤销"}</button>
            </div>
          </div>
        </div>
      )}
      {showRestore && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
          <div className="absolute inset-0 bg-black/60 backdrop-blur-sm animate-backdrop-in" onClick={closeRestoreDialog} />
          <div id="restore-dialog" role="dialog" aria-modal="true" aria-labelledby="restore-dialog-title" className="relative w-full max-w-md rounded-2xl border border-border bg-card p-5 shadow-2xl animate-modal-in">
            <div className="mb-3 flex items-start justify-between gap-3">
              <div>
                <h2 id="restore-dialog-title" className="text-base font-semibold text-foreground">恢复自动分组</h2>
                <p className="mt-1 text-xs text-muted">清除本作品的手动合并/拆分关系，按原始目录重新分组。文件、阅读进度和已保存的元数据不会被删除。</p>
              </div>
              <button type="button" onClick={closeRestoreDialog} className="rounded-lg p-1.5 text-muted hover:bg-background hover:text-foreground" title="关闭"><X className="h-4 w-4" /></button>
            </div>
            {membershipError && <p className="mb-3 text-xs text-accent">{membershipError}</p>}
            <div className="flex justify-end gap-2">
              <button type="button" data-autofocus onClick={closeRestoreDialog} disabled={restoring} className="h-9 rounded-lg border border-border px-4 text-sm text-muted disabled:opacity-40">取消</button>
              <button type="button" onClick={confirmRestore} disabled={restoring} className="h-9 rounded-lg bg-accent px-4 text-sm font-medium text-white disabled:opacity-40">{restoring ? "恢复中…" : "确认恢复"}</button>
            </div>
          </div>
        </div>
      )}
    </main>
  );
}
