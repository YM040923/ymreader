import { apiPath } from "@/lib/base-path";
/**
 * 书库管理 API
 * 对应后端 /api/admin/libraries/*
 */

// ============================================================
// 类型定义
// ============================================================

export interface Library {
  id: string;
  name: string;
  type: "comic" | "novel" | "mixed";
  rootPath: string;
  rootPaths?: string[]; // 多目录支持，包含主路径和额外路径
  enabled: boolean;
  sortOrder: number;
  defaultAccess: "public" | "private";
  scanEnabled: boolean;
  lastScanAt: string | null;
  lastScanAdded: number;
  lastScanTotal: number;
  createdAt: string;
  updatedAt: string;
  comicCount: number;
  workCount?: number;
  unitCount?: number;
  fileCount?: number;
  canManage?: boolean;
}

export interface LibraryDeleteResult {
  success: boolean;
  libraryId: string;
  libraryName: string;
  deletedContents: number;
  thumbnailCacheDeleted: number;
  pageCacheDeleted: number;
  deleteSourceFiles: false;
}

export interface MetadataSource {
  id: string;
  enabled: boolean;
}

export interface MetadataSourcePreferences {
  configured: boolean;
  global: MetadataSource[];
  libraries: Record<string, MetadataSource[]>;
}

export interface UserLibraryAccess {
  libraryId: string;
  canView: boolean;
  canDownload: boolean;
  canManage: boolean;
}

export interface LibraryRootConflict {
  path: string;
  libraryId: string;
  libraryName: string;
  otherLibraryId: string;
  otherLibraryName: string;
}

export interface OwnershipIssue {
  physicalPath: string;
  targetLibraryId: string;
  targetLibraryName: string;
  targetRelativePath: string;
  targetId: string;
  action: "move" | "merge";
  resolvable: boolean;
  records: Array<{
    id: string;
    title: string;
    libraryId: string;
    libraryName: string;
    relativePath: string;
  }>;
}

export interface LibraryOwnershipPreview {
  issues: OwnershipIssue[];
  rootConflicts: LibraryRootConflict[];
  issueCount: number;
  duplicateRows: number;
  canReconcile: boolean;
}

export interface LibraryOwnershipReconcileResult {
  issueCount: number;
  reconciled: number;
  mergedRows: number;
  movedRows: number;
  blocked: number;
}

// ============================================================
// API 函数
// ============================================================

async function safeJson<T>(res: Response): Promise<T> {
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    try {
      const data = await res.json();
      msg = data.error || msg;
    } catch {
      // ignore
    }
    throw new Error(msg);
  }
  return res.json() as Promise<T>;
}

// 获取所有书库
export async function fetchLibraries(): Promise<Library[]> {
  const res = await fetch(apiPath("/api/admin/libraries"));
  const data = await safeJson<{ libraries: Library[] }>(res);
  return data.libraries || [];
}

export async function reorderLibraries(ids: string[]): Promise<void> {
  const res = await fetch(apiPath("/api/admin/libraries/order"), {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ids }),
  });
  await safeJson(res);
}

// 创建书库
export async function createLibrary(library: {
  name: string;
  type: "comic" | "novel" | "mixed";
  rootPath?: string;
  rootPaths?: string[];
  enabled?: boolean;
  sortOrder?: number;
  defaultAccess?: "public" | "private";
  scanEnabled?: boolean;
}): Promise<Library> {
  const res = await fetch(apiPath("/api/admin/libraries"), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(library),
  });
  const data = await safeJson<{ library: Library }>(res);
  return data.library;
}

// 更新书库
export async function updateLibrary(
  id: string,
  updates: Partial<{
    name: string;
    type: "comic" | "novel" | "mixed";
    rootPath: string;
    rootPaths?: string[];
    enabled: boolean;
    sortOrder: number;
    defaultAccess: "public" | "private";
    scanEnabled: boolean;
  }>
): Promise<Library> {
  const res = await fetch(apiPath(`/api/admin/libraries/${id}`), {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(updates),
  });
  const data = await safeJson<{ library: Library }>(res);
  return data.library;
}

// 删除书库：删除书库记录、内容索引和派生缓存，不删除本地原始文件。
export async function deleteLibrary(id: string): Promise<LibraryDeleteResult> {
  const res = await fetch(apiPath(`/api/admin/libraries/${id}`), {
    method: "DELETE",
  });
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return res.json() as Promise<LibraryDeleteResult>;
}

export interface LibraryAccess {
  libraryId: string;
  canView: boolean;
  canDownload: boolean;
  canManage: boolean;
}

// 获取用户的书库访问权限
export async function fetchUserLibraryAccess(userId: string): Promise<{
  userId: string;
  libraries: Array<Library & LibraryAccess>;
}> {
  const res = await fetch(apiPath(`/api/admin/users/${userId}/library-access`));
  return safeJson(res);
}

// 扫描单个书库
export async function scanLibrary(
  id: string
): Promise<{ added: number; removed: number; library: Library }> {
  const res = await fetch(apiPath(`/api/admin/libraries/${id}/scan`), {
    method: "POST",
  });
  return safeJson(res);
}

export const METADATA_SOURCES_CHANGED = "metadata-sources-changed";

export async function fetchMetadataSources(signal?: AbortSignal) {
  return safeJson<MetadataSourcePreferences>(await fetch(apiPath("/api/metadata/sources"), { cache: "no-store", signal }));
}

export async function saveMetadataSources(libraryId: string, sources: MetadataSource[] | null) {
  const res = await fetch(apiPath("/api/metadata/sources"), {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(sources === null ? { libraryId, inherit: true } : { libraryId, sources }),
  });
  return safeJson<MetadataSourcePreferences>(res);
}

// 扫描当前用户拥有管理权限的书库（管理员与 canManage 用户均可调用）。
export async function scanManagedLibrary(
  id: string
): Promise<{ added: number; removed: number; library: Library }> {
  const res = await fetch(apiPath(`/api/libraries/${id}/scan`), {
    method: "POST",
  });
  return safeJson(res);
}

export async function previewLibraryOwnership(): Promise<LibraryOwnershipPreview> {
  const res = await fetch(apiPath("/api/admin/libraries/ownership-preview"));
  return safeJson(res);
}

export async function reconcileLibraryOwnership(rootOwners: Record<string, string> = {}): Promise<LibraryOwnershipReconcileResult> {
  const res = await fetch(apiPath("/api/admin/libraries/ownership-reconcile"), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ confirm: true, rootOwners }),
  });
  const data = await safeJson<{ result: LibraryOwnershipReconcileResult }>(res);
  return data.result;
}

// 设置用户的书库访问权限
export async function setUserLibraryAccess(
  userId: string,
  libraryAccess: LibraryAccess[]
): Promise<void> {
  const res = await fetch(apiPath(`/api/admin/users/${userId}/library-access`), {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ libraryAccess }),
  });
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    throw new Error(data.error || `HTTP ${res.status}`);
  }
}

// 获取当前用户可访问的书库（非 admin 接口）。服务端已经统一返回
// Work/Unit/File 三层计数；前端不得再根据旧 Series 数据二次扣减。
export async function fetchAccessibleLibraries(): Promise<Library[]> {
  const res = await fetch(apiPath("/api/libraries/accessible"));
  const data = await safeJson<{ libraries: Library[] }>(res);
  return (data.libraries || []).map((library) => ({
    ...library,
    comicCount: library.workCount ?? library.comicCount ?? 0,
  }));
}

export interface LibraryDirectoryNode {
  name: string;
  path: string;
  workCount: number;
  hasChildren: boolean;
  coverUrl?: string;
  coverComicId?: string;
}

export interface LibraryDirectoryBreadcrumb {
  name: string;
  path: string;
}

export interface LibraryDirectoryListing {
  libraryId: string;
  parent: string;
  breadcrumbs: LibraryDirectoryBreadcrumb[];
  directories: LibraryDirectoryNode[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
}

export async function fetchLibraryDirectories(
  libraryId: string,
  parent = "",
  options: { page?: number; pageSize?: number; view?: "files" | "editions" } = {}
): Promise<LibraryDirectoryListing> {
  const params = new URLSearchParams();
  if (options.view) params.set("view", options.view);
  if (parent) params.set("parent", parent);
  if (options.page && options.page > 1) params.set("page", String(options.page));
  if (options.pageSize) params.set("pageSize", String(options.pageSize));
  const query = params.toString();
  const res = await fetch(
    apiPath(`/api/libraries/${encodeURIComponent(libraryId)}/directories${query ? `?${query}` : ""}`)
  );
  return safeJson<LibraryDirectoryListing>(res);
}
