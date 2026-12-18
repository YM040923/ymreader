"use client";

import { useState, useCallback, useEffect, useMemo } from "react";
import Link from "next/link";
import { BookOpen, ChevronDown, ArrowRight, Server, Shuffle } from "lucide-react";
import { fetchAccessibleLibraries, type Library } from "@/api/libraries";
import { fetchWorks, scanBookshelf } from "@/api/works";
import DashboardTopBar from "@/components/DashboardTopBar";
import DashboardMain from "@/components/home/DashboardMain";
import DashboardAmbientBackdrop from "@/components/home/DashboardAmbientBackdrop";
import { coverSource, useReadingShelf } from "@/components/home/dashboard-shelf";
import { useShelfLayout } from "@/components/home/shelf-preference";
import ServerActivityPanel from "@/components/ServerActivityPanel";
import UploadDialog from "@/components/UploadDialog";
import NSFWCoverGuard from "@/components/NSFWCoverGuard";
import { useToast } from "@/components/Toast";
import { LIBRARY_ACCESS_CHANGED_EVENT } from "@/hooks/useComicList";
import { usePrivacyMode } from "@/hooks/usePrivacyMode";
import { useReaderOptions } from "@/hooks/useReaderOptions";
import { useWorks } from "@/hooks/useWorks";
import { useDrive115Visible } from "@/hooks/useDrive115Visible";
import { useAuth } from "@/lib/auth-context";
import { useLocale, useTranslation } from "@/lib/i18n";
import { isNSFW } from "@/lib/nsfw";
import { buildWorkDetailPath, buildWorkReaderPath, canManageWorks, selectWorkReadingTarget, workToComic } from "@/lib/work-model";
import { shelfQuantity } from "@/lib/reader/workFolio";
import type { Work } from "@/types/work";

export default function Home() {
  const { user } = useAuth();
  if (!user) return null;
  return <Dashboard key={`${user.id}:${user.role}`} user={user} />;
}

function Dashboard({ user }: { user: { id: string; role: string } }) {
  const t = useTranslation();
  const { locale } = useLocale();
  const toast = useToast();
  const layout = useShelfLayout(user.id);
  const { enabled: privacyEnabled, blurNSFW } = usePrivacyMode();
  const hideNSFW = privacyEnabled && blurNSFW;
  const [accessibleLibraries, setAccessibleLibraries] = useState<Library[]>([]);
  const [accessRevision, setAccessRevision] = useState(0);
  const [uploadDialogOpen, setUploadDialogOpen] = useState(false);
  const [scanningLibrary, setScanningLibrary] = useState(false);
  const [serverOpen, setServerOpen] = useState(false);
  const canManage = canManageWorks(user, accessibleLibraries);
  const localLibraries = accessibleLibraries.filter(lib => lib.enabled && !lib.id.startsWith("d115_"));
  const onUpload = canManage && localLibraries.some(lib => lib.canManage || user.role === "admin")
    ? () => setUploadDialogOpen(true) : undefined;

  useEffect(() => {
    let cancelled = false;
    const resetAccess = () => {
      cancelled = true;
      setAccessibleLibraries([]);
      setUploadDialogOpen(false);
      setAccessRevision(value => value + 1);
    };
    window.addEventListener(LIBRARY_ACCESS_CHANGED_EVENT, resetAccess);
    fetchAccessibleLibraries().then(libraries => {
      if (!cancelled) setAccessibleLibraries(libraries);
    }).catch(() => {});
    return () => {
      cancelled = true;
      window.removeEventListener(LIBRARY_ACCESS_CHANGED_EVENT, resetAccess);
    };
  }, [accessRevision]);

  const recent = useWorks({ page: 1, pageSize: 6, sortBy: "addedAt", sortOrder: "desc" });
  const unread = useWorks({ page: 1, pageSize: 1, readingStatus: "unread" });
  const reading = useReadingShelf();
  const driveIds = [...recent.works.map(work => work.coverComicId), ...reading.comics.map(comic => comic.work?.coverComicId)];
  useDrive115Visible(driveIds.filter(id => id?.startsWith("c115_")).join(","), async () => {
    await Promise.all([recent.refreshVisible(), reading.refreshVisible()]);
  });
  const refetch = useCallback(async () => {
    await Promise.all([recent.refetch(), unread.refetch(), reading.refetch()]);
  }, [recent.refetch, unread.refetch, reading.refetch]);

  useEffect(() => {
    let frame = 0;
    const refresh = () => {
      if (document.visibilityState !== "visible") return;
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => { void refetch(); });
    };
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [refetch]);

  const handleScanLibrary = useCallback(async () => {
    setScanningLibrary(true);
    try {
      toast.success(await scanBookshelf());
      await refetch();
    } catch (reason) {
      toast.error(typeof reason === "object" && reason && "message" in reason ? String(reason.message) : "书库扫描未完成");
    } finally {
      setScanningLibrary(false);
    }
  }, [refetch, toast]);

  return (
    <DashboardAmbientBackdrop>
      <DashboardTopBar
        onUpload={onUpload}
        uploading={uploadDialogOpen}
        onScanLibrary={user.role === "admin" && localLibraries.length ? handleScanLibrary : undefined}
        scanning={scanningLibrary}
      />
      <DashboardMain
        layout={layout}
        reading={reading}
        recent={recent}
        hideNSFW={hideNSFW}
        onUpload={onUpload}
        recentLink={
          <Link href="/books?view=works&sortBy=addedAt&sortOrder=desc" className="ds-text-link">
            {t.dashboard.viewAll}<ArrowRight size={15} />
          </Link>
        }
      >
        <div className="ds-library">
          <section aria-label={t.dashboard.libraryOverview}>
            <h2><Link href="/books">{t.dashboard.allLibrary}<ArrowRight size={18} /></Link></h2>
            <dl className="ds-totals">
              <div><dt>{locale === "en" ? t.dashboard.totalItems : "作品总数"}</dt><dd>{recent.loading || recent.error ? "—" : recent.total}</dd></div>
              <div><dt>{t.dashboard.unread}</dt><dd>{unread.loading || unread.error ? "—" : unread.total}</dd></div>
            </dl>
          </section>
          {recent.total > 0 && <RandomPick key={accessRevision} hideNSFW={hideNSFW} canShuffle={recent.total > 1} />}
        </div>
        {user.role === "admin" && (
          <section className="ds-server">
            <button type="button" className="ds-text-link" aria-expanded={serverOpen} aria-controls="home-server"
              onClick={() => setServerOpen(open => !open)}>
              <Server size={15} />{locale === "en" ? "Server status" : "服务器状态"}<ChevronDown size={15} />
            </button>
            <div id="home-server" hidden={!serverOpen}>{serverOpen && <ServerActivityPanel />}</div>
          </section>
        )}
      </DashboardMain>
      {canManage && <UploadDialog open={uploadDialogOpen} onClose={() => setUploadDialogOpen(false)} onUploaded={refetch} />}
    </DashboardAmbientBackdrop>
  );
}

function RandomPick({ hideNSFW, canShuffle }: { hideNSFW: boolean; canShuffle: boolean }) {
  const t = useTranslation();
  const { locale } = useLocale();
  const [work, setWork] = useState<Work | null>(null);
  const [pick, setPick] = useState<{ excludeWorkId?: string }>({});
  const [pending, setPending] = useState(true);
  const [failed, setFailed] = useState(false);
  const comic = useMemo(() => work && workToComic(work), [work]);

  useEffect(() => {
    let cancelled = false;
    fetchWorks({ pageSize: 1, page: 1, sortBy: "random", excludeWorkId: pick.excludeWorkId })
      .then(({ works }) => {
        if (cancelled) return;
        if (works[0]) setWork(works[0]);
        else setFailed(true);
      })
      .catch(() => { if (!cancelled) setFailed(true); })
      .finally(() => { if (!cancelled) setPending(false); });
    return () => { cancelled = true; };
  }, [pick]);

  function shuffle() {
    setPending(true);
    setFailed(false);
    if (comic) setPick({ excludeWorkId: comic.id });
    else setPick({});
  }

  const en = locale === "en";
  const quantity = work && shelfQuantity(work, en);
  const counts = [quantity && quantity.unitCount > 0 && `${quantity.unitCount} ${quantity.unitLabel}`,
    work && work.pageCount > 0 && `${work.pageCount} ${t.dashboard.pages}`].filter(Boolean).join(" · ");
  const author = comic?.author?.trim();
  const concealed = !!comic && hideNSFW && isNSFW(comic);
  const description = concealed ? undefined : work?.description?.trim();
  const target = useMemo(() => work && selectWorkReadingTarget(work, {}), [work]);
  const { options, loaded } = useReaderOptions("", work?.libraryId);
  // 显式 page 会覆盖阅读器的默认恢复逻辑；关闭进度跟踪时从所选版本起始页打开。
  const resume = target?.isContinue && options.progressTracking;
  const action = resume ? t.dashboard.continueAction : t.comicDetail.startReading;
  return (
    <section className="ds-pick" aria-busy={pending} aria-labelledby="random-pick-heading">
      <div className="ds-pick-cover">
        {comic && <NSFWCoverGuard key={`${comic.id}:${hideNSFW}`} src={coverSource(comic.coverUrl)} alt={comic.title}
          isNSFW={isNSFW(comic)} blurEnabled={hideNSFW} fill unoptimized className="object-cover" sizes="118px" />}
      </div>
      <div className="ds-pick-body">
        <div className="ds-pick-info">
          <h2 id="random-pick-heading">{en ? t.dashboard.randomPick : "随机抽一本"}</h2>
          <div className="ds-pick-meta" aria-live="polite">
            {failed && <p className="ds-error" role="alert">{t.reader.loadError}</p>}
            {pending && !comic && <p className="ds-pick-loading">{t.common.loading}</p>}
            {comic && work && <>
              <h3><Link className="ds-book-link" title={comic.title} href={buildWorkDetailPath(comic.id)}>{comic.title}</Link></h3>
              {(author || counts) && <p className="ds-byline" title={[author, counts].filter(Boolean).join(" · ")}>
                {author && <span>{author}</span>}
                {counts && <span>{counts}</span>}
              </p>}
              {description ? <p className="ds-pick-description">{description}</p> :
                !concealed && !!work.tags?.length && <div className="ds-tags">
                  {work.tags.slice(0, 3).map(({ name }) => (
                    <Link key={name} href={`/books?tag=${encodeURIComponent(name)}`} title={name}>{name}</Link>
                  ))}
                </div>}
            </>}
          </div>
        </div>
        {(canShuffle || failed) && <button type="button" className="ds-text-link" onClick={shuffle} disabled={pending}>
          <Shuffle size={15} />{failed ? t.reader.retry : en ? t.dashboard.shuffle : "换一本"}
        </button>}
        {work && target && loaded && <Link className="ds-continue ds-pick-read" aria-label={`${action} ${work.title}`}
          state={comic?.readState} href={buildWorkReaderPath(work, target.unit, resume ? target.page : target.unit.startPage)}>
          <BookOpen size={17} />{action}
        </Link>}
      </div>
    </section>
  );
}
