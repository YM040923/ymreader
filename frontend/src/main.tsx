import React from "react";
import ReactDOM from "react-dom/client";
import { BrowserRouter, Routes, Route, Outlet, useLocation, useParams } from "react-router-dom";
import "@/app/globals.css";
import "@/components/book-card-size.css";

import { ThemeProvider } from "@/lib/theme-context";
import { I18nProvider } from "@/lib/i18n";
import { AuthProvider } from "@/lib/auth-context";
import { AuthGuard } from "@/components/AuthGuard";
import { PWARegister } from "@/app/pwa-register";
import { useAuth } from "@/lib/auth-context";
import { Navigate } from "react-router-dom";
import { useSiteSettings } from "@/hooks/useSiteSettings";
import { displaySiteName } from "@/components/Navbar";

import { ErrorBoundary } from "@/components/ErrorBoundary";
import { ToastProvider } from "@/components/Toast";
import { ShellChromeProvider } from "@/lib/shell-chrome";
import DesktopSidebar from "@/components/DesktopSidebar";
import MobileBottomNav from "@/components/MobileBottomNav";
import PageProgressBar from "@/components/PageProgressBar";
import { LibraryTypeCompatibilityGuard } from "@/components/LibraryTypeCompatibilityGuard";
import { seriesIdFromShelfId } from "@/lib/series-id";
import { apiPath, getBasePath } from "@/lib/base-path";
import { parseReaderNavigation } from "@/lib/work-model";
import { openingPage } from "@/lib/reader/workNavigation";

// Pages — imported directly from original Next.js pages
// The "use client" directive is harmless in Vite
import Home from "@/app/page";
const BooksPage = React.lazy(() => import("@/app/books/page"));
const ComicDetail = React.lazy(() => import("@/app/comic/[id]/page"));
const WorkDetail = React.lazy(() => import("@/app/work/[id]/page"));
const Reader = React.lazy(() => import("@/app/reader/[id]/page"));
const NovelReader = React.lazy(() => import("@/app/novel/[id]/page"));
const SeriesDetail = React.lazy(() => import("@/app/series/[id]/page"));
const Recommendations = React.lazy(() => import("@/app/recommendations/page"));
const Stats = React.lazy(() => import("@/app/stats/page"));
const Logs = React.lazy(() => import("@/app/logs/page"));
const Settings = React.lazy(() => import("@/app/settings/page"));
const Scraper = React.lazy(() => import("@/app/scraper/page"));
const TagManager = React.lazy(() => import("@/app/tag-manager/page"));
const DataAdmin = React.lazy(() => import("@/app/data-admin/page"));
const DataQA = React.lazy(() => import("@/app/data-qa/page"));
const History = React.lazy(() => import("@/app/history/page"));
const BookFlipDevPage = React.lazy(() => import("@/app/dev/book-flip/page"));

/** 动态设置浏览器标签页标题 */
function SiteTitle() {
  const { siteName } = useSiteSettings();
  React.useEffect(() => {
    document.title = `${displaySiteName(siteName)} - Comic Reader`;
  }, [siteName]);
  return null;
}

/** 管理员路由守卫 —— 非管理员用户重定向到首页 */
function AdminRoute({ children }: { children: React.ReactNode }) {
  const { user } = useAuth();
  if (user && user.role !== "admin") {
    return <Navigate to="/" replace />;
  }
  return <>{children}</>;
}

function ComicDetailRoute() {
  const { id = "" } = useParams();
  const seriesId = seriesIdFromShelfId(id);
  if (seriesId) {
    return <Navigate to={`/series/${seriesId}`} replace />;
  }
  return <ComicDetail />;
}

/**
 * 作品卡片继续复用现有 ComicCard。后端为作品生成 series-{id} 的虚拟卡片 ID，
 * 这里在进入阅读器前将其安全转发到作品详情页；普通漫画仍进入原阅读器。
 */
function ReaderRoute() {
  const { id = "" } = useParams();
  const seriesId = seriesIdFromShelfId(id);
  if (seriesId) {
    return <Navigate to={`/series/${seriesId}`} replace />;
  }
  return <OpeningReader id={id} />;
}

function PageLoading() {
  return <div className="flex items-center justify-center h-screen"><div className="animate-spin rounded-full h-8 w-8 border-b-2 border-gray-900 dark:border-white"></div></div>;
}

function OpeningReader({ id }: { id: string }) {
  const location = useLocation();
  const hint = openingPage(location.state?.opening, parseReaderNavigation(location.search), id);
  const url = hint && apiPath(`/api/comics/${encodeURIComponent(id)}/page/${hint.page}`);
  return <React.Suspense fallback={url ? <img className="h-dvh w-full bg-black object-contain" src={url} fetchPriority="high" alt="" /> : <PageLoading />}>
    <Reader />
  </React.Suspense>;
}

/** 只替换当前路由内容，外层导航框架保持挂载。 */
function AnimatedOutlet() {
  const location = useLocation();
  // One reading session can span several archive files in the same work.
  const readingWork = location.pathname.startsWith('/reader/') && new URLSearchParams(location.search).get('workId');
  return (
    <div key={readingWork ? `reader:${readingWork}` : location.pathname} className={`animate-page-enter ${location.pathname.startsWith('/work/') ? 'overflow-x-clip' : 'overflow-x-hidden'}`}>
      <Outlet />
    </div>
  );
}

function PersistentShellLayout() {
  return (
    <div className="min-h-screen overflow-x-hidden">
      <DesktopSidebar />
      <div className="min-h-screen lg:ml-[var(--shell-sidebar-width)] transition-[margin] duration-300 ease-out">
        <AnimatedOutlet />
      </div>
    </div>
  );
}

function AppRoutes() {
  return (
    <Routes>
      <Route element={<PersistentShellLayout />}>
        <Route index element={<Home />} />
        <Route path="books" element={<BooksPage />} />
        <Route path="recommendations" element={<Recommendations />} />
        <Route path="stats" element={<AdminRoute><Stats /></AdminRoute>} />
        <Route path="logs" element={<AdminRoute><Logs /></AdminRoute>} />
        <Route path="settings" element={<Settings />} />
        <Route path="history" element={<History />} />
        <Route path="scraper" element={<AdminRoute><Scraper /></AdminRoute>} />
        <Route path="tag-manager" element={<AdminRoute><TagManager /></AdminRoute>} />
        <Route path="data-admin" element={<AdminRoute><DataAdmin /></AdminRoute>} />
        <Route path="data-qa" element={<AdminRoute><DataQA /></AdminRoute>} />
      </Route>

      <Route element={<AnimatedOutlet />}>
        <Route path="work/:id" element={<WorkDetail />} />
        <Route path="comic/:id" element={<ComicDetailRoute />} />
        <Route path="reader/:id" element={<ReaderRoute />} />
        <Route path="novel/:id" element={<NovelReader />} />
        <Route path="series/:id" element={<SeriesDetail />} />
        <Route path="dev/book-flip" element={<BookFlipDevPage />} />
        <Route path="*" element={<Navigate to="/books" replace />} />
      </Route>
    </Routes>
  );
}

function App() {
  return (
    <BrowserRouter basename={getBasePath()}>
      <ErrorBoundary>
        <ThemeProvider>
          <I18nProvider>
            <AuthProvider>
              <ToastProvider>
                <ShellChromeProvider>
                  <AuthGuard>
                    <SiteTitle />
                    <LibraryTypeCompatibilityGuard />
                    <PageProgressBar />
                    <React.Suspense fallback={<PageLoading />}>
                      <AppRoutes />
                    </React.Suspense>
                    <MobileBottomNav />
                  </AuthGuard>
                </ShellChromeProvider>
              </ToastProvider>
            </AuthProvider>
          </I18nProvider>
        </ThemeProvider>
      </ErrorBoundary>
      <PWARegister />
    </BrowserRouter>
  );
}

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>
);
